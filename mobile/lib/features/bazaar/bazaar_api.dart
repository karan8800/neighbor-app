import 'package:flutter/foundation.dart';

import '../../core/api.dart';
import '../../core/json.dart';
import '../store/store_models.dart';
import 'bazaar_models.dart';
import 'order_models.dart';

/// The bazaar's server calls (shop.go, orders.go). Screens take a client so tests can pass a fake one.
class BazaarClient {
  const BazaarClient();
  static BazaarClient instance = const BazaarClient();

  Api get _api => Api.instance;

  /// GET /auth/config → shopHome: show the bazaar as the home page.
  Future<bool> shopHome() async => (await _api.get('/auth/config'))['shopHome'] == true;

  /// GET /auth/config → orderDeliveryFee (₹, e.g. 20): shown on the checkout's "Delivery ₹20"
  /// chip before the first quote. Null when the server doesn't say.
  Future<int?> orderDeliveryFee() async {
    final v = (await _api.get('/auth/config'))['orderDeliveryFee'];
    return v is num ? asInt(v, 0, 0) : null;
  }

  Future<BazaarHomeData> home() async => BazaarHomeData.parse(await _api.get('/bazaar'));

  Future<SearchPage> search({String q = '', String cat = '', String sort = 'relevance', int page = 0, bool wide = false}) async {
    final query = <String, String>{
      if (q.trim().isNotEmpty) 'q': q.trim(),
      if (cat.isNotEmpty) 'cat': cat,
      if (sort.isNotEmpty && sort != 'relevance') 'sort': sort,
      if (page > 0) 'page': '$page',
      // keep the 5 km radius the first page widened to
      if (page > 0 && wide) 'wide': '1',
    };
    return SearchPage.parse(await _api.get('/bazaar/search', query));
  }

  Future<ShopPage> shop(String id) async {
    final p = ShopPage.parse(await _api.get('/shops/${Uri.encodeComponent(id)}'));
    if (p == null) throw ApiException('not_found', 'This shop is not available right now.', 404);
    return p;
  }

  Future<ProductCard> product(String id) async {
    final p = ProductCard.parse(await _api.get('/products/${Uri.encodeComponent(id)}'));
    if (p == null) throw ApiException('not_found', 'This product is not available right now.', 404);
    return p;
  }

  // ---- seller

  /// Null before the account opens a shop.
  Future<ShopInfo?> myShop() async => ShopInfo.parse((await _api.get('/me/shop'))['shop']);

  Future<ShopInfo?> saveShop(ShopDraft d) async => ShopInfo.parse((await _api.put('/me/shop', d.toJson()))['shop']);

  Future<List<SellerProduct>> myProducts() async => SellerProduct.list((await _api.get('/me/shop/products'))['items']);

  Future<SellerProduct?> addProduct(ProductDraft d) async => SellerProduct.parse(await _api.post('/me/shop/products', d.toJson()));

  Future<SellerProduct?> editProduct(String id, ProductDraft d) async =>
      SellerProduct.parse(await _api.put('/me/shop/products/${Uri.encodeComponent(id)}', d.toJson()));

  Future<SellerProduct?> setStock(String id, bool inStock) async =>
      SellerProduct.parse(await _api.post('/me/shop/products/${Uri.encodeComponent(id)}/stock', {'inStock': inStock}));

  Future<void> removeProduct(String id) async => _api.delete('/me/shop/products/${Uri.encodeComponent(id)}');

  // ---- orders, customer side (orders.go)

  /// POST /orders/quote: live prices and availability for the cart body.
  Future<Quote> quote(Map<String, dynamic> cart) async {
    final q = Quote.parse(await _api.post('/orders/quote', cart));
    if (q == null) throw ApiException('bad_answer', "Couldn't price your cart. Please try again.");
    return q;
  }

  /// POST /orders: places the order; the answer is the customer view.
  Future<Order> placeOrder(Map<String, dynamic> cart) async {
    final o = Order.parse(await _api.post('/orders', cart));
    if (o == null) throw ApiException('bad_answer', "Couldn't read the order. Check My orders.");
    return o;
  }

  /// GET /orders: my orders, newest first.
  Future<List<Order>> myOrders() async => Order.list((await _api.get('/orders'))['items']);

  Future<Order> myOrder(String id) async {
    final o = Order.parse(await _api.get('/orders/${Uri.encodeComponent(id)}'));
    if (o == null) throw ApiException('not_found', 'This order is not available.', 404);
    return o;
  }

  /// POST /orders/{id}/cancel {reason?}.
  Future<Order> cancelOrder(String id, {String reason = ''}) async {
    final o = Order.parse(await _api.post('/orders/${Uri.encodeComponent(id)}/cancel', {'reason': reason}));
    if (o == null) throw ApiException('not_found', 'This order is not available.', 404);
    return o;
  }

