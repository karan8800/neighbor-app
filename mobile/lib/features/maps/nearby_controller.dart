import 'dart:async';

import 'package:flutter/widgets.dart';

import '../../core/api.dart';
import '../../core/geo.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import 'nearby_location.dart';

abstract interface class NearbyClient {
  Future<bool> allowed({bool request = false});
  Future<NearbyFix> sample();
  Stream<NearbyFix> watch();
  Future<String?> area(NearbyFix fix);
  Future<Me> save(String session, Map<String, Object?> body);
  Future<Me> reload(String session);
  bool apply(String session, Me me);
}

/// One foreground watcher and one mutation at a time. Every async operation belongs
/// to its original login, area revision and user intent.
class NearbyController {
  NearbyController(
    this.client, {
    DateTime Function()? clock,
    this.retryDelay = const Duration(minutes: 2),
  }) : _clock = clock ?? DateTime.now;
  final NearbyClient client;
  final DateTime Function() _clock;
  final Duration retryDelay;
  final status = ValueNotifier<String>('Using saved area');
  String? _session;
  Me _me = Me();
  bool _foreground = false, _disposed = false, _busy = false;
  bool _sampling = false, _sampleAgain = false, _choosing = false;
  int _epoch = 0, _watchGeneration = 0;
  Timer? _retry;
  StreamSubscription<NearbyFix>? _watch;
  NearbyFix? _pending, _acknowledged;
  DateTime? _acknowledgedAt, _lastAttempt;
  Future<void> _tail = Future<void>.value();

  bool get _eligible =>
      !_disposed &&
      _foreground &&
      !_choosing &&
      _session != null &&
      _me.hasSavedLocation &&
      _me.nearby.context.isNotEmpty &&
      _me.nearby.mode == 'auto';

  void synchronize(String? session, Me me, {required bool foreground}) {
    if (_disposed) return;
    final identity =
        session != _session || me.nearby.context != _me.nearby.context;
    final locationChanged =
        identity ||
        me.nearby.mode != _me.nearby.mode ||
        me.nearby.revision != _me.nearby.revision;
    final changed =
        identity ||
        foreground != _foreground ||
        me.nearby.mode != _me.nearby.mode ||
        me.nearby.revision != _me.nearby.revision ||
        me.hasSavedLocation != _me.hasSavedLocation;
    _session = session;
    _me = me;
    _foreground = foreground;
    if (!changed) {
      if (_me.nearby.mode == 'auto' &&
          status.value == 'Using current location' &&
          (_me.nearby.source != 'gps' || !_me.nearby.usableAt(_clock()))) {
        _setStatus('Using saved area');
      }
      return;
    }
    _epoch++;
    _stop();
    _choosing = false;
    if (identity) {
      _lastAttempt = null;
    }
    if (locationChanged) {
      _acknowledged = null;
      _acknowledgedAt = null;
    }
    _setStatus(
      _me.nearby.mode == 'manual' && _me.nearby.source == 'manual'
          ? 'Using selected area'
          : _me.nearby.source == 'gps' && _me.nearby.usableAt(_clock())
          ? 'Waiting for location'
          : 'Using saved area',
    );
    if (_eligible) _start();
  }

  void _setStatus(String text) {
    if (!_disposed) status.value = text;
  }

  bool _current(int epoch, String session, NearbyArea target) =>
      !_disposed &&
      epoch == _epoch &&
      _session == session &&
      target.context == _me.nearby.context &&
      target.revision == _me.nearby.revision;

  void _stop() {
    _watchGeneration++;
    _retry?.cancel();
    _retry = null;
    unawaited(_watch?.cancel());
    _watch = null;
    _pending = null;
  }

  void _start() {
    if (!_eligible) return;
    _retry ??= Timer.periodic(retryDelay, (_) => unawaited(_sample()));
    unawaited(_sample());
  }

  Future<void> _sample() async {
    if (!_eligible) return;
    if (_sampling) {
      _sampleAgain = true;
      return;
    }
    _sampling = true;
    final epoch = _epoch, session = _session!, target = _me.nearby;
    try {
      final allowed = await client.allowed();
      if (!_current(epoch, session, target) || !_eligible) return;
      if (!allowed) {
        unawaited(_watch?.cancel());
        _watch = null;
        if (_me.nearby.source == 'gps' && _me.nearby.usableAt(_clock())) {
          _setStatus('Waiting for location');
          await _clearToSaved(epoch, session, target);
        } else {
          _setStatus('Using saved area');
        }
        return;
      }
      if (_watch == null) {
        final watchGeneration = _watchGeneration;
        _watch = client.watch().listen(
          (fix) {
            if (watchGeneration == _watchGeneration && _eligible) _receive(fix);
          },
          onError: (Object _) {
            if (watchGeneration != _watchGeneration) return;
            unawaited(_watch?.cancel());
            _watch = null;
            _setStatus('Waiting for location');
          },
          onDone: () {
            if (watchGeneration == _watchGeneration) _watch = null;
          },
        );
      }
      if (_me.nearby.source != 'gps') _setStatus('Waiting for location');
      final fix = await client.sample();
      if (_current(epoch, session, target) && _eligible) _receive(fix);
    } on Object {
      if (_current(epoch, session, target)) _setStatus('Waiting for location');
    } finally {
      _sampling = false;
      if (_sampleAgain) {
        _sampleAgain = false;
        if (_eligible) unawaited(_sample());
      }
    }
  }

