import 'dart:async';

import 'package:firebase_core/firebase_core.dart';
import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/widgets.dart';

import '../../core/api.dart';
import '../../core/json.dart';
import '../../core/prefs.dart';
import '../../core/store.dart';
import '../../ui/nav.dart';
import '../../ui/widgets.dart';
import '../accounts/accounts.dart';
import '../accounts/hub_orders.dart';
import '../bazaar/order_screen.dart';
import '../captain/captain_jobs.dart';
import '../chats/chat_screen.dart';
import '../store/store_bags.dart';
import '../support/support_screen.dart';

import 'push_registration.dart';

export 'push_registration.dart' show PushStatus;

/// Pop-up notifications on this phone, through Firebase Cloud Messaging.
///
/// After every login the phone's FCM token goes to the server (PUT /push/device). The server then
/// sends a notification for new chat messages, offers on my requests, being chosen, cooking steps
/// and the admin's announcements, even when the app is closed. It stops by itself when this login
/// ends (log out, or a login on another phone). Tapping a notification opens that chat or section.
///
/// It works when the APK was built with mobile/firebase/google-services.json; otherwise
/// [status] is [PushStatus.unavailable] and the app works as before.
class PushService with WidgetsBindingObserver {
  PushService._();
  static final PushService instance = PushService._();

  static const _offKey = 'push_off';
  final status = ValueNotifier<PushStatus>(PushStatus.starting);
  bool _started = false;
  PushRegistration? _registration;
  Map<String, String>? _pendingOpen;

  bool get wanted => Prefs.instance.get(_offKey) != true;

  Future<void> start() async {
    if (_started) return;
    _started = true;
    try {
      await Firebase.initializeApp();
    } on Object {
      status.value = PushStatus.unavailable;
      return;
    }
    final registration = PushRegistration(_FirebaseRegistrationClient());
    _registration = registration;
    registration.status.addListener(
      () => status.value = registration.status.value,
    );
    FirebaseMessaging.onMessage.listen(_foreground);
    FirebaseMessaging.onMessageOpenedApp.listen((m) => _open(m.data));
    FirebaseMessaging.instance.onTokenRefresh.listen((_) {
      _synchronize(force: true);
    }, onError: (Object _) => _synchronize(force: true));
    AppStore.instance.addListener(_storeChanged);
    WidgetsBinding.instance.addObserver(this);
    _synchronize(force: true);
    try {
      final first = await FirebaseMessaging.instance.getInitialMessage();
      if (first != null) _open(first.data);
    } on Object {
      // Opening a notification is optional; registration retries independently.
    }
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) _synchronize(force: true);
  }

  void _synchronize({bool force = false}) {
    final s = AppStore.instance;
    final session = s.phase == AppPhase.live ? Api.instance.token : null;
    _registration?.synchronize(session, wanted, force: force);
  }

  void _storeChanged() {
    _synchronize();
    final s = AppStore.instance;
    final pending = _pendingOpen;
    if (pending != null && s.phase == AppPhase.live && s.loaded) {
      _pendingOpen = null;
      if (pending['recipient'] == s.me.id) {
        scheduleMicrotask(() => unawaited(_go(pending)));
      }
    }
  }

  Future<void> setWanted(bool on) async {
    Prefs.instance.set(_offKey, on ? null : true);
    if (!on) _pendingOpen = null;
    _synchronize(force: true);
  }

  // ------------------------------------------------------------------ incoming

  void _foreground(RemoteMessage m) {
    // With the app open, chats and deals already update live; only announcements need showing.
    if (!wanted ||
        status.value != PushStatus.on ||
        m.data['kind'] != 'news' ||
        m.data['recipient'] != AppStore.instance.me.id) {
      return;
    }
    final n = m.notification;
    final text = [
      n?.title ?? '',
      n?.body ?? '',
    ].where((x) => x.isNotEmpty).join(': ');
    if (text.isNotEmpty) AppStore.instance.notice('📣 $text');
  }

  void _open(Map<String, dynamic> data) {
    if (!wanted) return;
    final d = <String, String>{
      for (final e in data.entries) e.key: '${e.value}',
    };
    if (asId(d['recipient']) == null) return;
    final s = AppStore.instance;
    if (s.phase != AppPhase.live || !s.loaded) {
      _pendingOpen = d; // opens once the app has logged in and loaded
      return;
    }
    unawaited(_go(d));
  }

  Future<void> _go(Map<String, String> d) async {
    final s = AppStore.instance;
    final session = Api.instance.token;
    if (!wanted ||
        s.phase != AppPhase.live ||
        session == null ||
        d['recipient'] != s.me.id) {
      return;
    }
    final type = d['type'];
    if (type == 'news') {
      navigatorKey.currentState?.popUntil((r) => r.isFirst);
      AppNav.instance.go('home');
      return;
    }
    if (type == 'support') {
      final nav = navigatorKey.currentState;
      if (nav == null) return;
      nav.popUntil((r) => r.isFirst);
      final ctx = navigatorKey.currentContext;
      if (ctx != null && ctx.mounted) await openSupport(ctx);
      return;
    }
    if (type == 'order') {
      await _openOrder(d);
      return;
    }
    if (type == 'bag') {
      await _openBags(d);
      return;
    }
    if (type == 'job') {
      await _openJobs();
      return;
    }
    final postId = asId(d['post']);
    if (postId == null) return;
    if (s.post(postId) == null) await s.refresh();
    if (session != Api.instance.token || d['recipient'] != s.me.id || !wanted) {
      return;
    }
    final p = s.post(postId);
    final nav = navigatorKey.currentState;
    if (p == null || nav == null) return;
    nav.popUntil((r) => r.isFirst);
    final helperId = asId(d['with']);
    final ctx = navigatorKey.currentContext;
    if (type == 'chat' && helperId != null && ctx != null && ctx.mounted) {
      await openChat(ctx, postId: postId, helperId: helperId);
      return;
    }
    switch (p.kind) {
      case 'food':
        AppNav.instance.go(
          'food',
          sub: p.isOrder ? (p.by == s.me.id ? 'ready' : 'sell') : 'ask',
        );
      case 'dish':
        AppNav.instance.go('food', sub: 'sell');
      case 'sell':
        AppNav.instance.go('sell');
      default:
        AppNav.instance.go(p.kind);
    }
  }
}

