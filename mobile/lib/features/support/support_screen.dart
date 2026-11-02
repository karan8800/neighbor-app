import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'support_api.dart';

/// Opens the support chat ("NeighborDoor Care").
Future<void> openSupport(BuildContext context) =>
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const SupportScreen(), settings: const RouteSettings(name: 'support')));

class SupportScreen extends StatefulWidget {
  const SupportScreen({super.key, this.client = const SupportClient()});
  final SupportClient client;

  @override
  State<SupportScreen> createState() => _SupportScreenState();
}

class _SupportScreenState extends State<SupportScreen> {
  final _input = TextEditingController();
  StreamSubscription<void>? _live;
  SupportThread? _thread;
  bool _failed = false, _sending = false;
  String _topic = supportTopicDefault;
  int _loadSeq = 0;

  @override
  void initState() {
    super.initState();
    _input.addListener(_onText);
    _live = AppStore.instance.supportChanged.listen((_) => unawaited(_load()));
    unawaited(_load());
  }

  @override
  void dispose() {
    unawaited(_live?.cancel());
    _input.removeListener(_onText);
    _input.dispose();
    super.dispose();
  }

  void _onText() => setState(() {});

  /// Keeps only the newest answer when loads and sends overlap.
  void _show(SupportThread t, int seq) {
    if (!mounted || seq != _loadSeq) return;
    setState(() {
      _thread = t;
      _failed = false;
    });
  }

  Future<void> _load() async {
    final seq = ++_loadSeq;
    try {
      _show(await widget.client.load(), seq);
    } on ApiException catch (e) {
      if (!mounted || seq != _loadSeq || e.isAuthLost) return;
      setState(() => _failed = true);
    }
  }

  Future<void> _send() async {
    final body = _input.text.trim();
    final t = _thread;
    if (_sending || body.isEmpty || t == null) return;
    setState(() => _sending = true);
    try {
      final topic = t.startsNew ? _topic : null;
      final r = await runAction(context, () => widget.client.send(body, topic: topic), refresh: false);
      if (r == null || !mounted) return;
      _input.clear();
      _show(r, ++_loadSeq);
    } finally {
      if (mounted) setState(() => _sending = false);
    }
  }

