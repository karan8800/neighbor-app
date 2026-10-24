import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/store.dart';
import 'package:neighbor/features/maps/nearby_location.dart';

void main() {
  test('movement keeps participant jobs while discovery stays nearby', () {
    final store = AppStore.instance;
    final oldMe = store.me, oldPosts = store.posts;
    addTearDown(() {
      store.me = oldMe;
      store.posts = oldPosts;
    });
    final now = DateTime.now().millisecondsSinceEpoch;
    Post job(
      String id,
      String status, {
      double lat = 29.6,
      String? helper,
      int? at,
      String kind = 'food',
    }) => Post.parse({
      'id': id,
      'kind': kind,
      'by': 'owner',
      'title': 'Test job',
      'lat': lat,
      'lng': 77.2,
      'status': status,
      'helper': helper,
      'at': at ?? now,
      'expiresAt': now + 3600000,
      'price': 100,
    })!;
    store.me = Me(id: 'helper', area: 'Current area', lat: 28.6, lng: 77.2);
    final jobs = [
      job('active', 'accepted', helper: 'helper'),
      job('recent', 'done', helper: 'helper'),
      job('old', 'done', helper: 'helper', at: now - 3 * 3600000),
      job('far-open', 'open'),
      job('near-open', 'open', lat: 28.601),
      job('other-job', 'accepted', helper: 'someone-else'),
      job('market', 'accepted', helper: 'helper', kind: 'sell'),
    ];
    store.posts = {for (final p in jobs) p.id: p};
    expect(
      store.visibleOthers().map((p) => p.id),
      unorderedEquals(['active', 'recent', 'near-open']),
    );
    expect(store.myPosts('sell').map((p) => p.id), contains('market'));
  });

  final now = DateTime.utc(2026, 10, 25);
  NearbyFix fix({double accuracy = 30, double lat = 28.6, DateTime? at}) =>
      NearbyFix(lat, 77.2, accuracy, at ?? now);

  test('GPS accepts only fresh bounded coordinates and useful accuracy', () {
    expect(fix().validAt(now), isTrue);
    for (final accuracy in [0.0, -1.0, 501.0, double.nan, double.infinity]) {
      expect(fix(accuracy: accuracy).validAt(now), isFalse);
    }
    expect(fix(lat: 91).validAt(now), isFalse);
    expect(
      fix(at: now.subtract(const Duration(seconds: 121))).validAt(now),
      isFalse,
    );
    expect(fix(at: now.add(const Duration(seconds: 31))).validAt(now), isFalse);
    expect(
      fix(at: now.subtract(const Duration(seconds: 120))).validAt(now),
      isTrue,
    );
  });

  test('movement threshold respects accuracy and five minute heartbeat', () {
    final previous = fix();
    expect(nearbyNeedsUpdate(fix(lat: 28.601), previous, now, now), isFalse);
    expect(nearbyNeedsUpdate(fix(lat: 28.604), previous, now, now), isTrue);
    expect(
      nearbyNeedsUpdate(fix(lat: 28.604, accuracy: 450), previous, now, now),
      isFalse,
    );
    // Match web: movement must exceed both observations' combined uncertainty.
    final uncertainPrevious = fix(accuracy: 200);
    expect(
      nearbyNeedsUpdate(
        fix(lat: 28.6027, accuracy: 200),
        uncertainPrevious,
        now,
        now,
      ),
      isFalse,
    );
    expect(
      nearbyNeedsUpdate(
        fix(lat: 28.60405, accuracy: 200),
        uncertainPrevious,
        now,
        now,
      ),
      isTrue,
    );
    final later = now.add(const Duration(minutes: 5));
    expect(nearbyNeedsUpdate(fix(at: later), previous, now, later), isTrue);
  });

  test('effective discovery point never replaces saved profile fields', () {
    final me = Me.parse({
      'id': 'member',
      'area': 'Home',
      'lat': 28.6,
      'lng': 77.2,
      'nearby': {
        'context': 'context',
        'mode': 'manual',
        'revision': 3,
        'area': 'Travel',
        'lat': 19.0,
        'lng': 72.8,
        'source': 'manual',
      },
    });
    expect((me.area, me.lat, me.lng), ('Travel', 19.0, 72.8));
    expect((me.savedArea, me.savedLat, me.savedLng), ('Home', 28.6, 77.2));
    expect(me.nearby.revision, 3);
    expect(me.hasSavedLocation, isTrue);
  });

  test(
    'old server model and constructor remain compatible; GPS expires safely',
    () {
      final old = Me(area: 'Home', lat: 28.6, lng: 77.2);
      expect((old.area, old.lat, old.lng), ('Home', 28.6, 77.2));
      final expired = Me(
        area: 'Home',
        lat: 28.6,
        lng: 77.2,
        nearby: NearbyArea(
          source: 'gps',
          area: 'Old GPS',
          lat: 19,
          lng: 72,
          updatedAt: DateTime.now()
              .subtract(const Duration(minutes: 31))
              .millisecondsSinceEpoch,
        ),
      );
      expect((expired.area, expired.lat), ('Home', 28.6));
      expect(
        Me(nearby: const NearbyArea(lat: 19, lng: 72)).hasLocation,
        isFalse,
      );
      expect(
        Me.parse({
          'area': 'Home',
          'lat': 28.6,
          'lng': 77.2,
          'nearby': {'lat': 'NaN', 'lng': 72},
        }).lat,
        28.6,
      );
    },
  );
}
