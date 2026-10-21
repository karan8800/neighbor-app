import 'dart:async';

import 'package:firebase_core/firebase_core.dart';
import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/foundation.dart';

import '../../core/api.dart';
import '../../core/json.dart';
import '../../core/prefs.dart';
import '../../core/store.dart';
import '../../ui/nav.dart';
import '../../ui/widgets.dart';
import '../chats/chat_screen.dart';

enum PushStatus { starting, unavailable, blocked, off, on }

/// Pop-up notifications on this phone, through Firebase Cloud Messaging.
///
/// After every login the phone's FCM token goes to the server (PUT /push/device). The server then
/// sends a notification for new chat messages, offers on my requests, being chosen, cooking steps
/// and the admin's announcements, even when the app is closed. It stops by itself when this login
/// ends (log out, or a login on another phone). Tapping a notification opens that chat or section.
///
/// It works when the APK was built with mobile/firebase/google-services.json; otherwise
/// [status] is [PushStatus.unavailable] and the app works as before.
class PushService {
  PushService._();
  static final PushService instance = PushService._();

  static const _offKey = 'push_off';
  static const _retryAfter = Duration(minutes: 2);

  final status = ValueNotifier<PushStatus>(PushStatus.starting);
  bool _started = false, _ready = false;
  String? _registeredFor; // the login (session token) this phone is registered for
  DateTime? _failedAt;
  Map<String, String>? _pendingOpen;

  /// The person hasn't switched notifications off on this phone.
  bool get wanted => Prefs.instance.get(_offKey) != true;

  /// Called once after the app starts.
  Future<void> start() async {
    if (_started) return;
    _started = true;
    try {
      await Firebase.initializeApp();
      _ready = true;
    } on Object {
      status.value = PushStatus.unavailable; // this build has no Firebase settings
      return;
    }
    status.value = PushStatus.off;
    FirebaseMessaging.onMessage.listen(_foreground);
    FirebaseMessaging.onMessageOpenedApp.listen((m) => _open(m.data));
    FirebaseMessaging.instance.onTokenRefresh.listen((_) {
      _registeredFor = null;
      _storeChanged();
    });
    try {
      final first = await FirebaseMessaging.instance.getInitialMessage();
      if (first != null) _open(first.data);
    } on Object {
      // no notification opened the app
    }
    AppStore.instance.addListener(_storeChanged);
    _storeChanged();
  }

  void _storeChanged() {
    final s = AppStore.instance;
    final token = Api.instance.token;
    if (s.phase != AppPhase.live || token == null) {
      _registeredFor = null;
      return;
    }
    final pending = _pendingOpen;
    if (pending != null && s.loaded) {
      _pendingOpen = null;
      scheduleMicrotask(() => unawaited(_go(pending)));
    }
    if (!_ready || !wanted || _registeredFor == token) return;
    final failed = _failedAt;
    if (failed != null && DateTime.now().difference(failed) < _retryAfter) return;
    _registeredFor = token;
    unawaited(_register(token));
  }

  Future<void> _register(String session) async {
    try {
      final perm = await FirebaseMessaging.instance.requestPermission();
      if (perm.authorizationStatus == AuthorizationStatus.denied) {
        status.value = PushStatus.blocked;
        return;
      }
      final fcm = await FirebaseMessaging.instance.getToken();
      if (fcm == null || session != Api.instance.token) return;
      await Api.instance.put('/push/device', {'kind': 'fcm', 'token': fcm});
      _failedAt = null;
      status.value = PushStatus.on;
    } on ApiException catch (e) {
      if (!e.isAuthLost) _retryLater();
    } on Object {
      _retryLater();
    }
  }

  void _retryLater() {
    _registeredFor = null;
    _failedAt = DateTime.now();
  }

  /// The switch in the account menu.
  Future<void> setWanted(bool on) async {
    Prefs.instance.set(_offKey, on ? null : true);
    if (!_ready) return;
    if (on) {
      _registeredFor = null;
      _failedAt = null;
      status.value = PushStatus.starting;
      _storeChanged();
      return;
    }
    status.value = PushStatus.off;
    _registeredFor = null;
    try {
      final fcm = await FirebaseMessaging.instance.getToken();
      if (fcm != null) await Api.instance.delete('/push/device', {'token': fcm});
    } on Object {
      // the server also forgets the phone when this login ends
    }
  }

  // ------------------------------------------------------------------ incoming

  void _foreground(RemoteMessage m) {
    // With the app open, chats and deals already update live; only announcements need showing.
    if (m.data['kind'] != 'news') return;
    final n = m.notification;
    final text = [n?.title ?? '', n?.body ?? ''].where((x) => x.isNotEmpty).join(': ');
    if (text.isNotEmpty) AppStore.instance.notice('📣 $text');
  }

  void _open(Map<String, dynamic> data) {
    final d = <String, String>{for (final e in data.entries) e.key: '${e.value}'};
    final s = AppStore.instance;
    if (s.phase != AppPhase.live || !s.loaded) {
      _pendingOpen = d; // opens once the app has logged in and loaded
      return;
    }
    unawaited(_go(d));
  }

  Future<void> _go(Map<String, String> d) async {
    final s = AppStore.instance;
    final type = d['type'];
    if (type == 'news') {
      navigatorKey.currentState?.popUntil((r) => r.isFirst);
      AppNav.instance.go('home');
      return;
    }
    final postId = asId(d['post']);
    if (postId == null) return;
    if (s.post(postId) == null) await s.refresh();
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
        AppNav.instance.go('food', sub: p.isOrder ? (p.by == s.me.id ? 'ready' : 'sell') : 'ask');
      case 'dish':
        AppNav.instance.go('food', sub: 'sell');
      case 'sell':
        AppNav.instance.go('sell');
      default:
        AppNav.instance.go(p.kind);
    }
  }
}
