import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/geo.dart';
import '../../core/json.dart';
import 'rider_models.dart';

/// Client for the Food v1 rider API (`/v1/food/rider/*`, `server/internal/app/food_rider.go`).
class FoodRiderApi {
  FoodRiderApi([Api? api]) : _api = api ?? Api.instance;
  final Api _api;

  static final FoodRiderApi instance = FoodRiderApi();
  static const _deviceChannel = MethodChannel('neighbor/app_updates');

  /// Reads the real Android battery percentage (`0..100`) without a third-party plugin.
  Future<int?> batteryLevel() async {
    if (kIsWeb || defaultTargetPlatform != TargetPlatform.android) return null;
    try {
      final level = await _deviceChannel.invokeMethod<int>('getBatteryLevel').timeout(const Duration(seconds: 5));
      return (level != null && level >= 0 && level <= 100) ? level : null;
    } on Object {
      return null;
    }
  }

  Future<GpsFix> locate() => currentLocation();

  Future<FoodRiderHome> home() async => FoodRiderHome.parse(await _api.get('/food/rider/'));

  Future<FoodRiderEarningsPage> earnings({String after = ''}) async {
    final r = await _api.get('/food/rider/earnings', after.isEmpty ? null : {'after': after});
    return FoodRiderEarningsPage(
      items: asList(r['items']).map(FoodRiderEarning.parse).whereType<FoodRiderEarning>().toList(),
      next: asStr(r['next'], 40),
    );
  }

  Future<FoodRiderProfile> setOnline({required bool online, double? lat, double? lng, int? battery}) async {
    final r = await _api.put('/food/rider/online', {
      'online': online,
      if (online) 'lat': lat,
      if (online) 'lng': lng,
      if (online) 'battery': battery,
    });
    return FoodRiderProfile.parse(r['rider']);
  }

  Future<void> sendLocation({required double lat, required double lng, int? battery}) async {
    await _api.put('/food/rider/loc', {
      'lat': lat,
      'lng': lng,
      if (battery != null) 'battery': battery,
    });
  }

  Future<FoodRiderProfile> setBreak(int minutes) async {
    final r = await _api.put('/food/rider/break', {'minutes': minutes});
    return FoodRiderProfile.parse(r['rider']);
  }

  Future<FoodRiderTask?> answerOffer(String offerId, String action) async {
    final r = await _api.post('/food/rider/offers/${Uri.encodeComponent(offerId)}', {'action': action});
    return FoodRiderTask.parse(r['task']);
  }

  Future<FoodRiderTask?> taskAction(
    String taskId,
    String action, {
    String otp = '',
    String photoId = '',
    String note = '',
  }) async {
    final r = await _api.post('/food/rider/tasks/${Uri.encodeComponent(taskId)}', {
      'action': action,
      if (otp.isNotEmpty) 'otp': otp,
      if (photoId.isNotEmpty) 'photoId': photoId,
      if (note.isNotEmpty) 'note': note,
    });
    return FoodRiderTask.parse(r['task']);
  }
}
