import 'dart:async';
import 'dart:math';

import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/core/appearance.dart';
import 'package:neighbor/core/geo.dart';
import 'package:neighbor/core/models.dart' show Me, NearbyArea, Place, SiteConfig;
import 'package:neighbor/core/store.dart';
import 'package:neighbor/food/api.dart';
import 'package:neighbor/food/banner_carousel.dart';
import 'package:neighbor/food/cart.dart';
import 'package:neighbor/food/models.dart';
import 'package:neighbor/food/screens/about_screen.dart';
import 'package:neighbor/food/screens/cart_screen.dart';
import 'package:neighbor/food/screens/deals_screen.dart';
import 'package:neighbor/food/screens/dish_screen.dart';
import 'package:neighbor/food/screens/gallery_screen.dart';
import 'package:neighbor/food/screens/home_screen.dart';
import 'package:neighbor/food/screens/orders_screen.dart';
import 'package:neighbor/food/screens/pay_screen.dart';
import 'package:neighbor/food/screens/personal_screen.dart';
import 'package:neighbor/food/screens/profile_screen.dart';
import 'package:neighbor/food/screens/restaurant_screen.dart';
import 'package:neighbor/food/screens/waiting_screen.dart';
import 'package:neighbor/food/session.dart';
import 'package:neighbor/food/shell.dart';
import 'package:neighbor/food/theme.dart';
import 'package:neighbor/food/widgets.dart';
import 'package:neighbor/ui/theme.dart';

FoodDish _dish(String id, {String rest = 'r_one', int price = 14400, bool orderable = true}) =>
    FoodDish(id: id, name: 'Dish $id', pricePaise: price, isVeg: true, portion: '1 plate', orderable: orderable, restaurantId: rest, restaurantName: 'Kitchen $rest');

Map<String, dynamic> _orderJson({String status = 'accepted', Map<String, dynamic>? more}) => {
  'id': 'o_1',
  'ref': 'ND-1001',
  'status': status,
  'restaurant': {'id': 'r_one', 'name': 'Sharma Kitchen'},
  'address': {'flat': 'B-12', 'landmark': '', 'area': 'Sector 62', 'lat': 28.62, 'lng': 77.36},
  'note': '',
  'bill': {'itemTotal': 28800, 'deliveryFee': 3000, 'foodTax': 1440, 'platformFee': 1100, 'platformGst': 198, 'tip': 0, 'toPay': 34538},
  'refundedPaise': 0,
  'removedPaise': 0,
  'createdAt': '2026-12-20T12:00:00Z',
  'placedAt': '2026-12-20T12:01:00Z',
  'promisedAt': '2026-12-20T12:45:00Z',
  'canCancel': true,
  'items': [
    {'itemId': 'd_1', 'name': 'Paneer Butter Masala', 'portion': '1 plate', 'isVeg': true, 'unitPaise': 14400, 'qty': 2, 'totalPaise': 28800, 'removed': false},
  ],
  ...?more,
};

FoodOrder _order({String status = 'accepted', Map<String, dynamic>? more}) => FoodOrder.parse(_orderJson(status: status, more: more))!;

class _FakeFood extends FoodApi {
  final List<String> calls = [];
  final List<Map<String, Object?>> placedWith = [];
  FoodOrder? next;
  FoodQuote? quoted;
  FoodPlaced? placed;
  ApiException? fail;

  FoodOrder _answer(String call) {
    calls.add(call);
    if (fail != null) throw fail!;
    return next!;
  }

  @override
  Future<FoodPlaced> order(String id) async => FoodPlaced(_answer('order $id'), null);
  @override
  Future<(List<FoodOrder>, String)> orders({String after = ''}) async => (<FoodOrder>[], '');
  @override
  Future<FoodOrder> cancel(String id, {String reason = ''}) async => _answer('cancel $id');
  @override
  Future<FoodOrder> choose(String id, String choice) async => _answer('choose $id $choice');

  static const kitchen = FoodRestaurant(
    id: 'r_one',
    name: 'Sharma Family Kitchen And Sweets Of Sector Sixty Two',
    address: 'Shop 4, Block C Market, Sector 62, Noida',
    isOpen: true,
    prepMinutes: 25,
    minOrderPaise: 9900,
    rating: 4.4,
    ratingCount: 128,
    distanceM: 1340,
  );
  final List<FoodDish> menu = [
    for (var i = 1; i <= 5; i++)
      FoodDish(
        id: 'd_$i',
        name: i == 1 ? 'Extra Special Paneer Butter Masala With Butter Naan Combo' : 'Dish $i',
        pricePaise: 14400,
        isVeg: i.isOdd,
        portion: 'Serves 1, about 350 g',
        description: 'Slow cooked, home style.',
        orderable: i != 5,
        available: i != 5,
        restaurantId: 'r_one',
        restaurantName: kitchen.name,
      ),
  ];

  @override
  Future<FoodHome> home(double lat, double lng) async => const FoodHome(served: true, area: 'Sector 62', restaurants: [kitchen]);
  FoodSuggestions suggestResult = const FoodSuggestions(chips: ['Pizza', 'Burger', 'Biryani']);
  String galleryDidYouMean = '';
  @override
  Future<FoodGalleryPage> gallery(
    double lat,
    double lng, {
    String q = '',
    bool veg = false,
    bool openNow = false,
    int maxPricePaise = 0,
    String after = '',
    int limit = 30,
  }) async {
    calls.add('gallery q=$q veg=$veg open=$openNow max=$maxPricePaise');
    final filtered = galleryDidYouMean.isNotEmpty && q.isNotEmpty ? const <FoodDish>[] : menu;
    return FoodGalleryPage(served: true, dishes: filtered, next: '', didYouMean: galleryDidYouMean);
  }

  @override
  Future<FoodSuggestions> suggest(double lat, double lng, {String q = ''}) async {
    calls.add('suggest q=$q');
    if (q.isEmpty) return suggestResult;
    return const FoodSuggestions(
      items: [
        FoodSuggestion(kind: 'dish', text: 'creamy panner roll', sub: 'Hello Pizza cafe · ₹199', id: 'd_1'),
      ],
    );
  }
  @override
  Future<FoodMenu> restaurant(String id) async => FoodMenu(kitchen, [FoodCategory('Main course', menu)]);
  @override
  Future<FoodDish> dish(String id) async => menu.firstWhere((d) => d.id == id);
  @override
  Future<List<FoodAddress>> addresses() async => const [];

  @override
  Future<FoodQuote> quote({required String restaurantId, required double lat, required double lng, required Map<String, int> qty, int tipPaise = 0}) async {
    calls.add('quote $qty tip $tipPaise');
    return quoted!;
  }

  List<FoodDeal> dealList = const [];
  @override
  Future<List<FoodDeal>> deals(double lat, double lng) async {
    calls.add('deals');
    return dealList;
  }

  @override
  Future<FoodDealQuote> dealQuote(String id, {required String addressId, int tipPaise = 0}) async {
    calls.add('dealQuote $id $addressId tip $tipPaise');
    if (fail != null) throw fail!;
    return FoodDealQuote(deal: dealList.firstWhere((d) => d.id == id), bill: quoted!.bill);
  }

  @override
  Future<FoodPlaced> buyDeal(String id, {required String addressId, required String idempotencyKey, int tipPaise = 0}) async {
    placedWith.add({'deal': id, 'addressId': addressId, 'key': idempotencyKey, 'tip': tipPaise});
    return placed!;
  }

  List<FoodBanner> bannerList = const [];
  ApiException? bannerFail;
  @override
  Future<List<FoodBanner>> banners(double lat, double lng) async {
    calls.add('banners');
    if (bannerFail != null) throw bannerFail!;
    return bannerList;
  }

  @override
  Future<void> bannerSeen(List<String> ids) async {
    calls.add('bannerSeen ${ids.join(',')}');
  }

