import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/core/prefs.dart';
import 'package:neighbor/core/store.dart';
import 'package:neighbor/features/bazaar/bazaar_api.dart';
import 'package:neighbor/features/bazaar/bazaar_home.dart';
import 'package:neighbor/features/bazaar/bazaar_models.dart';
import 'package:neighbor/features/bazaar/bazaar_search.dart';
import 'package:neighbor/features/bazaar/my_shop.dart';
import 'package:neighbor/features/bazaar/order_models.dart';
import 'package:neighbor/features/bazaar/product_screen.dart';
import 'package:neighbor/features/bazaar/shop_screen.dart';
import 'package:neighbor/features/search/search_api.dart';
import 'package:neighbor/ui/theme.dart';
import 'package:neighbor/ui/widgets.dart';

final _vertical = find.byWidgetPredicate((w) => w is Scrollable && w.axisDirection == AxisDirection.down).first;

const _photo = 'abcdefghijklmnopqrstuvwxyz234567';

Map<String, dynamic> _shopJson({String id = 's_1', String name = 'Sharma Kirana', bool open = true, int dist = 800}) => {
      'id': id,
      'name': name,
      'category': 'grocery',
      'area': 'Sector 15',
      'logo': '',
      'isOpen': open,
      'verified': false,
      'distanceM': dist,
      'products': 3,
    };

Map<String, dynamic> _productJson({String id = 'g_1', String name = 'Aashirvaad Atta', int price = 45, Object? mrp = 50, bool inStock = true, String photo = ''}) => {
      'id': id,
      'name': name,
      'brand': 'Aashirvaad',
      'category': 'grocery',
      'unit': '1 kg',
      'price': price,
      'mrp': mrp,
      'inStock': inStock,
      'photo': photo,
      'photos': photo.isEmpty ? <String>[] : [photo],
      'updatedAt': 1761900000000,
      'shop': _shopJson(),
    };

/// The search engine answers nothing here (search_test.dart covers suggestions).
class _NoSuggestions extends SearchClient {
  const _NoSuggestions();
  @override
  Future<List<Suggestion>> suggest(String scope, String q) async => const [];
}

class _Fake extends BazaarClient {
  _Fake({this.homeData});
  BazaarHomeData? homeData;
  final searches = <(String, String, String, int)>[];
  final pending = <String, Completer<SearchPage>>{};
  final added = <ProductDraft>[];
  final edited = <(String, ProductDraft)>[];
  bool flag = false, flagError = false, hasShop = true;
  final stockCalls = <(String, bool)>[];
  final removed = <String>[];
  final wides = <bool>[];

  @override
  Future<bool> shopHome() async {
    if (flagError) throw ApiException('unavailable', 'offline');
    return flag;
  }

  @override
  Future<ProductCard> product(String id) async =>
      ProductCard.parse({..._productJson(), 'details': 'Whole wheat flour', 'mine': false})!;

  @override
  Future<ShopPage> shop(String id) async => ShopPage.parse({
        'shop': {..._shopJson(open: false), 'about': 'Daily needs since 2005', 'hours': '9 am – 9 pm, closed Tuesday', 'status': 'active'},
        'products': [
          _productJson(),
          {..._productJson(id: 'g_2', name: 'Amul Milk', mrp: null), 'category': 'dairy-bakery'},
        ],
        'mine': false,
      })!;

  @override
  Future<ShopInfo?> myShop() async => hasShop
      ? ShopInfo.parse({..._shopJson(), 'address': 'Main Market', 'hours': '9 am – 9 pm', 'lat': 28.4, 'lng': 77.3, 'products': 2, 'live': 1})
      : null;

  @override
  Future<List<SellerProduct>> myProducts() async => [
        SellerProduct.parse({..._productJson(), 'switch': true, 'stock': 5, 'details': '', 'status': 'active'})!,
        SellerProduct.parse({..._productJson(id: 'g_2', name: 'Amul Milk', inStock: false), 'switch': false, 'stock': null, 'details': '', 'status': 'active'})!,
        if (withCatalog)
          SellerProduct.parse({..._productJson(id: 'g_3', name: 'Tata Salt'), 'switch': true, 'stock': null, 'details': '', 'status': catalogStatus, 'catalog': true, 'shopPrice': 25})!,
      ];
  bool withCatalog = false;
  String catalogStatus = 'active';

