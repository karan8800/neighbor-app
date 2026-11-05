import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/app.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/store.dart';
import 'package:neighbor/features/accounts/account_switcher.dart';
import 'package:neighbor/features/accounts/accounts.dart';
import 'package:neighbor/features/accounts/seller_hub.dart';
import 'package:neighbor/features/bazaar/bazaar_api.dart';
import 'package:neighbor/features/bazaar/bazaar_models.dart';
import 'package:neighbor/ui/theme.dart';
import 'package:neighbor/ui/widgets.dart';

Map<String, dynamic> _meJson({String mode = 'customer', String id = 'u_1'}) => {
  'id': id,
  'nick': 'Asha',
  'area': 'Sector 15',
  'lat': 28.4,
  'lng': 77.3,
  'mode': mode,
};

Map<String, dynamic> _accountsJson({bool shop = true, String mode = 'customer'}) => {
  'mode': mode,
  'accounts': [
    {'mode': 'customer', 'name': 'Asha', 'ready': true},
    if (shop)
      {
        'mode': 'shop',
        'name': 'Sharma Kirana',
        'id': 's_1',
        'ready': true,
        'status': 'active',
        'logo': '',
      },
  ],
  'start': [
    {'mode': 'shop', 'available': !shop},
    {'mode': 'kitchen', 'available': false, 'soon': true},
    {'mode': 'captain', 'available': false, 'soon': true},
  ],
};

class _FakeAccounts extends AccountsClient {
  _FakeAccounts({this.shop = true});
  bool shop;
  final modes = <String>[];

  @override
  Future<AccountsData> accounts() async =>
      AccountsData.parse(_accountsJson(shop: shop, mode: AppStore.instance.me.mode));

  @override
  Future<Me> setMode(String mode) async {
    modes.add(mode);
    if (mode == 'shop' && !shop) {
      throw ApiException('not_registered', 'Open your shop first.', 409);
    }
    return Me.parse(_meJson(mode: mode));
  }
}

class _FakeShop extends BazaarClient {
  final saved = <ShopDraft>[];
  bool open = true;

  ShopInfo get _info => ShopInfo.parse({
    'id': 's_1',
    'name': 'Sharma Kirana',
    'category': 'grocery',
    'area': 'Sector 15',
    'address': 'Shop 4, Main Market',
    'hours': '9 am – 9 pm',
    'logo': '',
    'isOpen': open,
    'status': 'active',
    'verification': 'unverified',
    'lat': 28.4,
    'lng': 77.3,
    'products': 2,
    'live': 1,
  })!;

  @override
  Future<ShopInfo?> myShop() async => _info;

  @override
  Future<ShopInfo?> saveShop(ShopDraft d) async {
    saved.add(d);
    open = d.isOpen;
    return _info;
  }

  @override
  Future<List<SellerProduct>> myProducts() async => [
    SellerProduct.parse({
      'id': 'g_1',
      'name': 'Aashirvaad Atta',
      'category': 'grocery',
      'unit': '1 kg',
      'price': 45,
      'inStock': true,
      'switch': true,
      'stock': 5,
      'status': 'active',
    })!,
  ];
}

// --- a fake HttpClient answering every request with one error (like api_session_test.dart)

