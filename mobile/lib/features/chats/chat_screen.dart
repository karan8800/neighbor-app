import 'dart:async';
import 'dart:typed_data';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/format.dart';
import '../../core/geo.dart';
import '../../core/json.dart';
import '../../core/media.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../deals/offers.dart';
import '../food/food_ready.dart';
import '../maps/map_bits.dart';
import 'chat_api.dart';

/// Opens the conversation about [postId] between the poster and [helperId] (the other neighbor).
/// When I'm the poster, helperId is the neighbor I talk to; when I'm not, helperId is my own id.
/// The poster may pass an empty helperId to choose from everyone who messaged about the post.
Future<void> openChat(BuildContext context, {required String postId, required String helperId}) async {
  final s = AppStore.instance;
  final p = s.post(postId);
  if (p == null) {
    showToast(context, errorWords['gone']!);
    return;
  }
  var hid = helperId;
  if (hid.isEmpty) {
    final hs = p.threads.keys.toList();
    if (hs.isEmpty) {
      showToast(context, 'No one has messaged about this yet.');
      return;
    }
    if (hs.length == 1) {
      hid = hs.first;
    } else {
      final picked = await showAppSheet<String>(context, builder: (ctx) => _WhoSheet(post: p));
      if (picked == null || !context.mounted) return;
      hid = picked;
    }
  }
  if (!okId(hid)) return;
  final me = s.me.id;
  // only the poster or the neighbor in this thread may open it
  if (p.by != me && hid != me) return;
  if (p.by == me && hid == me) {
    showToast(context, "You can't accept your own request.");
    return;
  }
  await Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => _ChatPage(initial: p, helperId: hid)));
  s.scheduleRefresh();
}

bool _isRideParty(Post p, AppStore s) =>
    p.kind == 'bike' && (p.status == 'accepted' || p.status == 'done') && (p.by == s.me.id || p.helper == s.me.id);

/// "2.4" or "3" (like the website prints numbers).
String _num(double v) => v == v.roundToDouble() ? v.round().toString() : v.toString();

// ------------------------------------------------------------------ who to talk to

class _WhoSheet extends StatelessWidget {
  const _WhoSheet({required this.post});
  final Post post;
  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    return SheetBody(title: 'Who do you want to talk to?', subtitle: aboutPost(post), children: [
      for (final e in post.threads.entries)
        ListTile(
          contentPadding: EdgeInsets.zero,
          leading: Avatar(e.key),
          title: Row(children: [
            Flexible(child: Text(s.nameOf(e.key), overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700))),
            if (post.helper == e.key) ...[const SizedBox(width: 8), Pill('Said yes', color: c.ok)],
          ]),
          subtitle: Text(e.value.text, maxLines: 1, overflow: TextOverflow.ellipsis),
          onTap: () => Navigator.pop(context, e.key),
        ),
    ]);
  }
}

// ------------------------------------------------------------------ the chat page

class _Pending {
  _Pending(this.kind, this.name, this.size, this.bytes);
  final String kind; // img | pdf
  final Uint8List? bytes;
  String name;
  int size;
  String? id;
  bool busy = true;
}

class _ChatPage extends StatefulWidget {
  const _ChatPage({required this.initial, required this.helperId});
  final Post initial;
  final String helperId;
  @override
  State<_ChatPage> createState() => _ChatPageState();
}

class _ChatPageState extends State<_ChatPage> {
  final List<ChatMessage> _msgs = [];
  bool _loaded = false, _failed = false;
  StreamSubscription<Map<String, dynamic>>? _live;
  bool _goneShown = false;
  Timer? _poll;

  final _input = TextEditingController();
  final _focus = FocusNode();
  bool _hasText = false, _sending = false;
  _Pending? _pend;

  VoiceRecorder? _rec;
  Timer? _recTimer;
  int _recSecs = 0;
  bool _voiceBusy = false, _recStarting = false;

  String get _pid => widget.initial.id;
  String get _hid => widget.helperId;
  AppStore get _s => AppStore.instance;
  Post get _post => _s.post(_pid) ?? widget.initial;

