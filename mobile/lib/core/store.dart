import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/widgets.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import 'api.dart';
import 'appearance.dart';
import 'config.dart';
import 'format.dart';
import 'geo.dart';
import 'json.dart';
import 'models.dart';
import 'prefs.dart';
import '../features/bazaar/cart.dart';

enum AppPhase { starting, loggedOut, live }

/// A short message to show at the bottom of the screen (a "toast").
class Notice {
  const Notice(this.text, {this.go});
  final String text;

  /// Where tapping the notice should take the person: a tab name ('food', 'bike', 'sell', ...),
  /// optionally with an inner tab after a colon ('bike:seg', 'sell:buy').
  final String? go;
}

/// Everything the app knows right now. One instance; screens listen to it.
///
/// Data comes from GET /v1/feed (already filtered by the server to what this person may see).
/// The WebSocket tells the app when something changed; the app then reloads the feed.
class AppStore extends ChangeNotifier with WidgetsBindingObserver {
  AppStore._();
  static final AppStore instance = AppStore._();

  static const _secure = FlutterSecureStorage();
  static const _tokenKey = 'session_token';

  AppPhase phase = AppPhase.starting;

  /// Why the person was logged out (shown on the login screen), e.g. opened on another device.
  String? logoutReason;

  Me me = Me();
  SiteConfig config = const SiteConfig();
  Earnings earnings = const Earnings();
  Set<String> admins = {};
  Map<String, Post> posts = {};
  Map<String, Person> people = {};
  Set<String> expiredRecent = {};
  int _skew = 0;

  /// False while the server can't be reached.
  bool online = true;
  /// Clear startup failure hint shown on the splash screen while retrying.
  String? startupError;
  bool _loadedOnce = false;
  bool get loaded => _loadedOnce;
  bool _endingSession = false;
  bool get nearbyEnabled =>
      phase == AppPhase.live &&
      !_endingSession &&
      !(config.food && !me.isShop && !me.isCaptain);

  final _notices = StreamController<Notice>.broadcast();
  final _messages = StreamController<Map<String, dynamic>>.broadcast();
  final _rides = StreamController<void>.broadcast();
  final _support = StreamController<void>.broadcast();
  final _orders = StreamController<String>.broadcast();
  final _food = StreamController<Map<String, dynamic>>.broadcast();

  /// Toasts to show (new offer, order confirmed, ...).
  Stream<Notice> get notices => _notices.stream;

  /// Live chat messages: {post, hid, msg}.
  Stream<Map<String, dynamic>> get messages => _messages.stream;

  /// A neighbor shared a trip going the person's way.
  Stream<void> get ridesChanged => _rides.stream;

  /// My support chat changed (a reply, resolved, a call noted): an open support screen refetches it.
  Stream<void> get supportChanged => _support.stream;

  /// A bazaar order changed (its id, like "ND-100001"): open order screens and the Seller Hub
  /// refetch it.
  Stream<String> get ordersChanged => _orders.stream;

  /// A food order changed (`{type: food, food: <order id>}`) or its rider moved
  /// (`{type: food_loc, food: <order id>, loc: [lat, lng]}`).
  Stream<Map<String, dynamic>> get foodEvents => _food.stream;

  /// Lets tests (and the app, after it changed an order itself) ring the same bell.
  void orderChanged(String id) => _orders.add(id);

  void notice(String text, {String? go}) => _notices.add(Notice(text, go: go));

  /// Shows a message I just sent in any open chat right away (same shape as a live WebSocket event).
  void addLocalMessage(
    String postId,
    String helperId,
    Map<String, dynamic> msg,
  ) => _messages.add({
    'type': 'message',
    'post': postId,
    'hid': helperId,
    'msg': msg,
  });

  // ------------------------------------------------------------ session

