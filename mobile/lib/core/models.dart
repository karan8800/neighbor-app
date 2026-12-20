import 'json.dart';

// Data shapes from GET /v1/feed and friends. Parsing mirrors the website's checks: anything
// invalid is dropped or replaced with a safe default.

const kinds = ['bike', 'food', 'rent', 'sell', 'dish'];
const statuses = ['open', 'accepted', 'done', 'closed'];
const requestKinds = [
  'bike',
  'food',
  'rent',
]; // these expire when nobody takes them

const whenOptions = ['Now', 'In 15 min', 'In 30 min', 'In 1 hour'];
const untilOptions = [
  'Within 1 hour',
  'Within 2 hours',
  'Tonight',
  'Tomorrow morning',
];
const durOptions = ['1 hour', '3 hours', 'Half a day', '1 day', '2 days'];
const condOptions = ['Like new', 'Good', 'Fair'];
const rentNeedOptions = ['30 min', '1 hour', '2 hours', '3 hours'];
const ageOptions = [
  'Under 6 months',
  '6-12 months',
  '1-2 years',
  '2-5 years',
  'Over 5 years',
];
const condHint = {
  'Like new': 'Barely used, no marks',
  'Good': 'Normal signs of use',
  'Fair': 'Visible wear, works fine',
};
const vegLabels = {'veg': 'Veg', 'egg': 'Egg', 'nonveg': 'Non-veg'};
const etaOptions = [20, 30, 45, 60, 90, 120, 180];

class Stage {
  const Stage(this.id, this.label, this.short);
  final String id, label, short;
}

const stages = [
  Stage('accepted', 'Order confirmed', 'Confirmed'),
  Stage('shopping', 'Getting ingredients', 'Ingredients'),
  Stage('cooking', 'Cooking', 'Cooking'),
  Stage('packing', 'Packing', 'Packing'),
  Stage('ready', 'Ready for pickup', 'Ready'),
  Stage('onway', 'On the way', 'On the way'),
  Stage('delivered', 'Delivered', 'Delivered'),
];
final stageIds = stages.map((s) => s.id).toList();
Stage stageOf(String id) =>
    stages.firstWhere((s) => s.id == id, orElse: () => stages.first);

class MarketCat {
  const MarketCat(this.id, this.label, this.emoji);
  final String id, label, emoji;
}

const marketCats = [
  MarketCat('mobile', 'Mobiles', '📱'),
  MarketCat('electronics', 'Electronics', '💻'),
  MarketCat('vehicle', 'Vehicles', '🏍️'),
  MarketCat('furniture', 'Furniture', '🛋️'),
  MarketCat('home', 'Home & kitchen', '🍳'),
  MarketCat('fashion', 'Fashion & watches', '⌚'),
  MarketCat('books', 'Books & sports', '📚'),
  MarketCat('kids', 'Kids', '🧸'),
  MarketCat('other', 'Other', '📦'),
];
MarketCat marketCat(String id) =>
    marketCats.firstWhere((c) => c.id == id, orElse: () => marketCats.last);

class KindInfo {
  const KindInfo(this.label, this.short, this.blurb, this.verb, this.autoMsg);
  final String label, short, blurb, verb, autoMsg;
}

const kindInfo = {
  'bike': KindInfo(
    'Bike Friend',
    'Bike',
    'Ride with a neighbor. Cheaper than Rapido.',
    "I'll take you",
    'Hi! I can give you a ride. Where should we meet?',
  ),
  'food': KindInfo(
    'Food Friend',
    'Food',
    "Home-cooked food from a neighbor's kitchen.",
    "I'll cook it",
    'Hi! I can make this for you. What time do you need it?',
  ),
  'rent': KindInfo(
    'Rent Friend',
    'Rent',
    'Forgot your helmet? Borrow one nearby.',
    'I have it',
    'Hi! I have one you can use. Where should I hand it over?',
  ),
  'sell': KindInfo(
    'Marketplace',
    'Market',
    'Buy and sell secondhand things within 3 km.',
    'Message',
    '',
  ),
  'dish': KindInfo(
    'Home food',
    'Home food',
    'Food your neighbors cooked today.',
    'Order',
    'Hi! Is this still available?',
  ),
};

class Offer {
  const Offer({
    required this.price,
    required this.eta,
    required this.note,
    required this.at,
  });
  final int price, eta, at;
  final String note;
}