  void _receive(NearbyFix fix) {
    if (!fix.validAt(_clock()) || !_eligible) return;
    _pending = fix;
    unawaited(_sendPending());
  }

  Future<T> _serialize<T>(Future<T> Function() job) {
    final result = _tail.then((_) => job());
    _tail = result.then<void>((_) {}, onError: (Object _, StackTrace _) {});
    return result;
  }

  Future<void> _clearToSaved(int epoch, String session, NearbyArea target) =>
      _serialize(() async {
        if (!_current(epoch, session, target) || !_eligible) return;
        if (_lastAttempt != null &&
            _clock().difference(_lastAttempt!) < const Duration(seconds: 60)) {
          return;
        }
        _lastAttempt = _clock();
        try {
          final result = await client.save(session, {
            'context': target.context,
            'revision': target.revision,
            'mode': 'auto',
          });
          if (_current(epoch, session, target) &&
              _eligible &&
              _adopt(session, result)) {
            _acknowledged = null;
            _acknowledgedAt = null;
            _setStatus('Using saved area');
          }
        } on ApiException catch (e) {
          if (_current(epoch, session, target) &&
              e.code == 'location_changed') {
            await _reconcile(epoch, session, target);
          }
        }
      });

  bool _adopt(String session, Me me) {
    if (_session != session || me.id != _me.id) return false;
    // Update before notifying the store, so our own ACK does not restart GPS.
    final previous = _me;
    _me = me;
    if (client.apply(session, me)) return true;
    _me = previous;
    return false;
  }

  Future<void> _sendPending() async {
    if (_busy || !_eligible) return;
    _busy = true;
    try {
      while (_pending != null && _eligible) {
        final fix = _pending!;
        _pending = null;
        final now = _clock();
        if (_lastAttempt != null &&
            now.difference(_lastAttempt!) < const Duration(seconds: 60)) {
          continue;
        }
        if (!nearbyNeedsUpdate(fix, _acknowledged, _acknowledgedAt, now)) {
          if (_me.nearby.source == 'gps' && _me.nearby.usableAt(now)) {
            _setStatus('Using current location');
          }
          continue;
        }
        final epoch = _epoch, session = _session!, target = _me.nearby;
        String? area;
        try {
          area = await client.area(fix);
        } on Object {
          // Coordinates are still useful when the address provider is down.
        }
        if (!_current(epoch, session, target) ||
            !_eligible ||
            !fix.validAt(_clock())) {
          continue;
        }
        await _serialize(() async {
          if (!_current(epoch, session, target) ||
              !_eligible ||
              !fix.validAt(_clock())) {
            return;
          }
          _lastAttempt = _clock();
          try {
            final result = await client.save(session, {
              'context': target.context,
              'revision': target.revision,
              'mode': 'auto',
              'lat': fix.lat,
              'lng': fix.lng,
              'area': area == null || area.trim().isEmpty
                  ? 'Current area'
                  : area,
              'observedAt': fix.observedAt.millisecondsSinceEpoch,
              'accuracyMeters': fix.accuracy,
            });
            if (!_current(epoch, session, target) || !_eligible) return;
            if (_adopt(session, result)) {
              _acknowledged = fix;
              _acknowledgedAt = _clock();
              _setStatus('Using current location');
            }
          } on ApiException catch (e) {
            if (!_current(epoch, session, target) || !_eligible) return;
            _setStatus('Waiting for location');
            if (e.code == 'location_changed') {
              await _reconcile(epoch, session, target);
            }
          } on Object {
            if (_current(epoch, session, target)) {
              _setStatus('Waiting for location');
            }
          }
        });
      }
    } finally {
      _busy = false;
    }
  }

  Future<void> _reconcile(int epoch, String session, NearbyArea target) async {
    try {
      final latest = await client.reload(session);
      if (!_current(epoch, session, target)) return;
      _epoch++;
      _stop();
      if (_adopt(session, latest) && _eligible) _start();
    } on Object {
      // The bounded timer will obtain a new fix; never replay old coordinates.
    }
  }

