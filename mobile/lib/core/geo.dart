import 'dart:math' as math;

import 'package:geolocator/geolocator.dart';

import 'api.dart';
import 'json.dart';
import 'models.dart';

/// Straight-line distance in km.
double kmBetween(double lat1, double lng1, double lat2, double lng2) {
  const t = math.pi / 180;
  final dLa = (lat2 - lat1) * t, dLo = (lng2 - lng1) * t;
  final h = math.pow(math.sin(dLa / 2), 2) + math.cos(lat1 * t) * math.cos(lat2 * t) * math.pow(math.sin(dLo / 2), 2);
  return 12742 * math.asin(math.min(1, math.sqrt(h)));
}

/// Road distance is about 1.3 times the straight line in Indian cities.
double roadKmFor(double straightKm) => (straightKm * 1.3 * 10).round() / 10;

/// What a bike taxi app would charge, and the friendly neighbor price (15% less, rounded to ₹5).
({int rapido, int friend}) fareFor(double roadKm) {
  final rapido = math.max(30, (20 + 8.5 * roadKm).round());
  final friend = math.max(20, ((rapido * 0.85) / 5).round() * 5);
  return (rapido: rapido, friend: friend);
}

/// Minutes by bike at a ~22 km/h city average.
int rideMinutes(double roadKm) => math.max(3, (roadKm / 22 * 60).round());

class GpsFix {
  const GpsFix(this.lat, this.lng, this.accuracy);
  final double lat, lng;
  final int accuracy; // metres

  String get accuracyText => accuracy <= 0
      ? ''
      : accuracy < 1000
          ? 'accurate to about $accuracy m'
          : 'approximate, about ${(accuracy / 1000).toStringAsFixed(1)} km';
}

class GpsException implements Exception {
  GpsException(this.message, {this.openSettings = false});
  final String message;
  final bool openSettings;
  @override
  String toString() => message;
}

/// Asks for location permission (once) and reads the current position.
Future<GpsFix> currentLocation() async {
  if (!await Geolocator.isLocationServiceEnabled()) {
    throw GpsException('Turn on Location (GPS) on your phone and try again.', openSettings: true);
  }
  var perm = await Geolocator.checkPermission();
  if (perm == LocationPermission.denied) perm = await Geolocator.requestPermission();
  if (perm == LocationPermission.denied) throw GpsException('Allow location so neighbors near you can be found.');
  if (perm == LocationPermission.deniedForever) {
    throw GpsException('Location is blocked for NeighborDoor. Open Settings → Permissions → Location and allow it.', openSettings: true);
  }
  try {
    final p = await Geolocator.getCurrentPosition(
      locationSettings: const LocationSettings(accuracy: LocationAccuracy.high, timeLimit: Duration(seconds: 20)),
    );
    return GpsFix(p.latitude, p.longitude, p.accuracy.round());
  } on Object {
    final last = await Geolocator.getLastKnownPosition();
    if (last != null) return GpsFix(last.latitude, last.longitude, last.accuracy.round());
    throw GpsException('Finding your location took too long. Move near a window or turn on GPS, then try again.');
  }
}

/// Place names for all of India come from the server (OpenStreetMap data).
class Geo {
  Geo._();
  static final Map<String, Place?> _rev = {};

  static Place _place(Map<String, dynamic> m, {double? lat, double? lng}) => Place(
        name: asStr(m['n'], 80),
        sub: asStr(m['t'], 120),
        label: asStr(m['label'], 60),
        full: asStr(m['full'], 160),
        lat: asLat(m['lat']) ?? lat ?? 0,
        lng: asLng(m['lng']) ?? lng ?? 0,
      );

  /// The name of the place at a point, or null when it can't be found right now.
  static Future<Place?> reverse(double lat, double lng) async {
    final k = '${lat.toStringAsFixed(4)},${lng.toStringAsFixed(4)}';
    if (_rev.containsKey(k)) return _rev[k];
    try {
      final r = await Api.instance.get('/geo/reverse', {'lat': '$lat', 'lng': '$lng'});
      final p = _place(r, lat: lat, lng: lng);
      if (p.label.isEmpty && p.name.isEmpty) return null;
      _rev[k] = p;
      return p;
    } on ApiException {
      return null;
    }
  }

  /// Places matching a name, nearest first when [near] is given.
  static Future<List<Place>> search(String q, {double? nearLat, double? nearLng}) async {
    final t = q.trim();
    if (t.length < 2) return const [];
    final r = await Api.instance.get('/geo/search', {
      'q': t,
      if (nearLat != null && nearLng != null) 'lat': '$nearLat',
      if (nearLat != null && nearLng != null) 'lng': '$nearLng',
    });
    return asList(r['items'])
        .map(asMap)
        .where((m) => asLat(m['lat']) != null && asLng(m['lng']) != null && asStr(m['n']).isNotEmpty)
        .map((m) => _place(m))
        .toList();
  }
}
