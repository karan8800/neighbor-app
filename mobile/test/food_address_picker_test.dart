import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/features/maps/place_picker.dart';
import 'package:neighbor/food/screens/address.dart';
import 'package:neighbor/food/theme.dart';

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