  @override
  void initState() {
    super.initState();
    _input.addListener(() {
      final has = _input.text.trim().isNotEmpty;
      if (has != _hasText) setState(() => _hasText = has);
    });
    void onEvent(Map<String, dynamic> ev) {
      if (!eventFor(ev, _pid, _hid)) return;
      final m = ChatMessage.parse(ev['msg']);
      if (m != null) _add(m);
    }

    // live messages from the WebSocket, and the ones I send (AppStore.addLocalMessage)
    _live = _s.messages.listen(onEvent);
    // not during the first build: marking seen updates the store, which rebuilds the screens below
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _s.markSeen(_pid, _hid);
    });
    unawaited(_pull());
    _poll = Timer.periodic(const Duration(seconds: 20), (_) => unawaited(_pull()));
  }

  @override
  void dispose() {
    unawaited(_live?.cancel());
    _poll?.cancel();
    _recTimer?.cancel();
    final r = _rec;
    _rec = null;
    if (r != null) unawaited(r.cancel().whenComplete(r.dispose));
    final vs = VoicePlayer.instance.state.value;
    if (vs.id != null && _msgs.any((m) => m.att?.id == vs.id)) unawaited(VoicePlayer.instance.stop().catchError((Object _) {}));
    _input.dispose();
    _focus.dispose();
    super.dispose();
  }

  // ---------------------------------------------------------------- messages

  bool _belongs(ChatMessage m) => m.by == _post.by || m.by == _hid;

  void _sort() => _msgs.sort((a, b) => a.at != b.at ? a.at.compareTo(b.at) : a.id.compareTo(b.id));

  Future<void> _pull() async {
    final mine = _post.by == _s.me.id;
    try {
      final r = await Api.instance.get('/posts/$_pid/messages', mine ? {'with': _hid} : null);
      if (!mounted) return;
      final list = asList(r['messages']).map(ChatMessage.parse).whereType<ChatMessage>().where(_belongs).toList();
      final ids = list.map((m) => m.id).toSet();
      final maxId = ids.isEmpty ? 0 : ids.reduce((a, b) => a > b ? a : b);
      // keep messages that arrived after this list was read
      final newer = _msgs.where((m) => m.id > maxId && !ids.contains(m.id));
      final before = _msgs.isEmpty ? '' : '${_msgs.length}:${_msgs.last.id}';
      final next = [...list, ...newer];
      setState(() {
        _msgs
          ..clear()
          ..addAll(next);
        _sort();
        _failed = false;
        _loaded = true;
      });
      final after = _msgs.isEmpty ? '' : '${_msgs.length}:${_msgs.last.id}';
      if (before != after) _s.markSeen(_pid, _hid);
    } on ApiException catch (e) {
      if (!mounted || e.isAuthLost) return;
      setState(() {
        _failed = true;
        _loaded = true;
      });
    }
  }

  void _add(ChatMessage m) {
    if (!mounted || !_belongs(m) || _msgs.any((x) => x.id == m.id)) return;
    setState(() {
      _msgs.add(m);
      _sort();
    });
    _s.markSeen(_pid, _hid);
  }

  // ---------------------------------------------------------------- sending

  Future<void> _submit() async {
    if (_sending || !_s.canWrite) return;
    final t = asStr(_input.text, 500);
    final pend = _pend;
    if (pend != null && pend.busy) {
      showToast(context, 'Wait a moment, the file is still uploading.');
      return;
    }
    if (t.isEmpty && pend == null) return;
    if (DateTime.now().millisecondsSinceEpoch - lastMsgAt < msgGapMs) {
      showToast(context, errorWords['rate_limited']!);
      return;
    }
    _input.clear();
    setState(() {
      _pend = null;
      _sending = true;
    });
    try {
      await _send(t, pend?.id, pend);
    } finally {
      if (mounted) setState(() => _sending = false);
    }
  }

  Future<void> _send(String t, String? att, _Pending? keep) async {
    try {
      final m = await sendChatMessage(_pid, _hid, t, att: att);
      if (m != null) _add(m);
    } on ApiException catch (e) {
      if (!mounted) return;
      if (_input.text.isEmpty && t.isNotEmpty) _input.text = t;
      if (keep != null && _pend == null) setState(() => _pend = keep);
      if (!e.isAuthLost) showToast(context, e.message);
    }
  }

  // ---------------------------------------------------------------- attachments

  Future<void> _attach() async {
    if (!_s.canWrite) return;
    final choice = await showModalBottomSheet<String>(
      context: context,
      showDragHandle: true,
      builder: (ctx) => SafeArea(
        child: Column(mainAxisSize: MainAxisSize.min, children: [
          Padding(padding: const EdgeInsets.only(bottom: 8), child: Text('Send a photo or PDF', style: ctx.tt.titleMedium)),
          ListTile(leading: const Icon(Icons.image_outlined), title: const Text('Photo'), onTap: () => Navigator.pop(ctx, 'img')),
          ListTile(leading: const Icon(Icons.picture_as_pdf_outlined), title: const Text('PDF document'), subtitle: const Text('Up to 5 MB'), onTap: () => Navigator.pop(ctx, 'pdf')),
          const SizedBox(height: 8),
        ]),
      ),
    );
    if (choice == null || !mounted) return;
    if (choice == 'img') {
      final bytes = await Media.pickPhoto(context);
      if (bytes == null || !mounted) return;
      await _upload(_Pending('img', '', bytes.length, bytes), () => Media.uploadPhoto(bytes));
    } else {
      final f = await Media.pickPdf(context);
      if (f == null || !mounted) return;
      final name = f.name.length > 60 ? f.name.substring(0, 60) : f.name;
      await _upload(_Pending('pdf', name, f.bytes.length, null), () => Media.uploadPdf(f.bytes, name));
    }
  }

  Future<void> _upload(_Pending my, Future<Uploaded> Function() up) async {
    setState(() => _pend = my);
    try {
      final r = await up();
      if (!mounted || _pend != my) return;
      setState(() {
        my.id = r.id;
        if (r.name.isNotEmpty) my.name = r.name;
        if (r.size > 0) my.size = r.size;
        my.busy = false;
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      if (_pend == my) setState(() => _pend = null);
      if (!e.isAuthLost) showToast(context, e.message.isEmpty ? "That file didn't upload. Try again." : e.message);
    }
  }

  // ---------------------------------------------------------------- voice notes

  Future<void> _startRec() async {
    // _recStarting: a second tap while Android asks for the microphone permission
    if (_rec != null || _recStarting || _voiceBusy || !_s.canWrite) return;
    _recStarting = true;
    final r = VoiceRecorder();
    bool ok;
    try {
      ok = await r.start();
    } on Object {
      _recStarting = false;
      await r.dispose();
      if (mounted) showToast(context, "Couldn't start the microphone.");
      return;
    }
    _recStarting = false;
    if (!ok) {
      await r.dispose();
      if (mounted) showToast(context, 'Allow microphone access to send voice notes.');
      return;
    }
    if (!mounted || _closedWhy(_post) != null) {
      await r.cancel();
      await r.dispose();
      return;
    }
    setState(() {
      _rec = r;
      _recSecs = 0;
    });
    _recTimer = Timer.periodic(const Duration(milliseconds: 250), (_) {
      if (!mounted || _rec != r) return;
      final sec = r.seconds;
      if (sec != _recSecs) setState(() => _recSecs = sec);
      if (sec >= VoiceRecorder.maxSeconds) unawaited(_stopRec(true));
    });
  }

  Future<void> _stopRec(bool send) async {
    final r = _rec;
    if (r == null) return;
    _recTimer?.cancel();
    setState(() => _rec = null);
    if (!send) {
      await r.cancel();
      await r.dispose();
      return;
    }
    ({Uint8List bytes, int seconds})? res;
    try {
      res = await r.stop();
    } on Object {
      res = null;
    } finally {
      await r.dispose();
    }
    if (!mounted) return;
    if (res == null) {
      showToast(context, 'Too short. Tap the mic and speak for a bit longer.');
      return;
    }
    if (res.bytes.isEmpty) {
      showToast(context, 'Nothing was recorded. Check your microphone.');
      return;
    }
    if (res.bytes.length > 2 * 1048576) {
      showToast(context, 'That voice note is too long.');
      return;
    }
    if (_closedWhy(_post) != null) return;
    setState(() => _voiceBusy = true);
    try {
      final up = await Media.uploadVoice(res.bytes, res.seconds);
      if (DateTime.now().millisecondsSinceEpoch - lastMsgAt < msgGapMs) await Future<void>.delayed(const Duration(milliseconds: msgGapMs));
      if (!mounted) return;
      await _send('', up.id, null);
    } on ApiException catch (e) {
      if (mounted && !e.isAuthLost) showToast(context, e.message);
    } finally {
      if (mounted) setState(() => _voiceBusy = false);
    }
  }

  /// Stops a recording and drops a waiting attachment (when the chat closes).
  void _stopInput() {
    if (_rec != null) unawaited(_stopRec(false));
    if (_pend != null) setState(() => _pend = null);
  }

  // ---------------------------------------------------------------- header

  /// No new messages once the order is complete, or after it went to someone else.
  (String, String)? _closedWhy(Post p) {
    if (p.status == 'done') return ('✅ Order completed', 'Chat is closed for this order.');
    if (p.status == 'closed') return ('This request was removed', 'Chat is closed.');
    if (p.status == 'accepted' && p.helper != null && p.helper != _hid) return ('This went to someone else', 'Chat is closed.');
    return null;
  }

  Future<void> _goWith(Post p) async {
    final say = toaster(context);
    final r = await dealAction(say, () => Api.instance.post('/posts/${p.id}/actions', {'action': 'choose', 'helper': _hid}));
    if (r == null) return;
    await sendAutoMessage(say, p.id, _hid,
        p.kind == 'bike' ? "Great, let's go with you! Open the route map from here." : "Great, let's go with you! Thanks, neighbor.");
    say('Confirmed');
  }

  Widget? _headAction(BuildContext context, Post p, bool mine, bool confirmed) {
    final s = context.store;
    final c = context.c;
    final expired = s.expired(p);
    final w = s.canWrite;
    Widget btn(String label, String kind, Future<void> Function()? fn, {IconData? icon}) =>
        AsyncButton(label: label, icon: icon, small: true, expand: false, color: c.kind(kind), onPressed: fn);
    if (mine && p.kind == 'food' && p.status == 'open' && !expired) {
      final o = p.offers[_hid];
      return o == null ? null : btn('Accept ${inr(o.price)}', 'food', w ? () => chooseHelper(context, p, _hid) : null);
    }
    if (mine && p.kind == 'sell' && p.status == 'open') {
      final o = p.offers[_hid];
      return btn(o != null ? 'Accept ${inr(o.price)}' : 'Sell to them', 'sell', w ? () => marketAcceptSheet(context, p, _hid) : null);
    }
    if (!mine && p.kind == 'sell' && p.status == 'open' && !expired) {
      return btn(p.offers[s.me.id] != null ? 'Change offer' : 'Make offer', 'sell', w ? () => marketOfferSheet(context, p) : null);
    }
    if (!mine && p.kind == 'dish' && p.status == 'open' && !expired) {
      // the website opens the listing to pick plates (dishSheet)
      return btn('Order', 'dish', () => showDishSheet(context, p));
    }
    if (mine && p.kind != 'sell' && p.kind != 'dish' && p.seg == null && p.status == 'open' && !expired) {
      return btn('Go with them', p.kind, w ? () => _goWith(p) : null);
    }
    if (confirmed && p.kind == 'bike') return btn('Route', 'bike', () => showRideRoute(context, p), icon: Icons.route_rounded);
    return null;
  }

  // ---------------------------------------------------------------- build

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final live = _s.post(_pid);
    if (live == null && s.loaded && !_goneShown) {
      // the post was removed (or is no longer visible to me): close the chat, like the website
      _goneShown = true;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        if (ModalRoute.of(context)?.isCurrent != true) {
          _goneShown = false; // a sheet is open on top: try again on the next rebuild
          return;
        }
        toast(errorWords['gone']!);
        Navigator.of(context).pop();
      });
    }
    final p = live ?? widget.initial;
    final mine = p.by == s.me.id;
    final other = mine ? _hid : p.by;
    final confirmed = p.status == 'accepted' && p.helper == (mine ? _hid : s.me.id);
    final closed = _closedWhy(p);
    if (closed != null && (_rec != null || _pend != null)) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) _stopInput();
      });
    }
    final action = _headAction(context, p, mine, confirmed);
    return Scaffold(
      appBar: AppBar(
        titleSpacing: 0,
        title: Row(children: [
          Avatar(other, size: 38),
          const SizedBox(width: 10),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(s.nameOf(other), maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 18)),
              Text('${kindInfo[p.kind]?.short ?? ''} · ${aboutPost(p)}${confirmed ? ' · Confirmed' : ''}',
                  maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 13, fontWeight: FontWeight.w500)),
            ]),
          ),
        ]),
        actions: [if (action != null) Padding(padding: const EdgeInsets.only(left: 8, right: 10), child: action)],
      ),
      body: Column(children: [
        Expanded(child: _messages(context, p, other)),
        if (closed != null)
          _ClosedBar(title: closed.$1, text: closed.$2)
        else if (_rec != null)
          _RecBar(seconds: _recSecs, onCancel: () => unawaited(_stopRec(false)), onSend: () => unawaited(_stopRec(true)))
        else ...[
          if (_pend != null) _AttPreview(pend: _pend!, onRemove: () {
            setState(() => _pend = null);
            _focus.requestFocus();
          }),
          _composer(context, s, other),
        ],
      ]),
    );
  }

  Widget _messages(BuildContext context, Post p, String other) {
    final s = context.store;
    final items = <Widget>[
      _Sys(text: '${s.nameOf(other)} lives within ${AppConfig.radiusKm.toStringAsFixed(0)} km of you. Say hi first, then make a plan. Meet in a public spot the first time.'),
      if (_isRideParty(p, s))
        Center(
          child: TextButton.icon(
            onPressed: () => showRideRoute(context, p),
            icon: const Icon(Icons.route_rounded, size: 18),
            label: const Text('Ride confirmed. See the route map'),
          ),
        ),
    ];
    if (!_loaded) {
      items.add(const _Sys(text: 'Loading messages…'));
    } else if (_msgs.isEmpty && !_failed) {
      items.add(_Sys(text: 'Send the first message. Try "${p.kind == 'sell' ? 'Is this still available?' : 'Hi! Which building are you in?'}"'));
    } else {
      String? day;
      for (final m in _msgs) {
        final d = _dayLabel(m.at);
        if (d != day) {
          day = d;
          items.add(_DayChip(label: d));
        }
        items.add(_Bubble(msg: m, mine: m.by == s.me.id));
      }
    }
    if (_failed) {
      items.add(Center(
        child: Padding(
          padding: const EdgeInsets.symmetric(vertical: 6),
          child: Wrap(crossAxisAlignment: WrapCrossAlignment.center, spacing: 6, children: [
            Text('Messages stopped updating.', style: TextStyle(color: context.c.danger, fontWeight: FontWeight.w600)),
            TextButton(onPressed: () => unawaited(_pull()), child: const Text('Reload chat')),
          ]),
        ),
      ));
    }
    return ListView.builder(
      reverse: true,
      keyboardDismissBehavior: ScrollViewKeyboardDismissBehavior.onDrag,
      padding: const EdgeInsets.fromLTRB(12, 12, 12, 8),
      itemCount: items.length,
      itemBuilder: (context, i) => items[items.length - 1 - i],
    );
  }

  String _dayLabel(int ms) {
    final t = DateTime.fromMillisecondsSinceEpoch(ms);
    final now = DateTime.now();
    final today = DateTime(now.year, now.month, now.day);
    final day = DateTime(t.year, t.month, t.day);
    final diff = today.difference(day).inDays;
    if (diff == 0) return 'Today';
    if (diff == 1) return 'Yesterday';
    return dateOnly(ms);
  }

  Widget _composer(BuildContext context, AppStore s, String other) {
    final c = context.c;
    final w = s.canWrite;
    final has = _hasText || _pend != null;
    return Material(
      color: c.surface,
      child: SafeArea(
        top: false,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(4, 8, 8, 8),
          child: Row(children: [
            IconButton(
              tooltip: 'Photo or PDF',
              icon: const Icon(Icons.attach_file_rounded),
              onPressed: w && !_voiceBusy ? () => unawaited(_attach()) : null,
            ),
            Expanded(
              child: TextField(
                controller: _input,
                focusNode: _focus,
                maxLength: 500,
                textCapitalization: TextCapitalization.sentences,
                textInputAction: TextInputAction.send,
                onSubmitted: (_) => unawaited(_submit()),
                onEditingComplete: () {}, // keep the keyboard open after sending, like the website

                decoration: InputDecoration(
                  hintText: 'Message ${s.nameOf(other)}…',
                  counterText: '',
                  isDense: true,
                  contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
                ),
              ),
            ),
            const SizedBox(width: 6),
            if (!has)
              _voiceBusy
                  ? const SizedBox(width: 48, height: 48, child: Padding(padding: EdgeInsets.all(14), child: CircularProgressIndicator(strokeWidth: 2.4)))
                  : IconButton.filledTonal(
                      tooltip: 'Record a voice note',
                      icon: const Icon(Icons.mic_none_rounded),
                      onPressed: w ? () => unawaited(_startRec()) : null,
                    )
            else
              FilledButton(
                onPressed: w && !_sending ? () => unawaited(_submit()) : null,
                style: FilledButton.styleFrom(minimumSize: const Size(64, 46), padding: const EdgeInsets.symmetric(horizontal: 16)),
                child: _sending
                    ? const SizedBox(width: 20, height: 20, child: CircularProgressIndicator(strokeWidth: 2.4))
                    : const Text('Send'),
              ),
          ]),
        ),
      ),
    );
  }
}

