import '../../core/json.dart';
import '../bazaar/bazaar_models.dart';
import 'store_logic.dart';

// Server answers for NeighborDoor stores (store.go, store_bags.go, captain_jobs.go, store_ledger.go),
// parsed defensively: a bad field becomes a sensible default, an unusable row is dropped.

/// The store that serves the customer: `{code "SP1", name, area, serveKm}`.
class StoreInfo {
  const StoreInfo({required this.code, this.name = '', this.area = ''});
  final String code, name, area;

  /// The place words for headers: the area, else the store's name.
  String get place => area.isNotEmpty ? area : name;

  static StoreInfo? parse(Object? v) {
    final m = asMap(v);
    final code = asStr(m['code'], 12);
    if (!okStoreCode(code)) return null;
    return StoreInfo(code: code, name: asStr(m['name'], 60), area: asStr(m['area'], 60));
  }
}

/// One item of the store's catalogue (no shop: customers never see which shop packs it).
class StoreItem {
  const StoreItem({required this.id, required this.name, this.brand = '', this.unit = '', this.category = '', this.photo = '', this.details = '', this.price = 0, this.mrp, this.maxQty = storeMaxQty});
  final String id, name, brand, unit, category, photo, details;
  final int price, maxQty;
  final int? mrp;

  int get off => discountPct(price, mrp);

  StoreCartItem get cartItem => StoreCartItem(id: id, name: name, unit: unit, photo: photo, price: price, maxQty: maxQty);

  static StoreItem? parse(Object? v) {
    final m = asMap(v);
    final id = m['id'];
    final name = asStr(m['name'], 80);
    if (!okStoreItem(id) || name.isEmpty) return null;
    final mrp = m['mrp'];
    return StoreItem(
      id: id as String,
      name: name,
      brand: asStr(m['brand'], 60),
      unit: asStr(m['unit'], 24),
      category: asStr(m['category'], 30),
      photo: okFileId(m['photo']) ? m['photo'] as String : '',
      details: asStr(m['details'], 1000),
      price: asInt(m['price'], 0, 0, 10000000),
      mrp: mrp is num ? asInt(mrp, 0, 0, 10000000) : null,
      maxQty: asInt(m['maxQty'], storeMaxQty, 1, storeMaxQty),
    );
  }

  static List<StoreItem> list(Object? v) {
    final seen = <String>{};
    return [
      for (final x in asList(v).map(parse).whereType<StoreItem>())
        if (seen.add(x.id)) x,
    ];
  }
}

/// GET /store: the store near the customer (null where none covers them) and a page of its items.
class StoreHomeData {
  const StoreHomeData({this.store, this.items = const [], this.categories = const [], this.total = 0, this.deliveryFee});
  final StoreInfo? store;
  final List<StoreItem> items;

  /// (category id, how many items).
  final List<(String, int)> categories;
  final int total;

  /// ₹ per delivery; null when the server doesn't say.
  final int? deliveryFee;

  static const none = StoreHomeData();

  static StoreHomeData parse(Object? v) {
    final m = asMap(v);
    final fee = m['deliveryFee'];
    return StoreHomeData(
      store: StoreInfo.parse(m['store']),
      items: StoreItem.list(m['items']),
      categories: [
        for (final c in asList(m['categories']).map(asMap))
          if (isBazaarCat(asStr(c['id'], 30)) && asInt(c['count'], 0, 0) > 0) (asStr(c['id'], 30), asInt(c['count'], 0, 0)),
      ],
      total: asInt(m['total'], 0, 0, 1000000),
      deliveryFee: fee is num ? asInt(fee, 0, 0, 100000) : null,
    );
  }
}

/// One line of POST /store/quote.
class StoreQuoteLine {
  const StoreQuoteLine({required this.item, this.name = '', this.unit = '', this.photo = '', this.price, this.qty = 0, this.lineTotal = 0, this.available = true, this.problem = ''});
  final String item, name, unit, photo, problem;
  final int? price;
  final int qty, lineTotal;
  final bool available;

  StoreQuoteFix get fix => StoreQuoteFix(item: item, name: name, price: price, problem: problem);

  static StoreQuoteLine? parse(Object? v) {
    final m = asMap(v);
    final id = m['item'];
    if (!okStoreItem(id)) return null;
    final price = m['price'];
    final problem = asStr(m['problem'], 40);
    return StoreQuoteLine(
      item: id as String,
      name: asStr(m['name'], 80),
      unit: asStr(m['unit'], 24),
      photo: okFileId(m['photo']) ? m['photo'] as String : '',
      price: price is num ? asInt(price, 0, 0, 10000000) : null,
      qty: asInt(m['qty'], 0, 0, storeMaxQty),
      lineTotal: asInt(m['lineTotal'], 0, 0),
      available: m['available'] != false && problem.isEmpty,
      problem: problem,
    );
  }
}

