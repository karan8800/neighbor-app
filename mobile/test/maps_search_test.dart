import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/prefs.dart';
import 'package:neighbor/features/maps/place_search.dart';
import 'package:neighbor/ui/theme.dart';

const mall = Place(
  name: 'Old mall result',
  sub: 'Faridabad',
  label: 'Mall',
  lat: 28.4,
  lng: 77.3,
);

void main() {
  testWidgets(
    'recent places keep separate branches and exclude invalid stored points',
    (tester) async {
      Prefs.instance.set('recentPlaces', [
        {'n': 'Broken', 'lat': 0, 'lng': 0},
      ]);
      rememberPlace(mall);
      rememberPlace(
        const Place(
          name: 'Old mall result',
          sub: 'Other branch',
          label: 'Mall',
          lat: 28.5,
          lng: 77.4,
        ),
      );
      rememberPlace(mall);
      expect(recentPlaces(), hasLength(2));
      expect(recentPlaces().first.lat, mall.lat);
      Prefs.instance.set('recentPlaces', []);
      await tester.pump(const Duration(milliseconds: 400));
    },
  );

  Future<void> render(
    WidgetTester tester,
    PlaceLookup search, {
    ValueChanged<Place>? onPick,
  }) async {
    await tester.binding.setSurfaceSize(const Size(360, 800));
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.dark),
        home: Scaffold(
          body: PlaceSearchField(
            search: search,
            showRecent: false,
            onPick: onPick ?? (_) {},
          ),
        ),
      ),
    );
  }

  testWidgets('clearing a query invalidates in-flight suggestions', (
    tester,
  ) async {
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final pending = Completer<List<Place>>();
    await render(
      tester,
      (String q, {double? nearLat, double? nearLng}) => pending.future,
    );
    await tester.enterText(find.byType(TextField), 'mall');
    await tester.pump(const Duration(milliseconds: 300));
    await tester.enterText(find.byType(TextField), '');
    pending.complete([mall]);
    await tester.pump();
    expect(find.text('Old mall result'), findsNothing);
    expect(find.text('Searching places…'), findsNothing);
    expect(tester.takeException(), isNull);
    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump(const Duration(milliseconds: 200));
  });

  testWidgets(
    'new query clears selectable old results before debounce and submit',
    (tester) async {
      addTearDown(() => tester.binding.setSurfaceSize(null));
      var picked = 0;
      final next = Completer<List<Place>>();
      await render(
        tester,
        (String q, {double? nearLat, double? nearLng}) async =>
            q == 'mall' ? [mall] : next.future,
        onPick: (_) => picked++,
      );
      await tester.enterText(find.byType(TextField), 'mall');
      await tester.pump(const Duration(milliseconds: 300));
      expect(find.text('Old mall result'), findsOneWidget);
      await tester.enterText(find.byType(TextField), 'station');
      await tester.pump();
      expect(find.text('Old mall result'), findsNothing);
      await tester.testTextInput.receiveAction(TextInputAction.search);
      expect(picked, 0);
      await tester.pump(const Duration(milliseconds: 300));
      await tester.pumpWidget(const SizedBox.shrink());
      next.complete([mall]);
      await tester.pump(const Duration(milliseconds: 200));
      expect(tester.takeException(), isNull);
    },
  );
}