  // ---- orders, shop side (the Seller Hub)

  /// GET /me/shop/orders?view=new|preparing|ready|done|all.
  Future<HubOrdersPage> shopOrders({String view = 'new'}) async => HubOrdersPage.parse(await _api.get('/me/shop/orders', {'view': view}));

  Future<Order> shopOrder(String id) async {
    final o = Order.parse(await _api.get('/me/shop/orders/${Uri.encodeComponent(id)}'));
    if (o == null) throw ApiException('not_found', 'This order is not available.', 404);
    return o;
  }

  /// POST /me/shop/orders/{id} {action, reason?, otp?}; the answer is the seller view.
  Future<Order> shopOrderAction(String id, String action, {String reason = '', String otp = ''}) async {
    final o = Order.parse(await _api.post('/me/shop/orders/${Uri.encodeComponent(id)}', {
      'action': action,
      if (reason.isNotEmpty) 'reason': reason,
      if (otp.isNotEmpty) 'otp': otp,
    }));
    if (o == null) throw ApiException('not_found', 'This order is not available.', 404);
    return o;
  }

  // ---- NeighborDoor store, customer side (store.go)

  /// GET /store: the store near the customer (the server uses the profile point) and a page of its
  /// items; with [q] / [cat] it searches them.
  Future<StoreHomeData> storeHome({String q = '', String cat = '', int offset = 0, int limit = 40}) async {
    final t = q.trim();
    return StoreHomeData.parse(await _api.get('/store', {
      if (t.isNotEmpty) 'q': t.length > 80 ? t.substring(0, 80) : t,
      if (cat.isNotEmpty) 'cat': cat,
      if (offset > 0) 'offset': '$offset',
      'limit': '$limit',
    }));
  }

  /// POST /store/quote: live prices, stock problems and the delivery fee.
  Future<StoreQuote> storeQuote(Map<String, dynamic> body) async => StoreQuote.parse(await _api.post('/store/quote', body));

  /// POST /store/orders: places a store order; the answer is the customer view.
  Future<StoreOrder> placeStoreOrder(Map<String, dynamic> body) async {
    final o = StoreOrder.parse(await _api.post('/store/orders', body));
    if (o == null) throw ApiException('bad_answer', "Couldn't read the order. Check My orders.");
    return o;
  }

  /// GET /store/orders: my store orders.
  Future<List<StoreOrder>> storeOrders() async => StoreOrder.list((await _api.get('/store/orders'))['items']);

  Future<StoreOrder> storeOrder(String id) async {
    final o = StoreOrder.parse(await _api.get('/store/orders/${Uri.encodeComponent(id)}'));
    if (o == null) throw ApiException('not_found', 'This order is not available.', 404);
    return o;
  }

  /// POST /store/orders/{id}/cancel {reason}.
  Future<StoreOrder> cancelStoreOrder(String id, {String reason = ''}) async {
    final o = StoreOrder.parse(await _api.post('/store/orders/${Uri.encodeComponent(id)}/cancel', {'reason': reason}));
    if (o == null) throw ApiException('not_found', 'This order is not available.', 404);
    return o;
  }

  // ---- NeighborDoor store, shop side (store_bags.go, store_ledger.go)

  /// GET /me/shop/bags: what to pack for NeighborDoor store orders.
  Future<BagsPage> shopBags() async => BagsPage.parse(await _api.get('/me/shop/bags'));

  /// POST /me/shop/bags/{order} {action: packed | cant_supply, reason}.
  Future<void> shopBagAction(String order, String action, {String reason = ''}) =>
      _api.post('/me/shop/bags/${Uri.encodeComponent(order)}', {'action': action, if (action == 'cant_supply') 'reason': reason});

  /// GET /me/shop/ledger: what NeighborDoor owes the shop.
  Future<Ledger?> shopLedger() async => Ledger.parse(await _api.get('/me/shop/ledger'));
}

/// Whether the home tab shows the bazaar (server flag SHOP_HOME). False until loaded, so the home
/// stays exactly as before when the server says no or can't be reached.
final ValueNotifier<bool> shopHomeFlag = ValueNotifier<bool>(false);

/// Whether the account already has a shop (for the menu's "Sell on NeighborDoor" / "My shop").
final ValueNotifier<bool?> hasShopFlag = ValueNotifier<bool?>(null);

Future<void>? _loadingFlag;

/// Loads the flag once at a time; failures keep the current value.
Future<void> loadShopHome([BazaarClient? client]) {
  return _loadingFlag ??= () async {
    try {
      shopHomeFlag.value = await (client ?? BazaarClient.instance).shopHome();
    } on ApiException {
      // keep what we had; tried again on the next refresh
    } finally {
      _loadingFlag = null;
    }
  }();
}