class ThreadSummary {
  const ThreadSummary({required this.text, required this.at, required this.by});
  final String text, by;
  final int at;
}

class TrackStep {
  const TrackStep({
    required this.stage,
    required this.at,
    required this.note,
    required this.eta,
    required this.img,
  });
  final String stage, note, img;
  final int at, eta;
}

class Pay {
  const Pay({
    required this.method,
    required this.state,
    required this.amount,
    required this.fee,
    required this.ref,
    required this.at,
    required this.feePaid,
  });
  final String method; // cash | upi
  final String state; // paid | confirmed | notreceived
  final int amount, fee, at;
  final String ref;
  final bool feePaid;

  static Pay? parse(Object? v) {
    final d = asMap(v);
    final method = d['method'], state = d['state'];
    if (!['cash', 'upi', 'razorpay'].contains(method) ||
        !['paid', 'confirmed', 'notreceived'].contains(state)) {
      return null;
    }
    final amount = asInt(d['amount'], 0, 0, 100000);
    final ref =
        d['ref'] is String &&
            RegExp(r'^[A-Za-z0-9]{0,30}$').hasMatch(d['ref'] as String)
        ? d['ref'] as String
        : '';
    return Pay(
      method: method as String,
      state: state as String,
      amount: amount,
      fee: method == 'upi' ? asInt(d['fee'], 0, 0, amount) : 0,
      ref: ref,
      at: asInt(d['at']),
      feePaid: asBool(d['feePaid']),
    );
  }
}

/// A delivery spot: a landmark text and/or a point.
class Drop {
  const Drop({required this.landmark, this.lat, this.lng});
  final String landmark;
  final double? lat, lng;
  bool get exact => lat != null && lng != null;

  static Drop? parse(Object? v) {
    final d = asMap(v);
    if (d.isEmpty) return null;
    final landmark = asStr(d['landmark'], 140);
    final lat = asLat(d['lat']), lng = asLng(d['lng']);
    if (landmark.isEmpty && (lat == null || lng == null)) return null;
    final both = lat != null && lng != null;
    return Drop(
      landmark: landmark,
      lat: both ? lat : null,
      lng: both ? lng : null,
    );
  }

  Map<String, dynamic> toJson() => {
    'landmark': landmark,
    if (exact) 'lat': lat,
    if (exact) 'lng': lng,
  };
}

class DishItem {
  const DishItem({
    required this.name,
    required this.price,
    required this.left,
    required this.qty,
  });
  final String name;
  final int price, left, qty;
}

/// One leg of a segmented ride (a bike post).
class SegInfo {
  const SegInfo({
    required this.plan,
    required this.i,
    required this.n,
    required this.trip,
    required this.tripTo,
    required this.driver,
    required this.offeredBy,
    required this.pickAt,
    required this.dropAt,
    required this.door,
    required this.vehicle,
  });
  final String plan, trip, tripTo, driver, offeredBy, vehicle;
  final int i, n, pickAt, dropAt;
  final bool door;

  static SegInfo? parse(Object? v) {
    final g = asMap(v);
    if (g.isEmpty) return null;
    return SegInfo(
      plan: asStr(g['plan'], 40),
      i: asInt(g['i'], 0, 0, 5),
      n: asInt(g['n'], 1, 1, 5),
      trip: asStr(g['trip'], 40),
      tripTo: asStr(g['tripTo'], 60),
      driver: asId(g['driver']) ?? '',
      offeredBy: asId(g['offeredBy']) ?? '',
      pickAt: asInt(g['pickAt']),
      dropAt: asInt(g['dropAt']),
      door: asBool(g['door']),
      vehicle: g['vehicle'] == 'car' ? 'car' : 'bike',
    );
  }
}

class Post {
  Post._(this.id, this.kind, this.by, this.lat, this.lng, this.raw);

  final String id, kind, by;
  final double lat, lng;

  /// The original JSON, for fields a screen needs that aren't modelled here.
  final Map<String, dynamic> raw;

  int at = 0, dealAt = 0, expiresAt = 0, price = 0, offerCount = 0;
  String status = 'open', area = '', title = '', details = '';
  String? helper;
  bool adminEdited = false, hasBill = false;
  Map<String, Offer> offers = {};
  Map<String, ThreadSummary> threads = {};
  List<TrackStep> track = [];
  Pay? pay;
  int? rating;
  Drop? drop; // shared with the chosen helper once the deal is on
  Drop? myDrop; // the poster's private delivery spot before anyone is chosen

