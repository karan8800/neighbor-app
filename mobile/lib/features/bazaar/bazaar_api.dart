import 'package:flutter/foundation.dart';

import '../../core/api.dart';
import 'bazaar_models.dart';

/// The bazaar's server calls (shop.go). Screens take a client so tests can pass a fake one.
class BazaarClient {
  const BazaarClient();
  static BazaarClient instance = const BazaarClient();

  Api get _api => Api.instance;

  /// GET /auth/config → shopHome: show the bazaar as the home page.
  Future<bool> shopHome() async => (await _api.get('/auth/config'))['shopHome'] == true;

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
