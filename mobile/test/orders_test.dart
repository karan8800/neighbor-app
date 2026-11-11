import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/prefs.dart';
import 'package:neighbor/core/store.dart';
import 'package:neighbor/features/accounts/hub_orders.dart';
import 'package:neighbor/features/bazaar/bazaar_api.dart';
import 'package:neighbor/features/bazaar/bazaar_home.dart';
import 'package:neighbor/features/bazaar/bazaar_models.dart';
import 'package:neighbor/features/bazaar/cart.dart';
import 'package:neighbor/features/bazaar/cart_screen.dart';
import 'package:neighbor/features/bazaar/order_models.dart';
import 'package:neighbor/features/bazaar/order_screen.dart';
import 'package:neighbor/features/bazaar/product_screen.dart';
import 'package:neighbor/features/bazaar/shop_screen.dart';
import 'package:neighbor/ui/theme.dart';
import 'package:neighbor/ui/widgets.dart';

// Bazaar orders on the phone: the cart, the quote, checkout, the order page and the Seller Hub.

final _vertical = find.byWidgetPredicate((w) => w is Scrollable && w.axisDirection == AxisDirection.down).first;

/// The vertical list inside a pushed page (the page underneath still has its own list in the tree).
Finder _verticalIn(Type page) => find.descendant(of: find.byType(page), matching: find.byWidgetPredicate((w) => w is Scrollable && w.axisDirection == AxisDirection.down)).first;

const _photo = 'abcdefghijklmnopqrstuvwxyz234567';

Map<String, dynamic> _shopJson({String id = 's_1', String name = 'Sharma Kirana', bool open = true}) =>
    {'id': id, 'name': name, 'category': 'grocery', 'area': 'Sector 15', 'logo': '', 'isOpen': open, 'distanceM': 800};

Map<String, dynamic> _productJson({String id = 'g_1', String name = 'Aashirvaad Atta', int price = 45, bool inStock = true, String shopId = 's_1', String shopName = 'Sharma Kirana'}) => {
      'id': id,
      'name': name,
      'brand': 'Aashirvaad',
      'category': 'grocery',
      'unit': '1 kg',
      'price': price,
      'mrp': price + 5,
      'inStock': inStock,
      'photo': '',
      'photos': <String>[],
      'shop': _shopJson(id: shopId, name: shopName),
    };

ProductCard _atta() => ProductCard.parse(_productJson())!;
ProductCard _milk() => ProductCard.parse(_productJson(id: 'g_2', name: 'Amul Milk', price: 20))!;
const _sharma = CartShop(id: 's_1', name: 'Sharma Kirana');
const _gupta = CartShop(id: 's_2', name: 'Gupta Store');

/// An order the way orders.go sends it; [seller] adds the seller view's fields.
Map<String, dynamic> _orderJson({
  String id = 'ND-100001',
  String status = 'placed',
  String fulfilment = 'delivery',
  String payment = 'cash',
  String payState = 'unpaid',
  bool seller = false,
  List<String>? actions,
  String cancelReason = '',
  String cancelledBy = '',
}) {
  final now = DateTime.now().millisecondsSinceEpoch;
  final open = status != 'delivered' && status != 'cancelled' && status != 'rejected';
  final m = <String, dynamic>{
    'id': id,
    'status': status,
    'fulfilment': fulfilment,
    'open': open,
    'subtotal': 110,
    'deliveryFee': fulfilment == 'delivery' ? 20 : 0,
    'appFee': 0,
    'total': fulfilment == 'delivery' ? 130 : 110,
    'payment': {'method': payment, 'state': payState, 'paidAt': payState == 'paid' ? now : null},
    'items': [
      {'product': 'g_1', 'name': 'Aashirvaad Atta', 'unit': '1 kg', 'photo': '', 'price': 45, 'qty': 2, 'lineTotal': 90},
      {'product': 'g_2', 'name': 'Amul Milk', 'unit': '500 ml', 'photo': _photo, 'price': 20, 'qty': 1, 'lineTotal': 20},
    ],
    'note': 'Ring twice',
    'cancelReason': cancelReason,
    'cancelledBy': cancelledBy,
    'createdAt': now - 60000,
    'acceptedAt': status == 'placed' ? null : now - 30000,
    'readyAt': null,
    'outAt': null,
    'deliveredAt': null,
    'closedAt': open ? null : now,
    'shop': {'id': 's_1', 'name': 'Sharma Kirana', 'logo': '', 'area': 'Sector 15', if (!seller) 'address': 'Shop 4, Main Market'},
  };
  if (fulfilment == 'delivery') {
    m['address'] = 'Flat 12, Tower B';
    m['landmark'] = 'Near the park';
  }
  if (seller) {
    m['customer'] = {'name': 'Asha', 'area': 'Sector 15'};
    if (fulfilment == 'delivery') {
      m['dropLat'] = 28.41;
      m['dropLng'] = 77.31;
      m['distanceM'] = 800;
    }
    m['actions'] = actions ??
        switch (status) {
          'placed' => ['accept', 'reject'],
          'accepted' => ['ready', 'reject'],
          'ready' => fulfilment == 'delivery' ? ['out', 'reject', 'paid'] : ['delivered', 'reject', 'paid'],
          'out' => ['delivered', 'paid'],
          'delivered' => payState == 'paid' ? <String>[] : ['paid'],
          _ => <String>[],
        };
  } else {
    if (fulfilment == 'delivery' && open) m['otp'] = '4826';
    if (payment == 'upi' && payState == 'unpaid') m['payTo'] = 'sharma@upi';
    m['canCancel'] = status == 'placed' || status == 'accepted';
  }
  return m;
}

class _Fake extends BazaarClient {
  _Fake({this.homeData});
  BazaarHomeData? homeData;

