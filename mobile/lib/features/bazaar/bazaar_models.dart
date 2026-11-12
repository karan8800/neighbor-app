import '../../core/format.dart';
import '../../core/json.dart';
import '../../core/prefs.dart';

// The neighbourhood bazaar (phase 1: browse, search, sellers list products; no buying yet).
// The server (server/internal/app/shop.go) owns every rule; these helpers parse its answers and
// check forms with the same limits so people see the problem before sending.

/// A shop/product category: the id the server uses, a friendly label and an emoji.
class BazaarCat {
  const BazaarCat(this.id, this.label, this.emoji);
  final String id, label, emoji;
}

/// Same list and order as the server's `shopCategories`.
const bazaarCats = <BazaarCat>[
  BazaarCat('grocery', 'Grocery & Staples', '🛒'),
  BazaarCat('fruits-veg', 'Fruits & Vegetables', '🥦'),
  BazaarCat('dairy-bakery', 'Dairy, Bread & Eggs', '🥛'),
  BazaarCat('snacks-drinks', 'Snacks & Drinks', '🍿'),
  BazaarCat('meat-fish', 'Meat & Fish', '🍗'),
  BazaarCat('pharmacy', 'Pharmacy', '💊'),
  BazaarCat('personal-care', 'Personal Care', '🧴'),
  BazaarCat('home-kitchen', 'Home & Kitchen', '🏠'),
  BazaarCat('electronics', 'Electronics', '🎧'),
  BazaarCat('mobiles', 'Mobiles & Accessories', '📱'),
  BazaarCat('fashion', 'Fashion', '👕'),
  BazaarCat('stationery', 'Stationery & Books', '✏️'),
  BazaarCat('pet', 'Pet Supplies', '🐾'),
  BazaarCat('restaurant', 'Restaurant', '🍽️'),
  BazaarCat('other', 'Other', '🛍️'),
];

final _catIds = {for (final c in bazaarCats) c.id};

bool isBazaarCat(String id) => _catIds.contains(id);

/// The category for an id; anything unknown shows as "Other".
BazaarCat bazaarCat(String id) => bazaarCats.firstWhere((c) => c.id == id, orElse: () => bazaarCats.last);

/// A NeighborDoor shop type. Its code letters and the shop's number make the shop's code (G-1001),
/// written on the board outside the shop and on riders' bags.
class ShopType {
  const ShopType(this.code, this.label, this.emoji);
  final String code, label, emoji;
}

/// Same list and order as the server's `shopTypes` (shop_types.go) and the website's SHOP_TYPES.
const shopTypes = <ShopType>[
  ShopType('G', 'Grocery & Kirana', '🛒'),
  ShopType('F', 'Fruits', '🍎'),
  ShopType('V', 'Vegetables (Sabzi)', '🥦'),
  ShopType('D', 'Dairy', '🥛'),
  ShopType('B', 'Bakery', '🍞'),
  ShopType('SW', 'Sweets & Mithai', '🍬'),
  ShopType('M', 'Meat, Fish & Eggs', '🍗'),
  ShopType('C', 'Chemist (Medical store)', '💊'),
  ShopType('BT', 'Beauty & Cosmetics', '💄'),
  ShopType('AP', 'Apparel (Clothes)', '👕'),
  ShopType('FW', 'Footwear', '👟'),
  ShopType('H', 'Hardware & Paint', '🔧'),
  ShopType('HK', 'Home & Kitchen', '🍳'),
  ShopType('EL', 'Electricals & Electronics', '💡'),
  ShopType('MB', 'Mobiles & Accessories', '📱'),
  ShopType('ST', 'Stationery & Books', '✏️'),
  ShopType('GT', 'Gifts & Toys', '🎁'),
  ShopType('PT', 'Pet Supplies', '🐾'),
  ShopType('R', 'Restaurant & Food', '🍽️'),
  ShopType('O', 'Other', '🛍️'),
];

/// The type for a code, or null for anything unknown.
ShopType? shopTypeOf(String? code) {
  for (final t in shopTypes) {
    if (t.code == code) return t;
  }
  return null;
}