/// POST /store/quote: live prices, stock problems and the fee for the delivery spot.
class StoreQuote {
  const StoreQuote({this.lines = const [], this.subtotal = 0, this.deliveryFee = 0, this.total = 0, this.ok = false});
  final List<StoreQuoteLine> lines;
  final int subtotal, deliveryFee, total;
  final bool ok;

  List<StoreQuoteFix> get fixes => [for (final l in lines) l.fix];
  List<StoreQuoteLine> get problems => lines.where((l) => l.problem.isNotEmpty).toList();

  StoreQuoteLine? lineOf(String item) {
    for (final l in lines) {
      if (l.item == item) return l;
    }
    return null;
  }

  static StoreQuote parse(Object? v) {
    final m = asMap(v);
    final subtotal = asInt(m['subtotal'], 0, 0);
    final fee = asInt(m['deliveryFee'], 0, 0);
    return StoreQuote(
      lines: asList(m['items']).map(StoreQuoteLine.parse).whereType<StoreQuoteLine>().toList(),
      subtotal: subtotal,
      deliveryFee: fee,
      total: asInt(m['total'], subtotal + fee, 0),
      ok: asBool(m['ok']),
    );
  }
}

/// One line of a store order. [unavailable]: no shop could supply it, so it isn't charged.
class StoreOrderLine {
  const StoreOrderLine({required this.name, this.unit = '', this.photo = '', this.price = 0, this.qty = 1, this.lineTotal = 0, this.unavailable = false});
  final String name, unit, photo;
  final int price, qty, lineTotal;
  final bool unavailable;

  static StoreOrderLine? parse(Object? v) {
    final m = asMap(v);
    final name = asStr(m['name'], 80);
    if (name.isEmpty) return null;
    final unavailable = m['unavailable'] == true;
    final price = asInt(m['price'], 0, 0);
    final qty = asInt(m['qty'], 1, 0, 999);
    return StoreOrderLine(
      name: name,
      unit: asStr(m['unit'], 24),
      photo: okFileId(m['photo']) ? m['photo'] as String : '',
      price: price,
      qty: qty,
      lineTotal: unavailable ? 0 : asInt(m['lineTotal'], price * qty, 0),
      unavailable: unavailable,
    );
  }
}

/// A NeighborDoor store order as the customer sees it (GET /store/orders/{id}).
class StoreOrder {
  const StoreOrder({
    required this.id,
    required this.status,
    this.open = true,
    this.storeCode = '',
    this.items = const [],
    this.subtotal = 0,
    this.deliveryFee = 0,
    this.total = 0,
    this.payMethod = 'cash',
    this.payState = 'unpaid',
    this.address = '',
    this.landmark = '',
    this.note = '',
    this.riderNumber = '',
    this.riderName = '',
    this.canCancel = false,
    this.cancelReason = '',
    this.cancelledBy = '',
    this.createdAt = 0,
    this.otp = '',
    this.payTo = '',
  });
  final String id, status, storeCode;
  final bool open, canCancel;
  final List<StoreOrderLine> items;
  final int subtotal, deliveryFee, total, createdAt;
  final String payMethod, payState, address, landmark, note, riderNumber, riderName, cancelReason, cancelledBy, otp, payTo;

  bool get hasRider => riderNumber.isNotEmpty;
  bool get isPaid => payState == 'paid';
  bool get cancelled => status == 'cancelled';
  String get statusLabel => storeStatusLabel(status, hasRider: hasRider);
  int get count => items.where((l) => !l.unavailable).fold(0, (n, l) => n + l.qty);

