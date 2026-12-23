import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/food/api.dart';
import 'package:neighbor/food/models.dart';
import 'package:neighbor/food/screens/restaurant_screen.dart';
import 'package:neighbor/food/theme.dart';
import 'package:neighbor/food/widgets.dart';
import 'package:neighbor/ui/widgets.dart' show AuthImage;

const _validLogo = 'abcdefghijklmnopqrstuvwxyz234567';

class _LogoFoodApi extends FoodApi {
  _LogoFoodApi(this.logo);
  final String logo;

  @override
  Future<FoodMenu> restaurant(String id) async {
    final rest = FoodRestaurant(
      id: id,
      name: 'Hello Pizza cafe',
      logo: logo,
      address: 'Gali No. 1, Sector 62',
      isOpen: true,
      prepMinutes: 30,
      minOrderPaise: 9900,
    );
    return FoodMenu(rest, [
      FoodCategory('Pizza', [
        for (var i = 1; i <= 10; i++)
          FoodDish(
            id: 'd_$i',
            name: 'Dish $i',
            pricePaise: 19900,
            isVeg: true,
            portion: '150 g',
            restaurantId: id,
            restaurantName: rest.name,
          ),
      ]),
    ]);
  }
}

Widget _app(Widget child, [Brightness b = Brightness.light]) => MaterialApp(theme: foodTheme(b), home: child);

void main() {
  test('FoodRestaurant.parse keeps valid logo upload id and drops bad values', () {
    final ok = FoodRestaurant.parse({'id': 'k_1', 'name': 'Hello Pizza cafe', 'logo': _validLogo});
    expect(ok?.logo, _validLogo);

    final bad = FoodRestaurant.parse({'id': 'k_1', 'name': 'Hello Pizza cafe', 'logo': 'https://evil.example/a.png'});
    expect(bad?.logo, '');

    final empty = FoodRestaurant.parse({'id': 'k_1', 'name': 'Hello Pizza cafe'});
    expect(empty?.logo, '');
  });

  testWidgets('RestaurantLogo falls back to uppercase initial cleanly at large text scale', (tester) async {
    await tester.pumpWidget(
      _app(
        const MediaQuery(
          data: MediaQueryData(textScaler: TextScaler.linear(2.0)),
          child: Scaffold(body: Center(child: RestaurantLogo(logo: '', name: 'hello pizza', size: 32))),
        ),
      ),
    );
    expect(find.text('H'), findsOneWidget);
    expect(find.byType(AuthImage), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('FoodRestaurantScreen AppBar keeps logo and name visible while scrolling', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    for (final b in Brightness.values) {
      await tester.pumpWidget(_app(FoodRestaurantScreen(key: UniqueKey(), id: 'k_1', api: _LogoFoodApi('')), b));
      await tester.pumpAndSettle();

      final appBar = find.byType(AppBar);
      expect(find.descendant(of: appBar, matching: find.byType(RestaurantLogo)), findsOneWidget);
      expect(find.descendant(of: appBar, matching: find.text('Hello Pizza cafe')), findsOneWidget);
      expect(find.descendant(of: appBar, matching: find.text('H')), findsOneWidget);

      await tester.drag(find.byType(ListView), const Offset(0, -500));
      await tester.pumpAndSettle();

      expect(find.descendant(of: appBar, matching: find.byType(RestaurantLogo)).hitTestable(), findsOneWidget);
      expect(find.descendant(of: appBar, matching: find.text('Hello Pizza cafe')).hitTestable(), findsOneWidget);
      expect(tester.takeException(), isNull);
    }

    await tester.pumpWidget(_app(FoodRestaurantScreen(key: UniqueKey(), id: 'k_1', api: _LogoFoodApi(_validLogo))));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));
    expect(find.descendant(of: find.byType(AppBar), matching: find.byType(AuthImage)), findsOneWidget);
    expect(tester.widget<AuthImage>(find.byType(AuthImage)).fileId, _validLogo);
    expect(find.descendant(of: find.byType(AppBar), matching: find.text('Hello Pizza cafe')), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
