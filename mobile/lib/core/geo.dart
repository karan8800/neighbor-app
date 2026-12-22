import 'dart:math' as math;

import 'package:geolocator/geolocator.dart';

import 'api.dart';
import 'json.dart';
import 'models.dart';

/// Straight-line distance in km.
double kmBetween(double lat1, double lng1, double lat2, double lng2) {
  const t = math.pi / 180;
  final dLa = (lat2 - lat1) * t, dLo = (lng2 - lng1) * t;
  final h =
      math.pow(math.sin(dLa / 2), 2) +
      math.cos(lat1 * t) * math.cos(lat2 * t) * math.pow(math.sin(dLo / 2), 2);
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

bool validGeoPoint(double lat, double lng) =>
    lat.isFinite &&
    lng.isFinite &&
    lat.abs() <= 90 &&
    lng.abs() <= 180 &&
    (lat != 0 || lng != 0);

/// Last-known positions are a short outage fallback, never a substitute for today's location.
GpsFix? recentGpsFix(Position? position, DateTime now) {
  if (position == null ||
      !validGeoPoint(position.latitude, position.longitude) ||
      !position.accuracy.isFinite ||
      position.accuracy < 0) {
    return null;
  }
  final age = now.difference(position.timestamp);
  if (age.isNegative || age > const Duration(minutes: 2)) return null;
  return GpsFix(
    position.latitude,
    position.longitude,
    position.accuracy.round(),
  );
}

/// Asks for location permission (once) and reads the current position.
Future<GpsFix> currentLocation() async {
  try {
    if (!await Geolocator.isLocationServiceEnabled()) {
      throw GpsException(
        'Turn on Location (GPS) on your phone and try again.',
        openSettings: true,
      );
    }
    var perm = await Geolocator.checkPermission();
    if (perm == LocationPermission.denied) {
      perm = await Geolocator.requestPermission();
    }
    if (perm == LocationPermission.denied) {
      throw GpsException('Allow location so neighbors near you can be found.');
    }
    if (perm == LocationPermission.deniedForever) {
      throw GpsException(
        'Location is blocked for NeighborDoor. Open Settings → Permissions → Location and allow it.',
        openSettings: true,
      );
    }
    // Try accurate GPS first, then fall back quickly to network/Wi-Fi accuracy (much faster indoors).
    for (final attempt in const [
      (accuracy: LocationAccuracy.high, limit: Duration(seconds: 10)),
      (accuracy: LocationAccuracy.medium, limit: Duration(seconds: 10)),
    ]) {
      try {
        final p = await Geolocator.getCurrentPosition(
          locationSettings: LocationSettings(
            accuracy: attempt.accuracy,
            timeLimit: attempt.limit,
          ),
        );
        final fix = recentGpsFix(p, DateTime.now());
        if (fix != null) return fix;
      } on Object {
        // Try the next accuracy level or a recent cached fix below.
      }
    }
    try {
      final last = recentGpsFix(
        await Geolocator.getLastKnownPosition(),
        DateTime.now(),
      );
      if (last != null) return last;
    } on Object {
      // Some devices cannot read the location cache while GPS is disabled.
    }
    throw GpsException(
      'Finding your location took too long. Move near a window or turn on GPS, then try again.',
    );
  } on GpsException {
    rethrow;
  } on Object {
    throw GpsException(
      'Could not read your location. Check Location permissions and try again.',
      openSettings: true,
    );
  }
}

/// Place names for all of India come from the server (OpenStreetMap data).
class Geo {
  Geo._();
  static final _client = GeoClient(
    (path, query) => Api.instance.get(path, query),
  );
  static Future<Place?> reverse(double lat, double lng) =>
      _client.reverse(lat, lng);
  static Future<List<Place>> search(
    String q, {
    double? nearLat,
    double? nearLng,
  }) => _client.search(q, nearLat: nearLat, nearLng: nearLng);

  /// Coordinates and address of a picked Google suggestion.
  static Future<Place> resolve(Place p) => _client.resolve(p);
}

/// Google (ChIJ…) and Ola (ola-platform:…) place ids.
final _placeId = RegExp(r'^[A-Za-z0-9_:.-]{10,300}$');

/// The attribution each search service asks for.
const geoSourceNames = {'google': 'Google Maps', 'ola': 'Ola Maps'};

/// A random id grouping the suggestions typed for one pick (Google bills a finished session once).
String newGeoSession([math.Random? rnd]) {
  final r = rnd ?? math.Random.secure();
  const hex = '0123456789abcdef';
  return List.generate(32, (i) => hex[r.nextInt(16)]).join();
}

/// Small bounded address cache; the selected coordinates always belong to the caller.
class GeoClient {
  GeoClient(this._get, {DateTime Function()? clock})
    : _clock = clock ?? DateTime.now;
  final Future<Map<String, dynamic>> Function(
    String path,
    Map<String, String> query,
  )
  _get;
  final DateTime Function() _clock;
  final Map<String, ({Place place, DateTime expires})> _rev = {};

  static Place _place(Map<String, dynamic> m, double lat, double lng) => Place(
    name: asStr(m['n'], 80),
    sub: asStr(m['t'], 120),
    label: asStr(m['label'], 60),
    full: asStr(m['full'], 160),
    lat: lat,
    lng: lng,
  );

  static Place _at(Place place, double lat, double lng) => Place(
    name: place.name,
    sub: place.sub,
    label: place.label,
    full: place.full,
    lat: lat,
    lng: lng,
  );

  /// The name of the place at a point, or null when it can't be found right now.
  Future<Place?> reverse(double lat, double lng) async {
    if (!validGeoPoint(lat, lng)) return null;
    final k = '${lat.toStringAsFixed(4)},${lng.toStringAsFixed(4)}';
    final cached = _rev[k];
    if (cached != null && _clock().isBefore(cached.expires)) {
      return _at(cached.place, lat, lng);
    }
    _rev.remove(k);
    try {
      final r = await _get('/geo/reverse', {'lat': '$lat', 'lng': '$lng'});
      final p = _place(r, lat, lng);
      if (p.label.isEmpty && p.name.isEmpty) return null;
      if (_rev.length >= 256) _rev.remove(_rev.keys.first);
      _rev[k] = (place: p, expires: _clock().add(const Duration(hours: 24)));
      return p;
    } on ApiException {
      return null;
    }
  }

  /// Places matching a name, biased toward the supplied nearby point.
  Future<List<Place>> search(
    String q, {
    double? nearLat,
    double? nearLng,
  }) async {
    final t = q.trim();
    if (t.length < 2) return const [];
    final near =
        nearLat != null && nearLng != null && validGeoPoint(nearLat, nearLng);
    final r = await _get('/geo/search', {
      'q': t,
      if (near) 'lat': '$nearLat',
      if (near) 'lng': '$nearLng',
      'v': '2',
      'session': _session,
    });
    return parseGeoItems(r).take(8).toList();
  }

  /// Fetches the coordinates of a picked Google suggestion; other places come back unchanged.
  /// The name the person saw is kept. A pick ends the search session.
  Future<Place> resolve(Place p) async {
    if (!p.needsLookup) return p;
    final session = _session;
    _session = newGeoSession();
    final r = await _get('/geo/place', {
      'src': p.source == 'ola' ? 'ola' : 'google',
      'id': p.id,
      'session': session,
    });
    final lat = asLat(r['lat']), lng = asLng(r['lng']);
    if (lat == null || lng == null || !validGeoPoint(lat, lng)) {
      throw ApiException(
        'not_found',
        "Couldn't get that place. Try again, or choose on the map.",
        404,
      );
    }
    final label = asStr(r['label'], 60);
    return Place(
      name: p.name,
      sub: p.sub,
      label: label.isEmpty ? p.name : label,
      full: asStr(r['full'], 160),
      lat: lat,
      lng: lng,
    );
  }

  String _session = newGeoSession();
}

/// Search results: OpenStreetMap places with coordinates, or Google suggestions with a place id.
List<Place> parseGeoItems(Map<String, dynamic> r) {
  final out = <Place>[];
  for (final m in asList(r['items']).map(asMap)) {
    final name = asStr(m['n'], 80);
    if (name.isEmpty) continue;
    final lat = asLat(m['lat']), lng = asLng(m['lng']);
    if (lat != null && lng != null && validGeoPoint(lat, lng)) {
      final p = GeoClient._place(m, lat, lng);
      final src = asStr(m['src'], 10);
      out.add(
        geoSourceNames.containsKey(src)
            ? Place(
                name: p.name,
                sub: p.sub,
                label: p.label,
                full: p.full,
                lat: lat,
                lng: lng,
                source: src,
              )
            : p,
      );
      continue;
    }
    final id = asStr(m['id'], 300);
    if (!_placeId.hasMatch(id) || id.contains('..')) continue;
    final d = m['d'];
    out.add(
      Place(
        name: name,
        sub: asStr(m['t'], 120),
        label: '',
        lat: double.nan,
        lng: double.nan,
        id: id,
        distanceKm: d is num && d.isFinite && d > 0 ? d.toDouble() : null,
        source: asStr(m['src'], 10) == 'ola' ? 'ola' : 'google',
      ),
    );
  }
  return out;
}