  @override
  Future<FoodBannerAction> bannerClick(String id) async {
    calls.add('bannerClick $id');
    if (fail != null) throw fail!;
    final b = bannerList.firstWhere((x) => x.id == id);
    return FoodBannerAction(actionType: b.actionType, actionTarget: b.actionTarget);
  }

  @override
  Future<FoodReelsPage> reels({String after = '', int limit = 10}) async => const FoodReelsPage(enabled: false, items: []);
  @override
  Future<FoodPlaced> place({
    required String restaurantId,
    required String addressId,
    required Map<String, int> qty,
    required String idempotencyKey,
    int tipPaise = 0,
    String note = '',
    String sourceReelId = '',
    String shareRef = '',
    String shareKind = '',
  }) async {
    placedWith.add({
      'restaurantId': restaurantId,
      'addressId': addressId,
      'qty': qty,
      'key': idempotencyKey,
      'tip': tipPaise,
      if (sourceReelId.isNotEmpty) 'sourceReelId': sourceReelId,
      if (shareRef.isNotEmpty) 'shareRef': shareRef,
      if (shareKind.isNotEmpty) 'shareKind': shareKind,
    });
    return placed!;
  }
}

void _noop() {}

Widget _app(Widget child, [Brightness b = Brightness.light]) => MaterialApp(theme: foodTheme(b), home: child);

