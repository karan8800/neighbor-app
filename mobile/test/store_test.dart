import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/prefs.dart';
import 'package:neighbor/core/store.dart';
import 'package:neighbor/features/accounts/seller_hub.dart';
import 'package:neighbor/features/bazaar/bazaar_api.dart';
import 'package:neighbor/features/bazaar/bazaar_home.dart';
import 'package:neighbor/features/bazaar/bazaar_models.dart';
import 'package:neighbor/features/bazaar/order_models.dart';
import 'package:neighbor/features/bazaar/order_screen.dart';
import 'package:neighbor/features/store/store_bags.dart';
import 'package:neighbor/features/store/store_cart.dart';
import 'package:neighbor/features/store/store_checkout.dart';
import 'package:neighbor/features/store/store_logic.dart';
import 'package:neighbor/features/store/store_models.dart';
import 'package:neighbor/features/store/store_order_screen.dart';
import 'package:neighbor/ui/theme.dart';
import 'package:neighbor/ui/widgets.dart';

// NeighborDoor stores on the phone: the same pure rules as the website (tools/test_store.cjs), the
// store home, the store cart and checkout, the store order, "My orders", and the Seller Hub's Bags.

const _atta = StoreCartItem(id: 'c_aaaaaaaaaaaaaaaa', name: 'Aashirvaad Atta', unit: '5 kg', photo: 'ph1', price: 245, maxQty: 3);
const _salt = StoreCartItem(id: 'c_bbbbbbbbbbbbbbbb', name: 'Tata Salt', unit: '1 kg', photo: '', price: 28, maxQty: 50);

Map<String, dynamic> _itemJson(String id, String name, int price, {int maxQty = 50, int? mrp, String category = 'grocery'}) => {
      'id': id,
      'name': name,
      'brand': 'Tata',
      'unit': '1 kg',
      'category': category,
      'photo': '',
      'details': 'Fresh stock',
      'price': price,
      'mrp': mrp,
      'maxQty': maxQty,
    };

String _cid(int i) => 'c_${'abcdefghijklmnopqrstuvwxyz234567'[i % 32]}${'abcdefghijklmnopqrstuvwxyz234567'[i ~/ 32 % 32]}${'a' * 14}';

/// A store order the way store.go sends it to the customer.
Map<String, dynamic> _storeOrderJson({
  String id = 'ND-100007',
  String status = 'placed',
  String payment = 'cash',
  String payState = 'unpaid',
  String? payTo,
  Map<String, dynamic>? rider,
  bool canCancel = true,
  String cancelledBy = '',
  String cancelReason = '',
  bool unavailable = false,
}) {
  final open = status != 'delivered' && status != 'cancelled';
  return {
    'id': id,
    'kind': 'store',
    'status': status,
    'open': open,
    'store': {'code': 'SP1', 'name': 'HSR 27th Main'},
    'items': [
      {'item': 'c_aaaaaaaaaaaaaaaa', 'name': 'Aashirvaad Atta', 'unit': '5 kg', 'photo': '', 'price': 245, 'qty': 2, 'lineTotal': 490},
      {'item': 'c_bbbbbbbbbbbbbbbb', 'name': 'Tata Salt', 'unit': '1 kg', 'photo': '', 'price': 28, 'qty': 1, 'lineTotal': unavailable ? 0 : 28, if (unavailable) 'unavailable': true},
    ],
    'subtotal': unavailable ? 490 : 518,
    'deliveryFee': 20,
    'total': unavailable ? 510 : 538,
    'payment': {'method': payment, 'state': payState, 'paidAt': null},
    'address': 'Flat 12, Tower B',
    'landmark': 'Near the park',
    'note': 'Ring twice',
    'rider': rider,
    'canCancel': canCancel && open,
    'cancelReason': cancelReason,
    'cancelledBy': cancelledBy,
    'createdAt': DateTime.now().millisecondsSinceEpoch - 120000,
    'readyAt': null,
    'pickedAt': null,
    'deliveredAt': null,
    'closedAt': open ? null : DateTime.now().millisecondsSinceEpoch,
    if (open) 'otp': '4826',
    'payTo': ?payTo,
  };
}

Map<String, dynamic> _bagJson({String status = 'placed', String reason = '', String? rider}) => {
      'order': 'ND-100007',
      'code': 'ND-100007 · G-1001',
      'status': status,
      'items': [
        {'name': 'Aashirvaad Atta', 'unit': '5 kg', 'photo': '', 'qty': 2, 'share': 460},
      ],
      'share': 460,
      'rejectReason': reason,
      'createdAt': DateTime.now().millisecondsSinceEpoch - 60000,
      'packedAt': null,
      'pickedAt': null,
      'closedAt': null,
      'actions': status == 'placed' ? ['packed', 'cant_supply', 'toString'] : (status == 'packed' ? ['cant_supply'] : <String>[]),
      'rider': rider,
      if (status == 'placed' || status == 'packed') 'pickupCode': '7319',
    };

class _Fake extends BazaarClient {
  _Fake();

