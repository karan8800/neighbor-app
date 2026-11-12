import '../../core/format.dart';
import '../../core/json.dart';

// Pure rules for NeighborDoor store orders, the same as the website's "store helpers"
// (web/index.html, tools/test_store.cjs): one store near the customer, shops never shown, the order
// split into one bag per shop, a captain collecting the bags. The server decides; these only
// shape the screens.

/// The same limits as the server (store.go).
const storeMaxLines = 30;
const storeMaxQty = 50;

final RegExp _storeItemRe = RegExp(r'^c_[a-z2-7]{16}$');
final RegExp _jobIdRe = RegExp(r'^j_[a-z2-7]{16}$');
final RegExp _storeCodeRe = RegExp(r'^SP[1-9]\d{0,5}$');
final RegExp _orderRefRe = RegExp(r'^ND-\d{1,12}$');
final RegExp _ctrl = RegExp(r'[\u0000-\u001f\u007f]');
final RegExp _onlyLeftRe = RegExp(r'^only_(\d+)_left$');

/// A catalogue item id ("c_" and 16 base32 letters).
bool okStoreItem(Object? v) => v is String && _storeItemRe.hasMatch(v);

/// A captain job id ("j_" and 16 base32 letters).
bool okJobId(Object? v) => v is String && _jobIdRe.hasMatch(v);

/// A store code ("SP1").
bool okStoreCode(Object? v) => v is String && _storeCodeRe.hasMatch(v);

/// An order number ("ND-100001").
bool okOrderRef(Object? v) => v is String && _orderRefRe.hasMatch(v);

/// A whole number of rupees between 0 and [hi]; anything else is 0.
int storeWhole(Object? v, [int hi = 10000000]) {
  num? n;
  if (v is num) {
    n = v;
  } else if (v is String) {
    n = num.tryParse(v.trim());
  }
  if (n == null || !n.isFinite || n < 0) return 0;
  return (n > hi ? hi : n).round();
}

/// A JSON whole number (2 or 2.0), else null.
int? _wholeInt(Object? v) {
  if (v is int) return v;
  if (v is double && v.isFinite && v == v.roundToDouble()) return v.toInt();
  return null;
}

String _clean(Object? v, int max) {
  if (v is! String) return '';
  final s = v.replaceAll(_ctrl, ' ').trim();
  return s.length > max ? s.substring(0, max) : s;
}

String _cut(String s, int max) => s.length > max ? s.substring(0, max) : s;

// ---------------------------------------------------------------- the store cart

/// One line of the store cart: the item as it looked when added, how many, and how many the store has.
class StoreCartLine {
  const StoreCartLine({required this.item, required this.name, this.unit = '', this.photo = '', this.price = 0, required this.qty, this.max = storeMaxQty});
  final String item, name, unit, photo;
  final int price, qty, max;

  int get lineTotal => price * qty;

  StoreCartLine copyWith({int? qty, String? name, int? price}) =>
      StoreCartLine(item: item, name: name ?? this.name, unit: unit, photo: photo, price: price ?? this.price, qty: qty ?? this.qty, max: max);

  Map<String, dynamic> toJson() => {'item': item, 'name': name, 'unit': unit, 'photo': photo, 'price': price, 'qty': qty, 'max': max};

  @override
  bool operator ==(Object other) =>
      other is StoreCartLine &&
      other.item == item &&
      other.name == name &&
      other.unit == unit &&
      other.photo == photo &&
      other.price == price &&
      other.qty == qty &&
      other.max == max;

  @override
  int get hashCode => Object.hash(item, name, unit, photo, price, qty, max);
}

/// The store cart: the store code it belongs to and its lines. Empty carts have no store.
class StoreCartData {
  const StoreCartData({this.store = '', this.items = const []});
  static const empty = StoreCartData();

  final String store;
  final List<StoreCartLine> items;

  bool get isEmpty => items.isEmpty;
  bool get isNotEmpty => items.isNotEmpty;

  /// Total quantity ("3 items").
  int get count => items.fold(0, (n, l) => n + l.qty);

  /// The lines as priced when added (the server's quote replaces it at checkout).
  int get total => items.fold(0, (n, l) => n + l.lineTotal);

  int qtyOf(String id) {
    for (final l in items) {
      if (l.item == id) return l.qty;
    }
    return 0;
  }

  StoreCartLine? line(String id) {
    for (final l in items) {
      if (l.item == id) return l;
    }
    return null;
  }

  Map<String, dynamic> toJson() => {'store': store, 'items': [for (final l in items) l.toJson()]};

  @override
  bool operator ==(Object other) => other is StoreCartData && other.store == store && _sameLines(other.items, items);

  @override
  int get hashCode => Object.hash(store, Object.hashAll(items));
}

bool _sameLines(List<StoreCartLine> a, List<StoreCartLine> b) {
  if (a.length != b.length) return false;
  for (var i = 0; i < a.length; i++) {
    if (a[i] != b[i]) return false;
  }
  return true;
}