  Future<void> start() async {
    WidgetsBinding.instance.addObserver(this);
    await Prefs.instance.load();
    Appearance.instance.restore();
    Api.instance.onAuthLost = _authLost;
    Api.instance.onWrongSide = (_) => unawaited(reloadMe());
    String? token;
    try {
      token = await _secure.read(key: _tokenKey);
    } on Object {
      token = null;
    }
    if (token == null || token.isEmpty) {
      _setPhase(AppPhase.loggedOut);
      return;
    }
    Api.instance.token = token;
    await refresh();
    if (phase == AppPhase.starting && Api.instance.token != null && !_loadedOnce && _retryTimer == null) {
      // Never enter an empty default shell (wrong app mode) before the first /feed succeeds.
      _scheduleRetry();
    }
  }

  /// Called after the PIN step returned a session token.
  Future<void> signedIn(String token) async {
    _session++;
    _endingSession = false;
    _wsTries = 0;
    _loadedOnce = false;
    startupError = null;
    _retryTries = 0;
    me = Me();
    posts = {};
    Api.instance.token = token;
    notifyListeners(); // cancel location work tied to the preceding login now
    try {
      await _secure.write(key: _tokenKey, value: token);
    } on Object {
      // the session still works for this run
    }
    logoutReason = null;
    await refresh();
    if (phase != AppPhase.live && Api.instance.token != null && !_loadedOnce) {
      _setPhase(AppPhase.starting);
      if (_retryTimer == null) _scheduleRetry();
    }
  }

  Future<void> logout({String? reason, bool tellServer = true}) async {
    _endingSession = true;
    notifyListeners(); // foreground GPS stops before the logout request waits on the network
    if (tellServer && Api.instance.token != null) {
      try {
        await Api.instance.post('/auth/logout');
      } on ApiException {
        // logged out locally anyway
      }
    }
    await _clearSession();
    logoutReason = reason;
    _setPhase(AppPhase.loggedOut);
  }

  Future<void> _clearSession() async {
    _session++; // answers to requests made before this point are ignored
    _stopTimers();
    _closeSocket();
    Api.instance.token = null;
    try {
      await _secure.delete(key: _tokenKey);
    } on Object {
      // nothing else to do
    }
    me = Me();
    posts = {};
    people = {};
    _loadedOnce = false;
    startupError = null;
    _retryTries = 0;
    online = true;
    Cart.instance
        .clear(); // a shared phone must not hand the next person this cart
    Prefs.instance.set('food:address', null);
  }

  void _authLost(ApiException e) {
    if (phase == AppPhase.loggedOut) return;
    unawaited(
      logout(
        reason: e.code == 'signed_out_elsewhere' ? e.message : null,
        tellServer: false,
      ),
    );
  }

  void _setPhase(AppPhase p) {
    phase = p;
    notifyListeners();
  }

  // ------------------------------------------------------------ feed

  bool _feedBusy = false, _feedAgain = false;
  int _locationGeneration = 0;

  /// A nearby/profile ACK replaces me atomically and invalidates old-area feeds.
  bool applyNearbyMe(String token, Me next) {
    if (Api.instance.token != token ||
        _endingSession ||
        next.id != me.id ||
        (next.nearby.context == me.nearby.context &&
            next.nearby.revision < me.nearby.revision)) {
      return false;
    }
    me = next;
    _locationGeneration++;
    notifyListeners();
    scheduleRefresh(Duration.zero);
    return true;
  }

  /// A fresh /me (after switching sides, or after a "wrong side" answer). The app root shows the
  /// customer app or the Seller Hub from [Me.mode]. Ignored after logout or for another login.
  bool applyMe(Me next) {
    if (phase == AppPhase.loggedOut ||
        _endingSession ||
        next.id == null ||
        (me.id != null && next.id != me.id)) {
      return false;
    }
    // keep a newer nearby area than this answer carries (same rule as the feed)
    final older =
        next.nearby.context == me.nearby.context &&
        next.nearby.revision < me.nearby.revision;
    me = older ? next.withNearby(me.nearby) : next;
    notifyListeners();
    scheduleRefresh(Duration.zero);
    return true;
  }

  bool _meBusy = false;

