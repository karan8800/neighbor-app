import 'dart:io';
import 'dart:math' as math;

import 'package:geolocator/geolocator.dart';

import '../../core/geo.dart';

/// A timestamped observation, never a cached profile address.
class NearbyFix {
  const NearbyFix(this.lat, this.lng, this.accuracy, this.observedAt);
  final double lat, lng, accuracy;
  final DateTime observedAt;

  bool validAt(DateTime now) {
    final age = now.difference(observedAt);
    return validGeoPoint(lat, lng) &&
        accuracy.isFinite &&
        accuracy > 0 &&
        accuracy <= 500 &&
        age <= const Duration(minutes: 2) &&
        age >= const Duration(seconds: -30);
  }

  static NearbyFix fromPosition(Position p) =>
      NearbyFix(p.latitude, p.longitude, p.accuracy, p.timestamp);
}

/// Ignore normal GPS wobble; periodically renew the server's short-lived GPS area.
bool nearbyNeedsUpdate(
  NearbyFix fix,
  NearbyFix? previous,
  DateTime? acknowledgedAt,
  DateTime now,
) {
  if (!fix.validAt(now)) return false;
  if (previous == null ||
      acknowledgedAt == null ||
      now.difference(acknowledgedAt) >= const Duration(minutes: 5)) {
    return true;
  }
  final distance =
      kmBetween(previous.lat, previous.lng, fix.lat, fix.lng) * 1000;
  return distance >= math.max(250, previous.accuracy + fix.accuracy);
}

/// Uses foreground OS permission only. Automatic work never opens a permission dialog.
class ForegroundLocation {
  Future<bool> allowed({bool request = false}) async {
    if (!await Geolocator.isLocationServiceEnabled()) return false;
    var permission = await Geolocator.checkPermission();
    if (request && permission == LocationPermission.denied) {
      permission = await Geolocator.requestPermission();
    }
    return permission == LocationPermission.whileInUse ||
        permission == LocationPermission.always;
  }

  LocationSettings _settings({bool single = false}) => Platform.isAndroid
      ? AndroidSettings(
          accuracy: LocationAccuracy.medium,
          distanceFilter: 250,
          intervalDuration: const Duration(seconds: 30),
          timeLimit: single ? const Duration(seconds: 20) : null,
        )
      : LocationSettings(
          accuracy: LocationAccuracy.medium,
          distanceFilter: 250,
          timeLimit: single ? const Duration(seconds: 20) : null,
        );

  Future<NearbyFix> sample() async => NearbyFix.fromPosition(
    await Geolocator.getCurrentPosition(
      locationSettings: _settings(single: true),
    ),
  );

  Stream<NearbyFix> watch() => Geolocator.getPositionStream(
    locationSettings: _settings(),
  ).map(NearbyFix.fromPosition);
}