  // bike
  String toName = '', when = 'Now';
  double? toLat, toLng;
  double roadKm = 0;
  int rapido = 0;
  // food request
  int plates = 1;
  String until = untilOptions.first;
  // rent
  String dur = durOptions[1], need = '30 min';
  // marketplace
  String cond = 'Good', cat = 'other', age = '', bill = '';
  bool neg = false, billPdf = false;
  List<String> photos = [], thumbs = [];
  int was = 0, renewedAt = 0;
  // home food listing (dish) and orders placed from one
  List<DishItem> items = [];
  String veg = 'veg', avail = '', fromDish = '', mode = 'pickup';
  int cookedAt = 0;
  bool pickup = false, delivery = false;
  // segmented ride leg
  SegInfo? seg;
  String invite = '';

  bool get isRequest => requestKinds.contains(kind);
  bool get isOrder => fromDish.isNotEmpty;
  bool get inDeal =>
      (status == 'accepted' || status == 'done') && helper != null;

  /// Portions still available on a home-food listing.
  int get dishLeft => items.fold(0, (s, it) => s + it.left);
  int get dishFrom => items.isEmpty
      ? 0
      : items.map((it) => it.price).reduce((a, b) => a < b ? a : b);

  /// Who pays whom: on the marketplace the buyer (helper) pays the seller; otherwise the poster pays the helper.
  String? get payer => kind == 'sell' ? helper : by;
  String? get payee => kind == 'sell' ? by : helper;

  String get currentStage => track.isEmpty ? 'accepted' : track.last.stage;

  String get headline => kind == 'bike' ? 'Ride to $toName' : title;