  /// Reloads /me (the server said this session is on the other side) and re-routes the app.
  Future<void> reloadMe([
    Future<Map<String, dynamic>> Function()? fetch,
  ]) async {
    if (_meBusy) return;
    if (fetch == null && Api.instance.token == null) return;
    _meBusy = true;
    final session = _session;
    try {
      final r = await (fetch ?? () => Api.instance.get('/me'))();
      if (session != _session) return;
      applyMe(Me.parse(r));
    } on ApiException {
      // the next feed carries the side too
    } finally {
      _meBusy = false;
    }
  }

  /// Changes on every login and logout, so a feed (or socket) that was on its way for the old
  /// session can't bring it back.
  int _session = 0;
  int _retryTries = 0;
  Timer? _feedTimer, _pollTimer, _retryTimer;

  void scheduleRefresh([Duration delay = const Duration(milliseconds: 250)]) {
    _feedTimer?.cancel();
    _feedTimer = Timer(delay, () => unawaited(refresh()));
  }

  String _formatStartupError(ApiException e) {
    if (e.status == 429 || e.code == 'rate_limited') {
      return 'Too many requests right now.\nWaiting a moment… (HTTP 429)';
    }
    if (e.status == 502 || e.status == 503 || e.status == 504) {
      return 'Server is waking up or restarting.\nRetrying automatically… (HTTP ${e.status})';
    }
    if (e.status >= 500) {
      return 'Server hit a temporary error.\nRetrying automatically… (HTTP ${e.status})';
    }
    return switch (e.detail) {
      'timeout' => 'Server is waking up or slow.\nRetrying automatically… (timeout)',
      'tls' => 'Secure connection failed.\nCheck phone date/time or network… (TLS)',
      'network' => 'No internet or server unreachable.\nRetrying automatically… (network)',
      _ => "Couldn't reach the server.\nRetrying automatically…${e.status > 0 ? ' (HTTP ${e.status})' : ''}",
    };
  }

  Future<void> refresh({bool fromRetry = false}) async {
    if (Api.instance.token == null) return;
    if (_feedBusy) {
      // Background retry ticks must not queue another immediate request after a slow failure.
      if (!fromRetry) _feedAgain = true;
      return;
    }
    if (!fromRetry) {
      _retryTimer?.cancel();
      _retryTimer = null;
    }
    _feedBusy = true;
    final session = _session;
    final locationGeneration = _locationGeneration;
    try {
      final f = await Api.instance.get('/feed');
      if (session != _session || Api.instance.token == null) return;
      final incomingMe = Me.parse(f['me']);
      if (locationGeneration != _locationGeneration ||
          (incomingMe.nearby.context == me.nearby.context &&
              incomingMe.nearby.revision < me.nearby.revision)) {
        _feedAgain = true;
        return;
      }
      _apply(f);
      online = true;
      startupError = null;
      _retryTries = 0;
      if (phase != AppPhase.live) {
        phase = AppPhase.live;
        _startTimers();
      }
      notifyListeners();
    } on ApiException catch (e) {
      if (!e.isAuthLost && session == _session) {
        online = false;
        if (!_loadedOnce) startupError = _formatStartupError(e);
        if (phase == AppPhase.starting && !_loadedOnce) {
          _scheduleRetry(rateLimited: e.status == 429 || e.code == 'rate_limited');
        }
        notifyListeners();
      }
    } finally {
      _feedBusy = false;
      if (_feedAgain) {
        _feedAgain = false;
        scheduleRefresh(const Duration(milliseconds: 150));
      }
    }
  }

  void _apply(Map<String, dynamic> f) {
    final st = asInt(f['serverTime']);
    if (st > 0) {
      _skew = (st - DateTime.now().millisecondsSinceEpoch).clamp(
        -86400000,
        86400000,
      );
    }
    me = Me.parse(f['me']);
    config = SiteConfig.parse(f['config']);
    earnings = Earnings.parse(f['earnings']);
    admins = asList(f['admins']).whereType<String>().where(okId).toSet();
    final ppl = <String, Person>{};
    asMap(f['people']).forEach((id, v) {
      if (okId(id)) ppl[id] = Person.parse(v);
    });
    people = ppl;
    final prev = posts;
    final next = <String, Post>{};
    for (final d in asList(f['posts'])) {
      final p = Post.parse(d);
      if (p != null) next[p.id] = p;
    }
    posts = next;
    expiredRecent = asList(
      f['expiredRecent'],
    ).whereType<String>().where(okId).toSet();
    if (_loadedOnce) _notifyChanges(prev, next);
    _loadedOnce = true;
  }