  /// GET /store: null store = no store here.
  Map<String, dynamic>? store = {'code': 'SP1', 'name': 'HSR 27th Main', 'area': 'HSR Layout', 'serveKm': 3};
  List<Map<String, dynamic>> items = [_itemJson('c_aaaaaaaaaaaaaaaa', 'Aashirvaad Atta', 245, maxQty: 3, mrp: 280), _itemJson('c_bbbbbbbbbbbbbbbb', 'Tata Salt', 28)];
  int total = 2;
  int? fee = 20;
  final storeQueries = <(String, String, int)>[];

  /// What the quote answers per item id: `problem` for that line.
  final problems = <String, String>{};
  final quotes = <Map<String, dynamic>>[];
  final placed = <Map<String, dynamic>>[];
  Object? placeError;

  Map<String, dynamic> order = _storeOrderJson();
  bool storeOrderMissing = false;
  final cancels = <(String, String)>[];

  List<Map<String, dynamic>> bags = [_bagJson()];
  int toPack = 1;
  int ledgerBalance = 1200;
  List<Map<String, dynamic>> ledgerRows = [];
  final bagActions = <(String, String, String)>[];

  @override
  Future<BazaarHomeData> home() async => BazaarHomeData.parse({'shops': <Object>[], 'fresh': <Object>[]});

  @override
  Future<List<Order>> myOrders() async => const [];

  @override
  Future<bool> shopHome() async => true;

  @override
  Future<StoreHomeData> storeHome({String q = '', String cat = '', int offset = 0, int limit = 40}) async {
    storeQueries.add((q, cat, offset));
    final page = items.skip(offset).take(limit).toList();
    return StoreHomeData.parse({
      'store': store,
      'items': store == null ? <Object>[] : page,
      'categories': [
        {'id': 'grocery', 'count': 2},
        {'id': 'cars', 'count': 9},
      ],
      'total': store == null ? 0 : total,
      'offset': offset,
      'limit': limit,
      'deliveryFee': fee,
    });
  }

  @override
  Future<StoreQuote> storeQuote(Map<String, dynamic> body) async {
    quotes.add(body);
    var sub = 0;
    final lines = <Map<String, dynamic>>[];
    for (final l in (body['items'] as List).cast<Map<String, dynamic>>()) {
      final it = items.firstWhere((x) => x['id'] == l['item']);
      final p = problems[l['item']] ?? '';
      final qty = l['qty'] as int;
      if (p.isEmpty) sub += (it['price'] as int) * qty;
      lines.add({'item': l['item'], 'name': it['name'], 'unit': it['unit'], 'photo': '', 'price': it['price'], 'qty': qty, 'lineTotal': (it['price'] as int) * qty, 'available': p.isEmpty, if (p.isNotEmpty) 'problem': p});
    }
    return StoreQuote.parse({'items': lines, 'subtotal': sub, 'deliveryFee': 20, 'total': sub + 20, 'ok': problems.isEmpty});
  }

  @override
  Future<StoreOrder> placeStoreOrder(Map<String, dynamic> body) async {
    placed.add(body);
    final e = placeError;
    if (e != null) throw e;
    return StoreOrder.parse(order)!;
  }

  @override
  Future<List<StoreOrder>> storeOrders() async => [StoreOrder.parse(order)!];

  @override
  Future<StoreOrder> storeOrder(String id) async {
    if (storeOrderMissing) throw ApiException('not_found', 'This order is not available.', 404);
    return StoreOrder.parse(order)!;
  }

  @override
  Future<Order> myOrder(String id) async => throw ApiException('not_found', 'This order is not available.', 404);

  @override
  Future<StoreOrder> cancelStoreOrder(String id, {String reason = ''}) async {
    cancels.add((id, reason));
    order = _storeOrderJson(status: 'cancelled', cancelledBy: 'customer', cancelReason: reason, canCancel: false);
    return StoreOrder.parse(order)!;
  }

  @override
  Future<ShopInfo?> myShop() async => ShopInfo.parse({'id': 's_1', 'name': 'Sharma Kirana', 'category': 'grocery', 'type': 'grocery', 'area': 'HSR Layout', 'isOpen': true, 'code': 'G-1001'});

  @override
  Future<HubOrdersPage> shopOrders({String view = 'new'}) async => HubOrdersPage.parse({'items': <Object>[], 'counts': <String, int>{}});

  @override
  Future<List<SellerProduct>> myProducts() async => const [];

  @override
  Future<BagsPage> shopBags() async => BagsPage.parse({'items': bags, 'toPack': toPack});

  @override
  Future<void> shopBagAction(String order, String action, {String reason = ''}) async {
    bagActions.add((order, action, reason));
    bags = [_bagJson(status: action == 'packed' ? 'packed' : 'rejected', reason: reason)];
    toPack = 0;
  }

  @override
  Future<Ledger?> shopLedger() async => Ledger.parse({'balance': ledgerBalance, 'items': ledgerRows});
}