  static Post? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']), by = asId(d['by']);
    final kind = d['kind'];
    final lat = asLat(d['lat']), lng = asLng(d['lng']);
    if (id == null ||
        by == null ||
        kind is! String ||
        !kinds.contains(kind) ||
        lat == null ||
        lng == null) {
      return null;
    }
    final p = Post._(id, kind, by, lat, lng, d);
    p.at = asInt(d['at']);
    p.status = pickOf<String>(d['status'], statuses, 'open');
    p.helper = asId(d['helper']);
    p.area = asStr(d['area'], 60);
    p.title = asStr(d['title'], 80);
    p.details = asStr(d['details'], kind == 'sell' ? 600 : 300);
    p.price = asInt(d['price'], 0, 0, 100000);
    p.adminEdited = asBool(d['adminEdited']);
    p.dealAt = asInt(d['dealAt']);
    p.expiresAt = asInt(d['expiresAt']);
    p.offerCount = asInt(d['offerCount'], 0, 0, 9999);
    if (p.status == 'accepted' && p.helper == null) p.status = 'open';
    if (p.helper == p.by) {
      p.helper = null;
      if (p.status == 'accepted') p.status = 'open';
    }
    if (kind == 'bike') {
      final tl = asLat(d['toLat']), tg = asLng(d['toLng']);
      if (tl == null || tg == null) return null;
      p.toLat = tl;
      p.toLng = tg;
      p.toName = asStr(d['toName'], 60);
      if (p.toName.isEmpty) p.toName = 'Destination';
      p.roadKm = (asDouble(d['roadKm']) ?? 0).clamp(0, 500).toDouble();
      p.roadKm = (p.roadKm * 10).round() / 10;
      p.rapido = asInt(d['rapido'], 0, 0, 100000);
      p.when = pickOf<String>(d['when'], whenOptions, 'Now');
    } else if (p.title.isEmpty) {
      return null;
    }
    if (kind == 'food') {
      p.plates = asInt(d['plates'], 1, 1, 20);
      p.until = pickOf<String>(d['until'], untilOptions, untilOptions.first);
      p.track = asList(d['track']).map(_stage).whereType<TrackStep>().toList();
      if (p.track.length > 20) p.track = p.track.sublist(p.track.length - 20);
    }
    p.drop = Drop.parse(d['drop']);
    p.myDrop = Drop.parse(d['myDrop']);
    final offers = asMap(d['offers']);
    for (final e in offers.entries.take(60)) {
      if (!okId(e.key) || e.key == by) continue;
      final o = asMap(e.value);
      final price = (kind == 'food' || kind == 'sell')
          ? asInt(o['price'], -1)
          : p.price;
      if (price < 0 || price > 100000) continue;
      p.offers[e.key] = Offer(
        price: price,
        eta: kind == 'food' ? asInt(o['eta'], 60, 10, 600) : 0,
        note: asStr(o['note'], 140),
        at: asInt(o['at']),
      );
    }
    final rating = asMap(d['rating']);
    if (kind != 'sell' && rating['stars'] is num) {
      p.rating = asInt(rating['stars'], 5, 1, 5);
    }
    if (kind == 'rent') {
      p.dur = pickOf<String>(d['dur'], durOptions, durOptions[1]);
      p.need = pickOf<String>(d['need'], rentNeedOptions, '30 min');
    }
    if (kind == 'sell') {
      p.photos = fileIds(d['photos']);
      final th = fileIds(d['thumbs']);
      p.thumbs = th.length == p.photos.length ? th : p.photos;
      p.cond = pickOf<String>(d['cond'], condOptions, 'Good');
      p.cat = marketCats.any((c) => c.id == d['cat'])
          ? d['cat'] as String
          : 'other';
      p.age = pickOf<String>(d['age'], ageOptions, '');
      p.neg = asBool(d['neg']);
      p.bill = okFileId(d['bill']) ? d['bill'] as String : '';
      p.billPdf = asBool(d['billPdf']);
      p.was = asInt(d['was'], 0, 0, 100000);
      if (p.was <= p.price) p.was = 0;
      p.renewedAt = asInt(d['renewedAt']);
      p.hasBill = asBool(d['hasBill']) || p.bill.isNotEmpty;
    }
    p.fromDish = asId(d['fromDish']) ?? '';
    if (kind == 'dish' || p.fromDish.isNotEmpty) {
      p.items = asList(d['items'])
          .take(8)
          .map((x) {
            final it = asMap(x);
            final name = asStr(it['name'], 40);
            if (name.isEmpty) return null;
            return DishItem(
              name: name,
              price: asInt(it['price'], 0, 0, 5000),
              left: asInt(it['left'], 0, 0, 50),
              qty: asInt(it['qty'], 0, 0, 20),
            );
          })
          .whereType<DishItem>()
          .toList();
      p.photos = fileIds(d['photos'], 4);
      p.veg = pickOf<String>(d['veg'], vegLabels.keys.toList(), 'veg');
    }
    if (kind == 'dish') {
      if (p.items.isEmpty) return null;
      p.cookedAt = asInt(d['cookedAt']);
      if (p.cookedAt == 0) p.cookedAt = p.at;
      p.pickup = asBool(d['pickup']);
      p.delivery = asBool(d['delivery']);
      p.avail = asStr(d['avail'], 20);
    }
    if (p.fromDish.isNotEmpty) {
      p.mode = d['mode'] == 'delivery' ? 'delivery' : 'pickup';
    }
    if (kind == 'bike') {
      p.seg = SegInfo.parse(d['seg']);
      if (p.seg != null) p.invite = asId(d['invite']) ?? '';
    }
    final threads = asMap(d['threads']);
    for (final e in threads.entries.take(100)) {
      if (!okId(e.key) || e.key == by) continue;
      final t = asMap(e.value);
      p.threads[e.key] = ThreadSummary(
        text: asStr(t['t'], 140),
        at: asInt(t['at']),
        by: asId(t['by']) ?? '',
      );
    }
    p.pay = Pay.parse(d['pay']);
    return p;
  }

  static TrackStep? _stage(Object? v) {
    final t = asMap(v);
    final s = t['s'];
    if (s is! String || !stageIds.contains(s)) return null;
    final img = t['img'];
    return TrackStep(
      stage: s,
      at: asInt(t['at']),
      note: asStr(t['note'], 140),
      eta: asInt(t['eta'], 0, 0, 600),
      img: img is String && RegExp(r'^[A-Za-z0-9_-]{16,64}$').hasMatch(img)
          ? img
          : '',
    );
  }
}

class Rep {
  const Rep(this.n, this.avg);
  final int n;
  final double? avg;
}

class Person {
  const Person({
    required this.nick,
    required this.area,
    this.lat,
    this.lng,
    required this.upi,
    required this.rep,
    this.payOnline = false,
  });
  final String nick, area, upi;

  /// This person can be paid online in the app (Razorpay payout account ready).
  final bool payOnline;
  final double? lat, lng;
  final Map<String, Rep> rep;

