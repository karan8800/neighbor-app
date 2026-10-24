import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/features/maps/nearby_controller.dart';
import 'package:neighbor/features/maps/nearby_location.dart';

Me member({
  int revision = 0,
  String context = 'context-A',
  String mode = 'auto',
  String source = 'saved',
  double lat = 28.6,
  double lng = 77.2,
  int? updatedAt,
}) => Me(
  id: 'member',
  area: 'Saved home',
  lat: 28.6,
  lng: 77.2,
  nearby: NearbyArea(
    context: context,
    revision: revision,
    mode: mode,
    source: source,
    lat: lat,
    lng: lng,
    area: source == 'saved' ? 'Saved home' : 'Nearby',
    updatedAt: updatedAt,
  ),
);

class _Client implements NearbyClient {
  _Client(this.now) {
    stream = StreamController<NearbyFix>.broadcast(
      onCancel: () => cancellations++,
    );
  }
  DateTime now;
  Me server = member();
  late final StreamController<NearbyFix> stream;
  bool permission = true,
      failSave = false,
      failArea = false,
      failSample = false;
  int watchCount = 0, cancellations = 0, samples = 0, permissionRequests = 0;
  int reloads = 0;
  Completer<NearbyFix>? sampleGate;
  Completer<String?>? areaGate;
  Completer<Me>? saveGate;
  final writes = <Map<String, Object?>>[];
  final sessions = <String>[];
  final applied = <Me>[];
  NearbyFix fix([double lat = 28.61]) => NearbyFix(lat, 77.2, 20, now);
  @override
  Future<bool> allowed({bool request = false}) async {
    if (request) permissionRequests++;
    return permission;
  }

  @override
  Future<NearbyFix> sample() async {
    samples++;
    if (failSample) throw StateError('GPS unavailable');
    final gate = sampleGate;
    if (gate != null) return gate.future;
    return fix();
  }

  @override
  Stream<NearbyFix> watch() {
    watchCount++;
    return stream.stream;
  }

  @override
  Future<String?> area(NearbyFix fix) async {
    if (failArea) throw StateError('Provider unavailable');
    final gate = areaGate;
    if (gate != null) return gate.future;
    return 'New area';
  }

  @override
  Future<Me> save(String session, Map<String, Object?> body) async {
    writes.add(Map.of(body));
    sessions.add(session);
    if (saveGate != null) return saveGate!.future;
    if (failSave) throw ApiException('unavailable', 'Offline');
    if (body['revision'] != server.nearby.revision ||
        body['context'] != server.nearby.context) {
      throw ApiException('location_changed', 'Area changed', 409);
    }
    final gps = body.containsKey('observedAt');
    final selected = body.containsKey('lat');
    server = member(
      revision: server.nearby.revision + 1,
      context: server.nearby.context,
      mode: body['mode']! as String,
      source: gps
          ? 'gps'
          : selected
          ? 'manual'
          : 'saved',
      lat: (body['lat'] as num?)?.toDouble() ?? 28.6,
      lng: (body['lng'] as num?)?.toDouble() ?? 77.2,
      updatedAt: gps ? now.millisecondsSinceEpoch : null,
    );
    return server;
  }

  @override
  Future<Me> reload(String session) async {
    reloads++;
    return server;
  }

  @override
  bool apply(String session, Me me) {
    applied.add(me);
    return true;
  }

  Future<void> dispose() => stream.close();
}