/// A bazaar order notification: `{type: order, order: ND-…, side: shop|customer}`.
/// The shop side opens the Seller Hub on that order; the customer side opens the order page.
/// When this session is on the other side, it is switched first (PUT /me/mode).
Future<void> _openOrder(Map<String, String> d) async {
  final id = d['order'] ?? '';
  if (!RegExp(r'^ND-\d{1,12}$').hasMatch(id)) return;
  final s = AppStore.instance;
  final nav = navigatorKey.currentState;
  final ctx = navigatorKey.currentContext;
  if (nav == null || ctx == null || !ctx.mounted) return;
  if (d['side'] == 'shop') {
    nav.popUntil((r) => r.isFirst);
    // the hub opens it as soon as it is on screen and knows the shop (set twice so a repeat of
    // the same id still rings the hub's listener)
    hubOpenOrder.value = null;
    hubOpenOrder.value = id;
    if (!s.me.isShop && !await switchSide(ctx, 'shop')) hubOpenOrder.value = null;
    return;
  }
  if (s.me.isShop) {
    nav.popUntil((r) => r.isFirst);
    if (!await switchSide(ctx, 'customer')) return;
    // the customer app replaces the hub on the next frame and pops to its root then; push after that
    await WidgetsBinding.instance.endOfFrame;
    await WidgetsBinding.instance.endOfFrame;
  } else {
    nav.popUntil((r) => r.isFirst);
  }
  final c = navigatorKey.currentContext;
  if (c != null && c.mounted && !AppStore.instance.me.isShop) await openOrder(c, id);
}

/// A NeighborDoor store bag to pack (`{type: bag, order, side: shop}`): the Seller Hub's Bags tab,
/// switching to the shop side first when needed.
Future<void> _openBags(Map<String, String> d) async {
  final nav = navigatorKey.currentState;
  final ctx = navigatorKey.currentContext;
  if (nav == null || ctx == null || !ctx.mounted) return;
  nav.popUntil((r) => r.isFirst);
  // "Order was cancelled" also reaches the captain who had it: refresh their jobs instead
  if (d['side'] != 'shop' && AppStore.instance.me.isCaptain) {
    captainJobsPing.value++;
    return;
  }
  // set twice so a repeat still rings the hub's listener
  hubOpenBags.value = false;
  hubOpenBags.value = true;
  if (!AppStore.instance.me.isShop && !await switchSide(ctx, 'shop')) hubOpenBags.value = false;
}

/// A delivery near the captain (`{type: job, side: captain}`): the Captain screen's jobs, switching
/// to the captain side first when needed.
Future<void> _openJobs() async {
  final nav = navigatorKey.currentState;
  final ctx = navigatorKey.currentContext;
  if (nav == null || ctx == null || !ctx.mounted) return;
  nav.popUntil((r) => r.isFirst);
  if (AppStore.instance.me.isCaptain) {
    captainJobsPing.value++;
    return;
  }
  await switchSide(ctx, 'captain');
}

class _FirebaseRegistrationClient implements PushRegistrationClient {
  @override
  Future<bool> serverReady(String session) async =>
      (await Api.instance.getForSession(session, '/push/config'))['android'] ==
      true;

  @override
  Future<bool> requestPermission() async {
    final settings = await FirebaseMessaging.instance.requestPermission();
    return settings.authorizationStatus == AuthorizationStatus.authorized ||
        settings.authorizationStatus == AuthorizationStatus.provisional;
  }

  @override
  Future<String?> token() async {
    await FirebaseMessaging.instance.setAutoInitEnabled(true);
    return FirebaseMessaging.instance.getToken();
  }

  @override
  Future<bool> register(String session, String token) async =>
      (await Api.instance.putForSession(session, '/push/device', {
        'kind': 'fcm',
        'token': token,
        'replace': true,
      }))['on'] ==
      true;

  @override
  Future<void> unregister(String session) async {
    await Api.instance.deleteForSession(session, '/push/device', {'all': true});
  }

  @override
  Future<void> deleteToken() async {
    await FirebaseMessaging.instance.setAutoInitEnabled(false);
    await FirebaseMessaging.instance.deleteToken();
  }
}
