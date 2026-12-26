import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/food/api.dart';
import 'package:neighbor/food/cart.dart';
import 'package:neighbor/food/models.dart';
import 'package:neighbor/food/reels/commissions_screen.dart';
import 'package:neighbor/food/reels/food_share.dart';
import 'package:neighbor/food/reels/make_reel_screen.dart';
import 'package:neighbor/food/reels/mp4_probe.dart';
import 'package:neighbor/food/reels/reels_screen.dart';
import 'package:neighbor/food/session.dart';
import 'package:neighbor/food/theme.dart';
import 'package:neighbor/food/widgets.dart';
import 'package:neighbor/ui/widgets.dart';

class _FakeReelsApi extends FoodApi {
  _FakeReelsApi({this.page, this.summary});
  final FoodReelsPage? page;
  final FoodCommissionsSummary? summary;

  @override
  Future<FoodReelsPage> reels({String after = '', int limit = 10}) async =>
      page ?? const FoodReelsPage(enabled: true, items: []);

  @override
  Future<FoodCommissionsSummary> commissions({String after = ''}) async =>
      summary ?? const FoodCommissionsSummary(refCode: 'abcdefgh23', pendingPaise: 0, eligiblePaise: 0, paidPaise: 0, items: []);
}

const _pizza = FoodDish(
  id: 'i_pizza1',
  name: 'Cheese Corn Pizza',
  pricePaise: 24900,
  isVeg: true,
  portion: 'Regular',
  restaurantId: 'k_hello1',
  restaurantName: 'Hello Pizza cafe',
);

const _burger = FoodDish(
  id: 'i_burger1',
  name: 'Chicken Burger',
  pricePaise: 14900,
  isVeg: false,
  portion: '1 pc',
  restaurantId: 'k_hello1',
  restaurantName: 'Hello Pizza cafe',
);