  @override
  Future<SellerProduct?> setStock(String id, bool inStock) async {
    stockCalls.add((id, inStock));
    return SellerProduct.parse({..._productJson(inStock: inStock), 'switch': inStock, 'stock': 5});
  }

  @override
  Future<void> removeProduct(String id) async => removed.add(id);


  @override
  Future<SellerProduct?> editProduct(String id, ProductDraft d) async {
    edited.add((id, d));
    return SellerProduct.parse(_productJson());
  }

  @override
  Future<BazaarHomeData> home() async {
    final d = homeData;
    if (d == null) throw ApiException('no_location', 'Set your area to see shops near you.', 409);
    return d;
  }

  @override
  Future<SearchPage> search({String q = '', String cat = '', String sort = 'relevance', int page = 0, bool wide = false}) {
    wides.add(wide);
    searches.add((q, cat, sort, page));
    return (pending[q] = Completer<SearchPage>()).future;
  }

  @override
  Future<SellerProduct?> addProduct(ProductDraft d) async {
    added.add(d);
    return SellerProduct.parse(_productJson());
  }

  // no orders in these tests (the "Your orders" strip stays hidden)
  @override
  Future<List<Order>> myOrders() async => const [];
}

void main() {
  group('parsing', () {
    test('product card with shop, MRP and photos', () {
      final p = ProductCard.parse(_productJson(photo: _photo))!;
      expect(p.id, 'g_1');
      expect(p.name, 'Aashirvaad Atta');
      expect(p.unit, '1 kg');
      expect(p.price, 45);
      expect(p.mrp, 50);
      expect(p.off, 10);
      expect(p.photo, _photo);
      expect(p.photos, [_photo]);
      expect(p.shop!.name, 'Sharma Kirana');
      expect(p.shop!.distanceM, 800);
      expect(p.inStock, isTrue);
    });

    test('nulls and bad values become safe defaults', () {
      final p = ProductCard.parse({'id': 'g_2', 'name': 'Milk', 'price': 30, 'mrp': null, 'category': 'weird', 'photo': 'bad id', 'shop': null})!;
      expect(p.mrp, isNull);
      expect(p.off, 0);
      expect(p.category, 'other');
      expect(p.photo, '');
      expect(p.photos, isEmpty);
      expect(p.shop, isNull);
      // MRP not above the price is dropped
      expect(ProductCard.parse({'id': 'g_3', 'name': 'Eggs', 'price': 60, 'mrp': 60})!.mrp, isNull);
      expect(ProductCard.parse({'id': '<x>', 'name': 'Bad'}), isNull);
      expect(ProductCard.parse({'id': 'g_4', 'name': ''}), isNull);
      expect(ProductCard.parse(null), isNull);
      final s = ShopCard.parse({'id': 's_9', 'name': 'Shop', 'distanceM': null})!;
      expect(s.distanceM, isNull);
      expect(s.isOpen, isTrue);
      expect(s.logo, '');
      expect(ShopCard.parse({'id': 's_9'}), isNull);
      // the server leaves distanceM out when it doesn't know my point: no "0 m"
      final noDist = ProductCard.parse({..._productJson(), 'shop': {'id': 's_1', 'name': 'Sharma Kirana'}})!;
      expect(noDist.shop!.distanceM, isNull);
    });

    test('seller product keeps switch, stock and details', () {
      final j = {..._productJson(inStock: false), 'switch': true, 'stock': 0, 'details': 'Whole wheat', 'status': 'active'};
      final sp = SellerProduct.parse(j)!;
      expect(sp.switchOn, isTrue);
      expect(sp.stock, 0);
      expect(sp.card.inStock, isFalse);
      expect(sp.details, 'Whole wheat');
      expect(SellerProduct.parse({..._productJson(), 'stock': null})!.stock, isNull);
    });

    test('bazaar home and search pages', () {
      final d = BazaarHomeData.parse({
        'radiusKm': 5,
        'wider': true,
        'categories': [
          {'id': 'grocery', 'count': 3},
          {'id': 'nope', 'count': 2},
          {'id': 'dairy-bakery', 'count': 0},
        ],
        'shops': [_shopJson(), 'junk'],
        'fresh': [_productJson()],
      });
      expect(d.wider, isTrue);
      expect(d.categories, [('grocery', 3)]);
      expect(d.shops, hasLength(1));
      expect(d.fresh, hasLength(1));
      expect(d.empty, isFalse);
      expect(BazaarHomeData.parse({}).empty, isTrue);
      final sp = SearchPage.parse({'items': [_productJson()], 'shops': <Object>[], 'more': true, 'page': 2});
      expect(sp.more, isTrue);
      expect(sp.page, 2);
    });

    test('my shop info', () {
      final s = ShopInfo.parse({'id': 's_1', 'name': 'Sharma', 'category': 'grocery', 'lat': 28.4, 'lng': 77.3, 'products': 4, 'live': 3, 'isOpen': false, 'verification': 'unverified'})!;
      expect(s.lat, 28.4);
      expect(s.products, 4);
      expect(s.live, 3);
      expect(s.isOpen, isFalse);
      expect(s.verified, isFalse);
      expect(ShopInfo.parse(null), isNull);
    });
  });

  group('helpers', () {
    test('category labels and fallback', () {
      expect(bazaarCats.map((c) => c.id), [
        'grocery', 'fruits-veg', 'dairy-bakery', 'snacks-drinks', 'meat-fish', 'pharmacy', 'personal-care', 'home-kitchen',
        'electronics', 'mobiles', 'fashion', 'stationery', 'pet', 'restaurant', 'other',
      ]);
      expect(bazaarCat('grocery').label, 'Grocery & Staples');
      expect(bazaarCat('grocery').emoji, '🛒');
      expect(bazaarCat('mobiles').label, 'Mobiles & Accessories');
      expect(bazaarCat('unknown').label, 'Other');
      expect(bazaarCat('unknown').emoji, '🛍️');
      expect(bazaarCat('').id, 'other');
    });

    test('distance', () {
      expect(fmtDistance(800), '800 m');
      expect(fmtDistance(10), '50 m');
      expect(fmtDistance(0), '50 m');
      expect(fmtDistance(1200), '1.2 km');
      expect(fmtDistance(990), '1.0 km');
      expect(fmtDistance(4960), '5.0 km');
      expect(fmtDistance(-5), '50 m');
    });

    test('discount is rounded down and only for a real MRP', () {
      expect(discountPct(45, 50), 10);
      expect(discountPct(99, 150), 34); // 34.0
      expect(discountPct(67, 100), 33);
      expect(discountPct(199, 200), 0);
      expect(discountPct(50, 50), 0);
      expect(discountPct(60, 50), 0);
      expect(discountPct(50, null), 0);
    });

    test('recent searches: newest first, no duplicates, at most 5', () {
      RecentSearches.clear();
      expect(RecentSearches.read(), isEmpty);
      for (final q in ['atta', 'milk', 'eggs', 'bread', 'rice', 'dal']) {
        RecentSearches.add(q);
      }
      expect(RecentSearches.read(), ['dal', 'rice', 'bread', 'eggs', 'milk']);
      RecentSearches.add('  MILK ');
      expect(RecentSearches.read(), ['MILK', 'dal', 'rice', 'bread', 'eggs']);
      RecentSearches.add('   ');
      expect(RecentSearches.read(), hasLength(5));
      Prefs.instance.set(RecentSearches.key, ['ok', 3, null, '']);
      expect(RecentSearches.read(), ['ok']);
      RecentSearches.clear();
    });

    test('product form: same rules as the server', () {
      ProductDraft ok() => ProductDraft(name: 'Atta', category: 'grocery', price: '45', photos: const [_photo]);
      expect(ok().check(), isNull);
      expect((ok()..photos = const []).check(), 'Add 1 to 6 photos.');
      expect((ok()..photos = List.filled(7, _photo)).check(), 'Add 1 to 6 photos.');
      expect((ok()..name = ' A ').check(), "Write the product's name.");
      expect((ok()..category = null).check(), 'Pick a category.');
      expect((ok()..category = 'cars').check(), 'Pick a category.');
      expect((ok()..price = '').check(), 'Set a price between ₹1 and ₹5,00,000.');
      expect((ok()..price = '0').check(), 'Set a price between ₹1 and ₹5,00,000.');
      expect((ok()..price = '500001').check(), 'Set a price between ₹1 and ₹5,00,000.');
      expect((ok()..price = '500000').check(), isNull);
      expect((ok()..mrp = '40').check(), "The MRP can't be less than your price.");
      expect((ok()..mrp = '45').check(), isNull);
      expect((ok()..mrp = '500001').check(), "The MRP can't be less than your price.");
      expect((ok()..stock = '100001').check(), 'Stock must be between 0 and 1,00,000.');
      expect((ok()..stock = '0').check(), isNull);
      expect((ok()..brand = 'x' * 41).check(), 'Keep the brand under 40 letters.');
      expect((ok()..unit = 'x' * 25).check(), 'Keep the unit under 24 letters.');
      expect((ok()..details = 'x' * 601).check(), 'Keep the details under 600 letters.');
      final j = (ok()
            ..mrp = ''
            ..stock = '')
          .toJson();
      expect(j['mrp'], 0);
      expect(j['stock'], isNull);
      expect(j['price'], 45);
      expect((ok()..stock = '12').toJson()['stock'], 12);
    });

    test('shop types: same codes and order as the server and the website', () {
      final server = RegExp(r'^\t"([A-Z]{1,2})":\s+"[a-z-]+",', multiLine: true)
          .allMatches(File('../server/internal/app/shop_types.go').readAsStringSync())
          .map((m) => m.group(1))
          .toList();
      expect(server, hasLength(20));
      expect(shopTypes.map((t) => t.code).toList(), server);
      final web = File('../web/index.html').readAsStringSync();
      for (final t in shopTypes) {
        expect(web.contains('["${t.code}", "${t.emoji}", "${t.label}"]'), isTrue, reason: 'web label for ${t.code}');
      }
      expect(shopTypeOf('C')!.label, 'Chemist (Medical store)');
      expect(shopTypeOf('g'), isNull);
      expect(shopTypeOf(null), isNull);
      expect(shopCodeOf('G-1001'), 'G-1001');
      for (final bad in ['g-1001', 'G1001', 'G-12', '<b>G-1001</b>', 42, null]) {
        expect(shopCodeOf(bad), '', reason: '$bad');
      }
      expect(shopCodePreview(null, 0), 'The letters of your NeighborDoor code show your shop type.');
      expect(shopCodePreview('H', 1042), 'Your NeighborDoor code: H-1042');
      expect(shopCodePreview('AP', 0), 'Your NeighborDoor code will be AP-<number>. You get your number when you open.');
      final card = ShopCard.parse({'id': 's_abc123', 'name': 'Apollo', 'category': 'pharmacy', 'code': 'C-1002'})!;
      expect(card.code, 'C-1002');
      final info = ShopInfo.parse({'id': 's_abc123', 'name': 'Apollo', 'type': 'C', 'number': 1002, 'code': 'C-1002'})!;
      expect([info.type, info.number, info.code], ['C', 1002, 'C-1002']);
      expect(ShopInfo.parse({'id': 's_abc123', 'name': 'Old', 'type': 'ZZ', 'code': 'x'})!.type, '');
    });

    test('shop form: same rules as the server', () {
      ShopDraft ok() => ShopDraft(name: 'Sharma Kirana', type: 'G', address: 'Main Market', lat: 28.4, lng: 77.3);
      expect(ok().check(), isNull);
      expect(ok().toJson()['type'], 'G');
      expect(ok().toJson().containsKey('category'), isFalse);
      expect((ok()..name = 'S').check(), 'Give your shop a name.');
      for (final bad in [null, '', 'g', 'XY', 'grocery']) {
        expect((ok()..type = bad).check(), 'Pick what kind of shop this is.', reason: '$bad');
      }
      expect((ok()..lat = null).check(), "Set your shop's location on the map.");
      expect((ok()
            ..lat = 0
            ..lng = 0)
          .check(), "Set your shop's location on the map.");
      expect((ok()..address = '  ').check(), "Add your shop's address, so riders and customers can find it.");
      expect(ok().toJson()['isOpen'], isTrue);
    });
  });

  group('screens at 360 x 640', () {
    final store = AppStore.instance;

    Future<void> render(WidgetTester tester, Widget home, {Brightness b = Brightness.light}) async {
      await tester.binding.setSurfaceSize(const Size(360, 640));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      await tester.pumpWidget(AppScope(
        store: store,
        child: MaterialApp(navigatorKey: navigatorKey, theme: buildTheme(b), home: Scaffold(body: home)),
      ));
      await tester.pump();
      await tester.pump();
    }

    testWidgets('bazaar home with shops and products, light and dark', (tester) async {
      final data = BazaarHomeData.parse({
        'wider': true,
        'categories': [
          {'id': 'grocery', 'count': 3},
          {'id': 'dairy-bakery', 'count': 1},
        ],
        'shops': [
          _shopJson(),
          _shopJson(id: 's_2', name: 'A very long shop name that will not fit on one line', open: false, dist: 1240),
        ],
        'fresh': [
          _productJson(),
          _productJson(id: 'g_2', name: 'Amul Taaza Toned Milk with a long long name', price: 27, mrp: null, inStock: false),
        ],
      });
      for (final b in [Brightness.light, Brightness.dark]) {
        await render(tester, BazaarHome(key: UniqueKey(), client: _Fake(homeData: data), onNeighborRequests: () {}), b: b);
        expect(find.text(searchHint), findsOneWidget);
        expect(find.text(widerNote), findsOneWidget);
        expect(find.text('Grocery & Staples'), findsWidgets);
        expect(find.text('Dairy, Bread & Eggs'), findsOneWidget);
        expect(find.text('Shops near you'), findsOneWidget);
        expect(find.text('800 m'), findsOneWidget);
        expect(find.text('1.2 km · Closed now'), findsOneWidget);
        await tester.scrollUntilVisible(find.text('Fresh near you'), 200, scrollable: _vertical);
        await tester.scrollUntilVisible(find.text('Aashirvaad Atta'), 200, scrollable: _vertical);
        expect(find.text('10% off'), findsWidgets);
        expect(find.text('₹45'), findsOneWidget);
        expect(find.text('₹50'), findsOneWidget);
        expect(find.text('Sharma Kirana · 800 m'), findsWidgets);
        expect(find.text('Out of stock'), findsOneWidget);
        await tester.scrollUntilVisible(find.text('See neighbor requests'), 200, scrollable: _vertical);
        expect(find.text('Help from neighbors'), findsOneWidget);
        expect(find.text('Secondhand'), findsOneWidget);
        expect(tester.takeException(), isNull);
      }
    });

    testWidgets('bazaar home empty state and "See neighbor requests"', (tester) async {
      var asked = 0;
      await render(tester, BazaarHome(client: _Fake(homeData: const BazaarHomeData()), onNeighborRequests: () => asked++));
      expect(find.text('No shops near you yet. Know a shop owner? Tell them to sell on NeighborDoor.'), findsOneWidget);
      expect(find.text('Open your own shop'), findsOneWidget);
      await tester.scrollUntilVisible(find.text('See neighbor requests'), 200, scrollable: _vertical);
      await tester.tap(find.text('See neighbor requests'));
      expect(asked, 1);
      expect(tester.takeException(), isNull);
    });

    testWidgets('bazaar home without an area asks to set it', (tester) async {
      await render(tester, BazaarHome(client: _Fake(), onNeighborRequests: () {}));
      expect(find.text('Set your area to see shops near you.'), findsOneWidget);
      expect(find.text('Set your area'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    testWidgets('search: debounced, stale answers ignored, empty text', (tester) async {
      RecentSearches.clear();
      final fake = _Fake();
      await render(tester, BazaarSearchScreen(client: fake, searchClient: const _NoSuggestions()));
      await tester.enterText(find.byType(TextField), 'mil');
      await tester.pump(const Duration(milliseconds: 100));
      expect(fake.searches, isEmpty); // still typing
      await tester.enterText(find.byType(TextField), 'milk');
      await tester.pump(const Duration(milliseconds: 300));
      expect(fake.searches.map((s) => s.$1), ['milk']);
      await tester.enterText(find.byType(TextField), 'milk bread');
      await tester.pump(const Duration(milliseconds: 300));
      expect(fake.searches.map((s) => s.$1), ['milk', 'milk bread']);

      // the newer search answers first; the older answer arrives later and must be ignored
      fake.pending['milk bread']!.complete(SearchPage.parse({
        'items': [_productJson(id: 'g_b', name: 'Brown Bread')],
        'shops': [_shopJson(id: 's_b', name: 'Bread Shop')],
        'wider': true,
        'more': true,
        'page': 0,
      }));
      await tester.pump();
      fake.pending['milk']!.complete(SearchPage.parse({
        'items': [_productJson(id: 'g_m', name: 'Toned Milk')],
      }));
      await tester.pump();
      expect(find.text('Brown Bread'), findsOneWidget);
      expect(find.text('Toned Milk'), findsNothing);
      expect(find.text('Bread Shop'), findsOneWidget);

      await tester.scrollUntilVisible(find.text('Load more'), 200, scrollable: _vertical);
      await tester.tap(find.text('Load more'));
      await tester.pump();
      expect(fake.searches.last, ('milk bread', '', 'relevance', 1));
      expect(fake.wides.last, isTrue); // later pages keep the widened 5 km radius
      expect(fake.wides.first, isFalse);

      // nothing found
      await tester.enterText(find.byType(TextField), 'xyzz');
      await tester.pump(const Duration(milliseconds: 300));
      fake.pending['xyzz']!.complete(const SearchPage());
      await tester.pump();
      expect(find.text('Nothing found for “xyzz”.'), findsOneWidget);

      // submitting remembers the search
      await tester.testTextInput.receiveAction(TextInputAction.search);
      await tester.pump();
      expect(RecentSearches.read().first, 'xyzz');
      fake.pending['xyzz']!.complete(const SearchPage());
      await tester.pump();
      expect(tester.takeException(), isNull);
      RecentSearches.clear();
      await tester.pump(const Duration(seconds: 1)); // let the settings file timer run
    });

    testWidgets('search sort and category are sent', (tester) async {
      final fake = _Fake();
      await render(tester, BazaarSearchScreen(client: fake, cat: 'grocery', searchClient: const _NoSuggestions()));
      expect(fake.searches, [('', 'grocery', 'relevance', 0)]);
      fake.pending['']!.complete(SearchPage.parse({'items': [_productJson()]}));
      await tester.pump();
      await tester.tap(find.text('Relevance'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Price: low to high').last);
      await tester.pumpAndSettle();
      expect(fake.searches.last, ('', 'grocery', 'price_low', 0));
      fake.pending['']!.complete(const SearchPage());
      await tester.pump();
      expect(tester.takeException(), isNull);
    });

    testWidgets('product form shows the first problem and checks MRP', (tester) async {
      final fake = _Fake();
      for (final b in [Brightness.light, Brightness.dark]) {
        await render(tester, ProductFormScreen(key: UniqueKey(), client: fake), b: b);
        final save = find.widgetWithText(FilledButton, 'Add product');
        await tester.scrollUntilVisible(save, 200, scrollable: _vertical);
        await tester.ensureVisible(save);
        await tester.pump();
        await tester.tap(save);
        await tester.pump();
        expect(find.text('Add 1 to 6 photos.'), findsOneWidget);
        expect(tester.takeException(), isNull);
        await tester.pump(const Duration(seconds: 8));
      }

      // editing an existing product: its photos are kept; the name rule is checked
      final existing = SellerProduct.parse({..._productJson(photo: _photo), 'switch': true, 'stock': 5, 'details': ''})!;
      await render(tester, ProductFormScreen(client: fake, product: existing));
      await tester.enterText(find.widgetWithText(TextField, 'Name'), 'A');
      final save = find.widgetWithText(FilledButton, 'Save product');
      await tester.scrollUntilVisible(save, 200, scrollable: _vertical);
      await tester.ensureVisible(save);
      await tester.pump();
      await tester.tap(save);
      await tester.pump();
      expect(find.text("Write the product's name."), findsOneWidget);
      await tester.pump(const Duration(seconds: 8));

      await tester.scrollUntilVisible(find.widgetWithText(TextField, 'MRP ₹ (optional)'), -200, scrollable: _vertical);
      await tester.enterText(find.widgetWithText(TextField, 'MRP ₹ (optional)'), '40');
      await tester.scrollUntilVisible(find.widgetWithText(TextField, 'Name'), -200, scrollable: _vertical);
      await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Atta');
      await tester.scrollUntilVisible(save, 200, scrollable: _vertical);
      await tester.ensureVisible(save);
      await tester.pump();
      await tester.tap(save);
      await tester.pump();
      expect(find.text("The MRP can't be less than your price."), findsOneWidget);
      expect(tester.takeException(), isNull);
      await tester.pump(const Duration(seconds: 8));
    });

    testWidgets('a valid edit is sent and the form closes', (tester) async {
      final fake = _Fake();
      final existing = SellerProduct.parse({..._productJson(photo: _photo), 'switch': true, 'stock': 5, 'details': 'Whole wheat'})!;
      bool? result;
      await render(
        tester,
        Builder(
          builder: (ctx) => TextButton(
            onPressed: () async => result = await Navigator.of(ctx).push<bool>(MaterialPageRoute(builder: (_) => ProductFormScreen(client: fake, product: existing))),
            child: const Text('open'),
          ),
        ),
      );
      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();
      await tester.scrollUntilVisible(find.widgetWithText(TextField, 'Price ₹'), 200, scrollable: _vertical);
      await tester.enterText(find.widgetWithText(TextField, 'Price ₹'), '48');
      final save = find.widgetWithText(FilledButton, 'Save product');
      await tester.scrollUntilVisible(save, 200, scrollable: _vertical);
      await tester.ensureVisible(save);
      await tester.pump();
      await tester.tap(save);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      expect(fake.edited, hasLength(1));
      final j = fake.edited.single.$2.toJson();
      expect(fake.edited.single.$1, 'g_1');
      expect(j['price'], 48);
      expect(j['mrp'], 50);
      expect(j['stock'], 5);
      expect(j['photos'], [_photo]);
      expect(j['details'], 'Whole wheat');
      expect(result, isTrue);
      expect(find.text('Product saved'), findsOneWidget);
      expect(tester.takeException(), isNull);
      await tester.pump(const Duration(seconds: 8));
    });

    testWidgets('product, shop and my shop pages fit a small phone', (tester) async {
      final fake = _Fake();
      for (final b in [Brightness.light, Brightness.dark]) {
        await render(tester, ProductScreen(key: UniqueKey(), id: 'g_1', client: fake), b: b);
        expect(find.text('Add to cart'), findsOneWidget);
        expect(find.text('10% off'), findsOneWidget);
        expect(find.text('In stock'), findsOneWidget);
        await tester.scrollUntilVisible(find.text('Whole wheat flour'), 200, scrollable: _vertical);
        expect(find.text('Sharma Kirana'), findsWidgets);
        expect(tester.takeException(), isNull);

        await render(tester, ShopScreen(key: UniqueKey(), id: 's_1', client: fake), b: b);
        expect(find.text('Closed now'), findsOneWidget);
        expect(find.text('9 am – 9 pm, closed Tuesday'), findsOneWidget);
        expect(find.text('All'), findsOneWidget); // two categories → chips
        await tester.ensureVisible(find.text('🥛 Dairy, Bread & Eggs'));
        await tester.pump();
        await tester.tap(find.text('🥛 Dairy, Bread & Eggs'));
        await tester.pump();
        expect(find.text('Aashirvaad Atta'), findsNothing);
        expect(find.text('Amul Milk'), findsOneWidget);
        expect(tester.takeException(), isNull);

        await render(tester, MyShopScreen(key: UniqueKey(), client: fake), b: b);
        expect(find.text('My shop'), findsOneWidget);
        expect(find.text('Edit shop'), findsOneWidget);
        expect(find.text('2 products'), findsOneWidget);
        await tester.scrollUntilVisible(find.text('Remove').first, 200, scrollable: _vertical);
        expect(find.text('5 in stock'), findsOneWidget);
        expect(tester.takeException(), isNull);
      }
    });

    testWidgets('my shop: stock switch and remove with confirm', (tester) async {
      final fake = _Fake();
      await render(tester, MyShopScreen(client: fake));
      await tester.scrollUntilVisible(find.byType(Switch).first, 200, scrollable: _vertical);
      await tester.ensureVisible(find.byType(Switch).first);
      await tester.pump();
      await tester.tap(find.byType(Switch).first);
      await tester.pump();
      expect(fake.stockCalls, [('g_1', false)]);
      await tester.pump(const Duration(seconds: 8));
      await tester.ensureVisible(find.text('Remove').first);
      await tester.pump();
      await tester.tap(find.text('Remove').first);
      await tester.pumpAndSettle();
      expect(find.text('Remove this product from your shop?'), findsOneWidget);
      await tester.tap(find.widgetWithText(FilledButton, 'Remove'));
      await tester.pump();
      expect(fake.removed, ['g_1']);
      await tester.pump(const Duration(seconds: 8));
      expect(tester.takeException(), isNull);
    });

    testWidgets('my shop: a catalogue product only has its stock switch', (tester) async {
      final fake = _Fake()..withCatalog = true;
      await render(tester, MyShopScreen(client: fake));
      await tester.scrollUntilVisible(find.text('From the NeighborDoor catalogue · You get ₹25'), 200, scrollable: _vertical);
      expect(find.text('From the NeighborDoor catalogue · You get ₹25'), findsOneWidget);
      expect(find.text('Edit'), findsNWidgets(2)); // the two products the seller added, not the catalogue one
      expect(find.text('Remove'), findsNWidgets(2));
      expect(find.byType(Switch), findsNWidgets(3));
      expect(tester.takeException(), isNull);
    });

    testWidgets('my shop: a product NeighborDoor hid shows Hidden, like the website', (tester) async {
      final fake = _Fake()
        ..withCatalog = true
        ..catalogStatus = 'hidden';
      await render(tester, MyShopScreen(client: fake));
      await tester.scrollUntilVisible(find.text('Hidden'), 200, scrollable: _vertical);
      expect(find.text('Hidden'), findsOneWidget);
      expect(File('../web/index.html').readAsStringSync(), contains('<span class="pill bad">Hidden</span>'));
      expect(tester.takeException(), isNull);
    });

    test('catalogue note: same words as the website', () {
      final web = File('../web/index.html').readAsStringSync();
      expect(web, contains('"From the NeighborDoor catalogue" + share'));
      expect(web, contains(r'` · You get ₹${p.shopPrice.toLocaleString("en-IN")}`'));
      expect(catalogNote(SellerProduct.parse({..._productJson(), 'catalog': true, 'shopPrice': 125000})!), 'From the NeighborDoor catalogue · You get ₹1,25,000');
      expect(catalogNote(SellerProduct.parse({..._productJson(), 'catalog': true, 'shopPrice': -5})!), 'From the NeighborDoor catalogue');
      expect(catalogNote(SellerProduct.parse({..._productJson(), 'catalog': 'yes', 'shopPrice': 9})!), '');
      expect(SellerProduct.parse(_productJson())!.catalog, isFalse);
    });

    testWidgets('no shop yet: open your shop', (tester) async {
      final fake = _Fake()..hasShop = false;
      await render(tester, MyShopScreen(client: fake));
      expect(find.text('Sell on NeighborDoor'), findsOneWidget);
      expect(find.text('Open your shop'), findsOneWidget);
      expect(hasShopFlag.value, isFalse);
      expect(tester.takeException(), isNull);
    });
  });

  test('the shopHome flag follows the server', () async {
    shopHomeFlag.value = false;
    await loadShopHome(_Fake()..flag = true);
    expect(shopHomeFlag.value, isTrue);
    await loadShopHome(_Fake()..flagError = true);
    expect(shopHomeFlag.value, isTrue); // a failed check keeps the last answer
    await loadShopHome(_Fake()..flag = false);
    expect(shopHomeFlag.value, isFalse);
  });
}
