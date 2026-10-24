import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/features/notify/push_registration.dart';

class _Client implements PushRegistrationClient {
  bool ready = true, allowed = true, acknowledged = true;
  bool failRegistration = false, failRemoval = false, failTokenDeletion = false;
  String? deviceToken = 'device-token';
  int permissions = 0, deletions = 0;
  final registrations = <String>[];
  final removals = <String>[];
  Completer<bool>? registrationGate;

  @override
  Future<bool> serverReady(String session) async => ready;
  @override
  Future<bool> requestPermission() async {
    permissions++;
    return allowed;
  }

  @override
  Future<String?> token() async => deviceToken;
  @override
  Future<bool> register(String session, String token) async {
    registrations.add('$session:$token');
    final gate = registrationGate;
    if (gate != null) return gate.future;
    if (failRegistration) throw ApiException('unavailable', 'Offline');
    return acknowledged;
  }

  @override
  Future<void> unregister(String session) async {
    removals.add(session);
    if (failRemoval) throw ApiException('unavailable', 'Offline');
  }

  @override
  Future<void> deleteToken() async {
    deletions++;
    if (failTokenDeletion) throw StateError('Offline');
  }
}

/// Matches Api.deleteForSession: an obsolete token is rejected locally before any request.
class _SessionGuardClient extends _Client {
  String? currentSession;
  final cleanupAttempts = <String>[];

  @override
  Future<void> unregister(String session) async {
    cleanupAttempts.add(session);
    if (session != currentSession) {
      throw ApiException('session_changed', 'Your login changed. Please try again.');
    }
    await super.unregister(session);
  }
}