void main() {
  test('mp4_probe parses mvhd v0 and v1 durations and enforces 3-30s / 40MB limits', () {
    final v0 = Uint8ArrayBuilder()
      ..u32(36)
      ..ascii('mvhd')
      ..u8(0)
      ..zero(11)
      ..u32(1000)
      ..u32(18500)
      ..zero(8);
    expect(parseMoovDurationMs(v0.build()), 18500);

    final v1 = Uint8ArrayBuilder()
      ..u32(48)
      ..ascii('mvhd')
      ..u8(1)
      ..zero(19)
      ..u32(600)
      ..u32(0)
      ..u32(12000)
      ..zero(8);
    expect(parseMoovDurationMs(v1.build()), 20000);
    expect(parseMoovDurationMs(Uint8List(8)), isNull);

    expect(validateReelFile(bytes: 0, info: const Mp4Info(isMp4: true, durationMs: 10000)), isNotNull);
    expect(validateReelFile(bytes: reelMaxBytes + 1, info: const Mp4Info(isMp4: true, durationMs: 10000)), isNotNull);
    expect(validateReelFile(bytes: 2048, info: const Mp4Info(isMp4: false, durationMs: 10000)), isNotNull);
    expect(validateReelFile(bytes: 2048, info: const Mp4Info(isMp4: true, durationMs: 2500)), isNotNull);
    expect(validateReelFile(bytes: 2048, info: const Mp4Info(isMp4: true, durationMs: 31000)), isNotNull);
    expect(validateReelFile(bytes: 2048, info: const Mp4Info(isMp4: true, durationMs: 30000)), isNull);
  });

  test('FoodReel.parse validates https video links, ms timestamps, and verified flag', () {
    final ok = FoodReel.parse({
      'id': 'v_abc123',
      'status': 'live',
      'source': 'customer',
      'verifiedOrder': true,
      'durationMs': 11000,
      'caption': 'Fresh and crispy',
      'videoUrl': 'https://acct.r2.cloudflarestorage.com/neighbordoor-reels/a.mp4?sig=1',
      'createdAt': 1798199000000,
      'author': {'id': 'u_1', 'nick': 'Asha'},
      'restaurant': {'id': 'k_hello1', 'name': 'Hello Pizza cafe'},
      'item': _pizza.toJson(),
    });
    expect(ok, isNotNull);
    expect(ok?.verifiedOrder, isTrue);
    expect(ok?.isKitchenPromo, isFalse);
    expect(ok?.durationLabel, '11 s');
    expect(ok?.createdAt, isNotNull);
    expect(ok?.videoUrl, startsWith('https://'));

    final badUrl = FoodReel.parse({
      'id': 'v_bad1',
      'status': 'live',
      'source': 'restaurant',
      'videoUrl': 'http://insecure.example/a.mp4',
    });
    expect(badUrl?.videoUrl, isEmpty);
    expect(badUrl?.isKitchenPromo, isTrue);
  });

  test('FoodShare builds attributed /f/d and /f/r links and FoodCart preserves attribution', () {
    expect(FoodShare.dishUri('i_pizza1', refCode: 'abcdefgh23').toString(), endsWith('/f/d/i_pizza1?ref=abcdefgh23'));
    expect(FoodShare.restaurantUri('k_hello1').path, '/f/r/k_hello1');

    final cart = FoodCart();
    expect(cart.add(_pizza), isTrue);
    cart.setAttribution(reelId: 'v_abc123');
    expect(cart.sourceReelId, 'v_abc123');
    final saved = cart.toJson();
    final restored = FoodCart()..restore(saved);
    expect(restored.sourceReelId, 'v_abc123');

    cart.clear();
    expect(cart.sourceReelId, isEmpty);
  });

  testWidgets('DishCard keeps Share button outside the photo and VegMark left of dish name', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        theme: foodTheme(Brightness.light),
        home: Scaffold(
          body: SizedBox(
            width: 180,
            height: 290,
            child: DishCard(_burger, onTap: () {}, cart: FoodCart()),
          ),
        ),
      ),
    );
    await tester.pump();
    expect(find.byIcon(Icons.share_outlined), findsOneWidget);
    expect(find.descendant(of: find.byType(AspectRatio), matching: find.byIcon(Icons.share_outlined)), findsNothing);
    expect(find.descendant(of: find.byType(AspectRatio), matching: find.byType(VegMark)), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('FoodReelsScreen displays live reel badges and Dish bar', (tester) async {
    foodTab.value = FoodTab.reels;
    final api = _FakeReelsApi(
      page: const FoodReelsPage(
        enabled: true,
        items: [
          FoodReel(
            id: 'v_promo1',
            status: 'live',
            source: 'restaurant',
            verifiedOrder: false,
            durationMs: 11000,
            caption: 'Cheese corn pizza is hot!',
            videoUrl: 'https://acct.r2.cloudflarestorage.com/neighbordoor-reels/a.mp4',
            authorNick: 'Krsna',
            restaurantId: 'k_hello1',
            restaurantName: 'Hello Pizza cafe',
            item: _pizza,
          ),
        ],
      ),
    );
    await tester.pumpWidget(
      MaterialApp(
        theme: foodTheme(Brightness.light),
        home: Scaffold(body: FoodReelsScreen(onExplore: () {}, api: api, cart: FoodCart(), enableNativeVideo: false)),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Kitchen promo'), findsOneWidget);
    expect(find.text('11 s'), findsOneWidget);
    expect(find.text('Cheese Corn Pizza'), findsOneWidget);
    expect(find.text('Order'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('FoodReelsScreen pauses playback when covered by Cart and resumes on back', (tester) async {
    foodTab.value = FoodTab.reels;
    addTearDown(() => foodTab.value = FoodTab.home);
    const channel = MethodChannel('neighbor/reel_video');
    final playingEvents = <bool>[];
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, (call) async {
      final args = call.arguments;
      if (call.method == 'create') return <String, Object?>{'id': 7};
      if (call.method == 'setPlaying' && args is Map && args['playing'] is bool) {
        playingEvents.add(args['playing'] as bool);
      }
      return true;
    });
    addTearDown(() => TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, null));

    final api = _FakeReelsApi(
      page: const FoodReelsPage(
        enabled: true,
        items: [
          FoodReel(
            id: 'v_promo1',
            status: 'live',
            source: 'restaurant',
            verifiedOrder: false,
            durationMs: 11000,
            caption: 'Cheese corn pizza is hot!',
            videoUrl: 'https://acct.r2.cloudflarestorage.com/neighbordoor-reels/a.mp4',
            authorNick: 'Krsna',
            restaurantId: 'k_hello1',
            restaurantName: 'Hello Pizza cafe',
            item: _pizza,
          ),
        ],
      ),
    );
    await tester.pumpWidget(
      MaterialApp(
        theme: foodTheme(Brightness.light),
        navigatorObservers: [appRouteObserver],
        home: Scaffold(body: FoodReelsScreen(onExplore: () {}, api: api, cart: FoodCart())),
      ),
    );
    await tester.pump();
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 20));
    expect(playingEvents, isNotEmpty);
    expect(playingEvents.last, isTrue);

    await tester.tap(find.text('Order'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));
    expect(find.text('Your cart'), findsOneWidget);
    expect(playingEvents.last, isFalse);

    tester.state<NavigatorState>(find.byType(Navigator)).pop();
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));
    expect(playingEvents.last, isTrue);
    expect(tester.takeException(), isNull);
  });

  testWidgets('FoodCommissionsScreen renders pending, eligible and paid totals with history', (tester) async {
    final api = _FakeReelsApi(
      summary: FoodCommissionsSummary(
        refCode: 'abcdefgh23',
        pendingPaise: 1500,
        eligiblePaise: 2500,
        paidPaise: 4000,
        items: [
          FoodCommissionEntry(
            id: '1',
            orderRef: 'ND-42',
            restaurantName: 'Hello Pizza cafe',
            source: 'reel',
            amountPaise: 1500,
            status: 'pending_restaurant_payout',
            createdAt: DateTime(2026, 12, 25),
          ),
        ],
      ),
    );
    await tester.pumpWidget(
      MaterialApp(
        theme: foodTheme(Brightness.light),
        home: FoodCommissionsScreen(api: api),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('₹15'), findsNWidgets(2)); // Pending card + history row
    expect(find.text('₹25'), findsOneWidget);
    expect(find.text('₹40'), findsOneWidget);
    expect(find.text('REEL'), findsOneWidget);
    expect(find.text('PENDING PAYOUT'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('MakeReelScreen offers direct camera recording and gallery choice', (tester) async {
    tester.view.physicalSize = const Size(360, 800);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    const order = FoodOrder(
      id: 'o_test1',
      ref: 'ND-100023',
      status: 'delivered',
      restaurantId: 'k_hello1',
      restaurantName: 'Hello Pizza cafe',
      bill: FoodBill(),
    );
    await tester.pumpWidget(
      MaterialApp(
        theme: foodTheme(Brightness.light),
        home: MakeReelScreen(order: order, api: _FakeReelsApi()),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Record video'), findsOneWidget);
    expect(find.text('Choose from gallery'), findsOneWidget);
    expect(find.text('Submit reel'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}

class Uint8ArrayBuilder {
  final BytesBuilder _b = BytesBuilder();

  void u8(int v) => _b.addByte(v & 0xff);

  void u32(int v) {
    final d = ByteData(4)..setUint32(0, v);
    _b.add(d.buffer.asUint8List());
  }

  void ascii(String s) => _b.add(s.codeUnits);

  void zero(int n) => _b.add(Uint8List(n));

  Uint8List build() => _b.toBytes();
}