/// A saved store cart is untrusted (it lives on the phone): keep only well-formed lines for one store
/// with sane quantities.
StoreCartData storeCartNormalize(Object? v) {
  if (v is! Map) return StoreCartData.empty;
  final c = asMap(v);
  final store = _clean(c['store'], 12);
  if (!okStoreCode(store)) return StoreCartData.empty;
  final out = <StoreCartLine>[];
  for (final raw in asList(c['items'])) {
    if (raw is! Map) continue;
    final it = asMap(raw);
    final id = it['item'];
    final qty = _wholeInt(it['qty']);
    if (!okStoreItem(id) || qty == null || qty < 1 || out.any((x) => x.item == id)) continue;
    final m = _wholeInt(it['max']);
    final max = m != null && m >= 1 ? (m > storeMaxQty ? storeMaxQty : m) : storeMaxQty;
    final name = _clean(it['name'], 80);
    out.add(StoreCartLine(
      item: id as String,
      name: name.isEmpty ? 'Item' : name,
      unit: _clean(it['unit'], 24),
      photo: _clean(it['photo'], 200),
      price: storeWhole(it['price']),
      qty: qty > max ? max : qty,
      max: max,
    ));
    if (out.length >= storeMaxLines) break;
  }
  return out.isEmpty ? StoreCartData.empty : StoreCartData(store: store, items: List.unmodifiable(out));
}

/// What an item looks like to the cart: the store's item, or a cart line turned back into one.
class StoreCartItem {
  const StoreCartItem({required this.id, required this.name, this.unit = '', this.photo = '', this.price = 0, this.maxQty});
  final String id, name, unit, photo;
  final int price;
  final int? maxQty;

  factory StoreCartItem.ofLine(StoreCartLine l) => StoreCartItem(id: l.item, name: l.name, unit: l.unit, photo: l.photo, price: l.price, maxQty: l.max);
}

/// The answer of [storeCartSet].
class StoreCartSetResult {
  const StoreCartSetResult(this.cart, {this.full = false, this.capped = false});
  final StoreCartData cart;

  /// Already [storeMaxLines] different items: nothing was added.
  final bool full;

  /// Asked for more than the store has (maxQty) or the per-item limit.
  final bool capped;
}

/// Sets one item's quantity (0 removes it). A cart from another store (the customer moved) starts over.
StoreCartSetResult storeCartSet(StoreCartData cart, String store, StoreCartItem it, int qty) {
  final norm = storeCartNormalize(cart.toJson());
  final base = norm.store == store ? norm : StoreCartData.empty;
  final mq = it.maxQty;
  final max = mq != null && mq >= 1 ? (mq > storeMaxQty ? storeMaxQty : mq) : storeMaxQty;
  final asked = qty < 0 ? 0 : qty;
  final want = asked > max ? max : asked;
  final had = base.items.indexWhere((x) => x.item == it.id);
  if (!okStoreItem(it.id) || !okStoreCode(store)) return StoreCartSetResult(base);
  if (want > 0 && had < 0 && base.items.length >= storeMaxLines) return StoreCartSetResult(base, full: true);
  final items = base.items.where((x) => x.item != it.id).toList();
  final name = it.name.trim();
  final line = StoreCartLine(
    item: it.id,
    name: name.isEmpty ? 'Item' : _cut(name, 80),
    unit: _cut(it.unit, 24),
    photo: _cut(it.photo, 200),
    price: storeWhole(it.price),
    qty: want,
    max: max,
  );
  if (want > 0) items.insert(had < 0 ? items.length : had, line);
  return StoreCartSetResult(
    items.isEmpty ? StoreCartData.empty : StoreCartData(store: store, items: List.unmodifiable(items)),
    capped: asked > want,
  );
}

/// What the checkout knows: how to pay, where to bring it, a note.
class StoreCheckout {
  const StoreCheckout({this.payment = 'cash', this.address = '', this.landmark = '', this.note = '', this.lat, this.lng});
  final String payment, address, landmark, note;
  final double? lat, lng;
}

/// The body for POST /store/quote and POST /store/orders (delivery only; the server picks the shops).
/// Prices are never sent.
Map<String, dynamic> storeCartBody(StoreCartData cart, StoreCheckout o) => {
      'items': [for (final x in cart.items) {'item': x.item, 'qty': x.qty}],
      'payment': o.payment == 'upi' ? 'upi' : 'cash',
      'address': _cut(o.address.trim(), 200),
      'landmark': _cut(o.landmark.trim(), 80),
      'note': _cut(o.note.trim(), 200),
      'lat': o.lat,
      'lng': o.lng,
    };

/// Adds `expectSubtotal` from a good quote, so the server refuses the order if prices moved meanwhile.
Map<String, dynamic> storePlaceBody(StoreCartData cart, StoreCheckout o, {bool quoteOk = false, int? subtotal}) {
  final b = storeCartBody(cart, o);
  if (quoteOk && subtotal != null && subtotal > 0) b['expectSubtotal'] = subtotal;
  return b;
}