void main() {
  testWidgets('logout and relogin recover after obsolete session cleanup', (
    tester,
  ) async {
    final client = _SessionGuardClient()..currentSession = 'session-A';
    final registration = PushRegistration(client);
    addTearDown(registration.dispose);
    registration.synchronize('session-A', true);
    await tester.pump();
    expect(registration.status.value, PushStatus.on);

    client.currentSession = null;
    registration.synchronize(null, true);
    await tester.pump();
    expect(registration.status.value, PushStatus.off);
    expect(client.cleanupAttempts, ['session-A']);
    expect(client.removals, isEmpty);
    expect(client.deletions, 1);

    client.currentSession = 'session-B';
    registration.synchronize('session-B', true);
    await tester.pump();
    expect(registration.status.value, PushStatus.on);
    expect(client.registrations, [
      'session-A:device-token',
      'session-B:device-token',
    ]);
    await tester.pump(const Duration(minutes: 2));
    expect(client.cleanupAttempts, ['session-A']);
    expect(client.registrations, hasLength(2));
  });

  testWidgets('direct account switch tolerates guarded cleanup of late success', (
    tester,
  ) async {
    final gate = Completer<bool>();
    final client = _SessionGuardClient()
      ..currentSession = 'session-A'
      ..registrationGate = gate;
    final registration = PushRegistration(client);
    addTearDown(registration.dispose);
    registration.synchronize('session-A', true);
    await tester.pump();
    expect(client.registrations, ['session-A:device-token']);

    client.currentSession = 'session-B';
    registration.synchronize('session-B', true);
    client.registrationGate = null;
    gate.complete(true);
    await tester.pump();
    expect(registration.status.value, PushStatus.on);
    expect(client.cleanupAttempts, ['session-A']);
    expect(client.removals, isEmpty);
    expect(client.deletions, 1);
    expect(client.registrations.last, 'session-B:device-token');
  });

  testWidgets('obsolete server cleanup still waits for Firebase deletion retry', (
    tester,
  ) async {
    final client = _SessionGuardClient()..currentSession = 'session-A';
    final registration = PushRegistration(client);
    addTearDown(registration.dispose);
    registration.synchronize('session-A', true);
    await tester.pump();

    client.currentSession = null;
    client.failTokenDeletion = true;
    registration.synchronize(null, true);
    await tester.pump();
    expect(registration.status.value, PushStatus.stopping);
    expect(client.deletions, 1);

    client.currentSession = 'session-B';
    registration.synchronize('session-B', true);
    await tester.pump();
    expect(registration.status.value, PushStatus.retrying);
    expect(client.registrations, ['session-A:device-token']);
    expect(client.deletions, 2);

    client.failTokenDeletion = false;
    await tester.pump(const Duration(minutes: 2));
    expect(registration.status.value, PushStatus.on);
    expect(client.deletions, 3);
    expect(client.cleanupAttempts, ['session-A', 'session-A', 'session-A']);
    expect(client.removals, isEmpty);
    expect(client.registrations.last, 'session-B:device-token');
  });

  testWidgets('server configuration must be ready before permission and On', (
    tester,
  ) async {
    final client = _Client()..ready = false;
    final registration = PushRegistration(client);
    addTearDown(registration.dispose);
    registration.synchronize('session-A', true);
    await tester.pump();
    expect(registration.status.value, PushStatus.unavailableServer);
    expect(client.permissions, 0);
    expect(client.registrations, isEmpty);
    client.ready = true;
    await tester.pump(const Duration(minutes: 2));
    expect(registration.status.value, PushStatus.on);
    expect(client.registrations, ['session-A:device-token']);
  });

  testWidgets('network failure retries on a timer without any feed event', (
    tester,
  ) async {
    final client = _Client()..failRegistration = true;
    final registration = PushRegistration(client);
    addTearDown(registration.dispose);
    registration.synchronize('session-A', true);
    await tester.pump();
    expect(registration.status.value, PushStatus.retrying);
    await tester.pump(const Duration(seconds: 119));
    expect(client.registrations, hasLength(1));
    client.failRegistration = false;
    await tester.pump(const Duration(seconds: 1));
    expect(registration.status.value, PushStatus.on);
    expect(client.registrations, hasLength(2));
  });

  testWidgets(
    'null Firebase token and missing server acknowledgement are retryable',
    (tester) async {
      final client = _Client()..deviceToken = null;
      final registration = PushRegistration(client);
      addTearDown(registration.dispose);
      registration.synchronize('session-A', true);
      await tester.pump();
      expect(registration.status.value, PushStatus.retrying);
      expect(client.registrations, isEmpty);
      client.deviceToken = 'ready-token';
      client.acknowledged = false;
      await tester.pump(const Duration(minutes: 2));
      expect(registration.status.value, PushStatus.retrying);
      client.acknowledged = true;
      await tester.pump(const Duration(minutes: 2));
      expect(registration.status.value, PushStatus.on);
    },
  );

  testWidgets(
    'switching off during registration revokes the late server success',
    (tester) async {
      final gate = Completer<bool>();
      final client = _Client()..registrationGate = gate;
      final registration = PushRegistration(client);
      addTearDown(registration.dispose);
      registration.synchronize('session-A', true);
      await tester.pump();
      expect(client.registrations, hasLength(1));
      registration.synchronize('session-A', false);
      expect(registration.status.value, PushStatus.stopping);
      gate.complete(true);
      await tester.pump();
      expect(registration.status.value, PushStatus.off);
      expect(client.removals, ['session-A']);
      expect(client.deletions, 1);
      await tester.pump(const Duration(minutes: 3));
      expect(client.registrations, hasLength(1));
    },
  );

  testWidgets(
    'account switch cleans old registration before enabling the new session',
    (tester) async {
      final gate = Completer<bool>();
      final client = _Client()..registrationGate = gate;
      final registration = PushRegistration(client);
      addTearDown(registration.dispose);
      registration.synchronize('session-A', true);
      await tester.pump();
      registration.synchronize('session-B', true);
      client.registrationGate = null;
      gate.complete(true);
      await tester.pump();
      expect(registration.status.value, PushStatus.on);
      expect(client.removals, ['session-A']);
      expect(client.registrations, [
        'session-A:device-token',
        'session-B:device-token',
      ]);
      expect(client.deletions, 1);
    },
  );

  testWidgets('logout does not leave On and cancels pending retries', (
    tester,
  ) async {
    final client = _Client()..failRegistration = true;
    final registration = PushRegistration(client);
    addTearDown(registration.dispose);
    registration.synchronize('session-A', true);
    await tester.pump();
    registration.synchronize(null, true);
    await tester.pump();
    expect(registration.status.value, PushStatus.off);
    await tester.pump(const Duration(minutes: 3));
    expect(client.registrations, hasLength(1));
    expect(client.removals, ['session-A']);
  });

  testWidgets('failed unsubscribe stays Turning off until cleanup succeeds', (
    tester,
  ) async {
    final client = _Client();
    final registration = PushRegistration(client);
    addTearDown(registration.dispose);
    registration.synchronize('session-A', true);
    await tester.pump();
    client.failRemoval = true;
    client.failTokenDeletion = true;
    registration.synchronize('session-A', false);
    await tester.pump();
    expect(registration.status.value, PushStatus.stopping);
    expect(
      client.deletions,
      1,
    ); // Firebase revocation is still tried after the API fails.
    client.failRemoval = false;
    client.failTokenDeletion = false;
    await tester.pump(const Duration(minutes: 2));
    expect(registration.status.value, PushStatus.off);
    expect(client.registrations, hasLength(1));
  });

  testWidgets('returning from OS Settings rechecks blocked permission', (
    tester,
  ) async {
    final client = _Client()..allowed = false;
    final registration = PushRegistration(client);
    addTearDown(registration.dispose);
    registration.synchronize('session-A', true);
    await tester.pump();
    expect(registration.status.value, PushStatus.blocked);
    client.allowed = true;
    registration.synchronize('session-A', true, force: true);
    await tester.pump();
    expect(registration.status.value, PushStatus.on);
  });

  testWidgets(
    'token refresh waits for the current registration before retrying',
    (tester) async {
      final gate = Completer<bool>();
      final client = _Client()..registrationGate = gate;
      final registration = PushRegistration(client);
      addTearDown(registration.dispose);
      registration.synchronize('session-A', true);
      await tester.pump();
      client.deviceToken = 'refreshed-token';
      registration.synchronize('session-A', true, force: true);
      await tester.pump();
      expect(client.registrations, hasLength(1));
      client.registrationGate = null;
      gate.complete(true);
      await tester.pump();
      expect(registration.status.value, PushStatus.on);
      expect(client.registrations.last, 'session-A:refreshed-token');
    },
  );
}
