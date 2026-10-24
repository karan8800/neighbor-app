import 'dart:async';

import 'package:flutter/foundation.dart';

import '../../core/geo.dart';
import '../../core/models.dart';

/// The current pin owns its address. Late GPS and reverse results cannot replace a newer choice.
class MapSelection extends ChangeNotifier {
  MapSelection({
    required this.lat,
    required this.lng,
    this.hasSelection = true,
    this.reverse = Geo.reverse,
    this.debounce = const Duration(milliseconds: 350),
  });

  final Future<Place?> Function(double lat, double lng) reverse;
  final Duration debounce;
  double lat, lng;
  bool hasSelection, looking = false;
  Place? place;
  Timer? _timer;
  int _revision = 0;
  bool _disposed = false;

  bool select(double latitude, double longitude) {
    if (_disposed ||
        !validGeoPoint(latitude, longitude) ||
        latitude.abs() > 85.05112878) {
      return false;
    }
    lat = (latitude * 1e5).round() / 1e5;
    lng = (longitude * 1e5).round() / 1e5;
    hasSelection = true;
    lookup();
    return true;
  }

  void lookup() {
    if (_disposed) return;
    _timer?.cancel();
    final revision = ++_revision;
    final atLat = lat, atLng = lng;
    place = null;
    looking = true;
    notifyListeners();
    _timer = Timer(debounce, () async {
      Place? result;
      try {
        result = await reverse(atLat, atLng);
      } on Object {
        /* Address lookup must not prevent manual pin selection. */
      }
      if (_disposed || revision != _revision) return;
      place = result;
      looking = false;
      notifyListeners();
    });
  }

  /// GPS is only allowed to replace the pin if no manual choice happened while it was pending.
  Future<bool> locate(Future<GpsFix> Function() request) async {
    final revision = _revision;
    try {
      final fix = await request();
      if (_disposed || revision != _revision) return false;
      return select(fix.lat, fix.lng);
    } on Object {
      if (_disposed || revision != _revision) return false;
      rethrow;
    }
  }

  @override
  void dispose() {
    _disposed = true;
    _revision++;
    _timer?.cancel();
    super.dispose();
  }
}