// ------------------------------------------------------------------ pieces

class _Sys extends StatelessWidget {
  const _Sys({required this.text});
  final String text;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 6, horizontal: 12),
      child: Center(
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
          decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(12)),
          child: Text(text, textAlign: TextAlign.center, style: TextStyle(color: c.muted, fontSize: 13.5)),
        ),
      ),
    );
  }
}

class _DayChip extends StatelessWidget {
  const _DayChip({required this.label});
  final String label;
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.symmetric(vertical: 8),
        child: Center(child: Pill(label)),
      );
}

class _Bubble extends StatelessWidget {
  const _Bubble({required this.msg, required this.mine});
  final ChatMessage msg;
  final bool mine;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final fg = mine ? c.onAccent : c.ink;
    final att = msg.att;
    const r = Radius.circular(18), tail = Radius.circular(6);
    return Align(
      alignment: mine ? Alignment.centerRight : Alignment.centerLeft,
      child: ConstrainedBox(
        constraints: BoxConstraints(maxWidth: MediaQuery.sizeOf(context).width * .78),
        child: Container(
          margin: const EdgeInsets.symmetric(vertical: 3),
          padding: att != null && att.kind == 'img' ? const EdgeInsets.fromLTRB(5, 5, 5, 6) : const EdgeInsets.fromLTRB(13, 9, 13, 7),
          decoration: BoxDecoration(
            color: mine ? c.accent : c.surface,
            border: mine ? null : Border.all(color: c.line),
            borderRadius: BorderRadius.only(topLeft: r, topRight: r, bottomLeft: mine ? r : tail, bottomRight: mine ? tail : r),
          ),
          child: Column(crossAxisAlignment: CrossAxisAlignment.end, mainAxisSize: MainAxisSize.min, children: [
            if (att != null) _AttView(att: att, mine: mine),
            if (msg.text.isNotEmpty)
              Padding(
                padding: EdgeInsets.fromLTRB(att?.kind == 'img' ? 8 : 0, att != null ? 6 : 0, att?.kind == 'img' ? 8 : 0, 0),
                child: SizedBox(
                  width: att != null ? double.infinity : null,
                  child: Text(msg.text, style: TextStyle(color: fg, fontSize: 15.5, height: 1.3)),
                ),
              ),
            Padding(
              padding: EdgeInsets.only(top: 2, right: att?.kind == 'img' ? 6 : 0),
              child: Text(clock(msg.at),
                  style: TextStyle(color: fg.withValues(alpha: .7), fontSize: 11.5, fontFeatures: const [FontFeature.tabularFigures()])),
            ),
          ]),
        ),
      ),
    );
  }
}