final _shopCodeRe = RegExp(r'^[A-Z]{1,2}-\d{4,7}$');

/// A shop code from the server ("G-1001"), checked before it is shown; '' otherwise.
String shopCodeOf(Object? v) => v is String && _shopCodeRe.hasMatch(v) ? v : '';

/// The line under the shop-type choice in the shop form (same words as the website).
String shopCodePreview(String? type, int number) {
  final t = shopTypeOf(type);
  if (t == null) return 'The letters of your NeighborDoor code show your shop type.';
  if (number > 0) return 'Your NeighborDoor code: ${t.code}-$number';
  return 'Your NeighborDoor code will be ${t.code}-<number>. You get your number when you open.';
}

/// "800 m" under a kilometre, else "1.2 km".
String fmtDistance(int metres) {
  if (metres < 0) metres = 0;
  if (metres < 1000) {
    final m = ((metres / 50).round() * 50).clamp(50, 1000);
    if (m < 1000) return '$m m';
  }
  return '${(metres / 1000).toStringAsFixed(1)} km';
}

/// Percent off the MRP, rounded down; 0 when there's no real discount.
int discountPct(int price, int? mrp) {
  if (mrp == null || mrp <= price || mrp <= 0 || price < 0) return 0;
  return ((mrp - price) * 100) ~/ mrp;
}

// ---------------------------------------------------------------- cards

/// A shop as customers see it in lists: `{id, name, category, area, logo, isOpen, verified, distanceM}`.
class ShopCard {
  const ShopCard({
    required this.id,
    required this.name,
    this.category = 'other',
    this.area = '',
    this.logo = '',
    this.isOpen = true,
    this.verified = false,
    this.distanceM,
    this.products = 0,
    this.code = '',
  });
  final String id, name, category, area, logo;
  final bool isOpen, verified;
  final int? distanceM;
  final int products;

  /// The shop's NeighborDoor code ("G-1001"), or '' when the server sent none.
  final String code;

  /// "S" for "Sharma Kirana": shown when there's no logo.
  String get initial => name.isEmpty ? '?' : name.characters1.toUpperCase();

  static ShopCard? parse(Object? v) {
    final m = asMap(v);
    final id = asId(m['id']);
    final name = asStr(m['name'], 60);
    if (id == null || name.isEmpty) return null;
    final cat = asStr(m['category'], 30);
    return ShopCard(
      id: id,
      name: name,
      category: isBazaarCat(cat) ? cat : 'other',
      area: asStr(m['area'], 80),
      logo: okFileId(m['logo']) ? m['logo'] as String : '',
      isOpen: m['isOpen'] != false,
      verified: asBool(m['verified']),
      distanceM: m['distanceM'] is num ? asInt(m['distanceM'], 0, 0) : null,
      products: asInt(m['products'], 0, 0),
      code: shopCodeOf(m['code']),
    );
  }
}

/// A product card: `{id, name, brand, category, unit, price, mrp, inStock, photo, photos, updatedAt, shop}`.
class ProductCard {
  const ProductCard({
    required this.id,
    required this.name,
    this.brand = '',
    this.category = 'other',
    this.unit = '',
    required this.price,
    this.mrp,
    this.inStock = true,
    this.photo = '',
    this.photos = const [],
    this.updatedAt = 0,
    this.shop,
    this.details = '',
    this.mine = false,
  });
  final String id, name, brand, category, unit, photo, details;
  final int price;

  /// Only when above the price.
  final int? mrp;
  final bool inStock, mine;
  final List<String> photos;
  final int updatedAt;
  final ShopCard? shop;

  int get off => discountPct(price, mrp);