  /// A deliberate choice supersedes GPS work immediately, even during geocoding.
  Future<void> choose({
    double? lat,
    double? lng,
    String? area,
    bool automatic = false,
  }) async {
    final session = _session;
    if (_disposed ||
        !_foreground ||
        session == null ||
        _me.nearby.context.isEmpty) {
      return;
    }
    final epoch = ++_epoch;
    _choosing = true;
    _stop();
    try {
      await _serialize(() async {
        if (_disposed ||
            epoch != _epoch ||
            session != _session ||
            !_foreground) {
          return;
        }
        // A preceding, already-sent GPS mutation can have committed. Refetch on
        // conflict, then retry this explicit choice once (never an old GPS fix).
        for (var attempt = 0; attempt < 2; attempt++) {
          final target = _me.nearby;
          try {
            final result = await client.save(session, {
              'context': target.context,
              'revision': target.revision,
              'mode': automatic ? 'auto' : 'manual',
              if (!automatic && lat != null && lng != null) ...{
                'lat': lat,
                'lng': lng,
                'area': area ?? 'Selected area',
              },
            });
            if (_current(epoch, session, target) && _foreground) {
              if (!_adopt(session, result)) return;
              _acknowledged = null;
              _acknowledgedAt = null;
              _setStatus(
                automatic
                    ? 'Waiting for location'
                    : lat == null
                    ? 'Using saved area'
                    : 'Using selected area',
              );
            }
            return;
          } on ApiException catch (e) {
            if (!_current(epoch, session, target) || !_foreground) return;
            if (e.code != 'location_changed' || attempt != 0) rethrow;
            final latest = await client.reload(session);
            if (!_current(epoch, session, target) || !_foreground) return;
            if (!_adopt(session, latest)) return;
          }
        }
      });
    } finally {
      if (epoch == _epoch && !_disposed) {
        _choosing = false;
        if (_eligible) _start();
      }
    }
  }

  Future<void> useCurrentLocation() async {
    if (_me.nearby.mode != 'auto') {
      await choose(automatic: true);
    }
    final session = _session;
    if (_disposed ||
        session == null ||
        !_foreground ||
        _me.nearby.mode != 'auto') {
      return;
    }
    final context = _me.nearby.context;
    final allowed = await client.allowed(request: true);
    if (_disposed ||
        session != _session ||
        context != _me.nearby.context ||
        _me.nearby.mode != 'auto') {
      return;
    }
    if (!allowed) {
      _setStatus(
        _me.nearby.source == 'gps'
            ? 'Waiting for location'
            : 'Using saved area',
      );
      throw GpsException(
        'Allow Location while using NeighborDoor, or choose an area below.',
      );
    }
    if (_eligible) {
      // A deliberate refresh may bypass the automatic cadence, while the server
      // keeps the last acknowledged point until a fresh sample succeeds.
      _lastAttempt = null;
      _acknowledged = null;
      _acknowledgedAt = null;
      _start();
    }
  }

  void dispose() {
    _disposed = true;
    _epoch++;
    _stop();
    status.dispose();
  }
}

class _NearbyClient implements NearbyClient {
  final _gps = ForegroundLocation();
  @override
  Future<bool> allowed({bool request = false}) =>
      _gps.allowed(request: request);
  @override
  Future<NearbyFix> sample() => _gps.sample();
  @override
  Stream<NearbyFix> watch() => _gps.watch();
  @override
  Future<String?> area(NearbyFix fix) async =>
      (await Geo.reverse(fix.lat, fix.lng))?.areaLabel;
  @override
  Future<Me> save(String session, Map<String, Object?> body) async =>
      Me.parse(await Api.instance.putForSession(session, '/me/nearby', body));
  @override
  Future<Me> reload(String session) async =>
      Me.parse(await Api.instance.getForSession(session, '/me'));
  @override
  bool apply(String session, Me me) =>
      AppStore.instance.applyNearbyMe(session, me);
}

class NearbyService with WidgetsBindingObserver {
  NearbyService._();
  static final instance = NearbyService._();
  final controller = NearbyController(_NearbyClient());
  bool _started = false, _foreground = true;

  void start() {
    if (_started) return;
    _started = true;
    final state = WidgetsBinding.instance.lifecycleState;
    _foreground = state == null || state == AppLifecycleState.resumed;
    WidgetsBinding.instance.addObserver(this);
    AppStore.instance.addListener(_sync);
    _sync();
  }

  void _sync() {
    final store = AppStore.instance;
    controller.synchronize(
      store.nearbyEnabled ? Api.instance.token : null,
      store.me,
      foreground: _foreground,
    );
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    _foreground = state == AppLifecycleState.resumed;
    _sync();
  }
}