/// A photo, a PDF or a voice note inside a bubble.
class _AttView extends StatelessWidget {
  const _AttView({required this.att, required this.mine});
  final Attachment att;
  final bool mine;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final fg = mine ? c.onAccent : c.ink;
    switch (att.kind) {
      case 'img':
        return Semantics(
          button: true,
          label: 'Open photo',
          child: GestureDetector(
            onTap: () => openPhoto(context, att.id),
            child: AuthImage(att.id, width: 230, height: 230, radius: 14),
          ),
        );
      case 'pdf':
        return InkWell(
          borderRadius: BorderRadius.circular(12),
          onTap: () => Media.openPdf(context, att.id),
          child: Padding(
            padding: const EdgeInsets.symmetric(vertical: 4),
            child: Row(mainAxisSize: MainAxisSize.min, children: [
              Icon(Icons.picture_as_pdf_outlined, color: fg, size: 30),
              const SizedBox(width: 10),
              Flexible(
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text(att.name.isEmpty ? 'Document.pdf' : att.name,
                      maxLines: 2, overflow: TextOverflow.ellipsis, style: TextStyle(color: fg, fontWeight: FontWeight.w700)),
                  Text('PDF · ${fmtSize(att.size)} · Tap to open', style: TextStyle(color: fg.withValues(alpha: .75), fontSize: 12.5)),
                ]),
              ),
            ]),
          ),
        );
      default:
        return _VoiceView(att: att, fg: fg);
    }
  }
}

