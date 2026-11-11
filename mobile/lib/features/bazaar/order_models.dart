import '../../core/json.dart';
import 'bazaar_models.dart';
import 'cart.dart';

// Bazaar orders (server/internal/app/orders.go): the quote the server gives for a cart, and an
// order as the customer or the shop sees it. Everything is parsed defensively; the server owns
// every rule, these helpers only turn its answers into screens.

// ---------------------------------------------------------------- quote

/// One line of POST /orders/quote: the product card, how many, and whether it can be bought.
class QuoteLine {
  const QuoteLine({required this.card, required this.qty, this.available = true, this.problem = '', this.lineTotal = 0});
  final ProductCard card;
  final int qty, lineTotal;
  final bool available;

  /// `out_of_stock`, `only_N_left`, `removed`, or empty.
  final String problem;

  /// What the cart screen shows next to a line that can't be bought.
  String get problemLabel => quoteProblemLabel(problem);

  /// For `only_N_left`: N; else null.
  int? get onlyLeft => quoteOnlyLeft(problem);

  static QuoteLine? parse(Object? v) {
    final m = asMap(v);
    final card = ProductCard.parse(m);
    if (card == null) return null;
    final qty = asInt(m['qty'], 0, 0, cartMaxQty);
    return QuoteLine(
      card: card,
      qty: qty,
      available: m['available'] != false,
      problem: asStr(m['problem'], 40),
      lineTotal: asInt(m['lineTotal'], card.price * qty, 0),
    );
  }
}

/// "Out of stock", "Only 2 left", "No longer available"; empty when there's no problem.
String quoteProblemLabel(String problem) {
  if (problem.isEmpty) return '';
  if (problem == 'out_of_stock') return 'Out of stock';
  if (problem == 'removed') return 'No longer available';
  final n = quoteOnlyLeft(problem);
  if (n != null) return 'Only $n left';
  return 'Not available';
}

final _onlyLeft = RegExp(r'^only_(\d{1,6})_left$');

int? quoteOnlyLeft(String problem) {
  final m = _onlyLeft.firstMatch(problem);
  return m == null ? null : int.tryParse(m.group(1)!);
}

/// POST /orders/quote.
class Quote {
  const Quote({
    required this.shopId,
    this.shopName = '',
    this.isOpen = true,
    this.live = true,
    this.lines = const [],
    this.subtotal = 0,
    this.deliveryFee = 0,
    this.appFee = 0,
    this.total = 0,
    this.ok = false,
  });
  final String shopId, shopName;
  final bool isOpen, live, ok;
  final List<QuoteLine> lines;
  final int subtotal, deliveryFee, appFee, total;

  /// Lines that can't be bought as they are.
  List<QuoteLine> get problems => lines.where((l) => !l.available).toList();

  static Quote? parse(Object? v) {
    final m = asMap(v);
    final shop = asMap(m['shop']);
    final id = asId(shop['id']);
    if (id == null) return null;
    final lines = asList(m['items']).map(QuoteLine.parse).whereType<QuoteLine>().toList();
    final subtotal = asInt(m['subtotal'], 0, 0);
    final fee = asInt(m['deliveryFee'], 0, 0);
    final appFee = asInt(m['appFee'], 0, 0);
    return Quote(
      shopId: id,
      shopName: asStr(shop['name'], 60),
      isOpen: shop['isOpen'] != false,
      live: shop['live'] != false,
      lines: lines,
      subtotal: subtotal,
      deliveryFee: fee,
      appFee: appFee,
      total: asInt(m['total'], subtotal + fee + appFee, 0),
      ok: asBool(m['ok']),
    );
  }
}

/// "Fix cart": removes lines that are gone or out of stock and trims the ones with too few left.
/// Returns how many lines changed.
int fixCart(Cart cart, Quote q) {
  var n = 0;
  for (final l in q.problems) {
    final left = l.onlyLeft;
    if (left != null && left > 0) {
      if (cart.qtyOf(l.card.id) > left) {
        cart.setQty(l.card.id, left);
        n++;
      }
    } else if (cart.qtyOf(l.card.id) > 0) {
      cart.remove(l.card.id);
      n++;
    }
  }
  return n;
}

// ---------------------------------------------------------------- order

/// One item of an order, as priced when the order was placed.
class OrderLine {
  const OrderLine({required this.product, required this.name, this.unit = '', this.photo = '', this.price = 0, this.qty = 1, this.lineTotal = 0});
  final String product, name, unit, photo;
  final int price, qty, lineTotal;

