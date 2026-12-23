import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/food/cart.dart';
import 'package:neighbor/food/models.dart';
import 'package:neighbor/food/theme.dart';
import 'package:neighbor/food/widgets.dart';

const _eggCurry = FoodDish(
  id: 'd_1',
  name: 'Egg Curry',
  pricePaise: 13000,
  isVeg: false,
  portion: '300g',
  restaurantId: 'k_1',
  restaurantName: 'Egg King Restaurant',
);

const _paneer = FoodDish(
  id: 'd_2',
  name: 'Creamy Paneer Butter Masala Roll',
  pricePaise: 19900,
  isVeg: true,
  portion: '300 g · serves 1',
  restaurantId: 'k_2',
  restaurantName: 'Hello Pizza cafe',
);

const _minimal = FoodDish(
  id: 'd_3',
  name: 'Plain Roti',
  pricePaise: 2500,
  isVeg: true,
  portion: '',
  restaurantId: 'k_2',
  restaurantName: '',
);

void main() {
  testWidgets('DishCard renders square photo, FSSAI marks, portion pill, restaurant, price and ADD + without dead space', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final cart = FoodCart();
    await tester.pumpWidget(
      MaterialApp(
        theme: foodTheme(Brightness.light),
        home: Builder(
          builder: (context) => Scaffold(
            body: CustomScrollView(
              slivers: [
                SliverPadding(
                  padding: const EdgeInsets.symmetric(horizontal: Sp.side, vertical: Sp.x3),
                  sliver: SliverGrid(
                    gridDelegate: dishGrid(context),
                    delegate: SliverChildListDelegate([
                      DishCard(_eggCurry, onTap: () {}, cart: cart),
                      DishCard(_paneer, onTap: () {}, cart: cart),
                      DishCard(_minimal, onTap: () {}, cart: cart),
                    ]),
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('Egg Curry'), findsOneWidget);
    expect(find.text('300g'), findsOneWidget);
    expect(find.text('Egg King Restaurant'), findsOneWidget);
    expect(find.text('₹130'), findsOneWidget);
    expect(find.text('final price'), findsNothing);
    expect(find.byIcon(Icons.storefront_outlined), findsNWidgets(2));
    expect(find.byWidgetPredicate((w) => w is Semantics && w.properties.label == 'Non-vegetarian'), findsOneWidget);
    expect(find.byWidgetPredicate((w) => w is Semantics && w.properties.label == 'Vegetarian'), findsNWidgets(2));
    expect(tester.widgetList<AspectRatio>(find.byType(AspectRatio)).every((w) => w.aspectRatio == 1), isTrue);
    // Owner rule: veg/non-veg mark always sits beside the dish name, never overlaid on the photo.
    expect(find.descendant(of: find.byType(AspectRatio), matching: find.byType(VegMark)), findsNothing);
    expect(tester.getTopLeft(find.byType(VegMark).first).dx, lessThan(tester.getTopLeft(find.text('Egg Curry')).dx));

    // Tapping ADD + updates the button into a compact stepper cleanly.
    await tester.tap(find.text('ADD +').first);
    await tester.pump();
    expect(cart.qtyOf('d_1'), 1);
    expect(find.byType(QtyStepper), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('dishGrid and DishCard fit 360dp, 412dp and 600dp in light, dark and large text scales', (tester) async {
    addTearDown(tester.view.reset);
    for (final size in const [Size(360, 720), Size(412, 915), Size(600, 900)]) {
      tester.view.physicalSize = size;
      tester.view.devicePixelRatio = 1;
      for (final (b, scale) in const [(Brightness.light, 1.0), (Brightness.dark, 1.0), (Brightness.light, 1.5), (Brightness.light, 2.0)]) {
        final cart = FoodCart();
        await tester.pumpWidget(
          MaterialApp(
            theme: foodTheme(b),
            home: MediaQuery(
              data: MediaQueryData(size: size, textScaler: TextScaler.linear(scale)),
              child: Builder(
                builder: (context) => Scaffold(
                  body: CustomScrollView(
                    slivers: [
                      SliverPadding(
                        padding: const EdgeInsets.symmetric(horizontal: Sp.side, vertical: Sp.x3),
                        sliver: SliverGrid(
                          gridDelegate: dishGrid(context),
                          delegate: SliverChildListDelegate([
                            DishCard(_eggCurry, onTap: () {}, cart: cart),
                            DishCard(_paneer, onTap: () {}, cart: cart),
                          ]),
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
        );
        await tester.pump();
        expect(find.text('Egg Curry'), findsOneWidget);
        expect(tester.takeException(), isNull);
      }
    }
  });
}