/// Play/pause, a progress bar and the time for a voice note. One plays at a time.
class _VoiceView extends StatelessWidget {
  const _VoiceView({required this.att, required this.fg});
  final Attachment att;
  final Color fg;

  @override
  Widget build(BuildContext context) {
    return ValueListenableBuilder<VoiceState>(
      valueListenable: VoicePlayer.instance.state,
      builder: (context, st, _) {
        final on = st.id == att.id;
        final playing = on && st.playing;
        final loading = on && st.loading;
        final totalMs = on && st.duration > Duration.zero ? st.duration.inMilliseconds : att.dur * 1000;
        final pct = on && totalMs > 0 ? (st.position.inMilliseconds / totalMs).clamp(0.0, 1.0) : 0.0;
        final shown = on && st.position > Duration.zero ? st.position.inMilliseconds / 1000 : att.dur;
        return Row(mainAxisSize: MainAxisSize.min, children: [
          SizedBox(
            width: 40,
            height: 40,
            child: loading
                ? Padding(padding: const EdgeInsets.all(10), child: CircularProgressIndicator(strokeWidth: 2.2, color: fg))
                : IconButton(
                    padding: EdgeInsets.zero,
                    tooltip: playing ? 'Pause voice message' : 'Play voice message',
                    icon: Icon(playing ? Icons.pause_circle_filled_rounded : Icons.play_circle_fill_rounded, color: fg, size: 36),
                    onPressed: () async {
                      try {
                        await VoicePlayer.instance.toggle(att.id);
                      } on Object {
                        if (context.mounted) showToast(context, "Couldn't play this voice note.");
                      }
                    },
                  ),
          ),
          const SizedBox(width: 8),
          SizedBox(
            width: 120,
            child: ClipRRect(
              borderRadius: BorderRadius.circular(99),
              child: LinearProgressIndicator(value: pct, minHeight: 5, color: fg, backgroundColor: fg.withValues(alpha: .25)),
            ),
          ),
          const SizedBox(width: 10),
          Text(fmtDur(shown), style: TextStyle(color: fg, fontWeight: FontWeight.w600, fontFeatures: const [FontFeature.tabularFigures()])),
        ]);
      },
    );
  }
}

