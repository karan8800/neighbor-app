import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/food/api.dart';
import 'package:neighbor/food/models.dart';
import 'package:neighbor/food/screens/home_screen.dart';
import 'package:neighbor/food/session.dart';
import 'package:neighbor/food/theme.dart';
import 'package:neighbor/food/widgets.dart';
import 'package:neighbor/ui/widgets.dart' show AuthImage;

const _logoA = 'abcdefghijklmnopqrstuvwxyz234567';

class _CardsFoodApi extends FoodApi {
  static const _rests = [
    FoodRestaurant(
      id: 'k_1',
      name: 'Hello Pizza cafe',
      logo: _logoA,
      bestFor: 'Wood-fired Pizza & Rolls',
      address: 'Sector 62',
      isOpen: true,
      prepMinutes: 30,
      distanceM: 414,
      rating: 4.5,
      ratingCount: 40,
    ),
    FoodRestaurant(
      id: 'k_2',
      name: 'Biryani House',
      bestFor: 'Best for Hyderabadi Biryani',
      address: 'Sector 62',
      isOpen: true,
      prepMinutes: 25,
      distanceM: 1340,
    ),
    FoodRestaurant(
      id: 'k_3',
      name: 'Chai Corner',
      address: 'Sector 62',
      isOpen: false,
      prepMinutes: 15,
      distanceM: 2200,
    ),
  ];

  @override
  Future<FoodHome> home(double lat, double lng) async => const FoodHome(served: true, area: 'Sector 62', restaurants: _rests);

  @override
  Future<FoodGalleryPage> gallery(
    double lat,
    double lng, {
    String q = '',
    bool veg = false,
    bool openNow = false,
    int maxPricePaise = 0,
    String after = '',
    int limit = 30,
  }) async => const FoodGalleryPage(served: true, dishes: [], next: '');

  @override
  Future<List<FoodBanner>> banners(double lat, double lng) async => const [];
}

void main() {
  test('FoodRestaurant.parse and bestForLabel handle bestFor safely', () {
    final parsed = FoodRestaurant.parse({'id': 'k_1', 'name': 'Hello Pizza', 'logo': _logoA, 'bestFor': '  Pizza & Rolls  '});
    expect(parsed?.bestFor, 'Pizza & Rolls');
    expect(parsed?.logo, _logoA);

    final long = FoodRestaurant.parse({'id': 'k_1', 'name': 'Hello Pizza', 'bestFor': 'x' * 80});
    expect(long?.bestFor.length, 50);

    expect(bestForLabel(''), '');
    expect(bestForLabel('   '), '');
    expect(bestForLabel('Pizza & Rolls'), 'Best for Pizza & Rolls');
    expect(bestForLabel('Best for Hyderabadi Biryani'), 'Best for Hyderabadi Biryani');
  });

  testWidgets('Restaurants near you scrolls horizontally with logo, distance and Best for badge', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    for (final b in Brightness.values) {
      final api = _CardsFoodApi();
      final session = FoodSession(api: api)..useAddress(const FoodAddress(id: 'a_1', label: 'home', flat: 'B-12', area: 'Sector 62', lat: 28.62, lng: 77.36));
      await tester.pumpWidget(
        MaterialApp(
          theme: foodTheme(b),
          home: Scaffold(key: UniqueKey(), body: FoodHomeScreen(onProfile: () {}, api: api, session: session)),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));

      expect(find.text('Restaurants near you'), findsOneWidget);
      expect(find.text('Hello Pizza cafe'), findsOneWidget);
      expect(find.text('414 m · ★ 4.5'), findsOneWidget);
      expect(find.text('Best for Wood-fired Pizza & Rolls'), findsOneWidget);
      expect(find.byType(RestaurantLogo), findsWidgets);
      expect(find.byType(AuthImage), findsOneWidget);
      expect(tester.takeException(), isNull);

      final strip = find.byWidgetPredicate((w) => w is ListView && w.scrollDirection == Axis.horizontal);
      expect(strip, findsOneWidget);
      await tester.drag(strip, const Offset(-300, 0));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));
      expect(find.text('Biryani House'), findsOneWidget);
      expect(find.text('Best for Hyderabadi Biryani'), findsOneWidget);
      expect(find.text('1.3 km · 25 min'), findsOneWidget);

      await tester.drag(strip, const Offset(-300, 0));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));
      expect(find.text('Chai Corner'), findsOneWidget);
      expect(find.text('Closed now · 2.2 km'), findsOneWidget);
      expect(tester.takeException(), isNull);

      session.stop();
      await tester.pumpWidget(const SizedBox());
    }
  });

  testWidgets('Home restaurant cards handle 2.0x text scale without overflow', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final api = _CardsFoodApi();
    final session = FoodSession(api: api)..useAddress(const FoodAddress(id: 'a_1', label: 'home', flat: 'B-12', area: 'Sector 62', lat: 28.62, lng: 77.36));
    await tester.pumpWidget(
      MaterialApp(
        theme: foodTheme(Brightness.light),
        home: MediaQuery(
          data: const MediaQueryData(textScaler: TextScaler.linear(2.0)),
          child: Scaffold(key: UniqueKey(), body: FoodHomeScreen(onProfile: () {}, api: api, session: session)),
        ),
      ),
    );
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));
    expect(find.text('Hello Pizza cafe'), findsOneWidget);
    expect(tester.takeException(), isNull);

    session.stop();
    await tester.pumpWidget(const SizedBox());
  });
}