class _Headers implements HttpHeaders {
  @override
  void set(String name, Object value, {bool preserveHeaderCase = false}) {}
  @override
  set contentType(ContentType? value) {}
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _Response extends Stream<List<int>> implements HttpClientResponse {
  _Response(this.statusCode, this.body);
  @override
  final int statusCode;
  final String body;
  @override
  StreamSubscription<List<int>> listen(
    void Function(List<int>)? onData, {
    Function? onError,
    void Function()? onDone,
    bool? cancelOnError,
  }) => Stream<List<int>>.value(utf8.encode(body)).listen(
    onData,
    onError: onError,
    onDone: onDone,
    cancelOnError: cancelOnError,
  );
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _Request implements HttpClientRequest {
  _Request(this.code);
  final String code;
  @override
  final _Headers headers = _Headers();
  @override
  set contentLength(int value) {}
  @override
  void add(List<int> data) {}
  @override
  Future<HttpClientResponse> close() async => _Response(
    403,
    jsonEncode({
      'error': {'code': code, 'message': 'Switch to your other account to do this.'},
    }),
  );
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _Client implements HttpClient {
  _Client(this.code);
  final String code;
  @override
  Future<HttpClientRequest> openUrl(String method, Uri url) async =>
      _Request(code);
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  final store = AppStore.instance;
  setUp(() => store.me = Me.parse(_meJson()));

  group('parsing', () {
    test('Me.mode: customer, shop, future sides; unknown is customer', () {
      expect(Me.parse(_meJson()).mode, 'customer');
      expect(Me.parse(_meJson(mode: 'shop')).mode, 'shop');
      expect(Me.parse(_meJson(mode: 'shop')).isShop, isTrue);
      expect(Me.parse(_meJson(mode: 'kitchen')).mode, 'kitchen');
      expect(Me.parse(_meJson(mode: 'captain')).isShop, isFalse);
      expect(Me.parse(_meJson(mode: 'admin')).mode, 'customer');
      expect(Me.parse({..._meJson(), 'mode': 3}).mode, 'customer');
      expect(Me.parse({'id': 'u_1'}).mode, 'customer');
      expect(Me().mode, 'customer');
      // keeping a newer nearby area keeps the side too
      expect(Me.parse(_meJson(mode: 'shop')).withNearby(const NearbyArea()).mode, 'shop');
    });

    test('accounts list: labels, current side, junk ignored', () {
      final d = AccountsData.parse({
        ..._accountsJson(mode: 'shop'),
        'accounts': [
          ...(_accountsJson()['accounts'] as List),
          {'mode': 'shop', 'name': 'Duplicate'},
          {'mode': 'admin', 'name': 'Nope'},
          'junk',
        ],
      });
      expect(d.mode, 'shop');
      expect(d.accounts.map((a) => a.label), ['Customer', 'Seller · Shop']);
      expect(d.shop!.name, 'Sharma Kirana');
      expect(d.shop!.id, 's_1');
      expect(d.canStart, isTrue);
      expect(sideLabel('captain'), 'Rider');
      expect(sideLabel('kitchen'), 'Seller · Kitchen');
      // an empty or broken answer still has the customer account
      final empty = AccountsData.parse(null);
      expect(empty.mode, 'customer');
      expect(empty.accounts.single.mode, 'customer');
      expect(empty.canStart, isFalse);
      expect(empty.shop, isNull);
      // a bad logo id is dropped
      final bad = SideAccount.parse({'mode': 'shop', 'name': 'X', 'logo': '../x'})!;
      expect(bad.logo, '');
    });

    test('start a business: which cards are enabled', () {
      final none = AccountsData.parse(_accountsJson(shop: false));
      expect(startState(none, 'shop'), StartState.open);
      expect(startState(none, 'kitchen'), StartState.soon);
      expect(startState(none, 'captain'), StartState.soon);
      final have = AccountsData.parse(_accountsJson());
      expect(startState(have, 'shop'), StartState.have);
      // the server says no and there is no shop: nothing to start
      final closed = AccountsData.parse({
        ..._accountsJson(shop: false),
        'start': [
          {'mode': 'shop', 'available': false},
        ],
      });
      expect(startState(closed, 'shop'), StartState.soon);
      expect(startCards.map((c) => c.title), ['Sell products', 'Sell food', 'Become a rider']);
    });

    test('orders are grouped by step and summed for today', () {
      final now = DateTime(2026, 11, 5, 12);
      final today = now.millisecondsSinceEpoch;
      final yesterday = now.subtract(const Duration(days: 1)).millisecondsSinceEpoch;
      final orders = [
        for (final o in [
          {'id': 'o_1', 'status': 'placed', 'total': 120, 'at': today},
          {'id': 'o_2', 'status': 'preparing', 'total': 80, 'at': today - 1000},
          {'id': 'o_3', 'status': 'ready', 'total': 50, 'at': yesterday},
          {'id': 'o_4', 'status': 'delivered', 'total': 200, 'at': today - 2000},
          {'id': 'o_5', 'status': 'cancelled', 'total': 999, 'at': today - 3000},
          {'id': 'o_6', 'status': 'placed', 'total': 10, 'at': today - 500},
          {'status': 'placed'},
        ])
          ?HubOrder.parse(o),
      ];
      expect(orders, hasLength(6));
      final g = groupOrders(orders);
      expect(g.keys, ['new', 'preparing', 'ready', 'done']);
      expect(g['new']!.map((o) => o.id), ['o_1', 'o_6']); // newest first
      expect(g['preparing']!.single.id, 'o_2');
      expect(g['ready']!.single.id, 'o_3');
      expect(g['done']!.map((o) => o.id), ['o_4', 'o_5']);
      expect(groupOrders(const []).values.every((l) => l.isEmpty), isTrue);
      final s = ordersSummary(orders, now);
      expect(s.orders, 5);
      expect(s.sales, 120 + 80 + 200 + 10);
      expect(s.pending, 4);
    });
  });

  group('wrong side', () {
    test('switch_to_* answers call the re-route hook; other errors do not', () async {
      expect(isWrongSideCode('switch_to_customer'), isTrue);
      expect(isWrongSideCode('switch_to_shop'), isTrue);
      expect(isWrongSideCode('switch_account'), isTrue);
      expect(isWrongSideCode('forbidden'), isFalse);
      for (final (code, calls) in [('switch_to_customer', 1), ('switch_to_shop', 1), ('forbidden', 0)]) {
        final api = Api.forTesting(_Client(code))..token = 't';
        final seen = <String>[];
        api.onWrongSide = (e) => seen.add(e.code);
        await expectLater(
          api.get('/bazaar'),
          throwsA(isA<ApiException>().having((e) => e.code, 'code', code)),
        );
        expect(seen, hasLength(calls));
      }
    });

    test('reloading /me moves the app to the side the server says', () async {
      expect(store.me.isShop, isFalse);
      await store.reloadMe(() async => _meJson(mode: 'shop'));
      expect(store.me.isShop, isTrue);
      await store.reloadMe(() async => _meJson());
      expect(store.me.mode, 'customer');
      // an answer for another login is ignored
      expect(store.applyMe(Me.parse(_meJson(mode: 'shop', id: 'u_2'))), isFalse);
      expect(store.me.mode, 'customer');
      // a failed reload keeps the side
      await store.reloadMe(() async => throw ApiException('unavailable', 'offline'));
      expect(store.me.mode, 'customer');
      await Future<void>.delayed(const Duration(milliseconds: 20));
    });
  });

  group('screens at 360 x 640', () {
    Future<void> render(WidgetTester tester, Widget home, {Brightness b = Brightness.light}) async {
      await tester.binding.setSurfaceSize(const Size(360, 640));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      await tester.pumpWidget(AppScope(
        store: store,
        child: MaterialApp(navigatorKey: navigatorKey, theme: buildTheme(b), home: home),
      ));
      await tester.pump();
      await tester.pump();
    }

    Widget sides(_FakeShop shop, _FakeAccounts acc) => AppSides(
      customer: Scaffold(
        body: Builder(
          builder: (ctx) => Center(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                const Text('Customer app'),
                TextButton(
                  onPressed: () => unawaited(showSwitchAccount(ctx, client: acc)),
                  child: const Text('Open switcher'),
                ),
                TextButton(
                  onPressed: () => unawaited(showStartBusiness(ctx, client: acc, bazaar: shop)),
                  child: const Text('Open start'),
                ),
              ],
            ),
          ),
        ),
      ),
      shop: SellerHub(client: shop, accounts: acc),
    );

    testWidgets('customer app or Seller Hub, by the side in /me', (tester) async {
      final shop = _FakeShop(), acc = _FakeAccounts();
      await render(tester, sides(shop, acc));
      expect(find.text('Customer app'), findsOneWidget);
      expect(find.text('Seller'), findsNothing);

      store.applyMe(Me.parse(_meJson(mode: 'shop')));
      await tester.pump();
      await tester.pump();
      expect(find.text('Customer app'), findsNothing);
      expect(find.text('Sharma Kirana'), findsOneWidget);
      expect(find.text('Seller'), findsOneWidget);
      expect(find.text('Orders'), findsOneWidget);
      expect(find.text('Products'), findsOneWidget);
      expect(find.text('Shop'), findsOneWidget);
      expect(tester.takeException(), isNull);

      // back from another tab goes to Orders and never to the customer app
      await tester.tap(find.text('Shop'));
      await tester.pump();
      await tester.pump();
      expect(find.text('Not verified yet'), findsOneWidget);
      await tester.binding.handlePopRoute();
      await tester.pump();
      expect(find.text('No orders yet'), findsOneWidget);
      expect(find.text('Customer app'), findsNothing);
      await tester.pump(const Duration(seconds: 1));
    });

    testWidgets('switch to the shop and back with the account switcher', (tester) async {
      final shop = _FakeShop(), acc = _FakeAccounts();
      await render(tester, sides(shop, acc));
      await tester.tap(find.text('Open switcher'));
      await tester.pumpAndSettle();
      expect(find.text('Switch account'), findsOneWidget);
      expect(find.text('Asha'), findsOneWidget);
      expect(find.text('Customer'), findsOneWidget);
      expect(find.text('Seller · Shop'), findsOneWidget);
      expect(find.byIcon(Icons.check_circle_rounded), findsOneWidget); // the current account
      expect(tester.takeException(), isNull);

      await tester.tap(find.text('Sharma Kirana'));
      await tester.pumpAndSettle();
      expect(acc.modes, ['shop']);
      expect(store.me.isShop, isTrue);
      expect(find.text('Switched to Sharma Kirana'), findsOneWidget);
      expect(find.text('Customer app'), findsNothing);
      expect(find.text('Seller'), findsOneWidget);

      await tester.tap(find.byTooltip('Menu'));
      await tester.pumpAndSettle();
      expect(find.text('Help & contact'), findsOneWidget);
      expect(find.text('Log out'), findsOneWidget);
      await tester.tap(find.text('Switch to customer account'));
      await tester.pumpAndSettle();
      expect(acc.modes, ['shop', 'customer']);
      expect(store.me.isShop, isFalse);
      expect(find.text('Customer app'), findsOneWidget);
      expect(find.text('Switched to your customer account'), findsOneWidget);
      expect(tester.takeException(), isNull);
      await tester.pump(const Duration(seconds: 8));
    });

    testWidgets('Seller Hub tabs fit a small phone, light and dark', (tester) async {
      for (final b in [Brightness.light, Brightness.dark]) {
        final shop = _FakeShop(), acc = _FakeAccounts();
        store.me = Me.parse(_meJson(mode: 'shop'));
        await render(tester, SellerHub(key: UniqueKey(), client: shop, accounts: acc), b: b);
        expect(find.text("Today's orders"), findsOneWidget);
        expect(find.text("Today's sales"), findsOneWidget);
        expect(find.text('Pending'), findsOneWidget);
        expect(find.text('₹0'), findsOneWidget);
        for (final s in ['New 0', 'Preparing 0', 'Ready 0', 'Done 0']) {
          expect(find.text(s), findsOneWidget);
        }
        expect(find.text('No orders yet'), findsOneWidget);
        expect(find.text("When customers order from your shop, they'll show up here."), findsOneWidget);
        expect(find.text('Open now'), findsOneWidget);
        expect(tester.takeException(), isNull);

        // Open now → PUT /me/shop with the whole shop
        await tester.tap(find.byType(Switch).first);
        await tester.pump();
        await tester.pump();
        expect(shop.saved.single.isOpen, isFalse);
        expect(shop.saved.single.name, 'Sharma Kirana');
        expect(shop.saved.single.address, 'Shop 4, Main Market');
        expect(find.text('Closed'), findsOneWidget);

        await tester.tap(find.text('Products'));
        await tester.pump();
        await tester.pump();
        expect(find.text('Add product'), findsOneWidget);
        expect(find.text('Aashirvaad Atta'), findsOneWidget);
        expect(find.text('View shop'), findsNothing); // the customer page is not opened from the hub
        expect(tester.takeException(), isNull);

        await tester.tap(find.text('Shop'));
        await tester.pump();
        await tester.pump();
        expect(find.text('Edit shop'), findsOneWidget);
        expect(find.text('Not verified yet'), findsOneWidget);
        expect(find.text('2 products'), findsOneWidget);
        expect(find.text('Customers see your shop when they are within 3 km.'), findsOneWidget);
        expect(tester.takeException(), isNull);
        await tester.pump(const Duration(seconds: 8));
      }
    });

    testWidgets('start a business: products open the shop form, the rest are soon', (tester) async {
      final shop = _FakeShop(), acc = _FakeAccounts(shop: false);
      await render(tester, sides(shop, acc));
      await tester.tap(find.text('Open start'));
      await tester.pumpAndSettle();
      expect(find.text('What would you like to do?'), findsOneWidget);
      expect(find.text('Open your shop. Customers within 3 km can order from you.'), findsOneWidget);
      expect(find.text('Home cooks and restaurants'), findsOneWidget);
      expect(find.text('Deliver orders and give rides. Earn on your time.'), findsOneWidget);
      expect(find.text('Coming soon'), findsNWidgets(2));
      expect(tester.takeException(), isNull);

      await tester.tap(find.text('Sell food'));
      await tester.pumpAndSettle();
      expect(find.text('What would you like to do?'), findsOneWidget); // disabled
      expect(acc.modes, isEmpty);

      await tester.tap(find.text('Sell products'));
      await tester.pumpAndSettle();
      expect(find.text('Open your shop'), findsOneWidget); // the shop form
      expect(find.text('Shop name'), findsOneWidget);
      expect(acc.modes, isEmpty);
      expect(tester.takeException(), isNull);
    });

    testWidgets('start a business with a shop already: switches to it', (tester) async {
      final shop = _FakeShop(), acc = _FakeAccounts();
      await render(tester, sides(shop, acc), b: Brightness.dark);
      await tester.tap(find.text('Open start'));
      await tester.pumpAndSettle();
      expect(find.text('You already have a shop'), findsOneWidget);
      await tester.tap(find.text('Sell products'));
      await tester.pumpAndSettle();
      expect(acc.modes, ['shop']);
      expect(find.text('Seller'), findsOneWidget);
      expect(find.text('Switched to Sharma Kirana'), findsOneWidget);
      expect(tester.takeException(), isNull);
      await tester.pump(const Duration(seconds: 8));
    });
  });
}