class _AttPreview extends StatelessWidget {
  const _AttPreview({required this.pend, required this.onRemove});
  final _Pending pend;
  final VoidCallback onRemove;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final img = pend.kind == 'img';
    return Container(
      color: c.sunk,
      padding: const EdgeInsets.fromLTRB(14, 8, 6, 8),
      child: Row(children: [
        if (img && pend.bytes != null)
          ClipRRect(borderRadius: BorderRadius.circular(8), child: Image.memory(pend.bytes!, width: 48, height: 48, fit: BoxFit.cover, cacheWidth: 144))
        else
          Icon(Icons.picture_as_pdf_outlined, size: 36, color: c.muted),
        const SizedBox(width: 12),
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(img ? 'Photo' : (pend.name.isEmpty ? 'Document.pdf' : pend.name),
                maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700)),
            Text(pend.busy ? 'Uploading…' : img ? 'Add a caption if you like, then Send' : 'PDF · ${fmtSize(pend.size)}',
                style: TextStyle(color: c.muted, fontSize: 13)),
          ]),
        ),
        if (pend.busy) const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(strokeWidth: 2)),
        IconButton(tooltip: 'Remove attachment', icon: const Icon(Icons.close_rounded), onPressed: onRemove),
      ]),
    );
  }
}

class _RecBar extends StatelessWidget {
  const _RecBar({required this.seconds, required this.onCancel, required this.onSend});
  final int seconds;
  final VoidCallback onCancel, onSend;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Material(
      color: c.surface,
      child: SafeArea(
        top: false,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(16, 8, 8, 8),
          child: Semantics(
            liveRegion: true,
            child: Row(children: [
              Container(width: 12, height: 12, decoration: BoxDecoration(color: c.danger, shape: BoxShape.circle)),
              const SizedBox(width: 10),
              Text(fmtDur(seconds), style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 16, fontFeatures: [FontFeature.tabularFigures()])),
              const SizedBox(width: 10),
              Expanded(child: Text('Recording… max 2:00', overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted))),
              TextButton(onPressed: onCancel, child: const Text('Cancel')),
              const SizedBox(width: 4),
              FilledButton.icon(onPressed: onSend, icon: const Icon(Icons.send_rounded, size: 18), label: const Text('Send')),
            ]),
          ),
        ),
      ),
    );
  }
}