  static ProductCard? parse(Object? v) {
    final m = asMap(v);
    final id = asId(m['id']);
    final name = asStr(m['name'], 80);
    if (id == null || name.isEmpty) return null;
    final price = asInt(m['price'], 0, 0);
    final mrp = m['mrp'] == null ? null : asInt(m['mrp'], 0, 0);
    final photos = fileIds(m['photos']);
    final photo = okFileId(m['photo']) ? m['photo'] as String : (photos.isNotEmpty ? photos.first : '');
    final cat = asStr(m['category'], 30);
    return ProductCard(
      id: id,
      name: name,
      brand: asStr(m['brand'], 40),
      category: isBazaarCat(cat) ? cat : 'other',
      unit: asStr(m['unit'], 24),
      price: price,
      mrp: mrp != null && mrp > price ? mrp : null,
      inStock: m['inStock'] != false,
      photo: photo,
      photos: photos.isEmpty && photo.isNotEmpty ? [photo] : photos,
      updatedAt: asInt(m['updatedAt']),
      shop: ShopCard.parse(m['shop']),
      details: asStr(m['details'], 600),
      mine: asBool(m['mine']),
    );
  }

  static List<ProductCard> list(Object? v) => asList(v).map(parse).whereType<ProductCard>().toList();
}

List<ShopCard> shopList(Object? v) => asList(v).map(ShopCard.parse).whereType<ShopCard>().toList();

/// The seller's view of one product: the card plus details, the on/off switch, stock and status.
class SellerProduct {
  const SellerProduct({required this.card, this.details = '', this.switchOn = true, this.stock, this.status = 'active', this.catalog = false, this.shopPrice});
  final ProductCard card;
  final String details, status;

  /// The seller's in-stock switch (card.inStock also needs stock left when it is tracked).
  final bool switchOn;

  /// Null = not tracked.
  final int? stock;

  /// A copy of a NeighborDoor catalogue product: the seller only switches its stock; [shopPrice] is the shop's share.
  final bool catalog;
  final int? shopPrice;

  String get id => card.id;

  static SellerProduct? parse(Object? v) {
    final m = asMap(v);
    final card = ProductCard.parse(m);
    if (card == null) return null;
    return SellerProduct(
      card: card,
      details: asStr(m['details'], 600),
      switchOn: m['switch'] != false,
      stock: m['stock'] is num ? asInt(m['stock'], 0, 0) : null,
      status: asStr(m['status'], 20),
      catalog: m['catalog'] == true,
      shopPrice: m['shopPrice'] is int && (m['shopPrice'] as int) > 0 ? m['shopPrice'] as int : null,
    );
  }

  static List<SellerProduct> list(Object? v) => asList(v).map(parse).whereType<SellerProduct>().toList();
}

/// Where a catalogue product comes from and the shop's share; '' for the seller's own products (same words as web).
String catalogNote(SellerProduct p) {
  if (!p.catalog) return '';
  final share = p.shopPrice;
  return 'From the NeighborDoor catalogue${share != null ? ' · You get ${inr(share)}' : ''}';
}

/// The account's own shop (GET /me/shop), or a shop page's header (GET /shops/{id}).
class ShopInfo {
  const ShopInfo({
    required this.id,
    required this.name,
    this.about = '',
    this.category = 'other',
    this.area = '',
    this.address = '',
    this.hours = '',
    this.logo = '',
    this.isOpen = true,
    this.status = 'active',
    this.verified = false,
    this.lat,
    this.lng,
    this.products = 0,
    this.live = 0,
    this.distanceM,
    this.type = '',
    this.number = 0,
    this.code = '',
  });
  final String id, name, about, category, area, address, hours, logo, status;
  final bool isOpen, verified;
  final double? lat, lng;
  final int products, live;
  final int? distanceM;

  /// The shop type code ('' when unknown), its number (0 when unknown) and the NeighborDoor code ("G-1001").
  final String type, code;
  final int number;

  String get initial => name.isEmpty ? '?' : name.characters1.toUpperCase();