  static OrderLine? parse(Object? v) {
    final m = asMap(v);
    final name = asStr(m['name'], 80);
    if (name.isEmpty) return null;
    final price = asInt(m['price'], 0, 0);
    final qty = asInt(m['qty'], 1, 1, cartMaxQty);
    return OrderLine(
      product: asId(m['product']) ?? '',
      name: name,
      unit: asStr(m['unit'], 24),
      photo: okFileId(m['photo']) ? m['photo'] as String : '',
      price: price,
      qty: qty,
      lineTotal: asInt(m['lineTotal'], price * qty, 0),
    );
  }
}

/// The shop on an order (`shop{id, name, logo, area, address, code}`; the address only for the customer).
class OrderShop {
  const OrderShop({required this.id, required this.name, this.logo = '', this.area = '', this.address = '', this.code = ''});
  final String id, name, logo, area, address;

  /// The shop's NeighborDoor code ("G-1001"), or ''.
  final String code;

  static OrderShop parse(Object? v) {
    final m = asMap(v);
    return OrderShop(
      id: asId(m['id']) ?? '',
      name: asStr(m['name'], 60),
      logo: okFileId(m['logo']) ? m['logo'] as String : '',
      area: asStr(m['area'], 80),
      address: asStr(m['address'], 200),
      code: shopCodeOf(m['code']),
    );
  }
}

const orderStatuses = ['placed', 'accepted', 'ready', 'out', 'delivered', 'cancelled', 'rejected'];

/// An order, in the customer's view or the seller's view (fields the other side doesn't get stay
/// empty/null).
class Order {
  const Order({
    required this.id,
    required this.status,
    this.fulfilment = 'delivery',
    this.open = true,
    this.subtotal = 0,
    this.deliveryFee = 0,
    this.appFee = 0,
    this.total = 0,
    this.payMethod = 'cash',
    this.payState = 'unpaid',
    this.paidAt,
    this.items = const [],
    this.note = '',
    this.cancelReason = '',
    this.cancelledBy = '',
    this.createdAt = 0,
    this.acceptedAt,
    this.readyAt,
    this.outAt,
    this.deliveredAt,
    this.closedAt,
    this.shop = const OrderShop(id: '', name: ''),
    this.address = '',
    this.landmark = '',
    this.otp = '',
    this.payTo = '',
    this.canCancel = false,
    this.customerName = '',
    this.customerArea = '',
    this.dropLat,
    this.dropLng,
    this.distanceM,
    this.actions = const [],
  });

  final String id, status, fulfilment, payMethod, payState, note, cancelReason, cancelledBy;
  final bool open;
  final int subtotal, deliveryFee, appFee, total, createdAt;
  final int? paidAt, acceptedAt, readyAt, outAt, deliveredAt, closedAt;
  final List<OrderLine> items;
  final OrderShop shop;

  // customer view
  final String address, landmark, otp, payTo;
  final bool canCancel;

  // seller view
  final String customerName, customerArea;
  final double? dropLat, dropLng;
  final int? distanceM;

  /// The buttons the Seller Hub shows now (`accept, ready, out, delivered, reject, paid`).
  final List<String> actions;

  bool get isDelivery => fulfilment == 'delivery';
  bool get isPaid => payState == 'paid';
  bool get ended => status == 'cancelled' || status == 'rejected';

  /// How many things in the order ("3 items").
  int get count => items.fold(0, (n, l) => n + l.qty);

  /// "Placed", "Accepted", "Packed", "On the way", "Delivered" / "Picked up", "Cancelled", "Rejected".
  String get statusLabel => orderStatusLabel(status, fulfilment);

  static Order? parse(Object? v) {
    final m = asMap(v);
    final id = asId(m['id']);
    if (id == null) return null;
    final pay = asMap(m['payment']);
    int? ms(Object? x) => x is num ? asInt(x, 0, 0) : null;
    final actions = asList(m['actions']).whereType<String>().where(sellerActionIds.contains).toList();
    final subtotal = asInt(m['subtotal'], 0, 0);
    final fee = asInt(m['deliveryFee'], 0, 0);
    final appFee = asInt(m['appFee'], 0, 0);
    return Order(
      id: id,
      status: pickOf(m['status'], orderStatuses, 'placed'),
      fulfilment: m['fulfilment'] == 'pickup' ? 'pickup' : 'delivery',
      open: m['open'] != false,
      subtotal: subtotal,
      deliveryFee: fee,
      appFee: appFee,
      total: asInt(m['total'], subtotal + fee + appFee, 0),
      payMethod: pay['method'] == 'upi' ? 'upi' : 'cash',
      payState: pay['state'] == 'paid' ? 'paid' : 'unpaid',
      paidAt: ms(pay['paidAt']),
      items: asList(m['items']).map(OrderLine.parse).whereType<OrderLine>().toList(),
      note: asStr(m['note'], 200),
      cancelReason: asStr(m['cancelReason'], 200),
      cancelledBy: asStr(m['cancelledBy'], 20),
      createdAt: asInt(m['createdAt'], 0, 0),
      acceptedAt: ms(m['acceptedAt']),
      readyAt: ms(m['readyAt']),
      outAt: ms(m['outAt']),
      deliveredAt: ms(m['deliveredAt']),
      closedAt: ms(m['closedAt']),
      shop: OrderShop.parse(m['shop']),
      address: asStr(m['address'], 200),
      landmark: asStr(m['landmark'], 80),
      otp: RegExp(r'^\d{4}$').hasMatch(asStr(m['otp'], 8)) ? asStr(m['otp'], 8) : '',
      payTo: okUpi(m['payTo']) ? m['payTo'] as String : '',
      canCancel: asBool(m['canCancel']),
      customerName: asStr(asMap(m['customer'])['name'], 30),
      customerArea: asStr(asMap(m['customer'])['area'], 80),
      dropLat: asLat(m['dropLat']),
      dropLng: asLng(m['dropLng']),
      distanceM: m['distanceM'] is num ? asInt(m['distanceM'], 0, 0) : null,
      actions: actions,
    );
  }

