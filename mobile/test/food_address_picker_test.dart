import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/geo.dart';
import 'package:neighbor/features/maps/place_picker.dart';
import 'package:neighbor/food/api.dart';
import 'package:neighbor/food/cart.dart';
import 'package:neighbor/food/models.dart';
import 'package:neighbor/food/screens/address.dart';
import 'package:neighbor/food/screens/cart_screen.dart';
import 'package:neighbor/food/session.dart';
import 'package:neighbor/food/theme.dart';

class _TestFoodApi extends FoodApi {
  @override
  Future<void> removeAddress(String id) async {}

  @override
  Future<FoodQuote> quote({required String restaurantId, required double lat, required double lng, required Map<String, int> qty, int tipPaise = 0}) async =>
      const FoodQuote(bill: FoodBill(itemTotal: 9900, deliveryFee: 3000, foodTax: 495, platformFee: 500, platformGst: 90, toPay: 13985), distanceM: 415);
}

void main() {
  test('placeDistanceError allows distant spots when maxKm is null and still enforces limits otherwise', () {
    // Old profile city in Bengaluru (12.97, 77.59), current Food delivery pin in Noida Sector 62 (28.62, 77.36).
    expect(
      placeDistanceError(homeLat: 12.9716, homeLng: 77.5946, lat: 28.6280, lng: 77.3649, maxKm: null),
      isNull,
    );

    final blocked = placeDistanceError(homeLat: 12.9716, homeLng: 77.5946, lat: 28.6280, lng: 77.3649, maxKm: 60);
    expect(blocked, contains('km away. Pick a place within 60 km.'));

    expect(
      placeDistanceError(homeLat: 28.6280, homeLng: 77.3649, lat: 28.6280, lng: 77.3649, maxKm: 60, needName: true),
      "That's where you are. Move the map to your destination.",
    );

    expect(
      placeDistanceError(homeLat: null, homeLng: null, lat: 28.6280, lng: 77.3649, maxKm: 60),
      isNull,
    );
  });

  test('removing the last selected address re-fetches live current GPS', () async {
    var gpsCalls = 0;
    final api = _TestFoodApi();
    final session = FoodSession(
      api: api,
      locate: () async {
        gpsCalls++;
        return const GpsFix(28.6280, 77.3649, 10);
      },
    );
    const saved = FoodAddress(id: 'a_1', label: 'home', flat: '166', area: 'Matrika Vihar', lat: 28.62, lng: 77.36);
    session.addresses = const [saved];
    session.useAddress(saved);

    await session.removeAddress('a_1');
    await Future<void>.delayed(Duration.zero);

    expect(gpsCalls, 1);
    expect(session.point?.addressId, isNull);
    expect(session.point?.lat, 28.6280);
    expect(session.point?.lng, 77.3649);
    session.stop();
  });

  testWidgets('FoodCartScreen shows active Add delivery address button before a saved address is chosen', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final api = _TestFoodApi();
    final session = FoodSession(api: api)..usePoint(28.6280, 77.3649, 'Sector 62 A');
    final cart = FoodCart()..add(const FoodDish(id: 'd_1', name: 'Coca Cola', pricePaise: 9900, isVeg: true, portion: '1.5l', restaurantId: 'k_1', restaurantName: 'Hello Pizza cafe'));

    await tester.pumpWidget(MaterialApp(theme: foodTheme(Brightness.light), home: FoodCartScreen(api: api, cart: cart, session: session)));
    await tester.pumpAndSettle();

    expect(find.text('Add delivery address'), findsOneWidget);
    expect(tester.widget<FilledButton>(find.byType(FilledButton)).onPressed, isNotNull);

    session.useAddress(const FoodAddress(id: 'a_1', label: 'home', flat: '166', area: 'Matrika Vihar', lat: 28.6280, lng: 77.3649));
    await tester.pump(const Duration(milliseconds: 400));
    await tester.pump();
    expect(find.text('Proceed to pay ₹139.85'), findsOneWidget);
    expect(tester.widget<FilledButton>(find.byType(FilledButton)).onPressed, isNotNull);
    expect(tester.takeException(), isNull);
    session.stop();
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('AddAddressScreen explains why Save address is disabled before a pin is set', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    await tester.pumpWidget(MaterialApp(theme: foodTheme(Brightness.light), home: const AddAddressScreen()));
    await tester.pumpAndSettle();

    expect(find.text('Tap Open map to pin your building.'), findsOneWidget);
    await tester.enterText(find.widgetWithText(TextField, 'House / flat number and floor'), '166');
    await tester.enterText(find.widgetWithText(TextField, 'Building, street and area'), 'Matrika Vihar');
    await tester.pump();

    expect(find.text('Tap Open map to pin your building.'), findsOneWidget);
    expect(tester.widget<FilledButton>(find.byType(FilledButton)).onPressed, isNull);
    expect(tester.takeException(), isNull);
  });
}
