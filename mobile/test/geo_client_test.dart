import 'package:flutter_test/flutter_test.dart';
import 'package:geolocator/geolocator.dart';
import 'package:neighbor/core/geo.dart';

void main() {
  test(
    'cached reverse names preserve each requested coordinate and expire',
    () async {
      var calls = 0;
      var now = DateTime.utc(2026, 10, 24);
      final geo = GeoClient((_, _) async {
        calls++;
        return {'n': 'Main gate', 'label': 'Sector 15', 'lat': 1.0, 'lng': 2.0};
      }, clock: () => now);
      final first = await geo.reverse(28.42312, 77.33811);
      final second = await geo.reverse(28.42313, 77.33812);
      expect(first?.lat, 28.42312);
      expect(second?.lat, 28.42313);
      expect(second?.lng, 77.33812);
      expect(calls, 1);
      now = now.add(const Duration(days: 1));
      await geo.reverse(28.42312, 77.33811);
      expect(calls, 2);
    },
  );

  test(
    'empty reverse result is retryable; invalid points never reach provider',
    () async {
      var calls = 0;
      final geo = GeoClient(
        (_, _) async => ++calls == 1 ? {} : {'label': 'Recovered'},
      );
      expect(await geo.reverse(0, 0), isNull);
      expect(await geo.reverse(double.nan, 77), isNull);
      expect(calls, 0);
      expect(await geo.reverse(28.4, 77.3), isNull);
      expect((await geo.reverse(28.4, 77.3))?.label, 'Recovered');
      expect(calls, 2);
    },
  );

  test(
    'search preserves Hindi query and drops malformed coordinate results',
    () async {
      final geo = GeoClient((_, query) async {
        expect(query['q'], 'नई दिल्ली');
        expect(query.containsKey('lat'), isFalse);
        return {
          'items': [
            {'n': 'Missing latitude', 'lng': 77.3},
            {'n': 'Bad latitude', 'lat': 'NaN', 'lng': 77.3},
            {'n': 'Null island', 'lat': 0, 'lng': 0},
            {'n': 'नई दिल्ली', 'lat': 28.6, 'lng': 77.2},
          ],
        };
      });
      final places = await geo.search(
        ' नई दिल्ली ',
        nearLat: double.nan,
        nearLng: 77.3,
      );
      expect(places, hasLength(1));
      expect(places.single.lat, 28.6);
    },
  );

  test('GPS fallback only accepts recent, finite, valid fixes', () {
    final now = DateTime.utc(2026, 10, 24);
    Position position({
      Duration age = Duration.zero,
      double lat = 28.4,
      double accuracy = 12,
    }) => Position(
      longitude: 77.3,
      latitude: lat,
      timestamp: now.subtract(age),
      accuracy: accuracy,
      altitude: 0,
      altitudeAccuracy: 0,
      heading: 0,
      headingAccuracy: 0,
      speed: 0,
      speedAccuracy: 0,
    );
    expect(
      recentGpsFix(position(age: const Duration(seconds: 30)), now)?.accuracy,
      12,
    );
    expect(
      recentGpsFix(position(age: const Duration(minutes: 3)), now),
      isNull,
    );
    expect(
      recentGpsFix(position(age: const Duration(seconds: -1)), now),
      isNull,
    );
    expect(recentGpsFix(position(lat: double.nan), now), isNull);
    expect(recentGpsFix(position(accuracy: double.infinity), now), isNull);
    expect(recentGpsFix(null, now), isNull);
  });
}
