import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/store.dart';
import 'package:neighbor/features/deals/pay_panel.dart';
import 'package:neighbor/ui/theme.dart';
import 'package:neighbor/ui/widgets.dart';

void main() {
  final store = AppStore.instance;
  late Me previousMe;
  late SiteConfig previousConfig;

  setUp(() {
    previousMe = store.me;
    previousConfig = store.config;
    store.me = Me(id: 'u_passenger', upi: 'passenger@upi');
    store.config = const SiteConfig();
  });
  tearDown(() {
    store.me = previousMe;
    store.config = previousConfig;
  });

  Post post({String kind = 'bike', String status = 'accepted', String state = 'confirmed', String method = 'cash'}) => Post.parse({
        'id': 'p_trip', 'kind': kind, 'by': 'u_passenger', 'helper': 'u_driver', 'status': status,
        'lat': 28.4, 'lng': 77.3, 'toLat': 28.5, 'toLng': 77.4, 'title': 'Dinner', 'price': 100,
        'pay': {'method': method, 'state': state, 'amount': 100, 'fee': 0},
      })!;

  Future<void> render(WidgetTester tester, Post p, Brightness brightness) async {
    await tester.binding.setSurfaceSize(const Size(360, 800));
    await tester.pumpWidget(AppScope(
      store: store,
      child: MaterialApp(theme: buildTheme(brightness), home: Scaffold(body: SingleChildScrollView(child: PayPanel(post: p)))),
    ));
  }

  testWidgets('paid rides remain booked in cash, UPI and online panels at phone width', (tester) async {
    addTearDown(() => tester.binding.setSurfaceSize(null));
    for (final brightness in [Brightness.light, Brightness.dark]) {
      for (final method in ['cash', 'upi', 'razorpay']) {
        await render(tester, post(method: method), brightness);
        expect(find.text('Payment received'), findsOneWidget);
        expect(find.text('The ride stays booked until the passenger taps Mark done after the trip.'), findsOneWidget);
        expect(find.text('Order completed'), findsNothing);
        expect(tester.takeException(), isNull);
      }
    }
  });

  testWidgets('driver confirms receipt without a Complete order action', (tester) async {
    addTearDown(() => tester.binding.setSurfaceSize(null));
    store.me = Me(id: 'u_driver', upi: 'driver@upi');
    await render(tester, post(state: 'paid'), Brightness.dark);
    expect(find.text('✓ Payment received'), findsOneWidget);
    expect(find.textContaining('Complete order'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('explicitly completed ride and non-ride orders retain completion labels', (tester) async {
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await render(tester, post(status: 'done'), Brightness.light);
    expect(find.text('Ride completed'), findsOneWidget);
    expect(find.textContaining('ride stays booked'), findsNothing);
    await render(tester, post(kind: 'food', status: 'done'), Brightness.dark);
    expect(find.text('Order completed'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