  static Person parse(Object? v) {
    final d = asMap(v);
    final rep = <String, Rep>{};
    asMap(d['rep']).forEach((k, val) {
      final r = asMap(val);
      rep[k] = Rep(asInt(r['n'], 0, 0), asDouble(r['avg']));
    });
    final upi = d['upi'];
    return Person(
      nick: asStr(d['nick'], 30),
      area: asStr(d['area'], 60),
      lat: asLat(d['lat']),
      lng: asLng(d['lng']),
      upi: okUpi(upi) ? upi as String : '',
      rep: rep,
      payOnline: asBool(d['payOnline']),
    );
  }
}

/// Private discovery area for this login. Saved profile coordinates remain separate.
class NearbyArea {
  const NearbyArea({
    this.context = '',
    this.mode = 'manual',
    this.revision = 0,
    this.area = '',
    this.lat,
    this.lng,
    this.source = 'saved',
    this.updatedAt,
  });
  final String context, mode, area, source;
  final int revision;
  final double? lat, lng;
  final int? updatedAt;

  bool usableAt(DateTime now) =>
      lat != null &&
      lng != null &&
      (lat != 0 || lng != 0) &&
      (source != 'gps' ||
          (updatedAt != null &&
              now.millisecondsSinceEpoch - updatedAt! <= 30 * 60 * 1000));

  static NearbyArea parse(Object? value) {
    final d = asMap(value);
    return NearbyArea(
      context: asStr(d['context'], 200),
      mode: d['mode'] == 'auto' ? 'auto' : 'manual',
      revision: asInt(d['revision'], 0, 0),
      area: asStr(d['area'], 60),
      lat: asLat(d['lat']),
      lng: asLng(d['lng']),
      source: pickOf(d['source'], ['gps', 'manual', 'saved'], 'saved'),
      updatedAt: d['updatedAt'] == null ? null : asInt(d['updatedAt']),
    );
  }
}

class Me {
  Me({
    this.id,
    this.nick = '',
    String area = '',
    double? lat,
    double? lng,
    this.nearby = const NearbyArea(),
    this.upi = '',
    this.phone = '',
    this.email = '',
    this.google = false,
    this.pinSet = false,
    this.isAdmin = false,
    this.paused = false,
    this.mode = 'customer',
  }) : savedArea = area,
       savedLat = lat,
       savedLng = lng;
  String? id;
  String nick, savedArea, upi, phone, email;
  double? savedLat, savedLng;
  final NearbyArea nearby;
  bool google, pinSet, isAdmin, paused;

  /// Which side of the app this login is on right now: 'customer', 'shop' or 'captain' (later
  /// 'kitchen'). Each side shows only its own interface.
  final String mode;

  /// True on the shop side: the app shows the Seller Hub instead of the customer app.
  bool get isShop => mode == 'shop';

  /// True on the captain (delivery partner) side: the app shows the Captain screen.
  bool get isCaptain => mode == 'captain';

  /// The same person with a different nearby area (used to keep a newer area than the answer).
  Me withNearby(NearbyArea n) => Me(
    id: id,
    nick: nick,
    area: savedArea,
    lat: savedLat,
    lng: savedLng,
    nearby: n,
    upi: upi,
    phone: phone,
    email: email,
    google: google,
    pinSet: pinSet,
    isAdmin: isAdmin,
    paused: paused,
    mode: mode,
  );

  bool get hasSavedLocation => savedLat != null && savedLng != null;
  bool get _useNearby => hasSavedLocation && nearby.usableAt(DateTime.now());
  String get area => _useNearby ? nearby.area : savedArea;
  double? get lat => _useNearby ? nearby.lat : savedLat;
  double? get lng => _useNearby ? nearby.lng : savedLng;
  bool get hasLocation => hasSavedLocation && lat != null && lng != null;
  String get login => phone.isNotEmpty ? phone : email;

  static Me parse(Object? v) {
    final d = asMap(v);
    final upi = d['upi'];
    return Me(
      id: asId(d['id']),
      nick: asStr(d['nick'], 30),
      area: asStr(d['area'], 60),
      lat: asLat(d['lat']),
      lng: asLng(d['lng']),
      nearby: NearbyArea.parse(d['nearby']),
      upi: okUpi(upi) ? upi as String : '',
      phone: asStr(d['phone'], 20),
      email: asStr(d['email'], 120),
      google: asBool(d['google']),
      pinSet: asBool(d['pinSet']),
      isAdmin: asBool(d['isAdmin']),
      paused: asBool(d['paused']),
      mode: accountMode(d['mode']),
    );
  }
}