  static StoreOrder? parse(Object? v) {
    final m = asMap(v);
    final id = m['id'];
    if (!okOrderRef(id)) return null;
    final pay = asMap(m['payment']);
    final rider = asMap(m['rider']);
    final store = asMap(m['store']);
    final otp = asStr(m['otp'], 8);
    final payTo = m['payTo'];
    return StoreOrder(
      id: id as String,
      status: asStr(m['status'], 20),
      open: m['open'] == true,
      storeCode: okStoreCode(store['code']) ? store['code'] as String : '',
      items: asList(m['items']).map(StoreOrderLine.parse).whereType<StoreOrderLine>().toList(),
      subtotal: asInt(m['subtotal'], 0, 0),
      deliveryFee: asInt(m['deliveryFee'], 0, 0),
      total: asInt(m['total'], 0, 0),
      payMethod: pay['method'] == 'upi' ? 'upi' : 'cash',
      payState: pay['state'] == 'paid' ? 'paid' : 'unpaid',
      address: asStr(m['address'], 200),
      landmark: asStr(m['landmark'], 80),
      note: asStr(m['note'], 200),
      riderNumber: asStr(rider['number'], 12),
      riderName: asStr(rider['name'], 30),
      canCancel: m['canCancel'] == true,
      cancelReason: asStr(m['cancelReason'], 200),
      cancelledBy: asStr(m['cancelledBy'], 20),
      createdAt: asInt(m['createdAt'], 0, 0),
      otp: RegExp(r'^\d{4}$').hasMatch(otp) ? otp : '',
      payTo: okUpi(payTo) ? payTo as String : '',
    );
  }

  static List<StoreOrder> list(Object? v) => asList(v).map(parse).whereType<StoreOrder>().toList();
}

// ---------------------------------------------------------------- the shop's bags

/// One item in a bag: what to pack and the shop's share for it.
class BagLine {
  const BagLine({required this.name, this.unit = '', this.qty = 1, this.share = 0});
  final String name, unit;
  final int qty, share;

  static BagLine? parse(Object? v) {
    final m = asMap(v);
    final name = asStr(m['name'], 80);
    if (name.isEmpty) return null;
    return BagLine(name: name, unit: asStr(m['unit'], 24), qty: asInt(m['qty'], 1, 0, 999), share: asInt(m['share'], 0, 0, 10000000));
  }
}

/// The shop's part of a store order (GET /me/shop/bags). It never shows the customer or the address.
class Bag {
  const Bag({required this.order, this.code = '', this.status = 'placed', this.items = const [], this.share = 0, this.rejectReason = '', this.createdAt = 0, this.actions = const [], this.rider = '', this.pickupCode = ''});
  final String order, code, status, rejectReason, rider, pickupCode;
  final List<BagLine> items;
  final int share, createdAt;

  /// Only the buttons the app knows ("packed", "cant_supply").
  final List<String> actions;

  static Bag? parse(Object? v) {
    final m = asMap(v);
    final order = m['order'];
    if (!okOrderRef(order)) return null;
    final code = asStr(m['pickupCode'], 8);
    return Bag(
      order: order as String,
      code: asStr(m['code'], 40),
      status: asStr(m['status'], 20),
      items: asList(m['items']).map(BagLine.parse).whereType<BagLine>().toList(),
      share: asInt(m['share'], 0, 0, 10000000),
      rejectReason: asStr(m['rejectReason'], 200),
      createdAt: asInt(m['createdAt'], 0, 0),
      actions: [for (final a in asList(m['actions'])) if (a is String && bagActionLabel(a).isNotEmpty) a],
      rider: asStr(m['rider'], 12),
      pickupCode: RegExp(r'^\d{4}$').hasMatch(code) ? code : '',
    );
  }
}

/// GET /me/shop/bags: the bags and how many are still to pack.
class BagsPage {
  const BagsPage({this.items = const [], this.toPack = 0});
  final List<Bag> items;
  final int toPack;

  static BagsPage parse(Object? v) {
    final m = asMap(v);
    return BagsPage(items: asList(m['items']).map(Bag.parse).whereType<Bag>().toList(), toPack: asInt(m['toPack'], 0, 0, 9999));
  }
}

// ---------------------------------------------------------------- the ledger

class LedgerRow {
  const LedgerRow({required this.kind, this.order = '', this.note = '', this.amount = 0, this.at = 0});
  final String kind, order, note;
  final int amount, at;

  static LedgerRow parse(Object? v) {
    final m = asMap(v);
    return LedgerRow(
      kind: asStr(m['kind'], 30),
      order: asStr(m['order'], 20),
      note: asStr(m['note'], 60),
      amount: asInt(m['amount'], 0, -1000000000, 1000000000),
      at: asInt(m['at'], 0, 0),
    );
  }
}

/// GET /me/shop/ledger or /me/captain/ledger: + means NeighborDoor owes the party.
class Ledger {
  const Ledger({this.balance = 0, this.items = const []});
  final int balance;
  final List<LedgerRow> items;

