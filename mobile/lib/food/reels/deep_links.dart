import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/json.dart';
import '../../ui/widgets.dart';
import '../api.dart';
import '../cart.dart';
import '../screens/dish_screen.dart';
import '../screens/restaurant_screen.dart';

final RegExp _refCodeRe = RegExp(r'^[a-z2-7]{8,16}$');

class FoodDeepLink {
  const FoodDeepLink({required this.kind, required this.id, this.refCode = ''});

  /// Either `'dish'` or `'restaurant'`.
  final String kind;
  final String id;
  final String refCode;
}

/// Strictly parses NeighborDoor food share URLs (`/f/d/{id}?ref=...` or `/f/r/{id}?ref=...`).
FoodDeepLink? parseFoodDeepLink(String raw, {Uri? base}) {
  final s = raw.trim();
  if (s.isEmpty || s.length > 500 || RegExp(r'\s').hasMatch(s)) return null;
  final uri = Uri.tryParse(s);
  if (uri == null || uri.scheme.toLowerCase() != 'https' || uri.userInfo.isNotEmpty) return null;
  final expectedHost = (base ?? Uri.parse(AppConfig.apiBase)).host.toLowerCase();
  if (expectedHost.isEmpty || uri.host.toLowerCase() != expectedHost) return null;
  final segs = uri.pathSegments;
  if (segs.length != 3 || segs[0] != 'f') return null;
  final kind = switch (segs[1]) {
    'd' => 'dish',
    'r' => 'restaurant',
    _ => '',
  };
  final id = asId(segs[2]);
  if (kind.isEmpty || id == null) return null;
  final rawRef = (uri.queryParameters['ref'] ?? '').trim().toLowerCase();
  final refCode = _refCodeRe.hasMatch(rawRef) ? rawRef : '';
  return FoodDeepLink(kind: kind, id: id, refCode: refCode);
}

/// Connects Android App Links (`neighbor/deep_links`) to the dish/restaurant screens and share attribution.
class FoodDeepLinks {
  FoodDeepLinks._();

  static const _channel = MethodChannel('neighbor/deep_links');
  static bool _listening = false;
  static void Function(FoodDeepLink link)? _onLink;

  static void start(void Function(FoodDeepLink link) onLink) {
    if (defaultTargetPlatform != TargetPlatform.android || kIsWeb) return;
    _onLink = onLink;
    if (!_listening) {
      _listening = true;
      _channel.setMethodCallHandler((call) async {
        if (call.method == 'link' && call.arguments is String) {
          final parsed = parseFoodDeepLink(call.arguments as String);
          if (parsed != null) _onLink?.call(parsed);
        }
      });
    }
    unawaited(_drainInitial());
  }

  static void stop() {
    _onLink = null;
  }

  static Future<void> _drainInitial() async {
    try {
      final raw = await _channel.invokeMethod<String>('getInitialLink');
      if (raw == null || raw.isEmpty) return;
      final parsed = parseFoodDeepLink(raw);
      if (parsed != null) _onLink?.call(parsed);
    } on MissingPluginException {
      // Running in tests or on an APK without the deep-link bridge.
    } on PlatformException {
      // Ignore malformed launch intents cleanly.
    }
  }

  static Future<void> open(BuildContext context, FoodDeepLink link, {FoodApi? api, FoodCart? cart}) async {
    final c = cart ?? FoodCart.instance;
    final a = api ?? FoodApi.instance;
    if (link.kind == 'restaurant') {
      if (link.refCode.isNotEmpty) {
        c.rememberShare(ref: link.refCode, kind: 'restaurant', restaurantId: link.id);
      }
      openRestaurant(context, link.id);
      return;
    }
    try {
      final dish = await a.dish(link.id);
      if (link.refCode.isNotEmpty) {
        c.rememberShare(ref: link.refCode, kind: 'dish', dishId: dish.id, restaurantId: dish.restaurantId);
      }
      if (context.mounted) openDish(context, dish);
    } on ApiException catch (e) {
      if (context.mounted) showToast(context, e.status == 404 ? 'This dish is no longer available.' : e.message);
    }
  }
}
