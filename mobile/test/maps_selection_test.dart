import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/geo.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/features/maps/map_selection.dart';

const first = Place(
  name: 'First gate',
  sub: '',
  label: 'First',
  full: 'First address',
  lat: 28.4,
  lng: 77.3,
);
const second = Place(
  name: 'Second gate',
  sub: '',
  label: 'Second',
  full: 'Second address',
  lat: 28.5,
  lng: 77.4,
);

void main() {
  testWidgets(
    'moving pin immediately clears old address and ignores reverse responses out of order',
    (tester) async {
      final lookups = <Completer<Place?>>[];
      final selection = MapSelection(
        lat: first.lat,
        lng: first.lng,
        reverse: (_, _) {
          final result = Completer<Place?>();
          lookups.add(result);
          return result.future;
        },
      );
      selection.lookup();
      await tester.pump(const Duration(milliseconds: 350));
      lookups[0].complete(first);
      await tester.pump();
      expect(selection.place?.full, 'First address');
      selection.select(28.45, 77.35);
      expect(selection.place, isNull);
      await tester.pump(const Duration(milliseconds: 350));
      selection.select(second.lat, second.lng);
      await tester.pump(const Duration(milliseconds: 350));
      lookups[2].complete(second);
      await tester.pump();
      lookups[1].complete(first);
      await tester.pump();
      expect(selection.place?.full, 'Second address');
      expect(selection.lat, second.lat);
      expect(selection.lng, second.lng);
      selection.dispose();
    },
  );

  testWidgets('manual pin choice wins against slow GPS and late GPS errors', (
    tester,
  ) async {
    final selection = MapSelection(
      lat: first.lat,
      lng: first.lng,
      reverse: (_, _) async => null,
    );
    final gps = Completer<GpsFix>();
    final locating = selection.locate(() => gps.future);
    selection.select(second.lat, second.lng);
    gps.complete(const GpsFix(12.9, 77.6, 10));
    expect(await locating, isFalse);
    expect(selection.lat, second.lat);
    final failed = Completer<GpsFix>();
    final retry = selection.locate(() => failed.future);
    selection.select(first.lat, first.lng);
    failed.completeError(GpsException('old request failed'));
    expect(await retry, isFalse);
    selection.dispose();
  });

  testWidgets(
    'reverse failure keeps selected point usable and can be retried',
    (tester) async {
      var calls = 0;
      final selection = MapSelection(
        lat: first.lat,
        lng: first.lng,
        reverse: (_, _) async {
          if (++calls == 1) throw StateError('temporary provider outage');
          return first;
        },
      );
      selection.select(first.lat, first.lng);
      await tester.pump(const Duration(milliseconds: 350));
      expect(selection.looking, isFalse);
      expect(selection.place, isNull);
      expect(selection.hasSelection, isTrue);
      expect(selection.lat, first.lat);
      selection.lookup();
      await tester.pump(const Duration(milliseconds: 350));
      expect(selection.place, first);
      selection.dispose();
    },
  );

  testWidgets(
    'invalid points are rejected and late callbacks after disposal are harmless',
    (tester) async {
      final reverse = Completer<Place?>(), gps = Completer<GpsFix>();
      final selection = MapSelection(
        lat: first.lat,
        lng: first.lng,
        reverse: (_, _) => reverse.future,
      );
      expect(selection.select(double.nan, 77), isFalse);
      expect(selection.select(0, 0), isFalse);
      expect(selection.select(90, 77), isFalse);
      selection.lookup();
      await tester.pump(const Duration(milliseconds: 350));
      final locating = selection.locate(() => gps.future);
      selection.dispose();
      reverse.complete(first);
      gps.complete(const GpsFix(12.9, 77.6, 10));
      await tester.pump();
      expect(await locating, isFalse);
      expect(tester.takeException(), isNull);
    },
  );
}