  Future<void> _call() async {
    final r = await runAction(context, widget.client.requestCall, refresh: false);
    if (r == null || !mounted) return;
    _show(r, ++_loadSeq);
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final t = _thread;
    return Scaffold(
      appBar: AppBar(
        titleSpacing: 0,
        title: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          const Text('NeighborDoor Care', maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(fontWeight: FontWeight.w800, fontSize: 18)),
          Text(supportSubtitle(t?.ticket),
              maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 13, fontWeight: FontWeight.w500)),
        ]),
      ),
      body: Column(children: [
        Expanded(child: _messages(context)),
        if (t != null) _bottom(context, s, t),
      ]),
    );
  }

  Widget _messages(BuildContext context) {
    final t = _thread;
    final items = <Widget>[];
    if (t == null) {
      items.add(_failed
          ? Center(
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 12),
                child: Wrap(crossAxisAlignment: WrapCrossAlignment.center, spacing: 6, children: [
                  Text("Couldn't load your support chat.", style: TextStyle(color: context.c.danger, fontWeight: FontWeight.w600)),
                  TextButton(onPressed: () => unawaited(_load()), child: const Text('Try again')),
                ]),
              ),
            )
          : const _Sys(text: 'Loading…'));
    } else {
      String? day;
      for (final m in t.messages) {
        final d = _dayLabel(m.at);
        if (d != day) {
          day = d;
          items.add(Padding(padding: const EdgeInsets.symmetric(vertical: 8), child: Center(child: Pill(d))));
        }
        items.add(_Bubble(msg: m));
      }
      if (t.startsNew) items.add(const _Sys(text: 'Tell us what happened. Our team replies here, usually within a few hours.'));
      if (_failed) {
        items.add(Center(child: TextButton(onPressed: () => unawaited(_load()), child: const Text('Messages stopped updating. Reload'))));
      }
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
    final diff = DateTime(now.year, now.month, now.day).difference(DateTime(t.year, t.month, t.day)).inDays;
    if (diff == 0) return 'Today';
    if (diff == 1) return 'Yesterday';
    return dateOnly(ms);
  }

  Widget _bottom(BuildContext context, AppStore s, SupportThread t) {
    final c = context.c;
    final showCall = canRequestCall(t, hasPhone: s.me.phone.isNotEmpty);
    final pending = callPending(t);
    return Material(
      color: c.surface,
      child: SafeArea(
        top: false,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(8, 8, 8, 8),
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.stretch, children: [
            if (t.resolved)
              Padding(
                padding: const EdgeInsets.fromLTRB(4, 0, 4, 8),
                child: Text('This ticket is resolved. Write again if you still need help.', style: TextStyle(color: c.muted, fontSize: 13.5)),
              ),
            if (pending)
              Padding(
                padding: const EdgeInsets.fromLTRB(4, 0, 4, 8),
                child: Text("📞 We'll call you soon on your registered number.", style: TextStyle(color: c.ok, fontSize: 13.5, fontWeight: FontWeight.w600)),
              )
            else if (showCall)
              Padding(
                padding: const EdgeInsets.only(bottom: 8),
                child: Align(
                  alignment: Alignment.centerLeft,
                  child: AsyncButton(
                    label: 'Request a call',
                    icon: Icons.call_outlined,
                    small: true,
                    expand: false,
                    outlined: true,
                    onPressed: _call, // paused accounts can still reach support
                  ),
                ),
              ),
            if (t.startsNew)
              Padding(
                padding: const EdgeInsets.only(bottom: 8),
                child: SingleChildScrollView(
                  scrollDirection: Axis.horizontal,
                  child: Row(children: [
                    for (final (value, label) in supportTopics)
                      Padding(
                        padding: const EdgeInsets.only(right: 6),
                        child: ChoiceChip(
                          label: Text(label),
                          selected: _topic == value,
                          onSelected: (_) => setState(() => _topic = value),
                        ),
                      ),
                  ]),
                ),
              ),
            Row(children: [
              Expanded(
                child: TextField(
                  controller: _input,
                  maxLength: supportBodyMax,
                  minLines: 1,
                  maxLines: 4,
                  textCapitalization: TextCapitalization.sentences,
                  decoration: const InputDecoration(
                    hintText: 'Type your message',
                    counterText: '',
                    isDense: true,
                    contentPadding: EdgeInsets.symmetric(horizontal: 14, vertical: 12),
                  ),
                ),
              ),
              const SizedBox(width: 6),
              FilledButton(
                onPressed: !_sending && _input.text.trim().isNotEmpty ? () => unawaited(_send()) : null,
                style: FilledButton.styleFrom(minimumSize: const Size(64, 46), padding: const EdgeInsets.symmetric(horizontal: 16)),
                child: _sending ? const SizedBox(width: 20, height: 20, child: CircularProgressIndicator(strokeWidth: 2.4)) : const Text('Send'),
              ),
            ]),
          ]),
        ),
      ),
    );
  }
}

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

class _Bubble extends StatelessWidget {
  const _Bubble({required this.msg});
  final SupportMessage msg;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final mine = !msg.fromAgent;
    final fg = mine ? c.onAccent : c.ink;
    const r = Radius.circular(18), tail = Radius.circular(6);
    return Align(
      alignment: mine ? Alignment.centerRight : Alignment.centerLeft,
      child: ConstrainedBox(
        constraints: BoxConstraints(maxWidth: MediaQuery.sizeOf(context).width * .78),
        child: Container(
          margin: const EdgeInsets.symmetric(vertical: 3),
          padding: const EdgeInsets.fromLTRB(13, 9, 13, 7),
          decoration: BoxDecoration(
            color: mine ? c.accent : c.surface,
            border: mine ? null : Border.all(color: c.line),
            borderRadius: BorderRadius.only(topLeft: r, topRight: r, bottomLeft: mine ? r : tail, bottomRight: mine ? tail : r),
          ),
          child: Column(crossAxisAlignment: mine ? CrossAxisAlignment.end : CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
            if (!mine)
              Padding(
                padding: const EdgeInsets.only(bottom: 2),
                child: Text(msg.name, style: TextStyle(color: c.accent, fontSize: 12.5, fontWeight: FontWeight.w700)),
              ),
            Text(msg.body, style: TextStyle(color: fg, fontSize: 15.5, height: 1.3)),
            Padding(
              padding: const EdgeInsets.only(top: 2),
              child: Text(clock(msg.at), style: TextStyle(color: fg.withValues(alpha: .7), fontSize: 11.5, fontFeatures: const [FontFeature.tabularFigures()])),
            ),
          ]),
        ),
      ),
    );
  }
}
