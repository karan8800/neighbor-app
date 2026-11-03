import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/geo.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/prefs.dart';
import 'package:neighbor/features/maps/place_search.dart';
import 'package:neighbor/ui/theme.dart';

void main() {
  test(
    'Ola suggestions keep their source; ids with dots or "../" are refused',
    () {
      final items = parseGeoItems({
        'items': [
          {
            'n': 'Forum South',
            't': 'Konanakunte',
            'lat': 12.88,
            'lng': 77.56,
            'src': 'ola',
          },
          {
            'n': 'Forum Mall',
            't': 'Koramangala',
            'id': 'ola-platform:5000039498427',
            'src': 'ola',
          },
          {'n': 'Sneaky', 'id': 'ola-platform:../../admin', 'src': 'ola'},
          {'n': 'Plain OSM', 'lat': 28.4, 'lng': 77.3},
        ],
      });
      expect(items.map((p) => p.name), [
        'Forum South',
        'Forum Mall',
        'Plain OSM',
      ]);
      expect(items[0].source, 'ola');
      expect(items[0].needsLookup, isFalse);
      expect(items[1].needsLookup, isTrue);
      expect(items[1].source, 'ola');
      expect(items[2].source, '');
    },
  );

  test('picking an Ola suggestion asks the server with src=ola', () async {
    Map<String, String>? asked;
    final geo = GeoClient((path, query) async {
      if (path == '/geo/place') asked = query;
      return {'lat': 12.93, 'lng': 77.61, 'label': 'Koramangala, Bengaluru'};
    });
    final p = await geo.resolve(
      const Place(
        name: 'Forum Mall',
        sub: 'Koramangala',
        label: '',
        lat: double.nan,
        lng: double.nan,
        id: 'ola-platform:5000039498427',
        source: 'ola',
      ),
    );
    expect(asked?['src'], 'ola');
    expect(asked?['id'], 'ola-platform:5000039498427');
    expect(p.lat, 12.93);
  });

  testWidgets('Ola suggestions show Ola attribution', (tester) async {
    Prefs.instance.set('recentPlaces', []);
    await tester.binding.setSurfaceSize(const Size(360, 800));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.dark),
        home: Scaffold(
          body: PlaceSearchField(
            showRecent: false,
            search: (q, {nearLat, nearLng}) async => const [
              Place(
                name: 'Forum South',
                sub: 'Konanakunte',
                label: '',
                lat: 12.88,
                lng: 77.56,
                source: 'ola',
              ),
            ],
            onPick: (_) {},
          ),
        ),
      ),
    );
    await tester.enterText(find.byType(TextField), 'forum');
    await tester.pump(const Duration(milliseconds: 350));
    expect(find.text('Ola Maps'), findsOneWidget);
    expect(find.text('Google Maps'), findsNothing);
    await tester.pump(const Duration(milliseconds: 400));
  });
}