  void _scheduleRetry({bool rateLimited = false}) {
    _retryTimer?.cancel();
    const backoff = [3, 5, 8, 12];
    final secs = rateLimited ? 15 : backoff[_retryTries.clamp(0, backoff.length - 1)];
    if (!rateLimited && _retryTries < backoff.length - 1) _retryTries++;
    _retryTimer = Timer(Duration(seconds: secs), () {
      _retryTimer = null;
      if (_foreground && phase == AppPhase.starting && Api.instance.token != null && !_loadedOnce) {
        unawaited(refresh(fromRetry: true));
      }
    });
  }

  static const _pollConnected = Duration(minutes: 3);
  static const _pollDisconnected = Duration(seconds: 45);

  void _resetPollTimer() {
    _pollTimer?.cancel();
    final every = _ws != null ? _pollConnected : _pollDisconnected;
    _pollTimer = Timer.periodic(every, (_) {
      if (_foreground) unawaited(refresh());
    });
  }

  void _startTimers() {
    _retryTimer?.cancel();
    _retryTimer = null;
    _retryTries = 0;
    _resetPollTimer();
    _connectSocket();
  }

  void _stopTimers() {
    _retryTimer?.cancel();
    _retryTimer = null;
    _pollTimer?.cancel();
    _pollTimer = null;
    _feedTimer?.cancel();
  }

  // ------------------------------------------------------------ realtime

  WebSocket? _ws;
  StreamSubscription<dynamic>? _wsSub;
  int _wsTries = 0;
  Timer? _wsRetry;
  bool _foreground = true;
  bool _connecting = false;

  Future<void> _connectSocket() async {
    if (_ws != null ||
        _connecting ||
        Api.instance.token == null ||
        !_foreground ||
        phase == AppPhase.loggedOut) {
      return;
    }
    _connecting = true;
    final session = _session;
    try {
      // ignore: close_sinks (closed in _closeSocket)
      final ws = await WebSocket.connect(
        AppConfig.ws().toString(),
        headers: Api.instance.authHeaders,
      ).timeout(const Duration(seconds: 15));
      if (session != _session ||
          !_foreground ||
          phase != AppPhase.live ||
          Api.instance.token == null) {
        // logged out (or in again), or the app went to the background, while connecting.
        // (No other socket can exist meanwhile: _connecting blocks new attempts.)
        unawaited(ws.close());
        _socketClosed(); // reconnects only if a session is live and the app is open
        return;
      }
      ws.pingInterval = const Duration(seconds: 25);
      _ws = ws;
      _wsTries = 0;
      _resetPollTimer();
      scheduleRefresh();
      _wsSub = ws.listen(
        _onSocket,
        onDone: _socketClosed,
        onError: (Object _) => _socketClosed(),
        cancelOnError: true,
      );
    } on WebSocketException {
      // the server answered but refused the connection: most likely this login ended (opened on
      // another device). The feed request finds out and shows the login screen with the reason.
      if (session == _session) scheduleRefresh();
      _socketClosed();
    } on Object {
      _socketClosed();
    } finally {
      _connecting = false;
    }
  }

  void _onSocket(dynamic data) {
    if (data is! String) return;
    Map<String, dynamic> ev;
    try {
      ev = asMap(jsonDecode(data));
    } on FormatException {
      return;
    }
    switch (ev['type']) {
      case 'signed_out':
        unawaited(
          logout(reason: errorWords['signed_out_elsewhere'], tellServer: false),
        );
        return;
      case 'message':
        _messages.add(ev);
      case 'ride':
        notice(
          '🛵 A neighbor just shared a trip going your way. Open Bike → Segmented ride.',
          go: 'bike:seg',
        );
        _rides.add(null);
      case 'support':
        _support.add(null);
        return; // only the support chat changed, not the feed
      case 'order':
        // a bazaar order moved (placed, accepted, packed, ...): the order screen, "Your orders"
        // and the Seller Hub refetch it; the neighbor feed didn't change
        _orders.add(asStr(ev['post'], 40));
        return;
      case 'food' || 'food_loc':
        _food.add(ev); // the food screens fetch that order again; the neighbor feed didn't change
        return;
    }
    scheduleRefresh();
  }