class _ClosedBar extends StatelessWidget {
  const _ClosedBar({required this.title, required this.text});
  final String title, text;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Material(
      color: c.sunk,
      child: SafeArea(
        top: false,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 14),
          child: SizedBox(
            width: double.infinity,
            child: Column(children: [
              Text(title, textAlign: TextAlign.center, style: const TextStyle(fontWeight: FontWeight.w800)),
              const SizedBox(height: 2),
              Text(text, textAlign: TextAlign.center, style: TextStyle(color: c.muted, fontSize: 13)),
            ]),
          ),
        ),
      ),
    );
  }
}

// ------------------------------------------------------------------ ride route (confirmed rides)

/// The route of a confirmed ride for the rider and the passenger: map, stops and Google Maps directions.
Future<void> showRideRoute(BuildContext context, Post p) async {
  final s = AppStore.instance;
  final toLat = p.toLat, toLng = p.toLng;
  if (p.kind != 'bike' || toLat == null || toLng == null) {
    showToast(context, errorWords['gone']!);
    return;
  }
  if (!_isRideParty(p, s)) {
    showToast(context, 'The route map opens for both of you once the ride is confirmed.');
    return;
  }
  final iRide = p.helper == s.me.id; // I'm the neighbor giving the ride
  ({double lat, double lng, String label, Color color})? start;
  if (iRide && s.me.hasLocation) {
    start = (lat: s.me.lat!, lng: s.me.lng!, label: 'You', color: avatarColor(s.me.id ?? 'x'));
  } else if (!iRide) {
    final hp = s.people[p.helper];
    if (hp != null && hp.lat != null && hp.lng != null) start = (lat: hp.lat!, lng: hp.lng!, label: s.nameOf(p.helper), color: avatarColor(p.helper ?? 'x'));
  }
  if (start != null && kmBetween(start.lat, start.lng, p.lat, p.lng) < 0.05) start = null;
  final toPick = start != null ? kmBetween(start.lat, start.lng, p.lat, p.lng) * 1.3 : 0.0;
  String ll(double lat, double lng) => '${lat.toStringAsFixed(6)},${lng.toStringAsFixed(6)}';
  final st = start;
  final g = Uri.https('www.google.com', '/maps/dir/', {
    'api': '1',
    'origin': iRide && st != null ? ll(st.lat, st.lng) : ll(p.lat, p.lng),
    'destination': ll(toLat, toLng),
    if (iRide && st != null) 'waypoints': ll(p.lat, p.lng),
    'travelmode': 'two-wheeler',
  });
  final osm = Uri.parse('https://www.openstreetmap.org/directions?engine=fossgis_osrm_car&route=${Uri.encodeComponent('${ll(p.lat, p.lng)};${ll(toLat, toLng)}')}');
  final who = iRide ? s.nameOf(p.by) : s.nameOf(p.helper);
  final pickupLabel = iRide ? 'Pickup: ${s.nameOf(p.by)}' : 'Pickup (you)';
  await showAppSheet<void>(context, builder: (ctx) {
    final c = ctx.c;
    Widget stop(Color col, String title, String sub) => Padding(
          padding: const EdgeInsets.symmetric(vertical: 6),
          child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Padding(padding: const EdgeInsets.only(top: 3), child: Container(width: 14, height: 14, decoration: BoxDecoration(color: col, shape: BoxShape.circle))),
            const SizedBox(width: 12),
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text(title, style: const TextStyle(fontWeight: FontWeight.w700)),
                Text(sub, style: TextStyle(color: c.muted, fontSize: 13.5)),
              ]),
            ),
          ]),
        );
    Widget stat(String big, String small) => Expanded(
          child: Column(children: [
            Text(big, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 18, fontFeatures: [FontFeature.tabularFigures()])),
            Text(small, style: TextStyle(color: c.muted, fontSize: 12.5)),
          ]),
        );
    return SheetBody(
      kind: 'bike',
      title: 'Ride route',
      subtitle: "${iRide ? "You're taking $who" : '$who is taking you'} · ${p.area.isEmpty ? 'Pickup' : p.area} → ${p.toName}",
      children: [
        RouteMap(stops: [
          if (st != null) MapStop(st.lat, st.lng, color: st.color, label: st.label, icon: Icons.person_pin_circle_rounded),
          MapStop(p.lat, p.lng, color: const Color(0xFF1D7A4B), label: 'Pickup', icon: Icons.trip_origin_rounded),
          MapStop(toLat, toLng, color: c.bike, label: 'Drop: ${p.toName}'),
        ]),
        gap12,
        if (st != null)
          stop(st.color, st.label == 'You' ? 'You start here' : '${st.label} starts here', '${fmtKm(toPick)} to pickup · about ${rideMinutes(toPick)} min'),
        stop(const Color(0xFF1D7A4B), pickupLabel, p.area.isEmpty ? 'Pickup point' : p.area),
        stop(c.bike, 'Drop: ${p.toName}', '${_num(p.roadKm)} km ride · about ${rideMinutes(p.roadKm)} min'),
        gap12,
        Container(
          padding: const EdgeInsets.symmetric(vertical: 12),
          decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(14)),
          child: Row(children: [
            stat(inr(p.price), 'agreed fare'),
            stat('${_num(p.roadKm)} km', 'approx. road'),
            stat('${rideMinutes(p.roadKm)} min', 'approx. time'),
          ]),
        ),
        gap16,
        FilledButton.icon(
          style: FilledButton.styleFrom(backgroundColor: c.bike, foregroundColor: c.onKind('bike')),
          onPressed: () => openLink(ctx, g),
          icon: const Icon(Icons.open_in_new_rounded),
          label: const Text('Open road route in Google Maps'),
        ),
        gap8,
        OutlinedButton(onPressed: () => openLink(ctx, osm), child: const Text('Open in OpenStreetMap')),
        gap12,
        const Hint('The map shows each stop; the line is a straight preview. Google Maps shows the exact road route with turn-by-turn directions.'),
      ],
    );
  });
}