void main() {
  late _Client client;
  late NearbyController controller;
  void nearbyTest(
    String description,
    Future<void> Function(WidgetTester) body,
  ) {
    testWidgets(description, (tester) async {
      // Construct queued futures in the same FakeAsync zone as the timer tests.
      client = _Client(DateTime.now());
      controller = NearbyController(client, clock: () => client.now);
      try {
        await body(tester);
      } finally {
        controller.dispose();
        final closing = client.dispose();
        await tester.pump();
        await closing;
      }
    });
  }

  Future<void> action(WidgetTester tester, Future<void> pending) async {
    await tester.pump();
    await pending;
  }

  void start() =>
      controller.synchronize('session-A', client.server, foreground: true);
  void advance(Duration duration) => client.now = client.now.add(duration);

  nearbyTest(
    'startup samples silently, one watch; pause cancels and resume renews',
    (tester) async {
      start();
      await tester.pump();
      expect(client.writes, hasLength(1));
      expect(client.permissionRequests, 0);
      expect(client.watchCount, 1);
      controller.synchronize('session-A', client.server, foreground: true);
      await tester.pump();
      expect(client.watchCount, 1);
      controller.synchronize('session-A', client.server, foreground: false);
      await tester.pump();
      expect(client.cancellations, 1);
      advance(const Duration(minutes: 6));
      await tester.pump(const Duration(minutes: 6));
      expect(client.samples, 1);
      controller.synchronize('session-A', client.server, foreground: true);
      await tester.pump();
      expect(client.watchCount, 2);
      expect(client.writes, hasLength(2));
    },
  );

  nearbyTest('jitter, 60 second throttle, movement and heartbeat', (
    tester,
  ) async {
    start();
    await tester.pump();
    client.stream.add(client.fix(28.62));
    await tester.pump();
    expect(client.writes, hasLength(1));
    advance(const Duration(seconds: 61));
    client.stream.add(client.fix(28.6101));
    await tester.pump();
    expect(client.writes, hasLength(1));
    client.stream.add(client.fix(28.62));
    await tester.pump();
    expect(client.writes, hasLength(2));
    advance(const Duration(minutes: 5));
    client.stream.add(client.fix(28.62));
    await tester.pump();
    expect(client.writes, hasLength(3));
  });

  nearbyTest('manual area beats GPS that finishes geocoding late', (
    tester,
  ) async {
    final gate = Completer<String?>();
    client.areaGate = gate;
    start();
    await tester.pump();
    await action(
      tester,
      controller.choose(lat: 19, lng: 72, area: 'Chosen area'),
    );
    gate.complete('Old GPS area');
    await tester.pump();
    expect(client.writes, hasLength(1));
    expect(client.writes.single['mode'], 'manual');
    expect(client.applied.single.savedLat, 28.6);
    expect(client.applied.single.lat, 19);
    expect(controller.status.value, 'Using selected area');
  });

  nearbyTest('background discards a pending GPS sample and its timer', (
    tester,
  ) async {
    final gate = Completer<NearbyFix>();
    client.sampleGate = gate;
    start();
    await tester.pump();
    controller.synchronize('session-A', client.server, foreground: false);
    gate.complete(client.fix());
    await tester.pump(const Duration(minutes: 3));
    expect(client.writes, isEmpty);
    expect(client.samples, 1);
    expect(client.cancellations, 1);
  });

  nearbyTest('logout and context change reject old geocode result', (
    tester,
  ) async {
    final gate = Completer<String?>();
    client.areaGate = gate;
    start();
    await tester.pump();
    controller.synchronize(null, Me(), foreground: true);
    client.server = member(context: 'context-B', mode: 'manual');
    controller.synchronize('session-B', client.server, foreground: true);
    gate.complete('Old result');
    await tester.pump();
    expect(client.writes, isEmpty);
    expect(client.applied, isEmpty);
  });

  nearbyTest('409 refreshes context and a later attempt takes a fresh sample', (
    tester,
  ) async {
    final stale = client.server;
    client.server = member(revision: 4);
    controller.synchronize('session-A', stale, foreground: true);
    await tester.pump();
    expect(client.reloads, 1);
    expect(client.writes, hasLength(1));
    final oldObservedAt = client.writes.single['observedAt'];
    advance(const Duration(minutes: 2));
    await tester.pump(const Duration(minutes: 2));
    expect(client.writes, hasLength(2));
    expect(client.writes.last['revision'], 4);
    expect(client.writes.last['observedAt'], isNot(oldObservedAt));
  });

  nearbyTest(
    'network failure retries with a new observation and no false current status',
    (tester) async {
      client.failSave = true;
      start();
      await tester.pump();
      expect(controller.status.value, 'Waiting for location');
      expect(client.applied, isEmpty);
      final oldObservedAt = client.writes.single['observedAt'];
      client.failSave = false;
      advance(const Duration(minutes: 2));
      await tester.pump(const Duration(minutes: 2));
      expect(client.writes, hasLength(2));
      expect(client.writes.last['observedAt'], isNot(oldObservedAt));
      expect(controller.status.value, 'Using current location');
    },
  );

  nearbyTest(
    'denied permission is silent; explicit current-location action may prompt',
    (tester) async {
      client.permission = false;
      start();
      await tester.pump();
      expect(client.writes, isEmpty);
      expect(client.samples, 0);
      expect(client.permissionRequests, 0);
      expect(controller.status.value, 'Using saved area');
      client.permission = true;
      await action(tester, controller.useCurrentLocation());
      await tester.pump();
      expect(client.permissionRequests, 1);
      expect(client.writes.last['mode'], 'auto');
    },
  );

  nearbyTest(
    'permission removed clears temporary GPS and preserves automatic preference',
    (tester) async {
      client.permission = false;
      client.server = member(
        source: 'gps',
        lat: 19,
        lng: 72,
        updatedAt: client.now.millisecondsSinceEpoch,
      );
      start();
      await tester.pump();
      expect(client.writes.single.containsKey('lat'), isFalse);
      expect(client.server.nearby.mode, 'auto');
      expect(client.server.nearby.source, 'saved');
      expect(controller.status.value, 'Using saved area');
    },
  );

  nearbyTest(
    'geocode outage still updates valid coordinates with a neutral label',
    (tester) async {
      client.failArea = true;
      start();
      await tester.pump();
      expect(client.writes.single['area'], 'Current area');
      expect(client.writes.single['lat'], 28.61);
      expect(controller.status.value, 'Using current location');
    },
  );

  nearbyTest(
    'malformed, imprecise and expired stream observations never reach API',
    (tester) async {
      client.failSample = true;
      start();
      await tester.pump();
      client.stream.add(NearbyFix(28.6, 77.2, 501, client.now));
      client.stream.add(NearbyFix(double.nan, 77.2, 20, client.now));
      client.stream.add(
        NearbyFix(
          28.6,
          77.2,
          20,
          client.now.subtract(const Duration(minutes: 3)),
        ),
      );
      await tester.pump();
      expect(client.writes, isEmpty);
    },
  );

  nearbyTest(
    'manual to auto renews GPS even inside the previous heartbeat window',
    (tester) async {
      start();
      await tester.pump();
      await action(tester, controller.choose(lat: 19, lng: 72, area: 'Travel'));
      advance(const Duration(seconds: 1));
      await action(tester, controller.useCurrentLocation());
      await tester.pump();
      expect(client.server.nearby.source, 'gps');
      expect(client.writes.last.containsKey('observedAt'), isTrue);
      expect(client.server.nearby.lat, 28.61);
    },
  );

  nearbyTest(
    'explicit refresh keeps current area on failure and bypasses automatic throttle',
    (tester) async {
      start();
      await tester.pump();
      expect(client.server.nearby.source, 'gps');
      final acknowledgedRevision = client.server.nearby.revision;
      client.failSample = true;
      await action(tester, controller.useCurrentLocation());
      await tester.pump();
      expect(client.server.nearby.revision, acknowledgedRevision);
      expect(client.server.nearby.source, 'gps');
      expect(client.writes, hasLength(1));
      client.failSample = false;
      advance(const Duration(seconds: 1));
      final sample = Completer<NearbyFix>();
      client.sampleGate = sample;
      await action(tester, controller.useCurrentLocation());
      sample.complete(client.fix(28.7));
      await tester.pump();
      expect(client.writes, hasLength(2));
      expect(
        client.writes.every((body) => body.containsKey('observedAt')),
        isTrue,
      );
      expect(client.server.nearby.lat, 28.7);
    },
  );

  nearbyTest('background ignores an already sent GPS acknowledgement', (
    tester,
  ) async {
    final gate = Completer<Me>();
    client.saveGate = gate;
    start();
    await tester.pump();
    controller.synchronize('session-A', client.server, foreground: false);
    gate.complete(
      member(
        revision: 1,
        source: 'gps',
        updatedAt: client.now.millisecondsSinceEpoch,
      ),
    );
    await tester.pump();
    expect(client.applied, isEmpty);
    expect(client.cancellations, 1);
  });

  nearbyTest(
    'manual choice serializes behind sent GPS and resolves its lost ACK',
    (tester) async {
      final gate = Completer<Me>();
      client.saveGate = gate;
      start();
      await tester.pump();
      final choose = controller.choose(lat: 19, lng: 72, area: 'Manual');
      await tester.pump();
      expect(client.writes, hasLength(1));
      client.server = member(
        revision: 1,
        source: 'gps',
        updatedAt: client.now.millisecondsSinceEpoch,
      );
      client.saveGate = null;
      gate.complete(client.server);
      await action(tester, choose);
      await tester.pump();
      expect(client.reloads, 1);
      expect(client.server.nearby.source, 'manual');
      expect(client.server.nearby.lat, 19);
      expect(client.applied.last.nearby.source, 'manual');
    },
  );
}