  void _socketClosed() {
    unawaited(_wsSub?.cancel());
    _wsSub = null;
    _ws = null;
    if (phase != AppPhase.live || Api.instance.token == null || !_foreground) {
      return;
    }
    _resetPollTimer();
    _wsRetry?.cancel();
    final secs = (1 << _wsTries.clamp(0, 5)).clamp(1, 30);
    _wsTries++;
    _wsRetry = Timer(
      Duration(seconds: secs),
      () => unawaited(_connectSocket()),
    );
  }

  void _closeSocket() {
    _wsRetry?.cancel();
    unawaited(_wsSub?.cancel());
    _wsSub = null;
    final ws = _ws;
    _ws = null;
    if (ws != null) unawaited(ws.close());
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) {
      _foreground = true;
      _wsTries = 0;
      if (phase == AppPhase.live) {
        unawaited(refresh());
        unawaited(_connectSocket());
      } else if (phase == AppPhase.starting && Api.instance.token != null) {
        unawaited(refresh());
      }
    } else if (state == AppLifecycleState.paused ||
        state == AppLifecycleState.hidden) {
      _foreground = false;
      _closeSocket(); // save battery; the feed reloads when the app opens again
    }
  }

  // ------------------------------------------------------------ helpers for screens

  int get nowMs => DateTime.now().millisecondsSinceEpoch + _skew;

  bool get canWrite => me.isAdmin || !me.paused;

  /// When I last posted anything (8 s gap between new posts, across all sections, like the website).
  int lastPostAt = 0;

  bool isAdminId(String? id) => id != null && admins.contains(id);

  /// The name to show for a person. Nobody else can pass as the admin.
  String nameOf(String? id) {
    if (id == null) return 'Neighbor';
    final n = id == me.id
        ? (me.nick.isEmpty ? 'You' : me.nick)
        : (people[id]?.nick.isNotEmpty == true ? people[id]!.nick : 'Neighbor');
    return id != me.id &&
            !isAdminId(id) &&
            n.toLowerCase() == config.adminName.toLowerCase()
        ? '$n (member)'
        : n;
  }

  bool reservedName(String n) =>
      !me.isAdmin &&
      (n.toLowerCase() == config.adminName.toLowerCase() ||
          RegExp(r'\badmin\b', caseSensitive: false).hasMatch(n));

  double distTo(Post p) =>
      me.hasLocation ? kmBetween(me.lat!, me.lng!, p.lat, p.lng) : 99;

  double? distToPoint(double? lat, double? lng) =>
      (me.hasLocation && lat != null && lng != null)
      ? kmBetween(me.lat!, me.lng!, lat, lng)
      : null;

  bool expired(Post p) {
    if (p.expiresAt > 0) return nowMs > p.expiresAt;
    final ttlHours = p.kind == 'sell' ? 24 * 30 : (p.kind == 'dish' ? 24 : 0.5);
    return DateTime.now().millisecondsSinceEpoch - p.at > ttlHours * 3600e3;
  }

  String timeLeft(Post p) => timeLeftText(p.expiresAt, nowMs);

  /// Finished deals stay on the lists for 2 hours, then live only in Order history.
  int doneAt(Post p) => (p.pay?.state == 'confirmed' && p.pay!.at > 0)
      ? p.pay!.at
      : (p.dealAt > 0 ? p.dealAt : p.at);
  bool recentDone(Post p) =>
      p.status == 'done' &&
      DateTime.now().millisecondsSinceEpoch - doneAt(p) < 2 * 3600e3;

  /// Other people's posts near me that I can act on (or deals where I'm the helper).
  List<Post> visibleOthers([String? kind]) {
    final out = posts.values.where((p) {
      if (kind != null && p.kind != kind) return false;
      if (p.seg != null || p.by == me.id) {
        return false;
      }
      if (p.status == 'open' && !expired(p)) {
        return distTo(p) <= AppConfig.radiusKm;
      }
      return p.helper == me.id &&
          p.kind != 'sell' &&
          (p.status == 'accepted' || recentDone(p));
    }).toList()..sort((a, b) => b.at.compareTo(a.at));
    return out;
  }

  /// My own posts of a kind that are still current (and marketplace items I'm buying).
  List<Post> myPosts(String kind) {
    final out = posts.values.where((p) {
      if (p.kind != kind || p.status == 'closed') return false;
      final mine =
          p.by == me.id ||
          (kind == 'sell' && p.helper == me.id && p.status != 'open');
      if (!mine) return false;
      if (p.status == 'done' && !recentDone(p)) return false;
      return !(p.status == 'open' && expired(p) && p.isRequest);
    }).toList()..sort((a, b) => b.at.compareTo(a.at));
    return out;
  }

  Post? post(String? id) => id == null ? null : posts[id];

  /// The app fee I still owe the admin (commission on online payments).
  int get feeDue => earnings.due;

  // ------------------------------------------------------------ chat unread counts

  /// Conversation key: "postId|helperId".
  static String threadKey(String postId, String helperId) =>
      '$postId|$helperId';

  Map<String, int> get _seen => Prefs.instance.intMap('seenThreads');

  void markSeen(String postId, String helperId) {
    final s = _seen;
    s[threadKey(postId, helperId)] = nowMs;
    if (s.length > 400) {
      final keys = s.keys.toList()..sort((a, b) => s[a]!.compareTo(s[b]!));
      for (final k in keys.take(s.length - 400)) {
        s.remove(k);
      }
    }
    Prefs.instance.set('seenThreads', s);
    notifyListeners();
  }

  /// All my conversations, newest first.
  List<({Post post, String helper, ThreadSummary last, bool unread})>
  conversations() {
    final seen = _seen;
    final out =
        <({Post post, String helper, ThreadSummary last, bool unread})>[];
    for (final p in posts.values) {
      p.threads.forEach((h, t) {
        if (p.by != me.id && h != me.id) return;
        final unread =
            t.by.isNotEmpty &&
            t.by != me.id &&
            t.at > (seen[threadKey(p.id, h)] ?? 0);
        out.add((post: p, helper: h, last: t, unread: unread));
      });
    }
    out.sort((a, b) => b.last.at.compareTo(a.last.at));
    return out;
  }

  int get unreadCount => conversations().where((c) => c.unread).length;

  // ------------------------------------------------------------ change notices (toasts)

  void _notifyChanges(Map<String, Post> prev, Map<String, Post> next) {
    final myId = me.id;
    if (prev.isEmpty || myId == null) return;
    String? msg;
    String? go;
    void say(String m, [String? g]) {
      msg ??= m;
      go ??= g;
    }

    for (final p in next.values) {
      if (msg != null) break;
      if (p.isOrder &&
          p.helper == myId &&
          p.status == 'accepted' &&
          !prev.containsKey(p.id)) {
        say(
          '🍲 New order from ${nameOf(p.by)}: ${p.title} · ${inr(p.price)}. See Food → Sell your food.',
          'food:sell',
        );
      }
    }
    for (final o in prev.values) {
      if (msg != null) break;
      if (o.isOrder &&
          o.status == 'accepted' &&
          !next.containsKey(o.id) &&
          (o.helper == myId || o.by == myId)) {
        say('Order cancelled: ${o.title}', 'food');
      }
    }
    for (final p in next.values) {
      if (msg != null) break;
      final s = p.seg;
      if (s != null &&
          p.status == 'open' &&
          p.invite == myId &&
          !prev.containsKey(p.id)) {
        say(
          s.offeredBy.isNotEmpty
              ? '🛵 ${nameOf(s.driver)} can take you to ${p.toName} at ${clock(s.pickAt)}. Accept in Bike → Segmented ride.'
              : '🙋 ${nameOf(p.by)} wants to ride with you at ${clock(s.pickAt)}. Answer in Bike → Segmented ride.',
          'bike:seg',
        );
      }
      final o = prev[p.id];
      if (s != null &&
          o != null &&
          o.status == 'open' &&
          p.status == 'accepted' &&
          p.by == myId) {
        say(
          '✅ ${nameOf(p.helper)} confirmed part ${s.i + 1} of your journey.',
          'bike:seg',
        );
      }
    }
    for (final o in prev.values) {
      if (msg != null) break;
      if (o.seg != null &&
          o.by == myId &&
          o.status == 'open' &&
          !next.containsKey(o.id) &&
          !expiredRecent.contains(o.id)) {
        say(
          "A rider couldn't take part of your journey. Search again in Segmented ride.",
          'bike:seg',
        );
      }
      if (o.isRequest &&
          o.seg == null &&
          o.by == myId &&
          o.status == 'open' &&
          !next.containsKey(o.id) &&
          expiredRecent.contains(o.id)) {
        say(
          '⏱ Nobody took your ${kindInfo[o.kind]!.short.toLowerCase()} request "${o.headline}" in time. It\'s saved in Order history, where you can post it again.',
        );
      }
    }
    final saved = Prefs.instance.stringSet('savedItems');
    for (final p in next.values) {
      if (msg != null) break;
      final o = prev[p.id];
      if (o == null) continue;
      if (p.kind == 'sell' && p.by == myId && p.status == 'open') {
        final fresh = p.offers.keys
            .where(
              (h) =>
                  o.offers[h] == null ||
                  o.offers[h]!.price != p.offers[h]!.price,
            )
            .toList();
        if (fresh.isNotEmpty) {
          final h = fresh.first;
          say(
            '🙋 ${nameOf(h)} offered ${p.price == 0 ? 'to take' : '${inr(p.offers[h]!.price)} for'} "${p.title}". See Marketplace → Sell.',
            'sell:sell',
          );
          continue;
        }
      }
      if (p.kind == 'sell' &&
          p.by != myId &&
          p.status == 'open' &&
          p.price < o.price &&
          (p.offers[myId] != null || saved.contains(p.id))) {
        say(
          '📉 Price drop: "${p.title}" is now ${priceText(p.price)}.',
          'sell:buy',
        );
      } else if (p.kind == 'sell' &&
          p.helper == myId &&
          p.status == 'accepted' &&
          o.helper != myId) {
        say(
          '🎉 ${nameOf(p.by)} accepted your offer for "${p.title}". Pay from Marketplace → Buy.',
          'sell:buy',
        );
      } else if (p.by == myId && p.status == 'open' && p.kind != 'sell') {
        final fresh = p.offers.keys.where((h) => o.offers[h] == null).toList();
        if (fresh.isNotEmpty) {
          final h = fresh.first;
          say(
            p.kind == 'food'
                ? '${nameOf(h)} offered to cook "${p.title}" for ${inr(p.offers[h]!.price)}. Confirm it at the top of Home.'
                : '${nameOf(h)} accepted your ${kindInfo[p.kind]!.short.toLowerCase()} request. Confirm it at the top of Home.',
            'home',
          );
        }
      } else if (p.kind == 'food' &&
          p.by == myId &&
          p.status == 'accepted' &&
          o.status == 'accepted' &&
          p.currentStage != o.currentStage) {
        say('Your food: ${stageOf(p.currentStage).label}', 'food');
      } else if (p.pay?.state == 'confirmed' &&
          o.pay?.state != 'confirmed' &&
          p.payer == myId) {
        final result = p.kind == 'bike'
            ? (p.status == 'done' ? 'Ride completed.' : 'Payment confirmed.')
            : 'Order completed.';
        say(
          '✅ $result ${nameOf(p.payee)} confirmed your payment of ${inr(p.pay!.amount)}.',
        );
      } else if (p.helper == myId &&
          p.status == 'accepted' &&
          o.helper != myId) {
        say(
          p.kind == 'food'
              ? '${nameOf(p.by)} accepted your offer! Tap Update progress as you cook.'
              : '${nameOf(p.by)} chose you!',
          p.kind,
        );
      }
    }
    if (msg != null) notice(msg!, go: go);
  }
}