/// The sides one login can be on. Anything else (an older server, a typo) is the customer side.
const accountModes = {'customer', 'shop', 'kitchen', 'captain'};

String accountMode(Object? v) =>
    v is String && accountModes.contains(v) ? v : 'customer';

class SiteConfig {
  const SiteConfig({
    this.adminName = 'Karan',
    this.notice = '',
    this.feeNow = 0,
    this.fee = 0,
    this.adminUpi = '',
    this.online = false,
    this.food = false,
  });
  final String adminName, notice, adminUpi;
  final double feeNow, fee;

  /// Online payments (Razorpay) are switched on for this server.
  final bool online;

  /// The food service switch is on: the customer side shows the food delivery app.
  final bool food;

  static SiteConfig parse(Object? v) {
    final c = asMap(v);
    final upi = c['adminUpi'];
    final name = asStr(c['adminName'], 30);
    return SiteConfig(
      adminName: name.isEmpty ? 'Karan' : name,
      notice: asStr(c['notice'], 200),
      feeNow: (asDouble(c['feeNow']) ?? 0).clamp(0, 20).toDouble(),
      fee: (asDouble(c['fee']) ?? 0).clamp(0, 20).toDouble(),
      adminUpi: okUpi(upi) ? upi as String : '',
      online: asBool(c['online']),
      food: asBool(c['food']),
    );
  }
}

class Earnings {
  const Earnings({
    this.online = 0,
    this.cash = 0,
    this.fees = 0,
    this.count = 0,
    this.claimed = 0,
    this.verified = 0,
  });
  final int online, cash, fees, count, claimed, verified;
  int get due => (fees - claimed).clamp(0, 1 << 30);

  static Earnings parse(Object? v) {
    final e = asMap(v);
    return Earnings(
      online: asInt(e['online'], 0, 0),
      cash: asInt(e['cash'], 0, 0),
      fees: asInt(e['fees'], 0, 0),
      count: asInt(e['count'], 0, 0),
      claimed: asInt(e['claimed'], 0, 0),
      verified: asInt(e['verified'], 0, 0),
    );
  }
}

/// A file sent in chat: photo (img), PDF or voice note.
class Attachment {
  const Attachment({
    required this.id,
    required this.kind,
    required this.name,
    required this.size,
    required this.dur,
  });
  final String id, kind, name;
  final int size, dur;

  static Attachment? parse(Object? v) {
    final a = asMap(v);
    if (!okFileId(a['id']) || !['img', 'pdf', 'voice'].contains(a['k'])) {
      return null;
    }
    return Attachment(
      id: a['id'] as String,
      kind: a['k'] as String,
      name: asStr(a['n'], 60),
      size: asInt(a['s'], 0, 0),
      dur: asInt(a['d'], 0, 0, 600),
    );
  }
}

class ChatMessage {
  const ChatMessage({
    required this.id,
    required this.by,
    required this.text,
    required this.at,
    this.att,
  });
  final int id, at;
  final String by, text;
  final Attachment? att;

  static ChatMessage? parse(Object? v) {
    final d = asMap(v);
    final by = asId(d['by']);
    if (by == null) return null;
    final text = asStr(d['t'], 2000), att = Attachment.parse(d['a']);
    if (text.isEmpty && att == null) return null;
    return ChatMessage(
      id: asInt(d['id']),
      by: by,
      text: text,
      at: asInt(d['at']),
      att: att,
    );
  }
}

/// A place from search or reverse lookup (/v1/geo/*).
class Place {
  const Place({
    required this.name,
    required this.sub,
    required this.label,
    required this.lat,
    required this.lng,
    this.full = '',
    this.id = '',
    this.distanceKm,
    this.source = '',
  });
  final String name, sub, label, full;
  final double lat, lng;

  /// A Google suggestion's place id. Such a suggestion has no coordinates until it is picked
  /// and looked up with [Geo.resolve].
  final String id;

  /// Distance from the person, when the search service sent it (Google suggestions).
  final double? distanceKm;

  /// Which search service suggested it ("ola", "google"), for its attribution; empty otherwise.
  final String source;

  bool get needsLookup => id.isNotEmpty && !(lat.isFinite && lng.isFinite);

  /// The short area label used on profiles ("Sector 15, Faridabad").
  String get areaLabel => label.isNotEmpty
      ? label
      : [name, sub.split(', ').first].where((s) => s.isNotEmpty).join(', ');
}