void main() {
  test('rupees and metres read like a bill', () {
    expect(rupees(0), '₹0');
    expect(rupees(30000), '₹300');
    expect(rupees(24143), '₹241.43');
    expect(rupees(105), '₹1.05');
    expect(rupees(12345600), '₹1,23,456');
    expect(rupees(100000000), '₹10,00,000');
    expect(rupees(-5000), '−₹50');
    expect(metres(850), '850 m');
    expect(metres(1340), '1.3 km');
  });

  group('cart', () {
    test('holds one restaurant and counts items', () {
      final cart = FoodCart();
      expect(cart.add(_dish('d_1')), isTrue);
      expect(cart.add(_dish('d_1')), isTrue);
      expect(cart.add(_dish('d_2', price: 5000)), isTrue);
      expect(cart.count, 3);
      expect(cart.itemTotalPaise, 33800);
      expect(cart.quantities, {'d_1': 2, 'd_2': 1});

      final other = _dish('d_9', rest: 'r_two');
      expect(cart.needsReplace(other), isTrue);
      expect(cart.add(other), isFalse, reason: 'two restaurants never mix');
      expect(cart.count, 3);
      cart.replaceWith(other);
      expect(cart.restaurantId, 'r_two');
      expect(cart.quantities, {'d_9': 1});

      cart.setQty(other, 0);
      expect(cart.isEmpty, isTrue);
      expect(cart.restaurantId, '');
    });

    test('quantity, tip and note stay inside the limits', () {
      final cart = FoodCart();
      cart.setQty(_dish('d_1'), 999);
      expect(cart.qtyOf('d_1'), FoodCart.maxQty);
      cart.setQty(_dish('d_1'), -4);
      expect(cart.isEmpty, isTrue);
      cart.add(_dish('d_1'));
      cart.tipPaise = -100;
      expect(cart.tipPaise, 0);
      cart.tipPaise = 1 << 40;
      expect(cart.tipPaise, FoodCart.maxTipPaise);
      cart.note = 'x' * 500;
      expect(cart.note.length, 200);
      for (var i = 2; i <= FoodCart.maxDishes + 5; i++) {
        cart.add(_dish('d_$i'));
      }
      expect(cart.dishes.length, FoodCart.maxDishes);
    });

    test('one key per checkout attempt; a changed cart starts a new one', () {
      final cart = FoodCart()..add(_dish('d_1'));
      final k = cart.attemptKey();
      expect(RegExp(r'^[A-Za-z0-9]{32}$').hasMatch(k), isTrue);
      expect(cart.attemptKey(), k, reason: 'a second tap sends the same key');
      cart.note = 'less spicy';
      expect(cart.attemptKey(), k, reason: 'the note is not part of the order identity');
      cart.add(_dish('d_1'));
      expect(cart.attemptKey(), isNot(k));
      final k2 = cart.attemptKey();
      cart.forgetAttempt();
      expect(cart.attemptKey(), isNot(k2));
      expect(FoodCart.newAttemptKey(Random(1)), FoodCart.newAttemptKey(Random(1)));
      expect(FoodCart.newAttemptKey(), isNot(FoodCart.newAttemptKey()));
    });

    test('is saved and read back; damaged data gives an empty cart', () {
      final cart = FoodCart()
        ..add(_dish('d_1'))
        ..add(_dish('d_2', price: 5000));
      cart.note = 'no onion';
      cart.tipPaise = 2000;
      final key = cart.attemptKey();
      final saved = cart.toJson();

      final back = FoodCart()..restore(saved);
      expect(back.quantities, {'d_1': 1, 'd_2': 1});
      expect(back.restaurantName, 'Kitchen r_one');
      expect(back.note, 'no onion');
      expect(back.tipPaise, 2000);
      expect(back.attemptKey(), key);

      for (final bad in <Object>[
        'cart',
        42,
        <String, Object?>{},
        <String, Object?>{'restaurantId': 'r_one', 'lines': 'x'},
        <String, Object?>{
          'restaurantId': 'r_one',
          'lines': [
            {'dish': _dish('d_7', rest: 'r_two').toJson(), 'qty': 2}, // another restaurant's dish
            {
              'dish': <String, Object?>{'id': 'd_8'},
              'qty': 1,
            },
            {'dish': _dish('d_1').toJson(), 'qty': 0},
          ],
        },
      ]) {
        final c = FoodCart()..restore(bad);
        expect(c.isEmpty, isTrue, reason: '$bad');
        expect(c.restaurantId, '');
      }
    });
  });

  group('models', () {
    test('an order parses, and a broken one is dropped', () {
      final o = _order(
        more: {
          'delivery': {
            'status': 'assigned',
            'rider': {'name': 'Ravi', 'phone': '+919999900009', 'lat': 28.61, 'lng': 77.35},
          },
          'deliveryOtp': '4821',
          'cancelRefundPaise': 20000,
        },
      );
      expect(o.ref, 'ND-1001');
      expect(o.isLive, isTrue);
      expect(o.isFinal, isFalse);
      expect(o.bill.toPay, 34538);
      expect(o.items.single.qty, 2);
      expect(o.addressLine, 'B-12, Sector 62');
      expect(o.rider?.name, 'Ravi');
      expect(o.deliveryOtp, '4821');
      expect(o.cancelRefundPaise, 20000);
      expect(foodStep(o).title, 'Cooking');

      expect(FoodOrder.parse(null), isNull);
      expect(FoodOrder.parse({'id': 'o_1'}), isNull);
      expect(FoodOrder.parse('x'), isNull);
      expect(_order(more: {'deliveryOtp': '<b>12</b>'}).deliveryOtp, '');
      expect(_order(more: {'sealPhoto': '../etc'}).sealPhoto, '');
    });

    test('every status has words for the customer', () {
      for (final s in {...foodLiveStatuses, ...foodFinalStatuses, 'pending_payment'}) {
        final step = foodStep(_order(status: s));
        expect(step.title, isNot('Order update'), reason: s);
        expect(_order(status: s).isFinal, foodFinalStatuses.contains(s), reason: s);
      }
      expect(_order(status: 'pending_payment').awaitingPayment, isTrue);
      final hold = _order(status: 'placed', more: {'holdUntil': '2026-12-20T12:10:00Z'});
      expect(hold.awaitingChoice, isTrue);
      expect(foodStep(hold).title, 'One dish is not available');
    });

    test("the payment page is only ever this server's own page", () {
      expect(FoodCheckout.parse({'payUrl': 'https://evil.example/pay/food/x', 'amountPaise': 100}), isNull);
      expect(FoodCheckout.parse({'payUrl': '//evil.example/pay/food/x'}), isNull);
      expect(FoodCheckout.parse({'payUrl': 'javascript:alert(1)'}), isNull);
      expect(FoodCheckout.parse({'payUrl': '/pay/other/x'}), isNull);
      expect(FoodCheckout.parse(null), isNull);
      final ok = FoodCheckout.parse({'payUrl': '/pay/food/o_1?k=u.1.abc', 'amountPaise': 34538})!;
      final uri = foodPayUri(ok);
      expect(uri.host, 'neighbor-app.onrender.com');
      expect(uri.scheme, 'https');
      expect(uri.path, '/pay/food/o_1');
      expect(uri.queryParameters['k'], 'u.1.abc');
      // dot segments and odd characters cannot leave the host
      final odd = foodPayUri(FoodCheckout.parse({'payUrl': '/pay/food/../../@evil.example/x'})!);
      expect(odd.host, uri.host);
    });

    test('a dish from the gallery and from a menu', () {
      final g = FoodDish.parse({
        'id': 'd_1',
        'name': 'Dal Tadka',
        'pricePaise': 12000,
        'isVeg': true,
        'portion': '1 bowl',
        'photo': 'a' * 32,
        'available': true,
        'orderable': false,
        'restaurant': {'id': 'r_one', 'name': 'Sharma Kitchen', 'isOpen': false},
      })!;
      expect(g.restaurantId, 'r_one');
      expect(g.orderable, isFalse);
      expect(g.photo, 'a' * 32);
      expect(FoodDish.parse({'id': 'd_1', 'name': 'Free', 'pricePaise': 0}), isNull);
      expect(FoodDish.parse({'id': 'd_1', 'name': 'x', 'pricePaise': 100, 'photo': 'http://x/y.png'})!.photo, '');
      final back = FoodDish.parse(g.toJson())!;
      expect(back.restaurantName, 'Sharma Kitchen');
      expect(back.pricePaise, 12000);
    });
  });

  group('session', () {
    test('follows a running order and lets go of a finished one', () {
      final s = FoodSession(api: _FakeFood());
      s.follow(_order());
      expect(s.active?.id, 'o_1');
      s.follow(_order(status: 'delivered'));
      expect(s.active, isNull);
      expect(s.last?.status, 'delivered');
      s.follow(_order(status: 'pending_payment'));
      s.follow(_order(status: 'expired'));
      expect(s.active, isNull);
      expect(s.last?.status, 'delivered', reason: 'an unpaid order is not a "last order"');
      s.stop();
    });
  });

  group('screens', () {
    Future<void> phone(WidgetTester tester) async {
      tester.view.physicalSize = const Size(360, 720);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
    }

    /// Ends a screen test: stops the session's timer and lets the last toast go.
    Future<void> finish(WidgetTester tester, FoodSession session) async {
      expect(tester.takeException(), isNull);
      session.stop();
      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 5));
    }

    testWidgets('cart bar and order strip sit above the tabs', (tester) async {
      await phone(tester);
      for (final b in Brightness.values) {
        final cart = FoodCart();
        final session = FoodSession(api: _FakeFood());
        await tester.pumpWidget(
          _app(FoodShell(key: UniqueKey(), cart: cart, session: session, pages: const [Text('home page'), Text('reels page'), Text('deals page'), Text('waiting page')]), b),
        );
        await tester.pump();
        expect(find.text('Home'), findsOneWidget);
        expect(find.text('Reels'), findsOneWidget);
        expect(find.text('Profile'), findsNothing, reason: 'Profile opens from the top of Home, not from a tab');
        final labels = tester.widgetList<Text>(find.descendant(of: find.byType(FoodTabBar), matching: find.byType(Text))).map((t) => t.data).toList();
        expect(labels, ['Home', 'Reels', 'Deals', 'Waiting']);
        expect(find.textContaining('items ·'), findsNothing);

        cart.add(_dish('d_1'));
        cart.add(_dish('d_1'));
        session.follow(_order());
        await tester.pump();
        expect(find.text('2 items · ₹288'), findsOneWidget);
        expect(find.textContaining('Cooking'), findsOneWidget);
        expect(find.text('Track'), findsOneWidget);

        await tester.tap(find.text('Track'));
        await tester.pump();
        expect(foodTab.value, FoodTab.waiting);
        expect(find.text('Track'), findsNothing, reason: 'the Waiting tab shows the order itself');
        expect(find.text('2 items · ₹288'), findsNothing);

        await tester.tap(find.text('Deals'));
        await tester.pump();
        expect(foodTab.value, FoodTab.deals);
        expect(find.text('deals page'), findsOneWidget);
        await finish(tester, session);
      }
    });

    testWidgets('waiting: code at the door, then cancel shows what comes back', (tester) async {
      await phone(tester);
      final api = _FakeFood();
      final session = FoodSession(api: api);
      session.ordersLoaded = true;
      await tester.pumpWidget(_app(Scaffold(body: FoodWaitingScreen(api: api, session: session))));
      expect(find.text('Nothing on the way'), findsOneWidget);

      session.follow(
        _order(
          status: 'arrived',
          more: {
            'canCancel': false,
            'deliveryOtp': '4821',
            'delivery': {
              'status': 'arrived',
              'rider': {'name': 'Ravi', 'phone': '+919999900009'},
            },
          },
        ),
      );
      await tester.pump();
      expect(find.text('AT YOUR DOOR'), findsOneWidget);
      expect(find.text('4 8 2 1'), findsOneWidget);
      expect(find.text('Ravi'), findsOneWidget);
      expect(find.text('Cancel order'), findsNothing);

      session.follow(_order(more: {'cancelRefundPaise': 20000}));
      await tester.pump();
      expect(find.text('4 8 2 1'), findsNothing, reason: 'the code shows only when the rider has the food');
      await tester.scrollUntilVisible(find.text('Cancel order'), 300);
      await tester.tap(find.text('Cancel order'));
      await tester.pumpAndSettle();
      expect(find.text('The food is already being cooked, so you get ₹200 back out of ₹345.38.'), findsOneWidget);
      await tester.tap(find.text('Keep my order'));
      await tester.pumpAndSettle();
      expect(api.calls, isEmpty);

      api.next = _order(status: 'cancelled', more: {'refundedPaise': 20000});
      await tester.tap(find.text('Cancel order'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Cancel order').last);
      await tester.pumpAndSettle();
      expect(api.calls, ['cancel o_1']);
      expect(session.active, isNull);
      expect(find.text('Your last order'), findsOneWidget);
      expect(find.text('Reorder'), findsOneWidget);
      await finish(tester, session);
    });

    testWidgets('waiting: a dish that cannot be made asks the customer', (tester) async {
      await phone(tester);
      final api = _FakeFood();
      final session = FoodSession(api: api);
      final hold = DateTime.now().toUtc().add(const Duration(minutes: 4)).toIso8601String();
      Map<String, dynamic> item(String name, bool removed) => {'itemId': 'd_$name', 'name': name, 'isVeg': true, 'qty': 1, 'totalPaise': 14400, 'removed': removed};
      session.follow(
        _order(
          status: 'placed',
          more: {
            'holdUntil': hold,
            'items': [item('Naan', false), item('Kheer', true)],
          },
        ),
      );
      await tester.pumpWidget(_app(Scaffold(body: FoodWaitingScreen(api: api, session: session))));
      expect(find.text('Sharma Kitchen cannot make:'), findsOneWidget);
      expect(find.text('• 1 × Kheer (₹144)'), findsOneWidget);
      expect(find.textContaining('Choose in 3:5'), findsOneWidget);
      expect(find.text('Cancel order'), findsNothing, reason: 'one clear choice at a time');

      api.next = _order(status: 'accepted');
      await tester.scrollUntilVisible(find.text('Send the rest'), 200);
      await tester.tap(find.text('Send the rest'));
      await tester.pumpAndSettle();
      expect(api.calls, ['choose o_1 send_rest']);
      expect(find.text('Sharma Kitchen cannot make:'), findsNothing);
      await tester.drag(find.byType(ListView), const Offset(0, 600));
      await tester.pump();
      expect(find.text('COOKING'), findsOneWidget);
      await finish(tester, session);
    });

    testWidgets('cart: the server bill, then the payment page, then paid', (tester) async {
      await phone(tester);
      final api = _FakeFood();
      final session = FoodSession(api: api);
      final cart = FoodCart()
        ..add(_dish('d_1'))
        ..add(_dish('d_1'));
      session.useAddress(const FoodAddress(id: 'a_1', label: 'home', flat: 'B-12', area: 'Sector 62', lat: 28.62, lng: 77.36));
      api.quoted = FoodQuote(bill: FoodBill.parse(_orderJson()['bill']), distanceM: 1340);
      final pending = _order(status: 'pending_payment', more: {'payBy': DateTime.now().toUtc().add(const Duration(minutes: 20)).toIso8601String()});
      api.placed = FoodPlaced(pending, FoodCheckout.parse({'payUrl': '/pay/food/o_1?k=u.1.abc', 'amountPaise': 34538}));
      api.next = pending;
      final opened = <Uri>[];

      await tester.pumpWidget(_app(FoodCartScreen(api: api, cart: cart, session: session)));
      await tester.pump(const Duration(seconds: 1)); // the quote waits a moment for more taps
      await tester.pump();
      expect(api.calls, ['quote {d_1: 2} tip 0']);
      expect(find.text('Proceed to pay ₹345.38'), findsOneWidget, reason: 'the server total, not ₹288 from the cart');

      unawaited(
        tester.state<NavigatorState>(find.byType(Navigator)).push(
          MaterialPageRoute<void>(
            builder: (_) => FoodPayScreen(
              placed: api.placed!,
              api: api,
              cart: cart,
              session: session,
              openPage: (_, uri) async {
                opened.add(uri);
                return true;
              },
            ),
          ),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      expect(opened.single.path, '/pay/food/o_1');
      expect(opened.single.host, 'neighbor-app.onrender.com');
      expect(find.text('Finish the payment in your browser'), findsOneWidget);
      expect(find.text('Open payment page again'), findsOneWidget);
      expect(cart.isEmpty, isFalse, reason: 'the cart stays until the server says paid');

      api.next = _order(status: 'placed');
      await tester.pump(const Duration(seconds: 3)); // the screen asks the server again
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      expect(find.text('Order placed'), findsOneWidget);
      expect(cart.isEmpty, isTrue);
      expect(session.active?.status, 'placed');
      await finish(tester, session);
    });

    testWidgets('deals: menu price and price now, no timer, then the server bill and the payment page', (tester) async {
      await phone(tester);
      const deal = FoodDeal(
        id: 'd_deal1',
        restaurantId: 'r_one',
        restaurantName: 'Sharma Family Kitchen And Sweets Of Sector Sixty Two',
        items: [
          FoodDealItem(name: 'Extra Special Paneer Butter Masala With Butter Naan Combo', portion: '300 g · serves 1', isVeg: true),
          FoodDealItem(name: 'Jeera Rice', portion: 'serves 1', isVeg: true, qty: 2),
        ],
        menuPaise: 18900,
        pricePaise: 13200,
        distanceM: 1340,
      );
      for (final b in Brightness.values) {
        final api = _FakeFood()..dealList = [deal];
        final session = FoodSession(api: api)..useAddress(const FoodAddress(id: 'a_1', label: 'home', flat: 'B-12', area: 'Sector 62', lat: 28.62, lng: 77.36));
        api.quoted = FoodQuote(bill: FoodBill.parse(_orderJson()['bill']));
        final pending = _order(status: 'pending_payment', more: {'payBy': DateTime.now().toUtc().add(const Duration(minutes: 5)).toIso8601String()});
        api.placed = FoodPlaced(pending, FoodCheckout.parse({'payUrl': '/pay/food/o_1?k=u.1.abc', 'amountPaise': 34538}));
        api.next = pending;
        final opened = <Uri>[];

        await tester.pumpWidget(_app(Scaffold(key: UniqueKey(), body: FoodDealsScreen(onExplore: _noop, api: api, session: session)), b));
        await tester.pump();
        expect(find.text('₹132'), findsOneWidget);
        expect(find.text('₹189'), findsOneWidget, reason: 'the real menu price, struck through');
        expect(find.textContaining('+ 1 more'), findsOneWidget);
        for (final hint in ['min', 'left', 'ends', 'off', 'cancel']) {
          expect(find.textContaining(RegExp('\\b$hint\\b', caseSensitive: false)), findsNothing, reason: 'a deal never shows "$hint"');
        }
        expect(tester.takeException(), isNull);

        // open the deal with the payment page stubbed
        unawaited(
          tester.state<NavigatorState>(find.byType(Navigator)).push(
            MaterialPageRoute<void>(
              builder: (_) => FoodDealScreen(
                deal: deal,
                api: api,
                session: session,
                openPage: (_, uri) async {
                  opened.add(uri);
                  return true;
                },
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();
        expect(api.calls, contains('dealQuote d_deal1 a_1 tip 0'));
        expect(find.text('Proceed to pay ₹345.38'), findsOneWidget, reason: 'the server total');
        expect(find.textContaining('already cooked and packed'), findsOneWidget);
        expect(find.text('× 2'), findsOneWidget);
        expect(tester.takeException(), isNull);

        await tester.tap(find.text('Proceed to pay ₹345.38'));
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 400));
        expect(api.placedWith.single['deal'], 'd_deal1');
        expect(api.placedWith.single['addressId'], 'a_1');
        expect((api.placedWith.single['key']! as String).length, 32);
        expect(opened.single.path, '/pay/food/o_1');
        await finish(tester, session);
      }
    });

    testWidgets('deals: a deal that has gone says so and offers the way back', (tester) async {
      await phone(tester);
      const deal = FoodDeal(id: 'd_deal1', restaurantId: 'r_one', restaurantName: 'Sharma Kitchen', items: [FoodDealItem(name: 'Dal Makhani')], menuPaise: 18900, pricePaise: 13200);
      final api = _FakeFood()
        ..dealList = [deal]
        ..fail = ApiException('deal_gone', 'This deal has just gone. Deals come and go quickly.', 409);
      final session = FoodSession(api: api)..useAddress(const FoodAddress(id: 'a_1', label: 'home', flat: 'B-12', area: 'Sector 62', lat: 28.62, lng: 77.36));
      await tester.pumpWidget(_app(FoodDealScreen(deal: deal, api: api, session: session)));
      await tester.pumpAndSettle();
      await tester.scrollUntilVisible(find.text('Back to deals'), 200, scrollable: find.byType(Scrollable).first);
      expect(find.text('This deal has just gone. Deals come and go quickly.'), findsOneWidget);
      expect(find.text('Back to deals'), findsOneWidget);
      expect(tester.widget<CtaButton>(find.byType(CtaButton)).onPressed, isNull);
      await finish(tester, session);
    });

    testWidgets('home, gallery, restaurant and dish fit a small phone in both themes', (tester) async {
      await phone(tester);
      final api = _FakeFood();
      for (final b in Brightness.values) {
        final session = FoodSession(api: api)..usePoint(28.62, 77.36, 'Sector 62');
        await tester.pumpWidget(_app(Scaffold(key: UniqueKey(), body: FoodHomeScreen(onProfile: () {}, api: api, session: session)), b));
        await tester.pumpAndSettle();
        expect(find.text('Restaurants near you'), findsOneWidget);
        expect(find.text(_FakeFood.kitchen.name), findsWidgets);
        expect(tester.takeException(), isNull);
        await tester.scrollUntilVisible(find.text('Dish 2'), 300, scrollable: find.byType(Scrollable).first);
        expect(find.text('Food Gallery'), findsOneWidget);
        expect(tester.takeException(), isNull);

        await tester.pumpWidget(_app(FoodGalleryScreen(key: UniqueKey(), api: api, session: session), b));
        await tester.pumpAndSettle();
        expect(find.text('Dish 2'), findsOneWidget);
        expect(tester.takeException(), isNull);

        await tester.pumpWidget(_app(FoodRestaurantScreen(key: UniqueKey(), id: 'r_one', api: api), b));
        await tester.pumpAndSettle();
        expect(find.text('Main course'), findsWidgets);
        expect(tester.takeException(), isNull);

        await tester.pumpWidget(_app(FoodDishScreen(key: UniqueKey(), dish: api.menu.first, api: api), b));
        await tester.pumpAndSettle();
        expect(find.text(api.menu.first.name), findsWidgets);
        expect(tester.takeException(), isNull);
        session.stop();
        await tester.pumpWidget(const SizedBox());
      }
    });

    testWidgets('profile grid, reels and about follow the design on a small phone', (tester) async {
      await phone(tester);
      for (final b in Brightness.values) {
        final session = FoodSession(api: _FakeFood());
        await tester.pumpWidget(_app(FoodShell(key: UniqueKey(), cart: FoodCart(), session: session, pages: [const Text('home page'), FoodReelsScreen(onExplore: _noop, api: _FakeFood()), FoodDealsScreen(onExplore: _noop, api: _FakeFood(), session: session), const Text('waiting page')]), b));
        await tester.pump();
        await tester.tap(find.text('Deals'));
        await tester.pump();
        expect(find.text('No deals near you right now'), findsOneWidget);
        openFoodProfile(tester.element(find.byType(FoodTabBar)));
        await tester.pumpAndSettle();
        expect(find.byType(FoodTabBar), findsNothing, reason: 'Profile is a page over the tabs');
        for (final label in ['Personal Details', 'Previous Orders', 'Saved Addresses', 'Saved Items', 'Help Center', 'Payment Methods', 'Refer & Earn', 'Commission Earned', 'About Us', 'Reels Profile', 'Log out']) {
          expect(find.text(label), findsOneWidget, reason: label);
        }
        expect(find.text('Offers & Coupons'), findsNothing, reason: 'no coupons in v1 (owner decision)');
        expect(tester.takeException(), isNull);

        await tester.tap(find.text('Payment Methods'));
        await tester.pumpAndSettle();
        expect(find.textContaining('never stores your card or UPI details'), findsOneWidget);
        await tester.pageBack();
        await tester.pumpAndSettle();

        await tester.tap(find.text('About Us'));
        await tester.pumpAndSettle();
        expect(find.text('Refunds and cancellation'), findsOneWidget);
        await tester.pageBack();
        await tester.pumpAndSettle();

        await tester.tap(find.text('Reels Profile'));
        await tester.pumpAndSettle();
        expect(foodTab.value, FoodTab.reels);
        expect(find.text('Food stories are coming soon'), findsOneWidget);
        await finish(tester, session);
      }
    });

    test('appearance: the saved choice is read back, anything else follows the phone', () {
      expect(themeModeFrom('light'), ThemeMode.light);
      expect(themeModeFrom('dark'), ThemeMode.dark);
      expect(themeModeFrom('system'), ThemeMode.system);
      expect(themeModeFrom(null), ThemeMode.system);
      expect(themeModeFrom(7), ThemeMode.system);
      expect(themeModeFrom('DARK'), ThemeMode.system);
    });

    testWidgets('personal details has only edit profile, PIN and appearance', (tester) async {
      await phone(tester);
      addTearDown(() => Appearance.instance.mode.value = ThemeMode.system);
      for (final b in Brightness.values) {
        Appearance.instance.mode.value = ThemeMode.system;
        await tester.pumpWidget(_app(const FoodProfileScreen(), b));
        await tester.tap(find.text('Personal Details'));
        await tester.pumpAndSettle();
        expect(find.byType(FoodPersonalScreen), findsOneWidget);
        for (final label in ['Edit profile', 'Create a PIN', 'Appearance', 'Same as phone', 'Light', 'Dark']) {
          expect(find.text(label), findsOneWidget, reason: label);
        }
        // the old app's account menu must not come back here (owner decision, 21 December 2026)
        for (final gone in ['Your earnings', 'Order history', 'My orders', 'Switch account', 'Start a business', 'Help & contact', 'Admin panel', 'Careers', 'Log out']) {
          expect(find.text(gone), findsNothing, reason: gone);
        }
        await tester.tap(find.text('Dark'));
        await tester.pump();
        expect(Appearance.instance.mode.value, ThemeMode.dark);
        await tester.tap(find.text('Light'));
        await tester.pump();
        expect(Appearance.instance.mode.value, ThemeMode.light);
        expect(tester.takeException(), isNull);
        await tester.pump(const Duration(seconds: 1)); // the saved choice is written a moment later
        await tester.pumpWidget(const SizedBox());
      }
    });

    testWidgets('an order card and its dishes fit a small phone', (tester) async {
      await phone(tester);
      final long = _order(
        status: 'rejected',
        more: {
          'restaurant': {'id': 'r_one', 'name': 'The Very Long Named Family Restaurant And Sweets Corner'},
          'note': 'Please make it less spicy and pack the curd separately, thank you so much',
          'items': [
            {'itemId': 'd_1', 'name': 'Extra Special Paneer Butter Masala With Butter Naan Combo', 'isVeg': false, 'qty': 12, 'totalPaise': 9999900, 'removed': true},
          ],
        },
      );
      for (final b in Brightness.values) {
        await tester.pumpWidget(
          _app(
            Scaffold(
              body: ListView(children: [OrderSummaryCard(long), OrderItemsCard(long), BillCard(long.bill)]),
            ),
            b,
          ),
        );
        expect(find.textContaining('not available, refunded'), findsOneWidget);
        expect(tester.takeException(), isNull);
      }
    });

    test('banners: validates https URLs, upload IDs and disclosure badges', () {
      const img = 'abcdefghijklmnopqrstuvwxyz234567';
      expect(isSafeBannerUrl('https://www.flipkart.com/iphone?affid=demo'), isTrue);
      for (final bad in ['', 'http://flipkart.com', 'javascript:alert(1)', 'https://user:pass@flipkart.com', 'https://flipkart.com/a b']) {
        expect(isSafeBannerUrl(bad), isFalse, reason: bad);
      }
      final aff = FoodBanner.parse({
        'id': 'b_one',
        'title': 'iPhone Deal',
        'subtitle': 'Check Flipkart',
        'badge': 'affiliate',
        'imageId': img,
        'actionType': 'url',
        'actionTarget': 'https://www.flipkart.com/iphone',
      });
      expect(aff, isNotNull);
      expect(aff!.isExternal, isTrue);
      expect(aff.hasDisclosure, isTrue);
      expect(aff.badgeLabel, 'AFFILIATE');

      final deals = FoodBanner.parse({
        'id': 'b_two',
        'title': 'Fresh Deals',
        'badge': 'featured',
        'imageId': img,
        'actionType': 'deals',
        'actionTarget': 'ignored',
      });
      expect(deals, isNotNull);
      expect(deals!.actionTarget, '');

      expect(FoodBanner.parse({'id': 'b_bad', 'title': 'Hi', 'badge': 'affiliate', 'imageId': 'not-32', 'actionType': 'deals'}), isNull);
      expect(FoodBanner.parse({'id': 'b_bad', 'title': 'Hi', 'badge': 'affiliate', 'imageId': img, 'actionType': 'url', 'actionTarget': 'http://evil.com'}), isNull);
      expect(FoodBanner.parse({'id': 'b_bad', 'title': 'Hi', 'badge': 'none', 'imageId': img, 'actionType': 'url', 'actionTarget': 'https://flipkart.com'}), isNull);
      expect(FoodBanner.parse({'id': 'b_bad', 'title': 'X', 'badge': 'new', 'imageId': img, 'actionType': 'deals'}), isNull);
    });

    testWidgets('banner carousel hides when empty, auto-slides, swipes, taps and fits small phones', (tester) async {
      const img = 'abcdefghijklmnopqrstuvwxyz234567';
      const slides = [
        FoodBanner(id: 'b_1', title: 'Best Biryani at ₹175', subtitle: 'Sector 62 kitchens', badge: 'featured', imageId: img, actionType: 'deals'),
        FoodBanner(id: 'b_2', title: 'iPhone 17 Launch Deal', subtitle: 'Check price on Flipkart', badge: 'affiliate', imageId: img, actionType: 'url', actionTarget: 'https://www.flipkart.com/iphone'),
      ];
      final api = _FakeFood()..bannerList = slides;
      FoodBannerAction? tapped;

      await tester.pumpWidget(_app(const Scaffold(body: FoodBannerCarousel(banners: []))));
      expect(find.byType(PageView), findsNothing);

      for (final width in [320.0, 360.0]) {
        tester.view.physicalSize = Size(width, 720);
        tester.view.devicePixelRatio = 1;
        addTearDown(tester.view.reset);
        for (final b in Brightness.values) {
          tapped = null;
          await tester.pumpWidget(
            _app(
              Scaffold(
                body: Padding(
                  padding: const EdgeInsets.symmetric(horizontal: 20),
                  child: FoodBannerCarousel(
                    banners: slides,
                    api: api,
                    onAction: (_, action) async => tapped = action,
                  ),
                ),
              ),
              b,
            ),
          );
          await tester.pump();
          expect(find.text('FEATURED'), findsOneWidget);
          expect(find.text('Best Biryani at ₹175'), findsOneWidget);
          expect(tester.takeException(), isNull);

          // Auto-advances after 3 seconds.
          await tester.pump(const Duration(seconds: 3));
          await tester.pumpAndSettle();
          expect(find.text('AFFILIATE'), findsOneWidget);
          expect(find.text('iPhone 17 Launch Deal'), findsOneWidget);
          expect(find.byIcon(Icons.open_in_new_rounded), findsOneWidget);

          // Tapping logs click and passes server target.
          await tester.tap(find.text('iPhone 17 Launch Deal'));
          await tester.pumpAndSettle();
          expect(api.calls, contains('bannerClick b_2'));
          expect(tapped?.actionType, 'url');
          expect(tapped?.actionTarget, 'https://www.flipkart.com/iphone');

          // Manual swipe works cleanly.
          await tester.drag(find.byType(PageView), const Offset(300, 0));
          await tester.pumpAndSettle();
          expect(find.text('Best Biryani at ₹175'), findsOneWidget);
          expect(tester.takeException(), isNull);

          await tester.pumpWidget(const SizedBox());
          await tester.pump(const Duration(seconds: 4));
        }
      }
    });

    testWidgets('home shows banners, reports seen once and survives banner errors', (tester) async {
      await phone(tester);
      const img = 'abcdefghijklmnopqrstuvwxyz234567';
      final api = _FakeFood()
        ..bannerList = const [
          FoodBanner(id: 'b_home1', title: 'Weekend Pizza Offer', badge: 'ad', imageId: img, actionType: 'deals'),
        ];
      final session = FoodSession(api: api)..usePoint(28.62, 77.36, 'Sector 62');
      await tester.pumpWidget(_app(Scaffold(key: UniqueKey(), body: FoodHomeScreen(onProfile: _noop, api: api, session: session))));
      await tester.pumpAndSettle();
      expect(find.text('Weekend Pizza Offer'), findsOneWidget);
      expect(find.text('AD'), findsOneWidget);
      expect(api.calls.where((c) => c == 'bannerSeen b_home1').length, 1);

      // Pull to refresh does not double-report already-seen banners.
      await tester.drag(find.byType(CustomScrollView), const Offset(0, 300));
      await tester.pumpAndSettle();
      expect(api.calls.where((c) => c == 'bannerSeen b_home1').length, 1);
      await finish(tester, session);

      // Banner failure never breaks Food Home.
      final broken = _FakeFood()..bannerFail = ApiException('boom', 'Failed');
      final session2 = FoodSession(api: broken)..usePoint(28.62, 77.36, 'Sector 62');
      await tester.pumpWidget(_app(Scaffold(key: UniqueKey(), body: FoodHomeScreen(onProfile: _noop, api: broken, session: session2))));
      await tester.pumpAndSettle();
      expect(find.text('Restaurants near you'), findsOneWidget);
      expect(find.byType(FoodBannerCarousel), findsNothing);
      await finish(tester, session2);
    });

    test('startup GPS overrides an old saved Bangalore city and address', () async {
      final oldMe = AppStore.instance.me;
      addTearDown(() => AppStore.instance.me = oldMe);
      AppStore.instance.me = Me(lat: 12.9716, lng: 77.5946, area: 'Indiranagar, Bengaluru');

      const blrAddr = FoodAddress(id: 'a_blr', label: 'home', flat: '12', area: 'Bengaluru', lat: 12.9716, lng: 77.5946);
      final api = _AddressFood([blrAddr]);
      final gps = Completer<GpsFix>();
      final rev = Completer<Place?>();
      final session = FoodSession(api: api, store: AppStore.instance, locate: () => gps.future, reverse: (lat, lng) => rev.future);
      addTearDown(session.stop);

      session.start();
      expect(session.locating, isTrue);
      expect(session.point, isNull, reason: 'must not flash old Bengaluru location while GPS runs');
      await Future<void>.delayed(Duration.zero); // let loadAddresses finish first
      expect(session.addressesLoaded, isTrue);
      expect(session.point, isNull, reason: 'saved Bengaluru address must not override in-flight GPS');

      gps.complete(const GpsFix(28.628, 77.3649, 15));
      await Future<void>.delayed(Duration.zero);
      expect(session.locating, isFalse);
      expect(session.point?.lat, 28.628);
      expect(session.point?.title, 'Current location');
      expect(session.point?.addressId, isNull);

      rev.complete(const Place(name: 'Sector 62 A', sub: 'Noida', label: 'Sector 62 A, Noida', lat: 28.628, lng: 77.3649));
      await Future<void>.delayed(Duration.zero);
      expect(session.point?.title, 'Sector 62 A');
    });

    test('startup GPS failure falls back to saved address, and manual choice wins over late GPS', () async {
      const saved = FoodAddress(id: 'a_1', label: 'home', flat: 'B-12', area: 'Sector 62', lat: 28.62, lng: 77.36);
      final api = _AddressFood([saved]);

      // Failure fallback marks usingFallback so refresh/resume retries GPS
      var failNow = true;
      final failing = FoodSession(
        api: api,
        locate: () async => failNow ? throw GpsException('Denied') : const GpsFix(28.628, 77.3649, 12),
      );
      addTearDown(failing.stop);
      failing.start();
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);
      expect(failing.locating, isFalse);
      expect(failing.usingFallback, isTrue);
      expect(failing.point?.addressId, 'a_1');
      failNow = false;
      await failing.locateCurrent();
      expect(failing.usingFallback, isFalse);
      expect(failing.point?.lat, 28.628);
      expect(failing.point?.addressId, isNull);

      // Fresh server nearby GPS beats an old saved Bengaluru address/profile on fallback
      final oldMe = AppStore.instance.me;
      final oldCfg = AppStore.instance.config;
      final oldPhase = AppStore.instance.phase;
      addTearDown(() {
        AppStore.instance.me = oldMe;
        AppStore.instance.config = oldCfg;
        AppStore.instance.phase = oldPhase;
      });
      AppStore.instance.me = Me(
        lat: 12.9716,
        lng: 77.5946,
        area: 'RBI Layout, Bangalore South',
        nearby: NearbyArea(
          mode: 'auto',
          source: 'gps',
          area: 'Sector 62 A',
          lat: 28.628,
          lng: 77.3649,
          updatedAt: DateTime.now().millisecondsSinceEpoch,
        ),
      );
      AppStore.instance.config = const SiteConfig(food: true);
      AppStore.instance.phase = AppPhase.live;
      expect(AppStore.instance.nearbyEnabled, isFalse, reason: 'food app owns GPS without NearbyService racing it');
      final nearbyFallback = FoodSession(api: _AddressFood(const [FoodAddress(id: 'a_blr', label: 'home', flat: '12', area: 'Bengaluru', lat: 12.9716, lng: 77.5946)]), store: AppStore.instance, locate: () async => throw GpsException('Timeout'));
      addTearDown(nearbyFallback.stop);
      nearbyFallback.start();
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);
      expect(nearbyFallback.point?.lat, 28.628);
      expect(nearbyFallback.point?.title, 'Sector 62 A');

      // Manual choice while GPS is running ignores late GPS response
      final lateGps = Completer<GpsFix>();
      final race = FoodSession(api: api, locate: () => lateGps.future, reverse: (lat, lng) async => const Place(name: 'Late', sub: '', label: 'Late', lat: 19, lng: 72));
      addTearDown(race.stop);
      race.start();
      race.useAddress(saved);
      lateGps.complete(const GpsFix(19.076, 72.8777, 10));
      await Future<void>.delayed(Duration.zero);
      expect(race.point?.addressId, 'a_1');
      expect(race.point?.lat, 28.62);
    });

    testWidgets('home shows a spinner instead of empty location prompt while GPS runs', (tester) async {
      await phone(tester);
      final api = _FakeFood();
      final gps = Completer<GpsFix>();
      final session = FoodSession(api: api, locate: () => gps.future);
      session.start();
      await tester.pumpWidget(_app(Scaffold(body: FoodHomeScreen(onProfile: _noop, api: api, session: session))));
      expect(find.text('Where should we deliver?'), findsNothing);
      gps.completeError(GpsException('Off'));
      await tester.pump();
      await tester.pump();
      expect(find.text('Where should we deliver?'), findsOneWidget);
      session.stop();
      await tester.pumpWidget(const SizedBox());
    });

    test('search suggestions parse safely', () {
      final d = FoodSuggestion.parse({'kind': 'dish', 'text': 'Paneer Roll', 'sub': 'Cafe · ₹199', 'id': 'i_abc123'});
      expect(d, isNotNull);
      expect(d!.kind, 'dish');
      expect(d.id, 'i_abc123');
      expect(FoodSuggestion.parse({'kind': 'weird', 'text': 'X'}), isNull);
      expect(FoodSuggestion.parse({'kind': 'dish', 'text': ''}), isNull);
    });

    testWidgets('smart search shows chips, live suggestions, filters and did-you-mean', (tester) async {
      await phone(tester);
      for (final b in Brightness.values) {
        final api = _FakeFood()
          ..suggestResult = const FoodSuggestions(
            recent: ['paneer roll'],
            chips: ['Pizza', 'Burger'],
          );
        final session = FoodSession(api: api)..usePoint(28.62, 77.36, 'Sector 62');
        await tester.pumpWidget(_app(FoodGalleryScreen(key: UniqueKey(), api: api, session: session), b));
        await tester.pumpAndSettle();

        expect(find.text('RECENT SEARCHES'), findsOneWidget);
        expect(find.text('paneer roll'), findsOneWidget);
        expect(find.text('Pizza'), findsOneWidget);
        expect(find.text('Veg only'), findsOneWidget);
        expect(find.text('Open now'), findsOneWidget);
        expect(find.text('Under ₹199'), findsOneWidget);
        expect(tester.takeException(), isNull);

        // Quick filters call the gallery API with the right flags.
        await tester.tap(find.text('Open now'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Under ₹199'));
        await tester.pumpAndSettle();
        expect(api.calls.any((c) => c.contains('open=true') && c.contains('max=19900')), isTrue);

        // Typing shows live suggestions card.
        await tester.tap(find.byType(TextField));
        await tester.enterText(find.byType(TextField), 'paner');
        await tester.pump(const Duration(milliseconds: 250));
        await tester.pumpAndSettle();
        expect(find.text('creamy panner roll'), findsOneWidget);
        expect(find.text('Hello Pizza cafe · ₹199'), findsOneWidget);

        // Zero results with didYouMean offers a tappable correction chip.
        api.galleryDidYouMean = 'paneer';
        await tester.testTextInput.receiveAction(TextInputAction.search);
        await tester.pumpAndSettle();
        expect(find.text('Did you mean “paneer”?'), findsOneWidget);
        expect(tester.takeException(), isNull);

        await finish(tester, session);
      }
    });

    testWidgets('non-empty CartBar stays compact in bottomNavigationBar on restaurant, dish and gallery screens', (tester) async {
      await phone(tester);
      final api = _FakeFood();
      final session = FoodSession(api: api)..usePoint(28.62, 77.36, 'Sector 62');
      FoodCart.instance.clear();
      FoodCart.instance.add(api.menu.first);
      addTearDown(FoodCart.instance.clear);

      await tester.pumpWidget(_app(FoodRestaurantScreen(key: UniqueKey(), id: 'r_one', api: api)));
      await tester.pumpAndSettle();
      expect(find.text('Main course'), findsWidgets);
      expect(find.text('View cart'), findsOneWidget);
      expect(tester.getSize(find.byType(CartBar)).height, lessThan(120));
      expect(tester.takeException(), isNull);

      await tester.pumpWidget(_app(FoodDishScreen(key: UniqueKey(), dish: api.menu.first, api: api)));
      await tester.pumpAndSettle();
      expect(find.text(api.menu.first.name), findsWidgets);
      expect(tester.getSize(find.byType(CartBar)).height, lessThan(120));
      expect(tester.takeException(), isNull);

      await tester.pumpWidget(_app(FoodGalleryScreen(key: UniqueKey(), api: api, session: session)));
      await tester.pumpAndSettle();
      expect(find.text('Dish 2'), findsOneWidget);
      expect(tester.getSize(find.byType(CartBar)).height, lessThan(120));
      expect(tester.takeException(), isNull);

      await finish(tester, session);
    });

    testWidgets('home has floating location and sticky search headers without overlap', (tester) async {
      await phone(tester);
      for (final b in Brightness.values) {
        final api = _LongGalleryFood();
        final session = FoodSession(api: api)..useAddress(const FoodAddress(id: 'a_1', label: 'home', flat: 'B-12', area: 'Sector 62', lat: 28.62, lng: 77.36));
        var profileTaps = 0;
        final colors = foodTheme(b).extension<NColors>()!;

        await tester.pumpWidget(
          _app(
            Scaffold(
              key: UniqueKey(),
              body: FoodHomeScreen(onProfile: () => profileTaps++, api: api, session: session),
            ),
            b,
          ),
        );
        await tester.pumpAndSettle();

        final locationSliver = find.byType(SliverPersistentHeader, skipOffstage: false).at(0);
        final searchSliver = find.byType(SliverPersistentHeader, skipOffstage: false).at(1);
        final searchBoxFinder = find.descendant(of: searchSliver, matching: find.byType(DecoratedBox)).first;
        RenderSliverPersistentHeader locRender() => tester.renderObject<RenderSliverPersistentHeader>(locationSliver);
        RenderSliverPersistentHeader searchRender() => tester.renderObject<RenderSliverPersistentHeader>(searchSliver);

        // At scroll offset 0: both headers visible, flush, search has solid bg and no bottom border.
        final locFull = locRender().geometry!.maxPaintExtent;
        final searchFull = searchRender().geometry!.maxPaintExtent;
        expect(locRender().geometry!.paintExtent, closeTo(locFull, 0.1));
        expect(searchRender().geometry!.paintExtent, closeTo(searchFull, 0.1));
        expect(searchFull, inInclusiveRange(60, 72));
        expect(tester.getTopLeft(searchBoxFinder).dy, closeTo(locFull, 0.1));
        final topDeco = tester.widget<DecoratedBox>(searchBoxFinder).decoration as BoxDecoration;
        expect(topDeco.color, colors.bg);
        expect(topDeco.border, isNull);
        expect(find.text('DELIVERING TO').hitTestable(), findsOneWidget);
        expect(find.text('Search a dish or restaurant').hitTestable(), findsOneWidget);
        expect(find.byTooltip('Profile').hitTestable(), findsOneWidget);

        // Scroll far down (avoiding the horizontal restaurants strip): location hides, search pins at top with border.
        final down = await tester.startGesture(const Offset(180, 600));
        await down.moveBy(const Offset(0, -20));
        await down.moveBy(const Offset(0, -450));
        await tester.pump();
        await down.up();
        await tester.pumpAndSettle();

        expect(locRender().geometry!.paintExtent, closeTo(0, 0.1));
        expect(searchRender().geometry!.paintExtent, closeTo(searchFull, 0.1));
        expect(tester.getTopLeft(searchBoxFinder).dy, closeTo(0, 0.1));
        final pinnedDeco = tester.widget<DecoratedBox>(searchBoxFinder).decoration as BoxDecoration;
        expect(pinnedDeco.color, colors.bg);
        expect(pinnedDeco.border, Border(bottom: BorderSide(color: colors.line)));
        expect(find.text('Search a dish or restaurant').hitTestable(), findsOneWidget);

        // Scroll slightly back up: location floats partially back above pinned search with zero overlap.
        final upPartial = await tester.startGesture(const Offset(180, 600));
        await upPartial.moveBy(const Offset(0, 20));
        await upPartial.moveBy(const Offset(0, 32));
        await tester.pump();
        await upPartial.up();
        await tester.pump();

        final partialLocPaint = locRender().geometry!.paintExtent;
        expect(partialLocPaint, greaterThan(0));
        expect(partialLocPaint, lessThan(locFull));
        expect(tester.getTopLeft(searchBoxFinder).dy, closeTo(partialLocPaint, 0.1));

        // Scroll further up: location floats fully back above pinned search and stays tappable.
        final upFull = await tester.startGesture(const Offset(180, 600));
        await upFull.moveBy(const Offset(0, 20));
        await upFull.moveBy(const Offset(0, 120));
        await tester.pump();
        await upFull.up();
        await tester.pumpAndSettle();

        expect(locRender().geometry!.paintExtent, closeTo(locFull, 0.1));
        expect(tester.getTopLeft(searchBoxFinder).dy, closeTo(locFull, 0.1));
        expect(find.text('DELIVERING TO').hitTestable(), findsOneWidget);
        expect(find.byTooltip('Profile').hitTestable(), findsOneWidget);
        expect(find.text('Search a dish or restaurant').hitTestable(), findsOneWidget);
        await tester.tap(find.byTooltip('Profile'));
        await tester.pump();
        expect(profileTaps, 1);

        // Border remains while still scrolled past the top.
        final floatedDeco = tester.widget<DecoratedBox>(searchBoxFinder).decoration as BoxDecoration;
        expect(floatedDeco.border, Border(bottom: BorderSide(color: colors.line)));

        // Scroll all the way back to top without triggering pull-to-refresh: border clears.
        final remaining = tester.state<ScrollableState>(find.byType(Scrollable).first).position.pixels;
        final backTop = await tester.startGesture(const Offset(180, 600));
        await backTop.moveBy(const Offset(0, 20));
        await backTop.moveBy(Offset(0, remaining));
        await tester.pump();
        await backTop.up();
        await tester.pumpAndSettle();

        final resetDeco = tester.widget<DecoratedBox>(searchBoxFinder).decoration as BoxDecoration;
        expect(resetDeco.border, isNull);
        expect(tester.takeException(), isNull);
        await finish(tester, session);
      }
    });

    testWidgets('home sticky headers scale cleanly with large text and keep search disabled without location', (tester) async {
      await phone(tester);
      final api = _LongGalleryFood();
      final session = FoodSession(api: api)..useAddress(const FoodAddress(id: 'a_1', label: 'home', flat: 'B-12, Very Long Apartment Name', area: 'Sector 62 Noida', lat: 28.62, lng: 77.36));

      for (final scale in [1.6, 2.0]) {
        await tester.pumpWidget(
          MaterialApp(
            theme: foodTheme(Brightness.light),
            home: Builder(
              builder: (context) => MediaQuery(
                data: MediaQuery.of(context).copyWith(textScaler: TextScaler.linear(scale)),
                child: Scaffold(key: UniqueKey(), body: FoodHomeScreen(onProfile: _noop, api: api, session: session)),
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();
        expect(tester.takeException(), isNull);

        final locationSliver = find.byType(SliverPersistentHeader, skipOffstage: false).at(0);
        final searchSliver = find.byType(SliverPersistentHeader, skipOffstage: false).at(1);
        final searchBoxFinder = find.descendant(of: searchSliver, matching: find.byType(DecoratedBox)).first;
        RenderSliverPersistentHeader locRender() => tester.renderObject<RenderSliverPersistentHeader>(locationSliver);

        final locFull = locRender().geometry!.maxPaintExtent;
        expect(tester.getTopLeft(searchBoxFinder).dy, closeTo(locFull, 0.1));

        final down = await tester.startGesture(const Offset(180, 600));
        await down.moveBy(const Offset(0, -20));
        await down.moveBy(const Offset(0, -450));
        await tester.pump();
        await down.up();
        await tester.pumpAndSettle();
        expect(locRender().geometry!.paintExtent, closeTo(0, 0.1));
        expect(tester.getTopLeft(searchBoxFinder).dy, closeTo(0, 0.1));
        expect(tester.takeException(), isNull);

        final up = await tester.startGesture(const Offset(180, 600));
        await up.moveBy(const Offset(0, 20));
        await up.moveBy(const Offset(0, 32));
        await tester.pump();
        await up.up();
        await tester.pump();
        expect(tester.getTopLeft(searchBoxFinder).dy, closeTo(locRender().geometry!.paintExtent, 0.1));
        expect(tester.takeException(), isNull);
      }

      session.stop();
      await tester.pumpWidget(const SizedBox());

      // Without a delivery point, search stays visible but disabled.
      final emptySession = FoodSession(api: api);
      await tester.pumpWidget(_app(Scaffold(body: FoodHomeScreen(onProfile: _noop, api: api, session: emptySession))));
      await tester.pumpAndSettle();
      expect(find.text('Choose your location'), findsOneWidget);
      final searchInk = find.ancestor(of: find.text('Search a dish or restaurant'), matching: find.byType(InkWell)).first;
      expect(tester.widget<InkWell>(searchInk).onTap, isNull);
      expect(find.byTooltip('Profile'), findsOneWidget);
      await finish(tester, emptySession);
    });
  });
}

class _LongGalleryFood extends _FakeFood {
  late final List<FoodDish> _many = [
    for (var i = 1; i <= 12; i++) _dish('d_$i'),
  ];

  @override
  Future<FoodGalleryPage> gallery(
    double lat,
    double lng, {
    String q = '',
    bool veg = false,
    bool openNow = false,
    int maxPricePaise = 0,
    String after = '',
    int limit = 30,
  }) async {
    return FoodGalleryPage(served: true, dishes: _many, next: '');
  }
}

class _AddressFood extends _FakeFood {
  _AddressFood(this._list);
  final List<FoodAddress> _list;
  @override
  Future<List<FoodAddress>> addresses() async => _list;
}
