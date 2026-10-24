import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/store.dart';
import 'package:neighbor/features/food/food_order_attempt.dart';
import 'package:neighbor/features/food/food_ready.dart';
import 'package:neighbor/ui/theme.dart';
import 'package:neighbor/ui/widgets.dart';

class _RecoveredJournal extends FoodOrderJournal {
  _RecoveredJournal(this.attempt);
  final FoodOrderAttempt attempt;

  @override
  Future<Map<String, FoodOrderAttempt>> list(String userId) async =>
      userId == 'u_buyer' ? {'p_missing_listing': attempt} : {};
}

void main() {
  Map<String, Object?> draft() => {
        'items': [<String, int>{'i': 0, 'qty': 2}],
        'mode': 'delivery',
        'drop': <String, Object?>{'landmark': 'Tower B', 'lat': 28.4, 'lng': 77.3},
        'note': 'Less spicy',
      };

  test('retry preserves the submitted quantities and delivery details', () {
    final body = draft();
    final attempt = FoodOrderAttempt.create(body);
    (body['items'] as List<Map<String, int>>).first['qty'] = 0;
    (body['drop'] as Map<String, Object?>)['landmark'] = 'Changed later';
    final firstRead = attempt.body;
    (firstRead['items'] as List).clear();
    final retry = FoodOrderAttempt.restore(attempt.saved)!;
    expect(retry.body['items'], [{'i': 0, 'qty': 2}]);
    expect(retry.body['drop'], {'landmark': 'Tower B', 'lat': 28.4, 'lng': 77.3});
    expect(retry.body['requestId'], attempt.body['requestId']);
    expect(retry.body['requestId'], matches(r'^[A-Za-z0-9_-]{16,128}$'));
  });

  test('a separate intended order gets a separate request ID', () {
    expect(FoodOrderAttempt.create(draft()).body['requestId'], isNot(FoodOrderAttempt.create(draft()).body['requestId']));
  });

  test('uncertain responses never unlock a second order', () {
    for (final status in [0, 401, 403, 423, 429, 500, 502, 503]) {
      expect(FoodOrderAttempt.isDefinitiveRejection(status, 'unavailable'), isFalse, reason: '$status may follow an earlier successful request');
    }
    expect(FoodOrderAttempt.isDefinitiveRejection(409, 'request_conflict'), isFalse);
    expect(FoodOrderAttempt.isDefinitiveRejection(409, 'conflict'), isTrue);
    expect(FoodOrderAttempt.isDefinitiveRejection(400, 'invalid'), isTrue);
  });

  group('pending order journal', () {
    late Directory dir;
    late FoodOrderJournal journal;

    setUp(() async {
      dir = await Directory.systemTemp.createTemp('neighbordoor-order-test-');
      journal = FoodOrderJournal(directory: () async => dir);
    });
    tearDown(() async => dir.delete(recursive: true));

    test('restart reloads the exact request, scoped to account and listing', () async {
      final attempt = FoodOrderAttempt.create(draft());
      await journal.save('u_buyer', 'p_dish', attempt);
      final restarted = FoodOrderJournal(directory: () async => dir);
      expect((await restarted.load('u_buyer', 'p_dish'))!.body, attempt.body);
      expect((await restarted.list('u_buyer'))['p_dish']!.body, attempt.body);
      expect(await restarted.list('u_other'), isEmpty);
      expect(await restarted.load('u_other', 'p_dish'), isNull);
      expect(await restarted.load('u_buyer', 'p_other'), isNull);
      await restarted.clear('u_buyer', 'p_dish', attempt);
      expect(await journal.load('u_buyer', 'p_dish'), isNull);
    });

    test('concurrent sheets submit one pending request', () async {
      final attempts = await Future.wait([
        journal.save('u_buyer', 'p_dish', FoodOrderAttempt.create(draft())),
        journal.save('u_buyer', 'p_dish', FoodOrderAttempt.create(draft())),
      ]);
      expect(attempts[0].body['requestId'], attempts[1].body['requestId']);
    });

    test('late confirmation of an earlier order does not clear the next order', () async {
      final first = await journal.save('u_buyer', 'p_dish', FoodOrderAttempt.create(draft()));
      await journal.clear('u_buyer', 'p_dish', first);
      final next = await journal.save('u_buyer', 'p_dish', FoodOrderAttempt.create(draft()));
      await journal.clear('u_buyer', 'p_dish', first);
      expect((await journal.load('u_buyer', 'p_dish'))!.body['requestId'], next.body['requestId']);
    });

    test('a failed write is reported before an order can be submitted', () async {
      final blocked = File('${dir.path}/not-a-directory');
      await blocked.writeAsString('occupied');
      final broken = FoodOrderJournal(directory: () async => Directory(blocked.path));
      await expectLater(broken.save('u_buyer', 'p_dish', FoodOrderAttempt.create(draft())), throwsA(isA<FileSystemException>()));
    });

    test('a damaged journal fails closed instead of forgetting an uncertain order', () async {
      await journal.save('u_buyer', 'p_dish', FoodOrderAttempt.create(draft()));
      final file = await Directory('${dir.path}/pending_food_orders').list().where((f) => f.path.endsWith('.json')).first;
      await File(file.path).writeAsString('{broken');
      await expectLater(journal.load('u_buyer', 'p_dish'), throwsA(isA<FormatException>()));
    });
  });

  testWidgets('recovery stays visible without the listing and is isolated on account change', (tester) async {
    // Disk restore and account-scoped discovery are covered above; this fixture
    // keeps real filesystem events out of the widget test's fake clock.
    final journal = _RecoveredJournal(FoodOrderAttempt.create(draft()));
    final store = AppStore.instance;
    final previous = store.me;
    store.me = Me(id: 'u_buyer');
    addTearDown(() async {
      store.me = previous;
      journal.dispose();
      await tester.binding.setSurfaceSize(null);
    });
    await tester.binding.setSurfaceSize(const Size(360, 800));
    Future<void> render(String user) async {
      await tester.pumpWidget(AppScope(store: store, child: MaterialApp(
        theme: buildTheme(Brightness.dark),
        home: Scaffold(body: PendingFoodOrders(userId: user, journal: journal)),
      )));
      await tester.pumpAndSettle();
    }
    await render('u_buyer');
    expect(find.text('Pending food order'), findsOneWidget);
    expect(find.text('Retry order confirmation'), findsOneWidget);
    expect(tester.widget<AsyncButton>(find.byType(AsyncButton)).onPressed, isNotNull);
    expect(tester.takeException(), isNull);
    store.me = Me(id: 'u_other');
    await render('u_other');
    expect(find.text('Retry order confirmation'), findsNothing);
  });
}