  static ShopInfo? parse(Object? v) {
    final m = asMap(v);
    final id = asId(m['id']);
    final name = asStr(m['name'], 60);
    if (id == null || name.isEmpty) return null;
    final cat = asStr(m['category'], 30);
    return ShopInfo(
      id: id,
      name: name,
      about: asStr(m['about'], 300),
      category: isBazaarCat(cat) ? cat : 'other',
      area: asStr(m['area'], 80),
      address: asStr(m['address'], 200),
      hours: asStr(m['hours'], 60),
      logo: okFileId(m['logo']) ? m['logo'] as String : '',
      isOpen: m['isOpen'] != false,
      status: asStr(m['status'], 20),
      verified: asStr(m['verification'], 20) == 'verified',
      lat: asLat(m['lat']),
      lng: asLng(m['lng']),
      products: asInt(m['products'], 0, 0),
      live: asInt(m['live'], 0, 0),
      distanceM: m['distanceM'] is num ? asInt(m['distanceM'], 0, 0) : null,
      type: shopTypeOf(asStr(m['type'], 2))?.code ?? '',
      number: asInt(m['number'], 0, 0),
      code: shopCodeOf(m['code']),
    );
  }
}

/// GET /bazaar.
class BazaarHomeData {
  const BazaarHomeData({this.radiusKm = 3, this.wider = false, this.area = '', this.categories = const [], this.shops = const [], this.fresh = const []});
  final int radiusKm;
  final bool wider;
  final String area;

  /// (category id, product count), only categories with products.
  final List<(String, int)> categories;
  final List<ShopCard> shops;
  final List<ProductCard> fresh;

  bool get empty => shops.isEmpty && fresh.isEmpty;

  static BazaarHomeData parse(Map<String, dynamic> m) => BazaarHomeData(
        radiusKm: asInt(m['radiusKm'], 3, 1, 50),
        wider: asBool(m['wider']),
        area: asStr(m['area'], 80),
        categories: [
          for (final c in asList(m['categories']).map(asMap))
            if (isBazaarCat(asStr(c['id'], 30)) && asInt(c['count']) > 0) (asStr(c['id'], 30), asInt(c['count'])),
        ],
        shops: shopList(m['shops']),
        fresh: ProductCard.list(m['fresh']),
      );
}

/// One page of GET /bazaar/search.
class SearchPage {
  const SearchPage({this.items = const [], this.shops = const [], this.more = false, this.page = 0, this.wider = false, this.didYouMean = ''});
  final List<ProductCard> items;
  final List<ShopCard> shops;
  final bool more, wider;
  final int page;

  /// A close product name or vocabulary word when page 0 found nothing ("plumbr" → "plumber"); else ''.
  final String didYouMean;

  static SearchPage parse(Map<String, dynamic> m) => SearchPage(
        items: ProductCard.list(m['items']),
        shops: shopList(m['shops']),
        more: asBool(m['more']),
        page: asInt(m['page'], 0, 0, 50),
        wider: asBool(m['wider']),
        didYouMean: asStr(m['didYouMean'], 80),
      );
}

/// GET /shops/{id}.
class ShopPage {
  const ShopPage({required this.shop, this.products = const [], this.mine = false});
  final ShopInfo shop;
  final List<ProductCard> products;
  final bool mine;

  static ShopPage? parse(Map<String, dynamic> m) {
    final s = ShopInfo.parse(m['shop']);
    if (s == null) return null;
    return ShopPage(shop: s, products: ProductCard.list(m['products']), mine: asBool(m['mine']));
  }
}

/// Search sorts: (value sent to the server, label).
const searchSorts = <(String, String)>[
  ('relevance', 'Relevance'),
  ('price_low', 'Price: low to high'),
  ('price_high', 'Price: high to low'),
  ('nearest', 'Nearest'),
  ('new', 'Newest'),
];

// ---------------------------------------------------------------- recent searches

/// The last 5 searches, kept on the phone (Prefs key 'recentSearches').
class RecentSearches {
  RecentSearches._();
  static const key = 'recentSearches';
  static const max = 5;

  static List<String> read([Prefs? prefs]) =>
      asList((prefs ?? Prefs.instance).get(key)).whereType<String>().map((s) => s.trim()).where((s) => s.isNotEmpty).take(max).toList();

  /// Puts [q] first (no duplicates, ignoring case) and keeps 5.
  static List<String> add(String q, [Prefs? prefs]) {
    final p = prefs ?? Prefs.instance;
    final t = q.trim();
    if (t.isEmpty) return read(p);
    final t80 = t.length > 80 ? t.substring(0, 80) : t;
    final list = [t80, ...read(p).where((x) => x.toLowerCase() != t80.toLowerCase())].take(max).toList();
    p.set(key, list);
    return list;
  }