/// One line of the server's quote, as far as the cart cares.
class StoreQuoteFix {
  const StoreQuoteFix({required this.item, this.name = '', this.price, this.problem = ''});
  final String item, name, problem;
  final int? price;
}

/// N of `only_N_left`, else null.
int? storeOnlyLeft(String problem) {
  final m = _onlyLeftRe.firstMatch(problem);
  return m == null ? null : int.tryParse(m.group(1)!);
}

/// Follows the server's quote: live names and prices; with [fix] drops what can't be bought and
/// trims to what's left.
StoreCartData storeSyncCart(StoreCartData cart, List<StoreQuoteFix> quote, {bool fix = false}) {
  final items = <StoreCartLine>[];
  for (final line in cart.items) {
    StoreQuoteFix? q;
    for (final x in quote) {
      if (x.item == line.item) {
        q = x;
        break;
      }
    }
    if (q == null) {
      items.add(line);
      continue;
    }
    final left = storeOnlyLeft(q.problem);
    final qty = !fix || q.problem.isEmpty ? line.qty : (left != null ? (line.qty < left ? line.qty : left) : 0);
    if (qty > 0) {
      final name = q.name.trim();
      items.add(line.copyWith(qty: qty, name: name.isEmpty ? line.name : _cut(name, 80), price: q.price == null ? line.price : storeWhole(q.price)));
    }
  }
  return items.isEmpty ? StoreCartData.empty : StoreCartData(store: cart.store, items: List.unmodifiable(items));
}

// ---------------------------------------------------------------- a store order

/// A store order's progress: the shops pack, a captain collects every bag, then brings it.
const storeSteps = <(String, String)>[('placed', 'Placed'), ('packing', 'Packing'), ('ready', 'Packed'), ('picked', 'On the way'), ('delivered', 'Delivered')];

/// Where [status] is on [storeSteps]; -1 when it isn't (cancelled, unknown).
int storeStep(String status) => storeSteps.indexWhere((s) => s.$1 == status);

/// "Packing", "Captain collecting" (packed and a captain took it), "Cancelled"; "Order" for anything unknown.
String storeStatusLabel(String status, {bool hasRider = false}) {
  if (status == 'cancelled') return 'Cancelled';
  final i = storeStep(status);
  if (i < 0) return 'Order';
  if (status == 'ready' && hasRider) return 'Captain collecting';
  return storeSteps[i].$2;
}

/// Who cancelled, in words for the customer.
String storeCancelText(String cancelledBy) => switch (cancelledBy) {
      'customer' => 'You cancelled this order',
      'system' => "Shops near you couldn't supply anything in this order",
      _ => 'NeighborDoor cancelled this order',
    };

// ---------------------------------------------------------------- the shop's bag

/// The bag's status in words.
String bagStatusLabel(String status) => switch (status) {
      'placed' => 'To pack',
      'packed' => 'Packed · waiting for captain',
      'picked' => 'Picked up',
      'rejected' => "Couldn't supply",
      'cancelled' => 'Cancelled',
      _ => 'Bag',
    };

/// How the status pill looks.
enum BagTone { plain, ok, bad }

BagTone bagTone(String status) => switch (status) {
      'picked' => BagTone.ok,
      'rejected' || 'cancelled' => BagTone.bad,
      _ => BagTone.plain,
    };

/// The words of a bag button; '' for anything the app doesn't know (that button isn't shown).
String bagActionLabel(String action) => switch (action) {
      'packed' => 'Packed',
      'cant_supply' => "Can't supply",
      _ => '',
    };

// ---------------------------------------------------------------- the captain's job

/// What the captain should do next on their active job.
String jobNextText(String status, List<String> bagStatuses) {
  if (status == 'assigned') {
    final left = bagStatuses.where((s) => s != 'picked').length;
    if (left == 0) return 'All bags picked up.';
    return 'Collect $left ${plural(left, 'bag', 'bags')}. Ask each shop for its pickup code.';
  }
  if (status == 'picked') return 'Deliver it. Ask the customer for their 4-digit code.';
  if (status == 'delivered') return 'Delivered. Nice work!';
  return '';
}

// ---------------------------------------------------------------- the ledger

/// A ledger row's kind in words.
String ledgerKindLabel(String kind) => switch (kind) {
      'shop_share' => 'Order share',
      'rider_fee' => 'Delivery fee',
      'cash_collected' => 'Cash collected',
      'settlement' => 'Settlement',
      _ => 'Entry',
    };

/// The balance in words: + means NeighborDoor owes the party, − means the party owes NeighborDoor.
/// [you] = false words it for someone else ("NeighborDoor owes ₹120").
String ledgerBalanceText(int balance, {bool you = true}) {
  if (balance > 0) return you ? 'NeighborDoor owes you ${inr(balance)}' : 'NeighborDoor owes ${inr(balance)}';
  if (balance < 0) return you ? 'You owe NeighborDoor ${inr(-balance)}' : 'Owes NeighborDoor ${inr(-balance)}';
  return 'All settled';
}
