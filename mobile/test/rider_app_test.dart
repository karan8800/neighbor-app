import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/core/store.dart';
import 'package:neighbor/rider_app.dart';

void main() {
  tearDown(() {
    Api.instance.token = null;
    AppStore.instance.phase = AppPhase.starting;
    AppStore.instance.online = true;
  });

  testWidgets('RiderApp shows branded RIDER splash offline with Retry and Log out', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    Api.instance.token = 'test-token';
    final s = AppStore.instance
      ..phase = AppPhase.starting
      ..online = false;

    await tester.pumpWidget(RiderApp(store: s));
    await tester.pump();

    expect(find.text('NeighborDoor'), findsOneWidget);
    expect(find.text('RIDER'), findsOneWidget);
    expect(find.text('Retry'), findsOneWidget);
    expect(find.text('Log out'), findsOneWidget);
    expect(find.text('Offering'), findsNothing);
    expect(tester.takeException(), isNull);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('RiderApp shows standalone home when live and logged in', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final s = AppStore.instance
      ..phase = AppPhase.live
      ..online = true;

    await tester.pumpWidget(
      RiderApp(
        store: s,
        home: const Scaffold(body: Center(child: Text('Rider home stub'))),
      ),
    );
    await tester.pump();

    expect(find.text('Rider home stub'), findsOneWidget);
    expect(find.text('Offering'), findsNothing);
    expect(tester.takeException(), isNull);
    await tester.pumpWidget(const SizedBox());
  });
}