  static void clear([Prefs? prefs]) => (prefs ?? Prefs.instance).set(key, null);
}

// ---------------------------------------------------------------- forms (same limits as the server)

int _len(String s) => s.trim().runes.length;

/// What the product form sends; [check] returns the server's message for the first problem.
class ProductDraft {
  ProductDraft({
    this.name = '',
    this.brand = '',
    this.category,
    this.unit = '',
    this.price = '',
    this.mrp = '',
    this.stock = '',
    this.details = '',
    this.inStock = true,
    this.photos = const [],
  });
  String name, brand, unit, price, mrp, stock, details;
  String? category;
  bool inStock;
  List<String> photos;

  static int? _num(String s) => s.trim().isEmpty ? null : int.tryParse(s.trim().replaceAll(',', ''));

  /// Null when the product can be sent.
  String? check() {
    final p = _num(price);
    final m = _num(mrp);
    final st = _num(stock);
    if (photos.isEmpty || photos.length > 6) return 'Add 1 to 6 photos.';
    if (_len(name) < 2) return "Write the product's name.";
    if (_len(name) > 80) return 'Keep the name under 80 letters.';
    if (_len(brand) > 40) return 'Keep the brand under 40 letters.';
    if (category == null || !isBazaarCat(category!)) return 'Pick a category.';
    if (_len(unit) > 24) return 'Keep the unit under 24 letters.';
    if (p == null || p < 1 || p > 500000) return 'Set a price between ₹1 and ₹5,00,000.';
    if (mrp.trim().isNotEmpty && (m == null || m < p || m > 500000)) return "The MRP can't be less than your price.";
    if (stock.trim().isNotEmpty && (st == null || st < 0 || st > 100000)) return 'Stock must be between 0 and 1,00,000.';
    if (_len(details) > 600) return 'Keep the details under 600 letters.';
    return null;
  }

  Map<String, dynamic> toJson() {
    final m = _num(mrp);
    return {
      'name': name.trim(),
      'brand': brand.trim(),
      'category': category,
      'unit': unit.trim(),
      'price': _num(price) ?? 0,
      'mrp': m ?? 0,
      'stock': _num(stock),
      'details': details.trim(),
      'inStock': inStock,
      'photos': photos,
    };
  }
}

/// What the shop form sends.
class ShopDraft {
  ShopDraft({this.name = '', this.type, this.about = '', this.address = '', this.area = '', this.hours = '', this.logo = '', this.lat, this.lng, this.isOpen = true});
  String name, about, address, area, hours, logo;

  /// The shop type code (see [shopTypes]); the server derives the shop's category from it.
  String? type;
  double? lat, lng;
  bool isOpen;

  String? check() {
    if (_len(name) < 2) return 'Give your shop a name.';
    if (_len(name) > 60) return 'Keep the shop name under 60 letters.';
    if (shopTypeOf(type) == null) return 'Pick what kind of shop this is.';
    if (lat == null || lng == null || lat!.abs() > 90 || lng!.abs() > 180 || (lat == 0 && lng == 0)) return "Set your shop's location on the map.";
    if (address.trim().isEmpty) return "Add your shop's address, so riders and customers can find it.";
    if (_len(address) > 200) return 'Keep the address under 200 letters.';
    if (_len(about) > 300) return 'Keep "About" under 300 letters.';
    if (_len(hours) > 60) return 'Keep the opening hours under 60 letters.';
    return null;
  }

  Map<String, dynamic> toJson() => {
        'name': name.trim(),
        'type': type,
        'about': about.trim(),
        'address': address.trim(),
        'area': area.trim(),
        'hours': hours.trim(),
        'logo': logo,
        'lat': lat,
        'lng': lng,
        'isOpen': isOpen,
      };
}

extension _FirstChar on String {
  /// The first visible character (keeps emoji and Devanagari letters whole enough for an avatar).
  String get characters1 => runes.isEmpty ? '' : String.fromCharCode(runes.first);
}
