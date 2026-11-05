import 'package:flutter/foundation.dart';

import '../../core/json.dart';
import '../../core/prefs.dart';
import 'bazaar_models.dart';

// The shopping cart: kept on the phone (Prefs key 'cart'), one shop per cart, and sent to the
// server as `{shop, items:[{product, qty}]}` for a quote and when the order is placed. Prices
// here are only what the person saw while browsing; the server re-prices everything.

/// The server's limits for one order (orders.go).
const cartMaxLines = 30;
const cartMaxQty = 50;

/// The shop a cart belongs to: just enough to show "Your cart has items from Sharma Kirana".
class CartShop {
  const CartShop({required this.id, required this.name});
  final String id, name;

  static CartShop? parse(Object? v) {
    final m = asMap(v);
    final id = asId(m['id']);
    final name = asStr(m['name'], 60);
    if (id == null || name.isEmpty) return null;
    return CartShop(id: id, name: name);
  }

  Map<String, dynamic> toJson() => {'id': id, 'name': name};
}

/// One line of the cart: the product as it looked when added, and how many.
class CartLine {
  CartLine({required this.product, required this.name, this.unit = '', this.photo = '', required this.price, required this.qty});
  final String product, name, unit, photo;
  final int price;
  int qty;

  int get lineTotal => price * qty;

  static CartLine? parse(Object? v) {
    final m = asMap(v);
    final id = asId(m['product']);
    final name = asStr(m['name'], 80);
    final qty = asInt(m['qty'], 0, 0, cartMaxQty);
    if (id == null || name.isEmpty || qty < 1) return null;
    return CartLine(
      product: id,
      name: name,
      unit: asStr(m['unit'], 24),
      photo: okFileId(m['photo']) ? m['photo'] as String : '',
      price: asInt(m['price'], 0, 0),
      qty: qty,
    );
  }

  Map<String, dynamic> toJson() => {'product': product, 'name': name, 'unit': unit, 'photo': photo, 'price': price, 'qty': qty};
}

/// Why an item couldn't be added.
enum CartAddResult {
  /// Added (or the quantity went up).
  added,

  /// The cart holds another shop's items; ask "Start a new cart?" first.
  otherShop,

  /// Already 30 different items.
  tooMany,

  /// Already 50 of this item.
  maxQty,
}

/// The cart. One instance for the app ([Cart.instance]); tests make their own with a [Prefs].
class Cart extends ChangeNotifier {
  Cart({Prefs? prefs, String key = prefsKey}) : _prefs = prefs ?? Prefs.instance, _key = key {
    _load();
  }

  static const prefsKey = 'cart';
  static final Cart instance = Cart();

  final Prefs _prefs;
  final String _key;
  CartShop? _shop;
  final List<CartLine> _lines = [];

  /// The shop the cart is for; null while the cart is empty.
  CartShop? get shop => _shop;
  List<CartLine> get lines => List.unmodifiable(_lines);
  bool get isEmpty => _lines.isEmpty;
  bool get isNotEmpty => _lines.isNotEmpty;

  /// Total quantity across lines ("3 items").
  int get count => _lines.fold(0, (n, l) => n + l.qty);

  /// Sum of the lines as priced when added (the server's quote replaces it on the cart screen).
  int get total => _lines.fold(0, (n, l) => n + l.lineTotal);

  /// How many of [productId] are in the cart (0 when none).
  int qtyOf(String productId) {
    for (final l in _lines) {
      if (l.product == productId) return l.qty;
    }
    return 0;
  }

  CartLine? line(String productId) {
    for (final l in _lines) {
      if (l.product == productId) return l;
    }
    return null;
  }

  /// True when items from [shopId] can go in without starting a new cart.
  bool accepts(String shopId) => _lines.isEmpty || _shop?.id == shopId;

  /// Adds one of [p] from [shop]. Does nothing (and says why) when the cart holds another shop's
  /// items or a limit is reached; the screen then asks "Start a new cart?".
  CartAddResult add(ProductCard p, CartShop shop) {
    if (!accepts(shop.id)) return CartAddResult.otherShop;
    final have = line(p.id);
    if (have != null) {
      if (have.qty >= cartMaxQty) return CartAddResult.maxQty;
      have.qty++;
    } else {
      if (_lines.length >= cartMaxLines) return CartAddResult.tooMany;
      _shop = shop;
      _lines.add(CartLine(product: p.id, name: p.name, unit: p.unit, photo: p.photo, price: p.price, qty: 1));
    }
    _changed();
    return CartAddResult.added;
  }

  /// Sets the quantity of a line (0 removes it); clamped to 50.
  void setQty(String productId, int qty) {
    final l = line(productId);
    if (l == null) return;
    if (qty <= 0) {
      _lines.remove(l);
    } else {
      l.qty = qty > cartMaxQty ? cartMaxQty : qty;
    }
    if (_lines.isEmpty) _shop = null;
    _changed();
  }

  void remove(String productId) => setQty(productId, 0);

  /// Empties the cart (after an order is placed, or "Start new cart").
  void clear() {
    if (_lines.isEmpty && _shop == null) return; // nothing to clear: don't touch storage
    _lines.clear();
    _shop = null;
    _changed();
  }

  /// Drops every line and starts again with one of [p] from [shop].
  void startNew(ProductCard p, CartShop shop) {
    _lines.clear();
    _shop = null;
    add(p, shop);
  }

  /// The body POST /orders/quote and POST /orders take for the items part.
  Map<String, dynamic> toRequest() => {
        'shop': _shop?.id ?? '',
        'items': [for (final l in _lines) {'product': l.product, 'qty': l.qty}],
      };

  Map<String, dynamic> toJson() => {
        'shop': _shop?.toJson(),
        'items': [for (final l in _lines) l.toJson()],
      };

  void _changed() {
    _prefs.set(_key, _lines.isEmpty ? null : toJson());
    notifyListeners();
  }

  void _load() {
    final m = asMap(_prefs.get(_key));
    final shop = CartShop.parse(m['shop']);
    final lines = asList(m['items']).map(CartLine.parse).whereType<CartLine>().toList();
    if (shop == null || lines.isEmpty) return;
    // one entry per product, at most 30 lines
    final seen = <String>{};
    for (final l in lines) {
      if (seen.add(l.product) && _lines.length < cartMaxLines) _lines.add(l);
    }
    _shop = shop;
  }
}