  /// The one order both sides talk about; actions move it along.
  String status = 'placed', payState = 'unpaid', fulfilment = 'delivery', payment = 'cash';
  String cancelReason = '', cancelledBy = '';

  /// What the quote answers with per product id: `problem` for that line.
  final problems = <String, String>{};
  bool shopOpen = true;
  Object? placeError;
  final quotes = <Map<String, dynamic>>[];
  final placed = <Map<String, dynamic>>[];
  final cancelled = <(String, String)>[];
  final actions = <(String, String, String, String)>[];
  final views = <String>[];

  Map<String, dynamic> _order({bool seller = false}) => _orderJson(
        status: status,
        fulfilment: fulfilment,
        payment: payment,
        payState: payState,
        seller: seller,
        cancelReason: cancelReason,
        cancelledBy: cancelledBy,
      );

  @override
  Future<bool> shopHome() async => true;

  @override
  Future<int?> orderDeliveryFee() async => 20;

  @override
  Future<BazaarHomeData> home() async => homeData ?? const BazaarHomeData();

  @override
  Future<ProductCard> product(String id) async => id == 'g_2' ? _milk() : _atta();

  @override
  Future<ShopPage> shop(String id) async => ShopPage.parse({
        'shop': {..._shopJson(id: id, name: id == 's_2' ? 'Gupta Store' : 'Sharma Kirana'), 'status': 'active'},
        'products': [
          // the shop page's products don't carry their shop (like the server's answer)
          {..._productJson(id: id == 's_2' ? 'g_9' : 'g_1', name: id == 's_2' ? 'Tata Salt' : 'Aashirvaad Atta'), 'shop': null},
          {..._productJson(id: 'g_8', name: 'Sold out thing', inStock: false), 'shop': null},
        ],
        'mine': false,
      })!;

  @override
  Future<Quote> quote(Map<String, dynamic> cart) async {
    quotes.add(cart);
    final items = <Map<String, dynamic>>[];
    var subtotal = 0;
    for (final it in (cart['items'] as List).cast<Map<String, dynamic>>()) {
      final id = it['product'] as String;
      final qty = it['qty'] as int;
      final p = id == 'g_2' ? _productJson(id: 'g_2', name: 'Amul Milk', price: 20) : _productJson();
      final problem = problems[id] ?? '';
      final available = problem.isEmpty;
      if (available) subtotal += (p['price'] as int) * qty;
      items.add({...p, 'qty': qty, 'available': available, 'lineTotal': (p['price'] as int) * qty, if (problem.isNotEmpty) 'problem': problem});
    }
    final fee = cart['fulfilment'] == 'pickup' ? 0 : 20;
    return Quote.parse({
      'shop': {'id': 's_1', 'name': 'Sharma Kirana', 'isOpen': shopOpen, 'live': true},
      'items': items,
      'subtotal': subtotal,
      'deliveryFee': fee,
      'appFee': 0,
      'total': subtotal + fee,
      'ok': shopOpen && problems.isEmpty,
    })!;
  }

  @override
  Future<Order> placeOrder(Map<String, dynamic> cart) async {
    placed.add(cart);
    final e = placeError;
    if (e != null) throw e;
    fulfilment = cart['fulfilment'] as String;
    payment = cart['payment'] as String;
    return Order.parse(_order())!;
  }

  @override
  Future<List<Order>> myOrders() async => [Order.parse(_order())!];

  @override
  Future<Order> myOrder(String id) async => Order.parse(_order())!;

  @override
  Future<Order> cancelOrder(String id, {String reason = ''}) async {
    cancelled.add((id, reason));
    status = 'cancelled';
    cancelledBy = 'customer';
    cancelReason = reason;
    return Order.parse(_order())!;
  }

  @override
  Future<HubOrdersPage> shopOrders({String view = 'new'}) async {
    views.add(view);
    final inView = switch (view) {
      'new' => status == 'placed',
      'preparing' => status == 'accepted',
      'ready' => status == 'ready' || status == 'out',
      'done' => status == 'delivered' || status == 'cancelled' || status == 'rejected',
      _ => true,
    };
    final open = status != 'delivered' && status != 'cancelled' && status != 'rejected';
    return HubOrdersPage.parse({
      'view': view,
      'items': [if (inView) _order(seller: true)],
      'counts': {'new': status == 'placed' ? 1 : 0, 'preparing': status == 'accepted' ? 1 : 0, 'ready': status == 'ready' || status == 'out' ? 1 : 0, 'pending': open ? 1 : 0, 'done': open ? 0 : 1},
      'today': {'orders': 3, 'sales': 560, 'pending': open ? 1 : 0},
    });
  }

  @override
  Future<Order> shopOrder(String id) async => Order.parse(_order(seller: true))!;

  /// The next action answers 409 wrong_step (the order moved on elsewhere).
  bool wrongStep = false;

  @override
  Future<Order> shopOrderAction(String id, String action, {String reason = '', String otp = ''}) async {
    if (wrongStep) {
      wrongStep = false;
      throw ApiException('wrong_step', "That step doesn't fit this order right now. Refresh and try again.", 409);
    }
    actions.add((id, action, reason, otp));
    switch (action) {
      case 'accept':
        status = 'accepted';
      case 'ready':
        status = 'ready';
      case 'out':
        status = 'out';
      case 'delivered':
        if (fulfilment == 'delivery' && otp != '4826') throw ApiException('otp_wrong', 'Ask the customer for their 4-digit delivery code.', 409);
        status = 'delivered';
      case 'reject':
        status = 'rejected';
        cancelledBy = 'seller';
        cancelReason = reason;
      case 'paid':
        payState = 'paid';
    }
    return Order.parse(_order(seller: true))!;
  }
}