  static List<Order> list(Object? v) => asList(v).map(parse).whereType<Order>().toList();
}

String orderStatusLabel(String status, String fulfilment) {
  final delivery = fulfilment == 'delivery';
  return switch (status) {
    'placed' => 'Placed',
    'accepted' => 'Accepted',
    'ready' => delivery ? 'Packed' : 'Ready for pickup',
    'out' => 'On the way',
    'delivered' => delivery ? 'Delivered' : 'Picked up',
    'cancelled' => 'Cancelled',
    'rejected' => 'Rejected',
    _ => status,
  };
}

/// The steps of the status stepper, in order: (status, label).
/// Delivery: Placed → Accepted → Packed → On the way → Delivered. Pickup: Placed → Accepted →
/// Ready → Picked up.
List<(String, String)> orderSteps(String fulfilment) => fulfilment == 'pickup'
    ? const [('placed', 'Placed'), ('accepted', 'Accepted'), ('ready', 'Ready'), ('delivered', 'Picked up')]
    : const [('placed', 'Placed'), ('accepted', 'Accepted'), ('ready', 'Packed'), ('out', 'On the way'), ('delivered', 'Delivered')];

/// Which step (0-based) an order is on; -1 when it was cancelled or rejected.
int orderStepIndex(Order o) {
  if (o.ended) return -1;
  final steps = orderSteps(o.fulfilment);
  for (var i = 0; i < steps.length; i++) {
    if (steps[i].$1 == o.status) return i;
  }
  return 0;
}

/// "2× Aashirvaad Atta, 1× Amul Milk" (the row in the Seller Hub; the widget trims it).
String orderItemsSummary(List<OrderLine> items) => items.map((l) => '${l.qty}× ${l.name}').join(', ');

// ---------------------------------------------------------------- seller side

const sellerActionIds = ['accept', 'ready', 'out', 'delivered', 'reject', 'paid'];

/// The button label for a seller action on this order.
String sellerActionLabel(String action, String fulfilment) {
  final delivery = fulfilment == 'delivery';
  return switch (action) {
    'accept' => 'Accept',
    'ready' => delivery ? 'Mark packed' : 'Ready for pickup',
    'out' => 'Out for delivery',
    'delivered' => 'Delivered',
    'reject' => 'Reject',
    'paid' => 'Mark paid',
    _ => action,
  };
}

/// The Seller Hub's order queues (GET /me/shop/orders?view=).
const hubViews = <({String id, String label})>[
  (id: 'new', label: 'New'),
  (id: 'preparing', label: 'Preparing'),
  (id: 'ready', label: 'Ready'),
  (id: 'done', label: 'Done'),
];

/// GET /me/shop/orders: one queue plus the counts and today's numbers.
class HubOrdersPage {
  const HubOrdersPage({this.view = 'new', this.items = const [], this.counts = const {}, this.todayOrders = 0, this.todaySales = 0, this.pending = 0});
  final String view;
  final List<Order> items;

  /// new, preparing, ready, pending.
  final Map<String, int> counts;
  final int todayOrders, todaySales, pending;

  int count(String view) => counts[view] ?? 0;

  static HubOrdersPage parse(Object? v) {
    final m = asMap(v);
    final counts = <String, int>{};
    asMap(m['counts']).forEach((k, x) => counts[k] = asInt(x, 0, 0));
    final today = asMap(m['today']);
    return HubOrdersPage(
      view: pickOf(m['view'], [for (final h in hubViews) h.id, 'all'], 'new'),
      items: Order.list(m['items']),
      counts: counts,
      todayOrders: asInt(today['orders'], 0, 0),
      todaySales: asInt(today['sales'], 0, 0),
      pending: asInt(today['pending'], counts['pending'] ?? 0, 0),
    );
  }
}
