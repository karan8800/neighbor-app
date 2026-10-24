import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/prefs.dart';
import 'package:neighbor/features/maps/place_search.dart';
import 'package:neighbor/ui/theme.dart';

const _privateArea = Place(
  name: 'Private nearby area',
  sub: 'Test area',
  label: 'Private nearby area',
  lat: 28.4,
  lng: 77.4,
);

void main() {
  for (final rememberSelection in [false, true]) {
    testWidgets(
      rememberSelection
          ? 'normal place selection still adds recent history'
          : 'private nearby selection does not add recent history',
      (tester) async {
        Prefs.instance.set('recentPlaces', []);
        Place? picked;
        await tester.binding.setSurfaceSize(const Size(360, 800));
        addTearDown(() => tester.binding.setSurfaceSize(null));
        await tester.pumpWidget(
          MaterialApp(
            theme: buildTheme(Brightness.dark),
            home: Scaffold(
              body: PlaceSearchField(
                showRecent: false,
                rememberSelection: rememberSelection,
                search: (query, {nearLat, nearLng}) async => [_privateArea],
                onPick: (place) => picked = place,
              ),
            ),
          ),
        );
        await tester.enterText(find.byType(TextField), 'Private');
        await tester.pump(const Duration(milliseconds: 300));
        await tester.tap(find.text('Private nearby area'));
        await tester.pump(const Duration(milliseconds: 400));
        expect(picked, _privateArea);
        expect(recentPlaces(), hasLength(rememberSelection ? 1 : 0));
        expect(tester.takeException(), isNull);
        Prefs.instance.set('recentPlaces', []);
        await tester.pumpWidget(const SizedBox.shrink());
        await tester.pump(const Duration(milliseconds: 400));
      },
    );
  }
}