void main() {
  final store = AppStore.instance;
  setUp(() {
    store.me = Me.parse({'id': 'u_1', 'nick': 'Asha', 'area': 'Sector 15', 'lat': 28.4, 'lng': 77.3});
    Prefs.instance.set('cart_test', null);
  });

  Cart newCart() => Cart(prefs: Prefs.instance, key: 'cart_test');

  group('cart', () {
    test('add, stepper, remove and totals', () {
      final c = newCart();
      expect(c.isEmpty, isTrue);
      expect(c.add(_atta(), _sharma), CartAddResult.added);
      expect(c.add(_atta(), _sharma), CartAddResult.added);
      expect(c.add(_milk(), _sharma), CartAddResult.added);
      expect(c.shop!.name, 'Sharma Kirana');
      expect(c.qtyOf('g_1'), 2);
      expect(c.qtyOf('g_2'), 1);
      expect(c.qtyOf('nope'), 0);
      expect(c.count, 3);
      expect(c.total, 110);
      expect(c.toRequest(), {
        'shop': 's_1',
        'items': [
          {'product': 'g_1', 'qty': 2},
          {'product': 'g_2', 'qty': 1},
        ],
      });
      c.setQty('g_1', 1);
      expect(c.total, 65);
      c.setQty('g_1', 99); // clamped to 50
      expect(c.qtyOf('g_1'), 50);
      c.setQty('g_1', 0); // 0 removes
      expect(c.qtyOf('g_1'), 0);
      c.remove('g_2');
      expect(c.isEmpty, isTrue);
      expect(c.shop, isNull);
      expect(c.count, 0);
    });

    test('one shop per cart, and the limits', () {
      final c = newCart();
      c.add(_atta(), _sharma);
      expect(c.accepts('s_1'), isTrue);
      expect(c.accepts('s_2'), isFalse);
      final salt = ProductCard.parse(_productJson(id: 'g_9', name: 'Tata Salt', shopId: 's_2', shopName: 'Gupta Store'))!;
      expect(c.add(salt, _gupta), CartAddResult.otherShop);
      expect(c.qtyOf('g_9'), 0);
      c.startNew(salt, _gupta);
      expect(c.shop!.id, 's_2');
      expect(c.lines.single.product, 'g_9');
      expect(c.accepts('s_1'), isFalse);
      c.clear();
      expect(c.accepts('s_1'), isTrue);
      // 50 of one item, 30 different items
      for (var i = 0; i < 50; i++) {
        expect(c.add(_atta(), _sharma), CartAddResult.added);
      }
      expect(c.add(_atta(), _sharma), CartAddResult.maxQty);
      for (var i = 1; i < 30; i++) {
        expect(c.add(ProductCard.parse(_productJson(id: 'p_$i', name: 'Item $i'))!, _sharma), CartAddResult.added);
      }
      expect(c.add(ProductCard.parse(_productJson(id: 'p_x', name: 'One more'))!, _sharma), CartAddResult.tooMany);
      expect(c.lines, hasLength(30));
    });

    test('is kept on the phone and read back', () {
      final c = newCart();
      c.add(_atta(), _sharma);
      c.add(_milk(), _sharma);
      c.setQty('g_1', 3);
      final again = newCart();
      expect(again.shop!.name, 'Sharma Kirana');
      expect(again.qtyOf('g_1'), 3);
      expect(again.lines.map((l) => l.name), ['Aashirvaad Atta', 'Amul Milk']);
      expect(again.total, 155);
      again.clear();
      expect(newCart().isEmpty, isTrue);
      // junk on disk is ignored
      Prefs.instance.set('cart_test', {
        'shop': {'id': 's_1', 'name': 'Sharma Kirana'},
        'items': [
          {'product': 'g_1', 'name': 'Atta', 'price': 45, 'qty': 0},
          {'product': 'g_1', 'name': 'Atta', 'price': 45, 'qty': 2},
          {'product': 'g_1', 'name': 'Atta again', 'price': 45, 'qty': 1},
          'junk',
          {'product': '<bad>', 'name': 'X', 'price': 1, 'qty': 1},
        ],
      });
      final fixed = newCart();
      expect(fixed.lines, hasLength(1));
      expect(fixed.qtyOf('g_1'), 2);
      Prefs.instance.set('cart_test', {'shop': null, 'items': []});
      expect(newCart().isEmpty, isTrue);
    });
  });

  group('quote and order parsing', () {
    test('quote lines, problem labels and fix cart', () {
      final q = Quote.parse({
        'shop': {'id': 's_1', 'name': 'Sharma Kirana', 'isOpen': true, 'live': true},
        'items': [
          {..._productJson(), 'qty': 2, 'available': true, 'lineTotal': 90},
          {..._productJson(id: 'g_2', name: 'Amul Milk', price: 20), 'qty': 3, 'available': false, 'problem': 'only_1_left', 'lineTotal': 60},
          {..._productJson(id: 'g_3', name: 'Eggs', price: 60), 'qty': 1, 'available': false, 'problem': 'out_of_stock'},
          {..._productJson(id: 'g_4', name: 'Old thing', price: 10), 'qty': 1, 'available': false, 'problem': 'removed'},
        ],
        'subtotal': 90,
        'deliveryFee': 20,
        'appFee': 0,
        'total': 110,
        'ok': false,
      })!;
      expect(q.shopName, 'Sharma Kirana');
      expect(q.lines, hasLength(4));
      expect(q.lines[0].problemLabel, '');
      expect(q.lines[1].problemLabel, 'Only 1 left');
      expect(q.lines[1].onlyLeft, 1);
      expect(q.lines[2].problemLabel, 'Out of stock');
      expect(q.lines[3].problemLabel, 'No longer available');
      expect(quoteProblemLabel('something_else'), 'Not available');
      expect(q.problems.map((l) => l.card.id), ['g_2', 'g_3', 'g_4']);
      expect(q.total, 110);
      expect(q.ok, isFalse);
      expect(Quote.parse({'items': <Object>[]}), isNull); // no shop id

      final c = newCart();
      c.add(_atta(), _sharma);
      c.setQty('g_1', 2);
      c.add(_milk(), _sharma);
      c.setQty('g_2', 3);
      c.add(ProductCard.parse(_productJson(id: 'g_3', name: 'Eggs', price: 60))!, _sharma);
      c.add(ProductCard.parse(_productJson(id: 'g_4', name: 'Old thing', price: 10))!, _sharma);
      expect(fixCart(c, q), 3);
      expect(c.qtyOf('g_1'), 2);
      expect(c.qtyOf('g_2'), 1);
      expect(c.qtyOf('g_3'), 0);
      expect(c.qtyOf('g_4'), 0);
      expect(fixCart(c, q), 0); // already fixed
    });

    test('customer and seller views, with nulls', () {
      final o = Order.parse(_orderJson(payment: 'upi'))!;
      expect(o.id, 'ND-100001');
      expect(o.status, 'placed');
      expect(o.isDelivery, isTrue);
      expect(o.open, isTrue);
      expect(o.total, 130);
      expect(o.count, 3);
      expect(o.items[1].photo, _photo);
      expect(o.items[0].lineTotal, 90);
      expect(o.otp, '4826');
      expect(o.payTo, 'sharma@upi');
      expect(o.canCancel, isTrue);
      expect(o.shop.address, 'Shop 4, Main Market');
      expect(o.acceptedAt, isNull);
      expect(o.closedAt, isNull);
      expect(o.paidAt, isNull);
      expect(o.actions, isEmpty);
      expect(o.customerName, '');
      expect(o.statusLabel, 'Placed');

      final s = Order.parse(_orderJson(status: 'ready', seller: true))!;
      expect(s.customerName, 'Asha');
      expect(s.customerArea, 'Sector 15');
      expect(s.distanceM, 800);
      expect(s.dropLat, 28.41);
      expect(s.actions, ['out', 'reject', 'paid']);
      expect(s.otp, '');
      expect(s.payTo, '');
      expect(s.canCancel, isFalse);
      expect(s.statusLabel, 'Packed');
      expect(Order.parse(_orderJson(status: 'ready', fulfilment: 'pickup'))!.statusLabel, 'Ready for pickup');
      expect(Order.parse(_orderJson(status: 'delivered', fulfilment: 'pickup'))!.statusLabel, 'Picked up');
      expect(Order.parse(_orderJson(status: 'out'))!.statusLabel, 'On the way');

      // missing and bad fields
      final bare = Order.parse({'id': 'ND-7', 'status': 'weird', 'payment': null, 'items': null, 'shop': null, 'otp': 'abcd', 'payTo': 'not a upi', 'actions': ['accept', 'fly']})!;
      expect(bare.status, 'placed');
      expect(bare.fulfilment, 'delivery');
      expect(bare.items, isEmpty);
      expect(bare.payMethod, 'cash');
      expect(bare.payState, 'unpaid');
      expect(bare.otp, '');
      expect(bare.payTo, '');
      expect(bare.actions, ['accept']);
      expect(bare.shop.name, '');
      expect(bare.createdAt, 0);
      expect(Order.parse({'status': 'placed'}), isNull);
      expect(Order.parse(null), isNull);
      expect(Order.list(['junk', _orderJson()]), hasLength(1));
    });

    test('hub page: counts and today', () {
      final p = HubOrdersPage.parse({
        'view': 'preparing',
        'items': [_orderJson(status: 'accepted', seller: true)],
        'counts': {'new': 2, 'preparing': 1, 'ready': 0, 'pending': 3},
        'today': {'orders': 5, 'sales': 1230, 'pending': 3},
      });
      expect(p.view, 'preparing');
      expect(p.items.single.status, 'accepted');
      expect(p.count('new'), 2);
      expect(p.count('done'), 0);
      expect(p.todayOrders, 5);
      expect(p.todaySales, 1230);
      expect(p.pending, 3);
      expect(HubOrdersPage.parse(null).view, 'new');
      expect(HubOrdersPage.parse({'view': 'nope'}).view, 'new');
    });
  });

  group('labels', () {
    test('stepper steps: delivery vs pickup', () {
      expect(orderSteps('delivery').map((s) => s.$2), ['Placed', 'Accepted', 'Packed', 'On the way', 'Delivered']);
      expect(orderSteps('pickup').map((s) => s.$2), ['Placed', 'Accepted', 'Ready', 'Picked up']);
      expect(orderStepIndex(Order.parse(_orderJson(status: 'out'))!), 3);
      expect(orderStepIndex(Order.parse(_orderJson(status: 'delivered', fulfilment: 'pickup'))!), 3);
      expect(orderStepIndex(Order.parse(_orderJson(status: 'placed'))!), 0);
      expect(orderStepIndex(Order.parse(_orderJson(status: 'cancelled'))!), -1);
      expect(orderStepIndex(Order.parse(_orderJson(status: 'rejected'))!), -1);
    });

    test('seller action labels', () {
      expect(sellerActionLabel('accept', 'delivery'), 'Accept');
      expect(sellerActionLabel('ready', 'delivery'), 'Mark packed');
      expect(sellerActionLabel('ready', 'pickup'), 'Ready for pickup');
      expect(sellerActionLabel('out', 'delivery'), 'Out for delivery');
      expect(sellerActionLabel('delivered', 'delivery'), 'Delivered');
      expect(sellerActionLabel('reject', 'pickup'), 'Reject');
      expect(sellerActionLabel('paid', 'pickup'), 'Mark paid');
    });

    test('items summary', () {
      final o = Order.parse(_orderJson())!;
      expect(orderItemsSummary(o.items), '2× Aashirvaad Atta, 1× Amul Milk');
      expect(orderItemsSummary(const []), '');
    });
  });

  group('screens at 360 x 640', () {
    Future<void> render(WidgetTester tester, Widget home, {Brightness b = Brightness.light}) async {
      await tester.binding.setSurfaceSize(const Size(360, 640));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      // a fresh app each time: pages pushed by the previous pass must not stay on the navigator
      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pumpWidget(AppScope(
        store: store,
        child: MaterialApp(navigatorKey: navigatorKey, theme: buildTheme(b), home: home),
      ));
      await tester.pump();
      await tester.pump();
    }

    /// Lets toast and settings-file timers finish so no timer is pending at the end.
    Future<void> settle(WidgetTester tester) => tester.pump(const Duration(seconds: 8));

    testWidgets('product page: add to cart, stepper and the cart bar, light and dark', (tester) async {
      for (final b in [Brightness.light, Brightness.dark]) {
        final cart = newCart();
        final fake = _Fake();
        await render(tester, ProductScreen(key: UniqueKey(), id: 'g_1', client: fake, cart: cart), b: b);
        await tester.scrollUntilVisible(find.text('Add to cart'), 200, scrollable: _vertical);
        await tester.ensureVisible(find.text('Add to cart'));
        await tester.pump();
        expect(find.text('Add to cart'), findsOneWidget);
        expect(find.text('View cart'), findsNothing);
        await tester.tap(find.text('Add to cart'));
        await tester.pump();
        expect(cart.qtyOf('g_1'), 1);
        expect(find.text('Add to cart'), findsNothing);
        expect(find.text('1'), findsOneWidget);
        expect(find.text('1 item · ₹45'), findsOneWidget);
        expect(find.text('View cart'), findsOneWidget);
        // the bar took some height: bring the stepper back into view
        await tester.ensureVisible(find.byTooltip('Add one'));
        await tester.pump();
        await tester.tap(find.byTooltip('Add one'));
        await tester.pump();
        expect(cart.qtyOf('g_1'), 2);
        expect(find.text('2 items · ₹90'), findsOneWidget);
        await tester.ensureVisible(find.byTooltip('Remove one'));
        await tester.pump();
        await tester.tap(find.byTooltip('Remove one'));
        await tester.pump();
        await tester.tap(find.byTooltip('Remove one'));
        await tester.pump();
        expect(cart.isEmpty, isTrue);
        expect(find.text('Add to cart'), findsOneWidget);
        expect(find.text('View cart'), findsNothing);
        expect(tester.takeException(), isNull);
        await settle(tester);
      }
    });

    testWidgets('shop page: cards add with the page\'s shop; another shop asks "Start a new cart?"', (tester) async {
      final cart = newCart()..add(_atta(), _sharma);
      final fake = _Fake();
      await render(tester, ShopScreen(id: 's_2', client: fake, cart: cart));
      expect(find.text('Gupta Store'), findsWidgets);
      expect(find.text('1 item · ₹45'), findsOneWidget); // the bar shows the other shop's cart
      // the out-of-stock card's "Add" is disabled
      final adds = find.widgetWithText(FilledButton, 'Add');
      expect(adds, findsNWidgets(2));
      expect(tester.widgetList<FilledButton>(adds).where((b) => b.onPressed == null), hasLength(1));
      await tester.tap(adds.first);
      await tester.pumpAndSettle();
      expect(find.text('Start a new cart?'), findsOneWidget);
      expect(find.text('Your cart has items from Sharma Kirana. Start a new cart?'), findsOneWidget);
      await tester.tap(find.text('Keep cart'));
      await tester.pumpAndSettle();
      expect(cart.shop!.id, 's_1');
      expect(cart.qtyOf('g_9'), 0);
      await tester.tap(adds.first);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Start new cart'));
      await tester.pumpAndSettle();
      expect(cart.shop!.id, 's_2');
      expect(cart.qtyOf('g_1'), 0);
      expect(cart.qtyOf('g_9'), 1);
      expect(find.text('1 item · ₹45'), findsOneWidget);
      expect(tester.takeException(), isNull);
      await settle(tester);
    });

    testWidgets('checkout: live quote, fix cart, and placing an order opens it', (tester) async {
      for (final b in [Brightness.light, Brightness.dark]) {
        final cart = newCart()
          ..add(_atta(), _sharma)
          ..add(_atta(), _sharma)
          ..add(_milk(), _sharma);
        final fake = _Fake()..problems['g_2'] = 'only_0_left';
        fake.problems['g_2'] = 'out_of_stock';
        await render(tester, CartScreen(key: UniqueKey(), cart: cart, client: fake, store: store), b: b);
        await tester.pump();
        expect(find.text('Your cart'), findsOneWidget);
        expect(find.text('From Sharma Kirana'), findsOneWidget);
        expect(fake.quotes.single['fulfilment'], 'delivery');
        expect(find.text('Out of stock'), findsOneWidget);
        expect(find.text('Fix cart'), findsOneWidget);
        // the "Place order" button waits for a clean quote
        final place = find.widgetWithText(FilledButton, 'Place order');
        await tester.scrollUntilVisible(place, 200, scrollable: _vertical);
        expect(tester.widget<FilledButton>(place).onPressed, isNull);
        await tester.scrollUntilVisible(find.text('Fix cart'), -200, scrollable: _vertical);
        fake.problems.clear();
        await tester.tap(find.text('Fix cart'));
        await tester.pump(const Duration(milliseconds: 400)); // the cart changed: re-quote after the debounce
        expect(cart.qtyOf('g_2'), 0);
        expect(cart.qtyOf('g_1'), 2);
        expect(find.text('Cart updated.'), findsOneWidget);
        expect(fake.quotes, hasLength(2));
        await settle(tester); // the toast sits over the bottom of the page
        expect(find.text('Delivery ₹20'), findsOneWidget);
        expect(find.text('Pickup Free'), findsOneWidget);
        await tester.scrollUntilVisible(find.text('₹110'), 200, scrollable: _vertical); // total = 90 + 20
        expect(find.text('₹110'), findsOneWidget);

        // pickup: the server's quote has no fee
        await tester.scrollUntilVisible(find.text('Pickup Free'), -200, scrollable: _vertical);
        await tester.ensureVisible(find.text('Pickup Free'));
        await tester.pump();
        await tester.tap(find.text('Pickup Free'));
        await tester.pump();
        expect(fake.quotes.last['fulfilment'], 'pickup');
        expect(find.text('₹110'), findsNothing);
        await tester.scrollUntilVisible(find.text('Total'), 200, scrollable: _vertical);
        expect(find.text('₹90'), findsWidgets);
        await tester.scrollUntilVisible(find.text('Delivery ₹20'), -200, scrollable: _vertical);
        await tester.ensureVisible(find.text('Delivery ₹20'));
        await tester.pump();
        await tester.tap(find.text('Delivery ₹20'));
        await tester.pump();
        expect(fake.quotes.last['fulfilment'], 'delivery');

        // delivery needs an address; the point comes from the nearby area
        await tester.scrollUntilVisible(place, 200, scrollable: _vertical);
        await tester.ensureVisible(place);
        await tester.pump();
        expect(tester.widget<FilledButton>(place).onPressed, isNotNull);
        await tester.tap(place);
        await tester.pump();
        expect(find.text('Add your delivery address.'), findsOneWidget);
        expect(fake.placed, isEmpty);
        await settle(tester);
        await tester.scrollUntilVisible(find.widgetWithText(TextField, 'Address'), -200, scrollable: _vertical);
        await tester.enterText(find.widgetWithText(TextField, 'Address'), 'Flat 12, Tower B');
        await tester.enterText(find.widgetWithText(TextField, 'Landmark (optional)'), 'Near the park');
        FocusManager.instance.primaryFocus?.unfocus(); // a focused field keeps scrolling itself into view
        await tester.pump();
        expect(find.text('Sector 15'), findsOneWidget); // the current nearby point
        await tester.scrollUntilVisible(place, 200, scrollable: _vertical);
        await tester.ensureVisible(place);
        await tester.pump();
        await tester.tap(place);
        await tester.pump();
        await tester.pump();
        final body = fake.placed.single;
        expect(body['shop'], 's_1');
        expect(body['items'], [
          {'product': 'g_1', 'qty': 2},
        ]);
        expect(body['fulfilment'], 'delivery');
        expect(body['payment'], 'cash');
        expect(body['address'], 'Flat 12, Tower B');
        expect(body['landmark'], 'Near the park');
        expect(body['lat'], 28.4);
        expect(body['lng'], 77.3);
        expect(body['expectSubtotal'], 90); // the subtotal of the quote shown: a price change meanwhile is refused
        expect(cart.isEmpty, isTrue);
        await tester.pumpAndSettle();
        // the order page
        expect(find.text('Order ND-100001'), findsOneWidget);
        expect(find.text('4 8 2 6'), findsOneWidget);
        expect(find.text('Share this code when your order arrives'), findsOneWidget);
        expect(tester.takeException(), isNull);
        await settle(tester);
      }
    });

    testWidgets('checkout: server errors are shown as they are; cart_changed re-quotes', (tester) async {
      final cart = newCart()..add(_atta(), _sharma);
      final fake = _Fake()..placeError = ApiException('cart_changed', "Some items in your cart aren't available any more. Please check your cart.", 409);
      await render(tester, CartScreen(cart: cart, client: fake, store: store));
      await tester.pump();
      await tester.tap(find.text('Pickup Free'));
      await tester.pump();
      final place = find.widgetWithText(FilledButton, 'Place order');
      await tester.scrollUntilVisible(place, 200, scrollable: _vertical);
      await tester.ensureVisible(place);
      await tester.pump();
      await tester.tap(place);
      await tester.pump();
      expect(find.text("Some items in your cart aren't available any more. Please check your cart."), findsOneWidget);
      expect(fake.quotes, hasLength(3)); // start, pickup, and again after cart_changed
      expect(cart.isNotEmpty, isTrue);
      fake.placeError = ApiException('too_far', 'Sharma Kirana delivers within 5 km. Choose pickup or a closer shop.', 409);
      await settle(tester);
      await tester.tap(place);
      await tester.pump();
      expect(find.text('Sharma Kirana delivers within 5 km. Choose pickup or a closer shop.'), findsOneWidget);
      expect(fake.quotes, hasLength(3));
      // a closed shop blocks the button
      fake.shopOpen = false;
      await settle(tester);
      await tester.scrollUntilVisible(find.text('Delivery ₹20'), -200, scrollable: _vertical);
      await tester.ensureVisible(find.text('Delivery ₹20'));
      await tester.pump();
      await tester.tap(find.text('Delivery ₹20'));
      await tester.pump();
      expect(find.text('This shop is closed right now. Try again when it opens.'), findsOneWidget);
      await tester.scrollUntilVisible(place, 200, scrollable: _vertical);
      expect(tester.widget<FilledButton>(place).onPressed, isNull);
      expect(tester.takeException(), isNull);
      await settle(tester);
    });

    testWidgets('order page: OTP, UPI to pay, cancel with a reason, live updates', (tester) async {
      for (final b in [Brightness.light, Brightness.dark]) {
        final fake = _Fake()..payment = 'upi';
        await render(tester, OrderScreen(key: UniqueKey(), id: 'ND-100001', client: fake, store: store), b: b);
        await tester.pump();
        expect(find.text('Placed'), findsWidgets);
        expect(find.text('4 8 2 6'), findsOneWidget);
        expect(find.text('Share this code when your order arrives'), findsOneWidget);
        for (final s in ['Accepted', 'Packed', 'On the way', 'Delivered']) {
          expect(find.text(s), findsOneWidget);
        }
        await tester.scrollUntilVisible(find.text('sharma@upi'), 200, scrollable: _vertical);
        expect(find.text('UPI · Not paid yet'), findsOneWidget);
        expect(find.byTooltip('Copy'), findsOneWidget);
        expect(find.text('Sharma Kirana'), findsOneWidget);
        expect(find.text('Flat 12, Tower B'), findsOneWidget);
        expect(find.text('Amul Milk'), findsOneWidget);

        // the shop accepted it: the WebSocket event refetches the order
        fake.status = 'accepted';
        store.orderChanged('ND-100001');
        await tester.pump();
        await tester.pump();
        await tester.scrollUntilVisible(find.text('Accepted').first, -200, scrollable: _vertical);
        expect(find.text('Accepted'), findsWidgets);

        final cancel = find.widgetWithText(OutlinedButton, 'Cancel order');
        await tester.scrollUntilVisible(cancel, 200, scrollable: _vertical);
        await tester.ensureVisible(cancel);
        await tester.pump();
        await tester.tap(cancel);
        await tester.pumpAndSettle();
        expect(find.text('Cancel this order?'), findsOneWidget);
        await tester.enterText(find.widgetWithText(TextField, 'Reason (optional)'), 'Ordered by mistake');
        await tester.tap(find.widgetWithText(FilledButton, 'Cancel order'));
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 500)); // the dialog's closing animation
        expect(fake.cancelled, [('ND-100001', 'Ordered by mistake')]);
        await tester.scrollUntilVisible(find.text('Cancelled by you'), -200, scrollable: _vertical);
        expect(find.text('Cancelled by you'), findsOneWidget);
        expect(find.text('Reason: Ordered by mistake'), findsOneWidget);
        expect(find.text('4 8 2 6'), findsNothing);
        expect(find.text('Cancel order'), findsNothing);
        expect(tester.takeException(), isNull);
        await settle(tester);
      }
    });

    testWidgets('bazaar home: "Your orders" strip and the cart bar opens the cart', (tester) async {
      final cart = newCart()..add(_atta(), _sharma);
      final fake = _Fake(homeData: BazaarHomeData.parse({'shops': [_shopJson()], 'fresh': [_productJson()]}));
      await render(tester, Scaffold(body: BazaarHome(client: fake, cart: cart, onNeighborRequests: () {})));
      await tester.pump();
      expect(find.text('Your orders'), findsOneWidget);
      expect(find.text('See all'), findsOneWidget);
      expect(find.text('ND-100001 · ₹130'), findsOneWidget);
      expect(find.text('1 item · ₹45'), findsOneWidget);
      await tester.tap(find.text('View cart'));
      await tester.pumpAndSettle();
      expect(find.text('Your cart'), findsOneWidget);
      expect(find.text('From Sharma Kirana'), findsOneWidget);
      expect(tester.takeException(), isNull);
      await settle(tester);
    });

    testWidgets('Seller Hub: the queue, accept, packed, out, the OTP dialog and reject', (tester) async {
      for (final b in [Brightness.light, Brightness.dark]) {
        final fake = _Fake();
        store.me = Me.parse({'id': 'u_2', 'nick': 'Sharma', 'area': 'Sector 15', 'lat': 28.4, 'lng': 77.3, 'mode': 'shop'});
        await render(tester, Scaffold(body: HubOrdersTab(key: UniqueKey(), client: fake, store: store)), b: b);
        await tester.pump();
        expect(find.text("Today's orders"), findsOneWidget);
        expect(find.text('3'), findsOneWidget);
        expect(find.text('₹560'), findsOneWidget);
        expect(find.text('New 1'), findsOneWidget);
        expect(find.text('Preparing 0'), findsOneWidget);
        expect(find.text('Done 0'), findsOneWidget);
        expect(find.text('ND-100001 · 1 min ago'), findsOneWidget);
        expect(find.text('Asha · Sector 15'), findsOneWidget);
        expect(find.text('2× Aashirvaad Atta, 1× Amul Milk'), findsOneWidget);
        expect(find.text('₹130'), findsOneWidget);
        expect(find.text('Delivery · 800 m'), findsOneWidget);
        expect(find.text('Cash · Unpaid'), findsOneWidget);
        expect(tester.takeException(), isNull);

        // the queues ask the server for their view
        await tester.tap(find.text('Preparing 0'));
        await tester.pump();
        await tester.pump();
        expect(fake.views.last, 'preparing');
        expect(find.text('Nothing here right now'), findsOneWidget);
        await tester.tap(find.text('New 1'));
        await tester.pump();
        await tester.pump();

        // open the order and walk it through
        await tester.tap(find.text('Asha · Sector 15'));
        await tester.pumpAndSettle();
        expect(find.text('Order ND-100001'), findsOneWidget);
        expect(find.text('Ring twice'), findsOneWidget);
        expect(find.text('Flat 12, Tower B'), findsOneWidget);
        expect(find.text('Landmark: Near the park'), findsOneWidget);
        final accept = find.widgetWithText(FilledButton, 'Accept');
        await tester.scrollUntilVisible(accept, 200, scrollable: _verticalIn(HubOrderScreen));
        expect(find.text('Reject'), findsOneWidget);
        expect(find.text('Mark packed'), findsNothing);
        await tester.ensureVisible(accept);
        await tester.pump();
        await tester.tap(accept);
        await tester.pump();
        await tester.pump();
        expect(fake.actions.last, ('ND-100001', 'accept', '', ''));
        expect(find.text('Order accepted'), findsOneWidget);
        await settle(tester);
        final packed = find.widgetWithText(FilledButton, 'Mark packed');
        await tester.scrollUntilVisible(packed, 200, scrollable: _verticalIn(HubOrderScreen));
        await tester.ensureVisible(packed);
        await tester.pump();
        await tester.tap(packed);
        await tester.pump();
        await tester.pump();
        expect(fake.actions.last.$2, 'ready');
        await settle(tester);
        final out = find.widgetWithText(FilledButton, 'Out for delivery');
        await tester.scrollUntilVisible(out, 200, scrollable: _verticalIn(HubOrderScreen));
        expect(find.text('Mark paid'), findsOneWidget);
        await tester.ensureVisible(out);
        await tester.pump();
        await tester.tap(out);
        await tester.pump();
        await tester.pump();
        expect(fake.actions.last.$2, 'out');
        await settle(tester);

        // Delivered asks for the customer's code; a wrong one is refused by the server
        final delivered = find.widgetWithText(FilledButton, 'Delivered');
        await tester.scrollUntilVisible(delivered, 200, scrollable: _verticalIn(HubOrderScreen));
        await tester.ensureVisible(delivered);
        await tester.pump();
        await tester.tap(delivered);
        await tester.pumpAndSettle();
        expect(find.text('Ask the customer for their code'), findsOneWidget);
        await tester.enterText(find.byType(TextField).last, '1111');
        await tester.tap(find.widgetWithText(FilledButton, 'Delivered').last);
        await tester.pump();
        await tester.pump();
        expect(fake.actions.last, ('ND-100001', 'delivered', '', '1111'));
        expect(find.text('Ask the customer for their 4-digit delivery code.'), findsOneWidget);
        expect(fake.status, 'out');
        await settle(tester);
        await tester.tap(delivered);
        await tester.pumpAndSettle();
        await tester.enterText(find.byType(TextField).last, '4826');
        await tester.tap(find.widgetWithText(FilledButton, 'Delivered').last);
        await tester.pump();
        await tester.pump();
        expect(fake.status, 'delivered');
        expect(find.text('Order delivered'), findsOneWidget);
        await settle(tester);
        // back to the top: "Packed" is only in the stepper (the timeline has no readyAt here)
        await tester.scrollUntilVisible(find.text('Packed'), -200, scrollable: _verticalIn(HubOrderScreen));
        expect(find.text('Delivered'), findsNWidgets(2)); // the status and the stepper's last step
        final paid = find.widgetWithText(OutlinedButton, 'Mark paid');
        await tester.scrollUntilVisible(paid, 200, scrollable: _verticalIn(HubOrderScreen));
        await tester.ensureVisible(paid);
        await tester.pump();
        await tester.tap(paid);
        await tester.pump();
        await tester.pump();
        expect(fake.payState, 'paid');
        await tester.scrollUntilVisible(find.text('Packed'), -200, scrollable: _verticalIn(HubOrderScreen));
        expect(find.text('Cash · Paid'), findsOneWidget);
        expect(find.text('Mark paid'), findsNothing);
        expect(tester.takeException(), isNull);
        await settle(tester);
      }
    });

    testWidgets('Seller Hub: reject needs a reason; wrong_step reloads', (tester) async {
      final fake = _Fake();
      store.me = Me.parse({'id': 'u_2', 'nick': 'Sharma', 'area': 'Sector 15', 'lat': 28.4, 'lng': 77.3, 'mode': 'shop'});
      await render(tester, HubOrderScreen(id: 'ND-100001', client: fake, store: store));
      await tester.pump();
      final reject = find.widgetWithText(OutlinedButton, 'Reject');
      await tester.scrollUntilVisible(reject, 200, scrollable: _vertical);
      await tester.ensureVisible(reject);
      await tester.pump();
      await tester.tap(reject);
      await tester.pumpAndSettle();
      expect(find.text('Reject this order?'), findsOneWidget);
      await tester.tap(find.widgetWithText(FilledButton, 'Reject order'));
      await tester.pump();
      expect(find.text('Tell the customer why (for example: item out of stock).'), findsOneWidget);
      expect(fake.actions, isEmpty);
      await settle(tester);
      await tester.enterText(find.widgetWithText(TextField, 'Reason'), 'Atta is over');
      await tester.pump();
      await tester.tap(find.widgetWithText(FilledButton, 'Reject order'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));
      expect(fake.actions.single, ('ND-100001', 'reject', 'Atta is over', ''));
      await tester.scrollUntilVisible(find.text('Rejected by you'), -200, scrollable: _vertical);
      expect(find.text('Reason: Atta is over'), findsOneWidget);
      expect(find.text('Accept'), findsNothing);
      await settle(tester);

      // a stale button (the order moved on elsewhere): 409 wrong_step → the order is reloaded
      fake.status = 'placed';
      fake.cancelReason = '';
      fake.cancelledBy = '';
      store.orderChanged('ND-100001');
      await tester.pump();
      await tester.pump();
      final accept = find.widgetWithText(FilledButton, 'Accept');
      await tester.scrollUntilVisible(accept, 200, scrollable: _vertical);
      fake.status = 'accepted'; // another device accepted it meanwhile
      fake.wrongStep = true;
      await tester.ensureVisible(accept);
      await tester.pump();
      await tester.tap(accept);
      await tester.pump();
      await tester.pump();
      expect(find.text("That step doesn't fit this order right now. Refresh and try again."), findsOneWidget);
      expect(find.text('Mark packed'), findsOneWidget); // reloaded: the order is accepted now
      expect(tester.takeException(), isNull);
      await settle(tester);
    });
  });
}
