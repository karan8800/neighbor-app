import 'dart:async';

import 'package:flutter/foundation.dart';

import '../../core/api.dart';
import '../../core/geo.dart';
import '../../core/store.dart';
import 'rider_api.dart';
import 'rider_models.dart';

enum RiderAccess { loading, ready, notRider, suspended, error }

/// Coordinates the foreground Food Rider screen: realtime WebSocket offers, safety polling,
/// GPS + battery pings well inside server freshness limits (60 s waiting / 180 s active),
/// and single-flight actions.
class FoodRiderController extends ChangeNotifier {
  FoodRiderController({
    FoodRiderApi? api,
    AppStore? store,
    this.onNewOffer,
    this.pollEvery = const Duration(seconds: 5),
    this.waitingPingEvery = const Duration(seconds: 30),
    this.activePingEvery = const Duration(seconds: 15),
  }) : _api = api ?? FoodRiderApi.instance,
       _store = store ?? AppStore.instance;

  final FoodRiderApi _api;
  final AppStore _store;
  final VoidCallback? onNewOffer;
  final Duration pollEvery, waitingPingEvery, activePingEvery;

  RiderAccess access = RiderAccess.loading;
  FoodRiderHome? data;
  String error = '';
  bool busy = false;
  DateTime? lastPingAt;
  int? lastBattery;
  String lastLocationError = '';

  StreamSubscription<Map<String, dynamic>>? _events;
  Timer? _pollTimer, _pingTimer;
  Duration? _activePingInterval;
  bool _loading = false, _again = false, _foreground = true, _disposed = false;
  String _alertedOfferId = '';

  bool get isOnline => data?.rider.online == true;
  bool get hasActiveTask => data?.task != null;

  void start() {
    _events ??= _store.foodEvents.listen((ev) {
      if (ev['type'] == 'food') unawaited(load());
    });
    unawaited(load());
  }

  void setForeground(bool value) {
    if (_foreground == value || _disposed) return;
    _foreground = value;
    _syncTimers();
    if (_foreground) {
      unawaited(load());
      if (isOnline || hasActiveTask) unawaited(pingLocation());
    }
  }

  Future<void> load() async {
    if (_disposed) return;
    if (_loading) {
      _again = true;
      return;
    }
    _loading = true;
    try {
      final home = await _api.home();
      if (_disposed) return;
      final offerId = home.offer?.id ?? '';
      if (offerId.isNotEmpty && offerId != _alertedOfferId) {
        _alertedOfferId = offerId;
        onNewOffer?.call();
      } else if (offerId.isEmpty) {
        _alertedOfferId = '';
      }
      data = home;
      access = RiderAccess.ready;
      error = '';
      _syncTimers();
      _emit();
    } on ApiException catch (e) {
      if (_disposed) return;
      if (e.code == 'not_rider') {
        access = RiderAccess.notRider;
        data = null;
        error = '';
        _stopTimers();
      } else if (e.code == 'rider_suspended') {
        access = RiderAccess.suspended;
        data = null;
        error = e.message;
        _stopTimers();
      } else if (data == null) {
        access = RiderAccess.error;
        error = e.message;
      }
      _emit();
    } finally {
      _loading = false;
      if (_again && !_disposed) {
        _again = false;
        unawaited(load());
      }
    }
  }

  /// Returns an error message when the call failed, or null on success.
  Future<String?> setOnline(bool online) async {
    if (busy || _disposed) return null;
    busy = true;
    _emit();
    try {
      if (online) {
        final fix = await _api.locate();
        if (!validGeoPoint(fix.lat, fix.lng)) {
          return 'Could not read your location. Please turn on GPS and try again.';
        }
        final battery = await _api.batteryLevel();
        if (battery == null) {
          return 'Could not read your phone battery level. Please use the Android app and try again.';
        }
        if (battery < 15) {
          return 'Charge your phone above 15% to go online.';
        }
        await _api.setOnline(online: true, lat: fix.lat, lng: fix.lng, battery: battery);
        lastBattery = battery;
        lastPingAt = DateTime.now();
        lastLocationError = '';
      } else {
        await _api.setOnline(online: false);
      }
      await load();
      return null;
    } on GpsException catch (e) {
      return e.message;
    } on ApiException catch (e) {
      return e.message;
    } finally {
      busy = false;
      _emit();
    }
  }

  Future<String?> pingLocation() async {
    if (_disposed || (!isOnline && !hasActiveTask)) return null;
    try {
      final fix = await _api.locate();
      if (!validGeoPoint(fix.lat, fix.lng)) return 'GPS unavailable';
      final battery = await _api.batteryLevel();
      await _api.sendLocation(lat: fix.lat, lng: fix.lng, battery: battery);
      if (_disposed) return null;
      lastPingAt = DateTime.now();
      if (battery != null) lastBattery = battery;
      lastLocationError = '';
      _emit();
      return null;
    } on GpsException catch (e) {
      lastLocationError = e.message;
      _emit();
      return e.message;
    } on ApiException catch (e) {
      if (e.code == 'offline') {
        unawaited(load());
      } else {
        lastLocationError = e.message;
        _emit();
      }
      return e.message;
    }
  }

  Future<String?> setBreak(int minutes) async {
    if (busy || _disposed) return null;
    busy = true;
    _emit();
    try {
      await _api.setBreak(minutes);
      await load();
      return null;
    } on ApiException catch (e) {
      return e.message;
    } finally {
      busy = false;
      _emit();
    }
  }

  Future<String?> answerOffer(String offerId, String action) async {
    if (busy || _disposed) return null;
    busy = true;
    _emit();
    try {
      await _api.answerOffer(offerId, action);
      _alertedOfferId = '';
      await load();
      return null;
    } on ApiException catch (e) {
      unawaited(load());
      return e.message;
    } finally {
      busy = false;
      _emit();
    }
  }

  Future<String?> taskAction(
    String taskId,
    String action, {
    String otp = '',
    String photoId = '',
    String note = '',
  }) async {
    if (busy || _disposed) return null;
    busy = true;
    _emit();
    try {
      await _api.taskAction(taskId, action, otp: otp, photoId: photoId, note: note);
      await load();
      return null;
    } on ApiException catch (e) {
      if (e.code == 'wrong_step') unawaited(load());
      return e.message;
    } finally {
      busy = false;
      _emit();
    }
  }

  void _syncTimers() {
    if (!_foreground || _disposed || access != RiderAccess.ready || (!isOnline && !hasActiveTask)) {
      _stopTimers();
      return;
    }
    _pollTimer ??= Timer.periodic(pollEvery, (_) => unawaited(load()));
    final wantPing = hasActiveTask ? activePingEvery : waitingPingEvery;
    if (_pingTimer == null || _activePingInterval != wantPing) {
      _pingTimer?.cancel();
      _activePingInterval = wantPing;
      _pingTimer = Timer.periodic(wantPing, (_) => unawaited(pingLocation()));
    }
  }

  void _stopTimers() {
    _pollTimer?.cancel();
    _pollTimer = null;
    _pingTimer?.cancel();
    _pingTimer = null;
    _activePingInterval = null;
  }

  void _emit() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _stopTimers();
    unawaited(_events?.cancel());
    _events = null;
    super.dispose();
  }
}