  static Ledger? parse(Object? v) {
    if (v is! Map) return null;
    final m = asMap(v);
    return Ledger(balance: asInt(m['balance'], 0, -1000000000, 1000000000), items: asList(m['items']).map(LedgerRow.parse).toList());
  }
}

// ---------------------------------------------------------------- the captain's jobs

/// One bag a captain collects from a shop.
class JobBag {
  const JobBag({required this.shopCode, this.code = '', this.shop = '', this.address = '', this.lat, this.lng, this.status = '', this.items = 0});
  final String shopCode, code, shop, address, status;
  final double? lat, lng;
  final int items;

  static JobBag? parse(Object? v) {
    final m = asMap(v);
    final shopCode = shopCodeOf(m['shopCode']);
    if (shopCode.isEmpty) return null;
    return JobBag(
      shopCode: shopCode,
      code: asStr(m['code'], 40),
      shop: asStr(m['shop'], 60),
      address: asStr(m['address'], 200),
      lat: asLat(m['lat']),
      lng: asLng(m['lng']),
      status: asStr(m['status'], 20),
      items: asInt(m['items'], 0, 0, 999),
    );
  }
}

/// Where the order goes (after every bag is picked up).
class JobDrop {
  const JobDrop({this.name = '', this.address = '', this.landmark = '', this.note = '', this.lat, this.lng});
  final String name, address, landmark, note;
  final double? lat, lng;

  static JobDrop? parse(Object? v) {
    if (v is! Map) return null;
    final m = asMap(v);
    return JobDrop(
      name: asStr(m['name'], 30),
      address: asStr(m['address'], 200),
      landmark: asStr(m['landmark'], 80),
      note: asStr(m['note'], 200),
      lat: asLat(m['lat']),
      lng: asLng(m['lng']),
    );
  }
}

/// A delivery job: an offer every captain near the store sees, or the captain's own job with its
/// bags (and the drop after pickup).
class Job {
  const Job({
    required this.id,
    this.status = 'offered',
    this.order = '',
    this.pay = 0,
    this.storeCode = '',
    this.storeName = '',
    this.storeArea = '',
    this.dropKm = 0,
    this.bagCount = 0,
    this.offeredAt = 0,
    this.collect = 0,
    this.bags = const [],
    this.drop,
    this.lockedUntil = 0,
  });
  final String id, status, order, storeCode, storeName, storeArea;
  final int pay, bagCount, offeredAt, collect, lockedUntil;
  final double dropKm;
  final List<JobBag> bags;
  final JobDrop? drop;

  String get storePlace => storeArea.isNotEmpty ? storeArea : storeName;
  String get nextText => jobNextText(status, [for (final b in bags) b.status]);
  bool lockedAt(int nowMs) => lockedUntil > nowMs;

  static Job? parse(Object? v) {
    final m = asMap(v);
    final id = m['id'];
    if (!okJobId(id)) return null;
    final store = asMap(m['store']);
    final km = asDouble(m['dropKm']) ?? 0;
    return Job(
      id: id as String,
      status: asStr(m['status'], 20),
      order: okOrderRef(m['order']) ? m['order'] as String : '',
      pay: asInt(m['pay'], 0, 0, 1000000),
      storeCode: okStoreCode(store['code']) ? store['code'] as String : '',
      storeName: asStr(store['name'], 60),
      storeArea: asStr(store['area'], 60),
      dropKm: km < 0 ? 0 : (km > 50 ? 50 : km),
      bagCount: asInt(m['bagCount'], 0, 0, 99),
      offeredAt: asInt(m['offeredAt'], 0, 0),
      collect: asInt(m['collect'], 0, 0, 10000000),
      bags: asList(m['bags']).map(JobBag.parse).whereType<JobBag>().toList(),
      drop: JobDrop.parse(m['drop']),
      lockedUntil: asInt(m['lockedUntil'], 0, 0),
    );
  }
}

/// GET /me/captain/jobs: the captain's own job (if any) and the offers near them.
class JobsPage {
  const JobsPage({this.active, this.offers = const []});
  final Job? active;
  final List<Job> offers;

  static JobsPage parse(Object? v) {
    final m = asMap(v);
    return JobsPage(active: Job.parse(m['active']), offers: asList(m['offers']).map(Job.parse).whereType<Job>().toList());
  }
}

/// "2.4" (one decimal, no trailing ".0" for whole kilometres) for "drop about 2.4 km away".
String kmText(double km) => km == km.roundToDouble() ? km.toStringAsFixed(0) : km.toStringAsFixed(1);
