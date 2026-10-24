import 'dart:async';

import 'package:flutter/foundation.dart';

import '../../core/api.dart';

enum PushStatus {
  starting,
  unavailable,
  unavailableServer,
  blocked,
  off,
  on,
  retrying,
  stopping,
}

/// A small test seam around Firebase and the authenticated device endpoints.
abstract interface class PushRegistrationClient {
  Future<bool> serverReady(String session);
  Future<bool> requestPermission();
  Future<String?> token();
  Future<bool> register(String session, String token);
  Future<void> unregister(String session);
  Future<void> deleteToken();
}

/// Serializes registration and revocation. Only a current, acknowledged session is "On".
/// Retries have a real timer; they do not depend on another feed update arriving.
class PushRegistration {
  PushRegistration(this.client, {this.retryDelay = const Duration(minutes: 2)});

  final PushRegistrationClient client;
  final Duration retryDelay;
  final status = ValueNotifier<PushStatus>(PushStatus.off);
  String? _session, _registeredSession, _cleanupSession;
  bool _wanted = true, _running = false, _dirty = false, _disposed = false;
  bool _needsLocalCleanup = false;
  int _generation = 0;
  Timer? _retry;

  void synchronize(String? session, bool wanted, {bool force = false}) {
    if (_disposed) return;
    final changed = session != _session || wanted != _wanted;
    if (!changed && !force) return;
    if (session != _session && _session != null) {
      _cleanupSession = _session;
      _needsLocalCleanup = true;
    }
    if (!wanted && (changed || force)) {
      _cleanupSession ??= session;
      _needsLocalCleanup = true;
    }
    _session = session;
    _wanted = wanted;
    _registeredSession = null;
    _generation++;
    _retry?.cancel();
    _retry = null;
    _dirty = true;
    if (!wanted || session == null) {
      status.value = _needsLocalCleanup ? PushStatus.stopping : PushStatus.off;
    } else {
      status.value = PushStatus.starting;
    }
    unawaited(_run());
  }

  bool _current(int generation) => !_disposed && generation == _generation;

  Future<void> _run() async {
    if (_running || _disposed) return;
    _running = true;
    try {
      while (_dirty && !_disposed) {
        _dirty = false;
        final generation = _generation;
        final session = _session;
        try {
          if (_needsLocalCleanup) {
            final oldSession = _cleanupSession;
            Object? failure;
            if (oldSession != null) {
              try {
                await client.unregister(oldSession);
              } on ApiException catch (e) {
                // The API refuses obsolete credentials after a login change. That server
                // cleanup is no longer actionable; Firebase deletion below is still required.
                if (!e.isAuthLost && e.code != 'session_changed') failure = e;
              } on Object catch (e) {
                failure = e;
              }
            }
            try {
              await client.deleteToken();
            } on Object catch (e) {
              failure ??= e;
            }
            if (!_current(generation)) continue;
            if (failure != null) throw failure;
            _needsLocalCleanup = false;
            _cleanupSession = null;
          }
          if (!_current(generation)) continue;
          if (!_wanted || session == null) {
            status.value = PushStatus.off;
            continue;
          }
          if (_registeredSession == session) continue;
          if (!await client.serverReady(session)) {
            if (_current(generation)) _later(PushStatus.unavailableServer);
            continue;
          }
          if (!_current(generation)) continue;
          if (!await client.requestPermission()) {
            if (_current(generation)) status.value = PushStatus.blocked;
            continue;
          }
          if (!_current(generation)) continue;
          final token = await client.token();
          if (!_current(generation)) continue;
          if (token == null || token.isEmpty) {
            _later(PushStatus.retrying);
            continue;
          }
          final registered = await client.register(session, token);
          if (!_current(generation)) {
            // This request may have reached the server just as the person switched off/logged out.
            _cleanupSession ??= session;
            _needsLocalCleanup = true;
            continue;
          }
          if (!registered) {
            _later(PushStatus.retrying);
            continue;
          }
          _registeredSession = session;
          status.value = PushStatus.on;
        } on ApiException catch (e) {
          if (_current(generation)) {
            if (e.isAuthLost) {
              status.value = PushStatus.off;
            } else {
              _later(
                !_wanted || session == null
                    ? PushStatus.stopping
                    : e.code == 'push_unavailable'
                    ? PushStatus.unavailableServer
                    : PushStatus.retrying,
              );
            }
          }
        } on Object {
          if (_current(generation)) {
            _later(
              !_wanted || session == null
                  ? PushStatus.stopping
                  : PushStatus.retrying,
            );
          }
        }
      }
    } finally {
      _running = false;
    }
  }

  void _later(PushStatus state) {
    status.value = state;
    _retry?.cancel();
    _retry = Timer(retryDelay, () {
      _retry = null;
      if (_disposed) return;
      _dirty = true;
      unawaited(_run());
    });
  }

  void dispose() {
    _disposed = true;
    _retry?.cancel();
    status.dispose();
  }
}
