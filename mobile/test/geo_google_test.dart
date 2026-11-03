import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/core/geo.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/prefs.dart';
import 'package:neighbor/features/maps/place_search.dart';
import 'package:neighbor/ui/theme.dart';

const _forum = Place(
  name: 'Forum Mall',
  sub: 'Koramangala, Bengaluru',
  label: '',
  lat: double.nan,
  lng: double.nan,
  id: 'ChIJplaceForumMall01',
  distanceKm: 2.3,
  source: 'google',
);

void main() {
  test('search results mix OpenStreetMap places and Google suggestions', () {
    final items = parseGeoItems({
      'items': [
        {'n': 'Sector 15', 't': 'Faridabad', 'lat': 28.42, 'lng': 77.33},
        {
          'n': 'Forum Mall',
          't': 'Koramangala',
          'id': 'ChIJplaceForumMall01',
          'd': 2.3,
        },
        {'n': 'Bad id', 'id': 'x y'},
        {'n': '', 'id': 'ChIJplaceEmptyName01'},
        {'n': 'No point', 'lat': 0, 'lng': 0},
      ],
    });
    expect(items.map((p) => p.name), ['Sector 15', 'Forum Mall']);
    expect(items[0].needsLookup, isFalse);
    expect(items[1].needsLookup, isTrue);
    expect(items[1].distanceKm, 2.3);
  });

  test('a pick resolves its location once and starts a new session', () async {
    final calls = <String, Map<String, String>>{};
    final sessions = <String>[];
    final geo = GeoClient((path, query) async {
      calls[path] = query;
      if (query['session'] != null) sessions.add(query['session']!);
      if (path == '/geo/search') {
        return {
          'items': [
            {
              'n': 'Forum Mall',
              't': 'Koramangala',
              'id': 'ChIJplaceForumMall01',
            },
          ],
        };
      }
      return {
        'lat': 12.93453,
        'lng': 77.61122,
        'label': 'Koramangala, Bengaluru',
        'full': 'Hosur Rd',
      };
    });
    final found = await geo.search('forum', nearLat: 12.9, nearLng: 77.6);
    expect(calls['/geo/search']!['v'], '2');
    final picked = await geo.resolve(found.single);
    expect(calls['/geo/place']!['id'], 'ChIJplaceForumMall01');
    expect(
      sessions[0],
      sessions[1],
    ); // suggestions and the pick share one session
    expect(picked.name, 'Forum Mall');
    expect(picked.lat, 12.93453);
    expect(picked.label, 'Koramangala, Bengaluru');
    expect(picked.needsLookup, isFalse);
    await geo.search('forum', nearLat: 12.9, nearLng: 77.6);
    expect(sessions.last, isNot(sessions.first));
    // a place that already has coordinates is not looked up
    const osm = Place(name: 'A', sub: '', label: '', lat: 1, lng: 2);
    expect(identical(await geo.resolve(osm), osm), isTrue);
  });

  test(
    'a lookup without a usable point fails with a friendly message',
    () async {
      final geo = GeoClient((_, _) async => {'lat': 0, 'lng': 0});
      await expectLater(
        geo.resolve(_forum),
        throwsA(
          isA<ApiException>().having(
            (e) => e.message,
            'message',
            contains('choose on the map'),
          ),
        ),
      );
    },
  );

  Future<void> render(
    WidgetTester tester,
    PlaceResolve resolve,
    ValueChanged<Place> onPick,
  ) async {
    Prefs.instance.set('recentPlaces', []);
    await tester.binding.setSurfaceSize(const Size(360, 800));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.dark),
        home: Scaffold(
          body: PlaceSearchField(
            showRecent: false,
            nearLat: 12.9,
            nearLng: 77.6,
            search: (q, {nearLat, nearLng}) async => [_forum],
            resolve: resolve,
            onPick: onPick,
          ),
        ),
      ),
    );
    await tester.enterText(find.byType(TextField), 'forum');
    await tester.pump(const Duration(milliseconds: 350));
  }

  testWidgets(
    'a Google suggestion shows attribution and resolves before the pick',
    (tester) async {
      Place? picked;
      await render(
        tester,
        (p) async => const Place(
          name: 'Forum Mall',
          sub: 'Koramangala, Bengaluru',
          label: 'Koramangala',
          lat: 12.93,
          lng: 77.61,
        ),
        (p) => picked = p,
      );
      expect(find.text('Google Maps'), findsOneWidget);
      expect(find.text('2.3 km'), findsOneWidget);
      await tester.tap(find.text('Forum Mall'));
      await tester.pumpAndSettle();
      expect(picked?.lat, 12.93);
      expect(recentPlaces().single.name, 'Forum Mall');
      expect(tester.takeException(), isNull);
      await tester.pump(const Duration(milliseconds: 400)); // unfocus timer
    },
  );

  testWidgets('a failed lookup keeps the list open and says why', (
    tester,
  ) async {
    Place? picked;
    await render(
      tester,
      (p) async => throw ApiException(
        'geo_busy',
        'Place search is busy right now. Choose the spot on the map instead.',
        503,
      ),
      (p) => picked = p,
    );
    await tester.tap(find.text('Forum Mall'));
    await tester.pumpAndSettle();
    expect(picked, isNull);
    expect(find.textContaining('Choose the spot on the map'), findsOneWidget);
    expect(find.text('Forum Mall'), findsOneWidget);
  });
}