void main() {
  final store = AppStore.instance;
  setUp(() {
    store.me = Me.parse({'id': 'u_1', 'nick': 'Asha', 'area': 'HSR Layout', 'lat': 12.91, 'lng': 77.64});
    Prefs.instance.set('storeCart_test', null);
    hubBagsToPack.value = 0;
  });

  StoreCart newCart() => StoreCart(prefs: Prefs.instance, key: 'storeCart_test');

  group('store helpers (the same rules as tools/test_store.cjs)', () {
    test('catalogue and job ids', () {
      expect(okStoreItem('c_aaaaaaaaaaaaaaaa'), isTrue);
      for (final bad in ['c_aaaaaaaaaaaaaaa1', 'g_aaaaaaaaaaaaaaaa', 'c_AAAAAAAAAAAAAAAA', '', null, 5]) {
        expect(okStoreItem(bad), isFalse, reason: '$bad');
      }
      expect(okJobId('j_abcdefghijklmnop'), isTrue);
      expect(okJobId('j_abc'), isFalse);
      expect(okStoreCode('SP12'), isTrue);
      for (final bad in ['sp1', 'SP', 'SP0', 'SP1234567', '<b>', null]) {
        expect(okStoreCode(bad), isFalse);
      }
    });

    test('store cart: add, cap at what the store has, remove; a different store starts over', () {
      var r = storeCartSet(StoreCartData.empty, 'SP1', _atta, 1);
      expect(r.cart.toJson(), {
        'store': 'SP1',
        'items': [
          {'item': _atta.id, 'name': 'Aashirvaad Atta', 'unit': '5 kg', 'photo': 'ph1', 'price': 245, 'qty': 1, 'max': 3},
        ],
      });
      r = storeCartSet(r.cart, 'SP1', _atta, 5);
      expect(r.capped, isTrue);
      expect(r.cart.qtyOf(_atta.id), 3);
      r = storeCartSet(r.cart, 'SP1', _salt, 2);
      expect(r.cart.count, 5);
      expect(r.cart.total, 3 * 245 + 2 * 28);
      r = storeCartSet(r.cart, 'SP1', _atta, 0);
      expect(r.cart.items.map((x) => x.item), [_salt.id]);
      r = storeCartSet(r.cart, 'SP2', _atta, 1);
      expect(r.cart.items.map((x) => x.item), [_atta.id], reason: 'another store: the old lines are gone');
      expect(r.cart.store, 'SP2');
      expect(storeCartSet(StoreCartData.empty, 'SP1', _salt, 0).cart.toJson(), {'store': '', 'items': <Object>[]});
      expect(storeCartSet(StoreCartData.empty, 'shop1', _salt, 1).cart.items, isEmpty, reason: 'not a store code');
      expect(storeCartSet(StoreCartData.empty, 'SP1', const StoreCartItem(id: 'bad', name: 'x'), 1).capped, isFalse);
    });

    test('store cart: line limit and tampered saved carts', () {
      final items = [for (var i = 0; i < storeMaxLines; i++) {'item': _cid(i), 'qty': 1}];
      final full = storeCartNormalize({'store': 'SP1', 'items': items});
      expect(full.items, hasLength(storeMaxLines));
      expect(storeCartSet(full, 'SP1', const StoreCartItem(id: 'c_zzzzzzzzzzzzzzzz', name: 'Salt', price: 28), 1).full, isTrue);
      expect(storeCartSet(full, 'SP1', StoreCartItem(id: _cid(0), name: 'x'), 2).full, isFalse, reason: 'a line already in the cart can still change');
      final dirty = storeCartNormalize({
        'store': 'SP1',
        'items': [
          {'item': _atta.id, 'qty': '2'},
          {'item': 'bad', 'qty': 1},
          {'item': _salt.id, 'qty': 900, 'name': 'Salt\u0000', 'price': -5},
          {'item': _salt.id, 'qty': 1},
          null,
        ],
      });
      expect(dirty.items.map((x) => [x.item, x.qty, x.name, x.price]), [
        [_salt.id, 50, 'Salt', 0],
      ]);
      expect(storeCartNormalize({'store': '<script>', 'items': [{'item': _atta.id, 'qty': 1}]}).toJson(), {'store': '', 'items': <Object>[]});
      expect(storeCartNormalize('junk'), StoreCartData.empty);
      expect(storeCartNormalize(null), StoreCartData.empty);
      expect(storeCartNormalize({'store': 'SP1', 'items': [{'item': _atta.id, 'qty': 2.0, 'max': 1}]}).items.single.qty, 1);
      expect(storeCartNormalize({'store': 'SP1', 'items': [{'item': _atta.id, 'qty': 1.5}]}), StoreCartData.empty);
    });

    test('store order body: delivery only, prices never sent, expectSubtotal from a good quote', () {
      final cart = storeCartSet(StoreCartData.empty, 'SP1', _atta, 2).cart;
      const o = StoreCheckout(payment: 'upi', address: '  Flat 302  ', landmark: 'Park', note: 'Ring', lat: 12.9, lng: 77.6);
      expect(storeCartBody(cart, o), {
        'items': [
          {'item': _atta.id, 'qty': 2},
        ],
        'payment': 'upi',
        'address': 'Flat 302',
        'landmark': 'Park',
        'note': 'Ring',
        'lat': 12.9,
        'lng': 77.6,
      });
      expect(storeCartBody(cart, const StoreCheckout(payment: 'card'))['payment'], 'cash');
      expect(storePlaceBody(cart, o, quoteOk: true, subtotal: 490)['expectSubtotal'], 490);
      expect(storePlaceBody(cart, o, subtotal: 490).containsKey('expectSubtotal'), isFalse);
      expect(storePlaceBody(cart, o, quoteOk: true).containsKey('expectSubtotal'), isFalse);
      expect(storePlaceBody(cart, o, quoteOk: true, subtotal: 0).containsKey('expectSubtotal'), isFalse);
    });

    test('the quote updates names and prices; Fix cart drops what is gone and trims to what is left', () {
      var cart = storeCartSet(StoreCartData.empty, 'SP1', _atta, 3).cart;
      cart = storeCartSet(cart, 'SP1', _salt, 4).cart;
      final quote = [
        StoreQuoteFix(item: _atta.id, name: 'Atta 5kg', price: 250, problem: 'only_1_left'),
        StoreQuoteFix(item: _salt.id, problem: 'out_of_stock'),
      ];
      final live = storeSyncCart(cart, quote);
      expect(live.items.map((x) => [x.name, x.price, x.qty]), [
        ['Atta 5kg', 250, 3],
        ['Tata Salt', 28, 4],
      ]);
      final fixed = storeSyncCart(cart, quote, fix: true);
      expect(fixed.items.map((x) => [x.item, x.qty]), [
        [_atta.id, 1],
      ]);
      expect(
        storeSyncCart(cart, [StoreQuoteFix(item: _atta.id, problem: 'removed'), StoreQuoteFix(item: _salt.id, problem: 'removed')], fix: true),
        StoreCartData.empty,
      );
      expect(storeSyncCart(cart, const []), cart, reason: 'lines the quote does not mention stay');
    });

    test('store order progress and words', () {
      expect(storeStep('placed'), 0);
      expect(storeStep('delivered'), 4);
      expect(storeStep('cancelled'), -1);
      expect(storeStatusLabel('packing'), 'Packing');
      expect(storeStatusLabel('ready'), 'Packed');
      expect(storeStatusLabel('ready', hasRider: true), 'Captain collecting');
      expect(storeStatusLabel('picked'), 'On the way');
      expect(storeStatusLabel('cancelled'), 'Cancelled');
      expect(storeStatusLabel('weird'), 'Order');
      expect(storeCancelText('customer'), 'You cancelled this order');
      expect(storeCancelText('system'), contains("couldn't supply"));
      expect(storeCancelText('admin'), 'NeighborDoor cancelled this order');
    });

    test('bags: status words, tones and only the known buttons', () {
      expect(bagStatusLabel('placed'), 'To pack');
      expect(bagStatusLabel('packed'), 'Packed · waiting for captain');
      expect(bagStatusLabel('constructor'), 'Bag');
      expect(bagTone('picked'), BagTone.ok);
      expect(bagTone('rejected'), BagTone.bad);
      expect(bagTone('placed'), BagTone.plain);
      expect(bagActionLabel('packed'), 'Packed');
      expect(bagActionLabel('cant_supply'), "Can't supply");
      expect(bagActionLabel('toString'), '');
    });

    test('captain: the next step of a job', () {
      expect(jobNextText('assigned', ['packed', 'picked']), 'Collect 1 bag. Ask each shop for its pickup code.');
      expect(jobNextText('assigned', ['packed', 'packed']), 'Collect 2 bags. Ask each shop for its pickup code.');
      expect(jobNextText('assigned', ['picked']), 'All bags picked up.');
      expect(jobNextText('picked', const []), contains('4-digit code'));
      expect(jobNextText('delivered', const []), 'Delivered. Nice work!');
      expect(jobNextText('', const []), '');
    });

    test('ledger words: + NeighborDoor owes the party, − the party owes NeighborDoor', () {
      expect(ledgerBalanceText(1200), 'NeighborDoor owes you ₹1,200');
      expect(ledgerBalanceText(-196), 'You owe NeighborDoor ₹196');
      expect(ledgerBalanceText(0), 'All settled');
      expect(ledgerBalanceText(120, you: false), 'NeighborDoor owes ₹120');
      expect(ledgerBalanceText(-120, you: false), 'Owes NeighborDoor ₹120');
      expect(ledgerKindLabel('cash_collected'), 'Cash collected');
      expect(ledgerKindLabel('__proto__'), 'Entry');
    });
  });

  group('parsing', () {
    test('GET /store: the store, items, known categories only, the fee', () {
      final d = StoreHomeData.parse({
        'store': {'code': 'SP1', 'name': 'HSR 27th Main', 'area': '', 'serveKm': 3},
        'items': [
          _itemJson('c_aaaaaaaaaaaaaaaa', 'Atta', 245, maxQty: 3, mrp: 280),
          _itemJson('c_aaaaaaaaaaaaaaaa', 'Atta again', 1),
          _itemJson('p_bad', 'Bad id', 1),
          {'id': 'c_cccccccccccccccc', 'name': '', 'price': 2},
        ],
        'categories': [
          {'id': 'grocery', 'count': 2},
          {'id': 'cars', 'count': 9},
          {'id': 'dairy-bakery', 'count': 0},
        ],
        'total': 2,
        'deliveryFee': 0,
      });
      expect(d.store!.code, 'SP1');
      expect(d.store!.place, 'HSR 27th Main');
      expect(d.items.map((x) => x.name), ['Atta']);
      expect(d.items.single.maxQty, 3);
      expect(d.items.single.off, 12);
      expect(d.categories, [('grocery', 2)]);
      expect(d.deliveryFee, 0);
      expect(StoreHomeData.parse({'store': null}).store, isNull);
      expect(StoreHomeData.parse({'store': {'code': 'X1'}}).store, isNull);
      expect(StoreHomeData.parse('junk').deliveryFee, isNull);
    });

    test('a store order: rider, OTP, payTo, unavailable lines', () {
      final o = StoreOrder.parse(_storeOrderJson(status: 'ready', rider: {'number': 'CPT-1001', 'name': 'Ravi'}, payment: 'upi', payTo: 'neighbordoor@upi', unavailable: true))!;
      expect(o.statusLabel, 'Captain collecting');
      expect(o.otp, '4826');
      expect(o.payTo, 'neighbordoor@upi');
      expect(o.items.last.unavailable, isTrue);
      expect(o.items.last.lineTotal, 0);
      expect(o.count, 2);
      expect(StoreOrder.parse({..._storeOrderJson(), 'payTo': 'not a upi', 'otp': '12'})!.payTo, '');
      expect(StoreOrder.parse({..._storeOrderJson(), 'otp': '12'})!.otp, '');
      expect(StoreOrder.parse({'id': 'X-1'}), isNull);
    });

    test('bags and jobs drop junk', () {
      final p = BagsPage.parse({'items': [_bagJson(), {'order': 'bad'}], 'toPack': 1});
      expect(p.items, hasLength(1));
      expect(p.items.single.actions, ['packed', 'cant_supply']);
      expect(p.items.single.pickupCode, '7319');
      final j = JobsPage.parse({
        'active': {'id': 'nope'},
        'offers': [
          {'id': 'j_aaaaaaaaaaaaaaaa', 'status': 'offered', 'order': 'ND-1', 'pay': 30, 'store': {'code': 'SP1'}, 'dropKm': 2, 'bagCount': 1},
          {'id': 'x'},
        ],
      });
      expect(j.active, isNull);
      expect(j.offers.single.storeCode, 'SP1');
      expect(kmText(j.offers.single.dropKm), '2');
      expect(kmText(1.4), '1.4');
      expect(Ledger.parse('x'), isNull);
    });
  });

  group('the store cart', () {
    test('saved on the phone; another store clears it', () {
      final c = newCart();
      expect(c.set('SP1', _atta, 2), StoreCartChange.done);
      expect(c.set('SP1', _atta, 9), StoreCartChange.capped);
      expect(c.qtyOf(_atta.id), 3);
      expect(newCart().qtyOf(_atta.id), 3, reason: 'read back from Prefs');
      expect(c.keepOnly('SP1'), isFalse);
      expect(c.keepOnly('SP2'), isTrue);
      expect(c.isEmpty, isTrue);
      expect(Prefs.instance.get('storeCart_test'), isNull);
      Prefs.instance.set('storeCart_test', {'store': 'SP1', 'items': 'junk'});
      expect(newCart().isEmpty, isTrue);
    });
  });

  group('screens at 360 x 640', () {
    Future<void> render(WidgetTester tester, Widget home, {Brightness b = Brightness.light}) async {
      await tester.binding.setSurfaceSize(const Size(360, 640));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pumpWidget(AppScope(store: store, child: MaterialApp(navigatorKey: navigatorKey, theme: buildTheme(b), home: home)));
      await tester.pump();
      await tester.pump();
    }

    Future<void> settle(WidgetTester tester) => tester.pump(const Duration(seconds: 8));
    Finder vertical() => find.byWidgetPredicate((w) => w is Scrollable && w.axisDirection == AxisDirection.down).hitTestable().last;

    /// Builds [f] (lazy lists) and scrolls it fully into view.
    Future<void> show(WidgetTester tester, Finder f, {double delta = 200}) async {
      if (f.evaluate().isEmpty) await tester.scrollUntilVisible(f, delta, scrollable: vertical());
      await tester.ensureVisible(f);
      // let the fling end: a moving list ignores taps
      await tester.pump(const Duration(seconds: 1));
    }

    testWidgets('store home: no shops, categories, Add up to what the store has, the cart bar', (tester) async {
      for (final b in [Brightness.light, Brightness.dark]) {
        final fake = _Fake();
        final cart = newCart()..clear();
        await render(tester, Scaffold(body: BazaarHome(key: UniqueKey(), client: fake, storeCart: cart, onNeighborRequests: () {})), b: b);
        await tester.pump();
        expect(find.text('NeighborDoor delivery'), findsOneWidget);
        expect(find.text('HSR Layout · Delivery ₹20'), findsOneWidget);
        expect(find.text('My orders'), findsOneWidget);
        expect(find.text('Shop by category'), findsOneWidget);
        expect(find.text('Everything we deliver'), findsOneWidget);
        expect(find.text('Shops near you'), findsNothing);
        expect(find.text('Load more'), findsNothing);
        expect(tester.takeException(), isNull);

        final add = find.widgetWithText(FilledButton, 'Add').first;
        await show(tester, add);
        await tester.tap(add);
        await tester.pump();
        expect(cart.qtyOf('c_aaaaaaaaaaaaaaaa'), 1);
        expect(cart.store, 'SP1');
        expect(find.text('1 item · ₹245'), findsOneWidget);
        expect(find.text('View cart'), findsOneWidget);
        // the store has 3: the fourth tap says so
        for (var i = 0; i < 3; i++) {
          await tester.tap(find.byTooltip('Add one').first);
          await tester.pump();
        }
        expect(cart.qtyOf('c_aaaaaaaaaaaaaaaa'), 3);
        expect(find.text('Only 3 available right now.'), findsOneWidget);
        expect(find.text('3 items · ₹735'), findsOneWidget);
        expect(tester.takeException(), isNull);
        await settle(tester);
      }
    });

    testWidgets('store home: Load more, a cart from another store is cleared, no store keeps the bazaar', (tester) async {
      final fake = _Fake()
        ..items = [for (var i = 0; i < 41; i++) _itemJson(_cid(i), 'Item $i', 10 + i)]
        ..total = 41;
      final cart = newCart()..set('SP9', _atta, 1);
      await render(tester, Scaffold(body: BazaarHome(client: fake, storeCart: cart, onNeighborRequests: () {})));
      await tester.pump();
      expect(cart.isEmpty, isTrue);
      expect(find.text("You're near a different NeighborDoor store now, so your cart was cleared."), findsOneWidget);
      await show(tester, find.text('Load more'));
      await tester.tap(find.text('Load more'));
      await tester.pump();
      await tester.pump();
      expect(fake.storeQueries.last, ('', '', 40));
      expect(find.text('Load more'), findsNothing);
      expect(tester.takeException(), isNull);
      await settle(tester);

      final none = _Fake()..store = null;
      await render(tester, Scaffold(body: BazaarHome(key: UniqueKey(), client: none, storeCart: newCart(), onNeighborRequests: () {})));
      await tester.pump();
      expect(find.text('NeighborDoor delivery'), findsNothing);
      expect(find.textContaining('No shops near you yet'), findsOneWidget);
      await settle(tester);
    });

    testWidgets('checkout: live quote, Fix cart, cash or UPI, place → the order', (tester) async {
      for (final b in [Brightness.light, Brightness.dark]) {
        final fake = _Fake()..problems['c_bbbbbbbbbbbbbbbb'] = 'out_of_stock';
        final cart = newCart()
          ..clear()
          ..set('SP1', _atta, 2)
          ..set('SP1', _salt, 1);
        const info = StoreInfo(code: 'SP1', name: 'HSR 27th Main', area: 'HSR Layout');
        await render(tester, StoreCheckoutScreen(key: UniqueKey(), store: info, fee: 20, cart: cart, client: fake, appStore: store), b: b);
        await tester.pump(const Duration(milliseconds: 400));
        await tester.pump();
        expect(find.text('Your cart'), findsOneWidget);
        expect(find.text('NeighborDoor delivery · HSR Layout'), findsOneWidget);
        expect(fake.quotes, isNotEmpty);
        expect(fake.quotes.last['items'], [
          {'item': 'c_aaaaaaaaaaaaaaaa', 'qty': 2},
          {'item': 'c_bbbbbbbbbbbbbbbb', 'qty': 1},
        ]);
        expect(fake.quotes.last.containsKey('price'), isFalse);
        expect(find.text('Out of stock'), findsOneWidget);
        expect(find.text("Fix cart · remove what's not available"), findsOneWidget);
        await show(tester, find.text('Pay the captain'));
        expect(find.text('Pay the captain'), findsOneWidget);
        expect(find.text("To NeighborDoor's UPI ID"), findsOneWidget);
        expect(find.text('NOTE FOR THE CAPTAIN (OPTIONAL)'), findsOneWidget);
        expect(tester.takeException(), isNull);
        await tester.tap(find.text("To NeighborDoor's UPI ID"));
        await tester.pump();

        // Fix cart drops the salt and quotes again; now it can be placed
        fake.problems.clear();
        await show(tester, find.text("Fix cart · remove what's not available"), delta: -200);
        await tester.tap(find.text("Fix cart · remove what's not available"));
        await tester.pump(const Duration(milliseconds: 400));
        await tester.pump();
        expect(cart.qtyOf('c_bbbbbbbbbbbbbbbb'), 0);
        expect(find.text('Out of stock'), findsNothing);

        // address first
        final place = find.text('Place order · ₹510');
        await show(tester, place);
        await tester.tap(place);
        await tester.pump();
        expect(find.text('Add your delivery address.'), findsOneWidget);
        expect(fake.placed, isEmpty);
        await settle(tester);

        await show(tester, find.widgetWithText(TextField, 'Address'), delta: -200);
        await tester.enterText(find.widgetWithText(TextField, 'Address'), 'Flat 12, Tower B');
        FocusManager.instance.primaryFocus?.unfocus();
        await tester.pump(const Duration(seconds: 1));
        await show(tester, place);
        await tester.tap(place);
        await tester.pump();
        await tester.pumpAndSettle();
        expect(fake.placed.single['payment'], 'upi');
        expect(fake.placed.single['address'], 'Flat 12, Tower B');
        expect(fake.placed.single['expectSubtotal'], 490);
        expect(fake.placed.single['lat'], 12.91);
        expect(cart.isEmpty, isTrue);
        expect(find.text('Order placed! Shops near you are packing it.'), findsOneWidget);
        expect(find.text('Order ND-100007'), findsOneWidget);
        expect(tester.takeException(), isNull);
        await settle(tester);
      }
    });

    testWidgets('checkout: server errors as they are; cart_changed quotes again', (tester) async {
      final fake = _Fake()..placeError = ApiException('cart_changed', 'Prices changed. Check your cart and try again.', 409);
      final cart = newCart()
        ..clear()
        ..set('SP1', _atta, 1);
      await render(tester, StoreCheckoutScreen(store: const StoreInfo(code: 'SP1', area: 'HSR Layout'), cart: cart, client: fake, appStore: store));
      await tester.pump(const Duration(milliseconds: 400));
      await tester.pump();
      await tester.enterText(find.widgetWithText(TextField, 'Address'), 'Flat 12, Tower B');
      final quotes = fake.quotes.length;
      final place = find.text('Place order · ₹265');
      await show(tester, place);
      await tester.tap(place);
      await tester.pump();
      await tester.pump();
      expect(find.text('Prices changed. Check your cart and try again.'), findsOneWidget);
      expect(fake.quotes.length, greaterThan(quotes));
      expect(cart.qtyOf(_atta.id), 1, reason: 'the cart stays');
      expect(tester.takeException(), isNull);
      await settle(tester);
    });

    testWidgets('store order: steps, code, captain, not charged lines, UPI, cancel', (tester) async {
      for (final b in [Brightness.light, Brightness.dark]) {
        final fake = _Fake()..order = _storeOrderJson(status: 'ready', rider: {'number': 'CPT-1001', 'name': 'Ravi'}, payment: 'upi', payTo: 'neighbordoor@upi', unavailable: true, canCancel: false);
        await render(tester, StoreOrderScreen(key: UniqueKey(), id: 'ND-100007', client: fake, store: store), b: b);
        await tester.pump();
        expect(find.text('NeighborDoor · Captain collecting'), findsOneWidget);
        for (final s in ['Placed', 'Packing', 'Packed', 'On the way', 'Delivered']) {
          expect(find.text(s), findsOneWidget);
        }
        expect(find.text('Share this code with the captain when your order arrives'), findsOneWidget);
        expect(find.textContaining('is collecting your order from the shops.'), findsOneWidget);
        await show(tester, find.text('Not available · not charged'));
        expect(find.text('Not available · not charged'), findsOneWidget);
        await show(tester, find.text('neighbordoor@upi'));
        expect(find.text('Pay NeighborDoor. After you pay, we mark the order as paid.'), findsOneWidget);
        expect(find.text('Cancel order'), findsNothing);
        expect(tester.takeException(), isNull);
        await settle(tester);
      }

      // no UPI set up; then cancel while it's still placed
      final fake = _Fake()..order = _storeOrderJson(payment: 'upi');
      await render(tester, StoreOrderScreen(key: UniqueKey(), id: 'ND-100007', client: fake, store: store));
      await tester.pump();
      await show(tester, find.text("UPI isn't set up yet. Please pay the captain in cash."));
      await show(tester, find.text('Cancel order'));
      await tester.tap(find.text('Cancel order'));
      await tester.pumpAndSettle();
      await tester.enterText(find.byType(TextField), 'Ordered by mistake');
      await tester.tap(find.text('Yes, cancel order'));
      await tester.pump();
      await tester.pump();
      expect(fake.cancels, [('ND-100007', 'Ordered by mistake')]);
      expect(find.text('Order cancelled.'), findsOneWidget);
      await show(tester, find.text('You cancelled this order'), delta: -200);
      expect(find.text('Ordered by mistake'), findsWidgets);
      expect(tester.takeException(), isNull);
      await settle(tester);
    });

    testWidgets('My orders lists store orders; a notification number that is a store order opens it', (tester) async {
      final fake = _Fake();
      await render(tester, MyOrdersScreen(client: fake, store: store));
      await tester.pump();
      expect(find.text('⚡ NeighborDoor'), findsOneWidget);
      expect(find.textContaining('ND-100007 · 3 items'), findsOneWidget);
      expect(find.text('Placed'), findsOneWidget);
      await tester.tap(find.text('⚡ NeighborDoor'));
      await tester.pumpAndSettle();
      expect(find.text('NeighborDoor · Placed'), findsOneWidget);
      await settle(tester);

      // GET /orders/{id} says not_found: try the store order
      await render(tester, OrderScreen(key: UniqueKey(), id: 'ND-100007', client: fake, store: store));
      await tester.pumpAndSettle();
      expect(find.text('NeighborDoor · Placed'), findsOneWidget);
      expect(tester.takeException(), isNull);
      fake.storeOrderMissing = true;
      await render(tester, OrderScreen(key: UniqueKey(), id: 'ND-100008', client: fake, store: store));
      await tester.pumpAndSettle();
      expect(find.text('This order is not available.'), findsOneWidget);
      await settle(tester);
    });

    testWidgets('Seller Hub Bags: badge, account, pickup code, Packed, Can\'t supply needs a reason', (tester) async {
      for (final b in [Brightness.light, Brightness.dark]) {
        final fake = _Fake();
        store.me = Me.parse({'id': 'u_2', 'nick': 'Sharma', 'area': 'HSR Layout', 'lat': 12.91, 'lng': 77.64, 'mode': 'shop'});
        await render(tester, SellerHub(key: UniqueKey(), client: fake), b: b);
        await tester.pump();
        expect(find.text('Bags'), findsOneWidget);
        expect(hubBagsToPack.value, 1);
        expect(find.descendant(of: find.byType(Badge), matching: find.text('1')), findsOneWidget);
        await tester.tap(find.text('Bags'));
        await tester.pumpAndSettle();
        expect(find.text('NEIGHBORDOOR ACCOUNT'), findsOneWidget);
        expect(find.text('NeighborDoor owes you ₹1,200'), findsOneWidget);
        expect(find.text('Your share of every delivered bag is added here. NeighborDoor pays it out every week.'), findsOneWidget);
        expect(find.text('ND-100007 · G-1001'), findsOneWidget);
        expect(find.text('To pack'), findsOneWidget);
        expect(find.text('Your share ₹460'), findsOneWidget);
        expect(find.text('7319'), findsOneWidget);
        expect(find.text('Read it out to the NeighborDoor captain who shows order ND-100007.'), findsOneWidget);
        expect(tester.takeException(), isNull);

        // Can't supply: a reason of 3+ letters first
        await show(tester, find.widgetWithText(OutlinedButton, "Can't supply"));
        await tester.tap(find.widgetWithText(OutlinedButton, "Can't supply"));
        await tester.pump();
        expect(find.text("WHAT CAN'T YOU SUPPLY?"), findsOneWidget);
        expect(find.text("We'll try another shop for these items."), findsOneWidget);
        await show(tester, find.widgetWithText(FilledButton, "Can't supply"));
        await tester.tap(find.widgetWithText(FilledButton, "Can't supply"));
        await tester.pump();
        expect(find.text('Say what you can\'t supply (for example: atta finished).'), findsOneWidget);
        expect(fake.bagActions, isEmpty);
        await settle(tester);
        await tester.tap(find.text('Back'));
        await tester.pump();

        // Packed
        await show(tester, find.text('Packed'));
        await tester.tap(find.text('Packed'));
        await tester.pump();
        await tester.pump();
        expect(fake.bagActions, [('ND-100007', 'packed', '')]);
        expect(find.text('Packed. A captain will come for it with this order number.'), findsOneWidget);
        expect(find.text('Packed · waiting for captain'), findsOneWidget);
        expect(hubBagsToPack.value, 0);
        await settle(tester);

        // the remaining button sends the reason
        await show(tester, find.widgetWithText(OutlinedButton, "Can't supply"));
        await tester.tap(find.widgetWithText(OutlinedButton, "Can't supply"));
        await tester.pump();
        await tester.enterText(find.byType(TextField), 'Atta finished');
        await show(tester, find.widgetWithText(FilledButton, "Can't supply"));
        await tester.tap(find.widgetWithText(FilledButton, "Can't supply"));
        await tester.pump();
        await tester.pump();
        expect(fake.bagActions.last, ('ND-100007', 'cant_supply', 'Atta finished'));
        expect(find.text("Okay. We'll try another shop for those items."), findsOneWidget);
        expect(find.text("Couldn't supply"), findsOneWidget);
        expect(find.text('You said: “Atta finished”'), findsOneWidget);
        expect(tester.takeException(), isNull);
        await settle(tester);
      }
    });

    testWidgets('Seller Hub Bags: empty and a ledger with rows', (tester) async {
      final fake = _Fake()
        ..bags = []
        ..toPack = 0
        ..ledgerBalance = -40
        ..ledgerRows = [
          {'kind': 'shop_share', 'order': 'ND-100007', 'note': '', 'amount': 460, 'at': 1},
          {'kind': 'settlement', 'order': '', 'note': 'Paid by UPI', 'amount': -500, 'at': 2},
        ];
      store.me = Me.parse({'id': 'u_2', 'nick': 'Sharma', 'area': 'HSR Layout', 'lat': 12.91, 'lng': 77.64, 'mode': 'shop'});
      await render(tester, SellerHub(client: fake));
      await tester.pump();
      await tester.tap(find.text('Bags'));
      await tester.pumpAndSettle();
      expect(find.byType(Badge), findsWidgets);
      expect(find.text('You owe NeighborDoor ₹40'), findsOneWidget);
      expect(find.text('Order share · ND-100007'), findsOneWidget);
      expect(find.text('+₹460'), findsOneWidget);
      expect(find.text('Settlement · Paid by UPI'), findsOneWidget);
      expect(find.text('−₹500'), findsOneWidget);
      expect(find.text('No bags yet'), findsOneWidget);
      expect(tester.takeException(), isNull);
      await settle(tester);
    });
  });
}
