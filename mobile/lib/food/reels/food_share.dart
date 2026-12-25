import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../ui/widgets.dart';
import '../api.dart';
import '../models.dart';

/// Builds attributed share links (`/f/d/{id}?ref=...` or `/f/r/{id}?ref=...`) and opens Android's native share sheet.
class FoodShare {
  FoodShare._();

  static const _channel = MethodChannel('neighbor/share');
  static String _cachedRef = '';

  static Uri dishUri(String dishId, {String refCode = ''}) {
    final base = AppConfig.web('/f/d/$dishId');
    return refCode.isEmpty ? base : base.replace(queryParameters: {'ref': refCode});
  }

  static Uri restaurantUri(String restaurantId, {String refCode = ''}) {
    final base = AppConfig.web('/f/r/$restaurantId');
    return refCode.isEmpty ? base : base.replace(queryParameters: {'ref': refCode});
  }

  static Future<String> _refCode(FoodApi api) async {
    if (_cachedRef.isNotEmpty) return _cachedRef;
    try {
      final summary = await api.commissions();
      _cachedRef = summary.refCode;
      return _cachedRef;
    } on ApiException {
      return '';
    }
  }

  static Future<void> shareDish(BuildContext context, FoodDish dish, {FoodApi? api}) async {
    final ref = await _refCode(api ?? FoodApi.instance);
    final url = dishUri(dish.id, refCode: ref);
    final where = dish.restaurantName.isEmpty ? '' : ' from ${dish.restaurantName}';
    final text = 'Check out ${dish.name}$where (${rupees(dish.pricePaise)}) on NeighborDoor!\n$url';
    if (!context.mounted) return;
    await _send(context, text, subject: dish.name);
  }

  static Future<void> shareRestaurant(BuildContext context, {required String id, required String name, FoodApi? api}) async {
    final ref = await _refCode(api ?? FoodApi.instance);
    final url = restaurantUri(id, refCode: ref);
    final text = 'Order from $name on NeighborDoor!\n$url';
    if (!context.mounted) return;
    await _send(context, text, subject: name);
  }

  static Future<void> _send(BuildContext context, String text, {required String subject}) async {
    try {
      await _channel.invokeMethod<bool>('shareText', {'text': text, 'subject': subject});
    } on MissingPluginException {
      await Clipboard.setData(ClipboardData(text: text));
      if (context.mounted) showToast(context, 'Share link copied.');
    } on PlatformException {
      await Clipboard.setData(ClipboardData(text: text));
      if (context.mounted) showToast(context, 'Share link copied.');
    }
  }
}
