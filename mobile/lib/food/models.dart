import '../core/json.dart';

/// Food v1 data, exactly as the server sends it (docs/api.md "Food v1"). All money is integer paise and
/// always comes from the server; the app never computes a bill.

/// "₹241.43", "₹300" (no decimals for whole rupees), with Indian digit grouping.
String rupees(int paise) {
  final neg = paise < 0;
  final p = paise.abs();
  final whole = (p ~/ 100).toString();
  final buf = StringBuffer();
  // Indian grouping: last three digits, then pairs
  final head = whole.length > 3 ? whole.substring(0, whole.length - 3) : '';
  final tail = whole.length > 3 ? whole.substring(whole.length - 3) : whole;
  for (var i = 0; i < head.length; i++) {
    buf.write(head[i]);
    if ((head.length - i - 1) % 2 == 0) buf.write(',');
  }
  buf.write(tail);
  final frac = p % 100;
  return '${neg ? '−' : ''}₹$buf${frac == 0 ? '' : '.${frac.toString().padLeft(2, '0')}'}';
}

/// "850 m", "1.3 km".
String metres(int m) => m < 1000 ? '$m m' : '${(m / 100).round() / 10} km';

int _paise(Object? v) => asInt(v, 0, 0, 1 << 40);

DateTime? _time(Object? v) => v is String && v.isNotEmpty ? DateTime.tryParse(v)?.toLocal() : null;

class FoodRestaurant {
  const FoodRestaurant({
    required this.id,
    required this.name,
    this.logo = '',
    this.bestFor = '',
    this.address = '',
    this.isOpen = false,
    this.prepMinutes = 0,
    this.minOrderPaise = 0,
    this.rating = 0,
    this.ratingCount = 0,
    this.distanceM = 0,
  });
  final String id, name, logo, bestFor, address;
  final bool isOpen;
  final int prepMinutes, minOrderPaise, ratingCount, distanceM;
  final double rating;

  static FoodRestaurant? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']);
    final name = asStr(d['name'], 80);
    if (id == null || name.isEmpty) return null;
    final logos = fileIds([d['logo']], 1);
    return FoodRestaurant(
      id: id,
      name: name,
      logo: logos.isEmpty ? '' : logos.first,
      bestFor: asStr(d['bestFor'], 50),
      address: asStr(d['address'], 200),
      isOpen: asBool(d['isOpen']),
      prepMinutes: asInt(d['prepMinutes'], 0, 0, 600),
      minOrderPaise: _paise(d['minOrderPaise']),
      rating: (asDouble(d['rating']) ?? 0).clamp(0, 5).toDouble(),
      ratingCount: asInt(d['ratingCount'], 0, 0),
      distanceM: asInt(d['distanceM'], 0, 0),
    );
  }
}

/// One dish: a gallery card, a menu row or the dish page.
class FoodDish {
  const FoodDish({
    required this.id,
    required this.name,
    required this.pricePaise,
    required this.isVeg,
    required this.portion,
    this.description = '',
    this.photos = const [],
    this.available = true,
    this.orderable = true,
    this.restaurantId = '',
    this.restaurantName = '',
  });
  final String id, name, portion, description, restaurantId, restaurantName;
  final int pricePaise;
  final bool isVeg, available;

  /// Can be added to the cart right now: the dish is available and its restaurant is open.
  final bool orderable;
  final List<String> photos;

  String get photo => photos.isEmpty ? '' : photos.first;

  /// A gallery card (`restaurant` inside, one `photo`) or a menu item (`photos`); [restaurant] fills in the
  /// restaurant for menu items.
  static FoodDish? parse(Object? v, {FoodRestaurant? restaurant}) {
    final d = asMap(v);
    final id = asId(d['id']);
    final name = asStr(d['name'], 80);
    final price = _paise(d['pricePaise']);
    if (id == null || name.isEmpty || price <= 0) return null;
    final r = asMap(d['restaurant']);
    final photos = d['photo'] is String ? fileIds([d['photo']], 1) : fileIds(d['photos']);
    final available = d['available'] != false;
    return FoodDish(
      id: id,
      name: name,
      pricePaise: price,
      isVeg: asBool(d['isVeg']),
      portion: asStr(d['portion'], 60),
      description: asStr(d['description'], 300),
      photos: photos,
      available: available,
      orderable: d.containsKey('orderable') ? asBool(d['orderable']) : available && (restaurant?.isOpen ?? true),
      restaurantId: asId(r['id']) ?? restaurant?.id ?? '',
      restaurantName: r.isEmpty ? (restaurant?.name ?? '') : asStr(r['name'], 80),
    );
  }

  Map<String, Object?> toJson() => {
    'id': id,
    'name': name,
    'pricePaise': pricePaise,
    'isVeg': isVeg,
    'portion': portion,
    'photos': photos,
    'restaurant': {'id': restaurantId, 'name': restaurantName},
  };
}

class FoodCategory {
  const FoodCategory(this.name, this.dishes);
  final String name;
  final List<FoodDish> dishes;
}

/// The bill, line by line, as the server computed it.
class FoodBill {
  const FoodBill({
    this.itemTotal = 0,
    this.deliveryFee = 0,
    this.foodTax = 0,
    this.platformFee = 0,
    this.platformGst = 0,
    this.tip = 0,
    this.toPay = 0,
  });
  final int itemTotal, deliveryFee, foodTax, platformFee, platformGst, tip, toPay;

  static FoodBill parse(Object? v) {
    final d = asMap(v);
    return FoodBill(
      itemTotal: _paise(d['itemTotal']),
      deliveryFee: _paise(d['deliveryFee']),
      foodTax: _paise(d['foodTax']),
      platformFee: _paise(d['platformFee']),
      platformGst: _paise(d['platformGst']),
      tip: _paise(d['tip']),
      toPay: _paise(d['toPay']),
    );
  }
}

class FoodQuote {
  const FoodQuote({required this.bill, this.distanceM = 0, this.belowMinimumBy = 0});
  final FoodBill bill;
  final int distanceM, belowMinimumBy;

  static FoodQuote parse(Map<String, dynamic> d) => FoodQuote(
    bill: FoodBill.parse(d['bill']),
    distanceM: asInt(d['distanceM'], 0, 0),
    belowMinimumBy: _paise(d['belowMinimumBy']),
  );
}

class FoodAddress {
  const FoodAddress({
    required this.id,
    required this.label,
    required this.flat,
    required this.area,
    required this.lat,
    required this.lng,
    this.landmark = '',
  });
  final String id, label, flat, landmark, area;
  final double lat, lng;

  String get title => switch (label) {
    'home' => 'Home',
    'work' => 'Work',
    _ => 'Other',
  };
  String get line => [flat, landmark, area].where((s) => s.isNotEmpty).join(', ');

  static FoodAddress? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']);
    final lat = asLat(d['lat']), lng = asLng(d['lng']);
    if (id == null || lat == null || lng == null) return null;
    return FoodAddress(
      id: id,
      label: asStr(d['label'], 10),
      flat: asStr(d['flat'], 80),
      landmark: asStr(d['landmark'], 80),
      area: asStr(d['area'], 120),
      lat: lat,
      lng: lng,
    );
  }
}

class FoodOrderItem {
  const FoodOrderItem({
    required this.itemId,
    required this.name,
    required this.qty,
    required this.totalPaise,
    this.portion = '',
    this.isVeg = true,
    this.removed = false,
  });
  final String itemId, name, portion;
  final int qty, totalPaise;
  final bool isVeg;

  /// The kitchen could not make this dish; it was taken off the order.
  final bool removed;

  static FoodOrderItem? parse(Object? v) {
    final d = asMap(v);
    final name = asStr(d['name'], 80);
    if (name.isEmpty) return null;
    return FoodOrderItem(
      itemId: asId(d['itemId']) ?? '',
      name: name,
      portion: asStr(d['portion'], 60),
      qty: asInt(d['qty'], 1, 1, 50),
      totalPaise: _paise(d['totalPaise']),
      isVeg: asBool(d['isVeg']),
      removed: asBool(d['removed']),
    );
  }
}

class FoodRider {
  const FoodRider({required this.name, this.phone = '', this.lat, this.lng});
  final String name, phone;
  final double? lat, lng;
}

/// What the Razorpay checkout needs. [payUrl] is the server's payment page for this order.
class FoodCheckout {
  const FoodCheckout({required this.payUrl, required this.amountPaise});
  final String payUrl;
  final int amountPaise;

  static FoodCheckout? parse(Object? v) {
    final d = asMap(v);
    final url = asStr(d['payUrl'], 400);
    // only this server's own payment page: never an address someone else chose
    if (!url.startsWith('/pay/food/')) return null;
    return FoodCheckout(payUrl: url, amountPaise: _paise(d['amountPaise']));
  }
}

const foodLiveStatuses = {'placed', 'accepted', 'ready', 'picked_up', 'arrived'};
const foodFinalStatuses = {'delivered', 'expired', 'rejected', 'missed', 'cancelled', 'not_found', 'refused', 'failed'};

class FoodOrder {
  const FoodOrder({
    required this.id,
    required this.ref,
    required this.status,
    required this.restaurantId,
    required this.restaurantName,
    required this.bill,
    this.items = const [],
    this.addressLine = '',
    this.note = '',
    this.refundedPaise = 0,
    this.removedPaise = 0,
    this.refundNote = '',
    this.cancelBy = '',
    this.cancelReason = '',
    this.canCancel = false,
    this.cancelRefundPaise,
    this.holdUntil,
    this.payBy,
    this.createdAt,
    this.placedAt,
    this.promisedAt,
    this.closedAt,
    this.deliveryStatus = '',
    this.rider,
    this.deliveryOtp = '',
    this.sealPhoto = '',
    this.dropLat,
    this.dropLng,
    this.hasReel = false,
  });
  final String id, ref, status, restaurantId, restaurantName, addressLine, note, refundNote, cancelBy, cancelReason;
  final FoodBill bill;
  final List<FoodOrderItem> items;
  final int refundedPaise, removedPaise;
  final bool canCancel;

  /// What cancelling right now would give back (null when the server did not say).
  final int? cancelRefundPaise;
  final DateTime? holdUntil, payBy, createdAt, placedAt, promisedAt, closedAt;

  /// '' until the restaurant accepts; then searching, assigned, at_restaurant, picked_up, at_door, ...
  final String deliveryStatus;
  final FoodRider? rider;
  final String deliveryOtp, sealPhoto;
  final double? dropLat, dropLng;
  final bool hasReel;

  bool get isFinal => foodFinalStatuses.contains(status);
  bool get isLive => foodLiveStatuses.contains(status);
  bool get awaitingPayment => status == 'pending_payment';

  /// The kitchen cannot make a dish and the customer has to choose: send the rest or cancel.
  bool get awaitingChoice => status == 'placed' && holdUntil != null;
  int get itemCount => items.where((i) => !i.removed).fold(0, (n, i) => n + i.qty);

  static FoodOrder? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']);
    final status = asStr(d['status'], 20);
    if (id == null || status.isEmpty) return null;
    final rest = asMap(d['restaurant']);
    final addr = asMap(d['address']);
    final delivery = asMap(d['delivery']);
    final r = asMap(delivery['rider']);
    final otp = asStr(d['deliveryOtp'], 8);
    final seal = d['sealPhoto'];
    return FoodOrder(
      id: id,
      ref: asStr(d['ref'], 20),
      status: status,
      restaurantId: asId(rest['id']) ?? '',
      restaurantName: asStr(rest['name'], 80),
      bill: FoodBill.parse(d['bill']),
      items: asList(d['items']).map(FoodOrderItem.parse).whereType<FoodOrderItem>().toList(),
      addressLine: [asStr(addr['flat'], 80), asStr(addr['landmark'], 80), asStr(addr['area'], 120)].where((s) => s.isNotEmpty).join(', '),
      note: asStr(d['note'], 200),
      refundedPaise: _paise(d['refundedPaise']),
      removedPaise: _paise(d['removedPaise']),
      refundNote: asStr(d['refundNote'], 300),
      cancelBy: asStr(d['cancelBy'], 20),
      cancelReason: asStr(d['cancelReason'], 300),
      canCancel: asBool(d['canCancel']),
      cancelRefundPaise: d['cancelRefundPaise'] == null ? null : _paise(d['cancelRefundPaise']),
      holdUntil: _time(d['holdUntil']),
      payBy: _time(d['payBy']),
      createdAt: _time(d['createdAt']),
      placedAt: _time(d['placedAt']),
      promisedAt: _time(d['promisedAt']),
      closedAt: _time(d['closedAt']),
      deliveryStatus: asStr(delivery['status'], 20),
      rider: r.isEmpty ? null : FoodRider(name: asStr(r['name'], 40), phone: asStr(r['phone'], 20), lat: asLat(r['lat']), lng: asLng(r['lng'])),
      deliveryOtp: RegExp(r'^\d{4,6}$').hasMatch(otp) ? otp : '',
      sealPhoto: okFileId(seal) ? seal as String : '',
      dropLat: asLat(addr['lat']),
      dropLng: asLng(addr['lng']),
      hasReel: asBool(d['hasReel']),
    );
  }
}

/// The words a customer sees for each step of an order.
class FoodStep {
  const FoodStep(this.title, this.detail);
  final String title, detail;
}

FoodStep foodStep(FoodOrder o) {
  final rider = o.rider?.name ?? '';
  switch (o.status) {
    case 'pending_payment':
      return const FoodStep('Payment not finished', 'Pay to send this order to the restaurant.');
    case 'placed':
      return o.awaitingChoice
          ? const FoodStep('One dish is not available', 'Choose what to do with the rest of your order.')
          : FoodStep('Waiting for ${o.restaurantName}', 'The restaurant is looking at your order. You can still cancel for a full refund.');
    case 'accepted':
      return FoodStep('Cooking', rider.isEmpty ? 'Your food is being cooked. We are finding a delivery partner.' : '$rider will pick up your food.');
    case 'ready':
      return FoodStep('Packed and sealed', rider.isEmpty ? 'Waiting for a delivery partner.' : '$rider is collecting your order.');
    case 'picked_up':
      return FoodStep('On the way', rider.isEmpty ? 'Your food is on the way.' : '$rider is bringing your food.');
    case 'arrived':
      return FoodStep('At your door', 'Tell ${rider.isEmpty ? 'the delivery partner' : rider} your delivery code.');
    case 'delivered':
      return const FoodStep('Delivered', 'Enjoy your food.');
    case 'expired':
      return const FoodStep('Not paid in time', 'This order was closed. Nothing was charged.');
    case 'rejected':
      return const FoodStep('The restaurant could not take this order', 'Your money is being returned in full.');
    case 'missed':
      return const FoodStep('The restaurant did not answer', 'Your money is being returned in full.');
    case 'cancelled':
      return FoodStep('Cancelled', o.cancelReason.isEmpty ? 'This order was cancelled.' : o.cancelReason);
    case 'not_found':
      return const FoodStep('We could not reach you', 'The delivery partner waited at your address and could not hand over the order.');
    case 'refused':
      return const FoodStep('Order not accepted at the door', 'Your money is being returned in full.');
    case 'failed':
      return const FoodStep('We could not deliver this order', 'Your money is being returned in full.');
  }
  return const FoodStep('Order update', '');
}

/// One dish in a deal's bag.
class FoodDealItem {
  const FoodDealItem({required this.name, this.portion = '', this.isVeg = false, this.qty = 1});
  final String name, portion;
  final bool isVeg;
  final int qty;
}

/// A deal: food that is already cooked, at a lower price (docs/designs/food-deals.md). The server sends the
/// real menu price and the price to pay now, and nothing else about how the price is made.
class FoodDeal {
  const FoodDeal({
    required this.id,
    required this.restaurantId,
    required this.restaurantName,
    required this.items,
    required this.menuPaise,
    required this.pricePaise,
    this.photo = '',
    this.distanceM = 0,
  });
  final String id, restaurantId, restaurantName, photo;
  final List<FoodDealItem> items;
  final int menuPaise, pricePaise, distanceM;

  /// "Paneer Butter Masala + 2 more"
  String get title => items.length == 1 ? items.first.name : '${items.first.name} + ${items.length - 1} more';
  int get count => items.fold(0, (a, x) => a + x.qty);

  static FoodDeal? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']);
    final rest = FoodRestaurant.parse(d['restaurant']);
    final items = <FoodDealItem>[
      for (final x in asList(d['items']).map(asMap))
        if (asStr(x['name'], 80).isNotEmpty)
          FoodDealItem(name: asStr(x['name'], 80), portion: asStr(x['portion'], 60), isVeg: asBool(x['isVeg']), qty: asInt(x['qty'], 1, 1, 50)),
    ];
    final menu = _paise(d['menuPaise']), price = _paise(d['pricePaise']);
    if (id == null || rest == null || items.isEmpty || price <= 0 || menu < price) return null;
    final photos = d['photo'] is String ? fileIds([d['photo']], 1) : const <String>[];
    return FoodDeal(
      id: id,
      restaurantId: rest.id,
      restaurantName: rest.name,
      items: items,
      menuPaise: menu,
      pricePaise: price,
      photo: photos.isEmpty ? '' : photos.first,
      distanceM: asInt(d['distanceM'], 0, 0),
    );
  }
}

/// The bill for a deal delivered to one address, with the deal as it is priced right now.
class FoodDealQuote {
  const FoodDealQuote({required this.deal, required this.bill});
  final FoodDeal deal;
  final FoodBill bill;
}

const _bannerBadges = {'none', 'ad', 'sponsored', 'affiliate', 'new', 'featured'};
const _bannerActions = {'none', 'restaurant', 'dish', 'deals', 'url'};

/// Strict https:// URL check for external sponsor/affiliate banners (no credentials, no whitespace).
bool isSafeBannerUrl(String raw) {
  final s = raw.trim();
  if (s.isEmpty || s.length > 500 || RegExp(r'\s').hasMatch(s)) return false;
  final uri = Uri.tryParse(s);
  return uri != null && uri.scheme == 'https' && uri.host.isNotEmpty && uri.userInfo.isEmpty;
}

/// One promotional, sponsored or affiliate banner shown in the auto-sliding carousel on Food Home.
class FoodBanner {
  const FoodBanner({
    required this.id,
    required this.title,
    required this.imageId,
    this.subtitle = '',
    this.badge = 'none',
    this.actionType = 'none',
    this.actionTarget = '',
  });
  final String id, title, subtitle, badge, imageId, actionType, actionTarget;

  bool get isExternal => actionType == 'url';
  bool get isClickable => actionType != 'none';
  bool get hasDisclosure => badge == 'ad' || badge == 'sponsored' || badge == 'affiliate';

  String get badgeLabel => switch (badge) {
    'ad' => 'AD',
    'sponsored' => 'SPONSORED',
    'affiliate' => 'AFFILIATE',
    'new' => 'NEW',
    'featured' => 'FEATURED',
    _ => '',
  };

  static FoodBanner? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']);
    final title = asStr(d['title'], 80);
    final imageId = d['imageId'];
    if (id == null || title.length < 2 || !okFileId(imageId)) return null;
    final badge = asStr(d['badge'], 20).toLowerCase();
    final safeBadge = _bannerBadges.contains(badge) ? badge : 'none';
    final rawAction = asStr(d['actionType'], 20).toLowerCase();
    final actionType = _bannerActions.contains(rawAction) ? rawAction : 'none';
    var target = asStr(d['actionTarget'], 500);
    if (actionType == 'url') {
      // Never accept non-https links or undisclosed external ads even if a bad payload arrives.
      if (!isSafeBannerUrl(target) || safeBadge == 'none') return null;
    } else if (actionType == 'restaurant' || actionType == 'dish') {
      final safeId = asId(target);
      if (safeId == null) return null;
      target = safeId;
    } else {
      target = '';
    }
    return FoodBanner(
      id: id,
      title: title,
      subtitle: asStr(d['subtitle'], 120),
      badge: safeBadge,
      imageId: imageId as String,
      actionType: actionType,
      actionTarget: target,
    );
  }
}

/// One autocomplete suggestion returned by GET /v1/food/suggest.
class FoodSuggestion {
  const FoodSuggestion({
    required this.kind,
    required this.text,
    this.sub = '',
    this.id = '',
  });
  final String kind, text, sub, id;

  static FoodSuggestion? parse(Object? v) {
    final d = asMap(v);
    final kind = asStr(d['kind'], 20).toLowerCase();
    final text = asStr(d['text'], 80);
    if (text.isEmpty || (kind != 'dish' && kind != 'restaurant' && kind != 'did_you_mean')) return null;
    return FoodSuggestion(
      kind: kind,
      text: text,
      sub: asStr(d['sub'], 120),
      id: asId(d['id']) ?? '',
    );
  }
}

DateTime? _epochOrIso(Object? v) {
  if (v is num && v > 0) return DateTime.fromMillisecondsSinceEpoch(v.round()).toLocal();
  return _time(v);
}

bool isSafeReelUrl(String raw) {
  final s = raw.trim();
  if (s.isEmpty || s.length > 2048 || RegExp(r'\s').hasMatch(s)) return false;
  final uri = Uri.tryParse(s);
  return uri != null && uri.scheme == 'https' && uri.host.isNotEmpty && uri.userInfo.isEmpty;
}

/// One short food video (verified customer delivered order or restaurant kitchen promo).
class FoodReel {
  const FoodReel({
    required this.id,
    required this.status,
    required this.source,
    required this.durationMs,
    this.caption = '',
    this.reason = '',
    this.verifiedOrder = false,
    this.videoUrl = '',
    this.authorId = '',
    this.authorNick = '',
    this.restaurantId = '',
    this.restaurantName = '',
    this.item,
    this.createdAt,
    this.publishedAt,
  });

  final String id, status, source, caption, reason, videoUrl, authorId, authorNick, restaurantId, restaurantName;
  final int durationMs;
  final bool verifiedOrder;
  final FoodDish? item;
  final DateTime? createdAt, publishedAt;

  bool get isKitchenPromo => source == 'restaurant';
  String get durationLabel => '${(durationMs / 1000).round().clamp(1, 30)} s';

  static FoodReel? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']);
    if (id == null) return null;
    final author = asMap(d['author']);
    final rest = asMap(d['restaurant']);
    final rawUrl = asStr(d['videoUrl'], 2048);
    final item = d['item'] == null ? null : FoodDish.parse(d['item']);
    final restId = asId(rest['id']) ?? item?.restaurantId ?? '';
    final restName = asStr(rest['name'], 80).isNotEmpty ? asStr(rest['name'], 80) : (item?.restaurantName ?? '');
    return FoodReel(
      id: id,
      status: asStr(d['status'], 20),
      source: asStr(d['source'], 20),
      caption: asStr(d['caption'], 300),
      reason: asStr(d['reason'], 300),
      verifiedOrder: asBool(d['verifiedOrder']),
      durationMs: asInt(d['durationMs'], 0, 0, 60000),
      videoUrl: isSafeReelUrl(rawUrl) ? rawUrl : '',
      authorId: asId(author['id']) ?? '',
      authorNick: asStr(author['nick'], 60),
      restaurantId: restId,
      restaurantName: restName,
      item: item,
      createdAt: _epochOrIso(d['createdAt']),
      publishedAt: _epochOrIso(d['publishedAt']),
    );
  }
}

class FoodReelsPage {
  const FoodReelsPage({required this.enabled, required this.items, this.next = ''});
  final bool enabled;
  final List<FoodReel> items;
  final String next;
}

class FoodReelUpload {
  const FoodReelUpload({
    required this.reel,
    required this.url,
    required this.contentType,
    required this.contentLength,
    required this.expiresInSec,
  });
  final FoodReel reel;
  final String url, contentType;
  final int contentLength, expiresInSec;

  static FoodReelUpload parse(Map<String, dynamic> r) {
    final reel = FoodReel.parse(r['reel']);
    final up = asMap(r['upload']);
    final url = asStr(up['url'], 2048);
    final headers = asMap(up['headers']);
    if (reel == null || !isSafeReelUrl(url)) {
      throw const FormatException('Invalid reel upload response.');
    }
    return FoodReelUpload(
      reel: reel,
      url: url,
      contentType: asStr(headers['Content-Type'], 40).isNotEmpty ? asStr(headers['Content-Type'], 40) : 'video/mp4',
      contentLength: asInt(headers['Content-Length'], 0, 0, 1 << 32),
      expiresInSec: asInt(up['expiresInSec'], 600, 1, 3600),
    );
  }
}

class FoodCommissionEntry {
  const FoodCommissionEntry({
    required this.id,
    required this.orderRef,
    required this.restaurantName,
    required this.source,
    required this.amountPaise,
    required this.status,
    this.restaurantPaidOutAt,
    this.paidAt,
    this.createdAt,
  });

  final String id, orderRef, restaurantName, source, status;
  final int amountPaise;
  final DateTime? restaurantPaidOutAt, paidAt, createdAt;

  String get sourceLabel => switch (source) {
    'reel' => 'Reel',
    'share_dish' => 'Dish share',
    'share_restaurant' => 'Restaurant share',
    _ => 'Referral',
  };

  String get statusLabel => switch (status) {
    'paid' => 'Paid',
    'eligible' => 'Eligible',
    _ => 'Pending payout',
  };

  static FoodCommissionEntry? parse(Object? v) {
    final d = asMap(v);
    final id = asStr(d['id'], 40);
    if (id.isEmpty) return null;
    return FoodCommissionEntry(
      id: id,
      orderRef: asStr(d['orderRef'], 30),
      restaurantName: asStr(d['restaurantName'], 80),
      source: asStr(d['source'], 30),
      amountPaise: _paise(d['amountPaise']),
      status: asStr(d['status'], 40),
      restaurantPaidOutAt: _time(d['restaurantPaidOutAt']),
      paidAt: _time(d['paidAt']),
      createdAt: _time(d['createdAt']),
    );
  }
}

class FoodCommissionsSummary {
  const FoodCommissionsSummary({
    required this.refCode,
    required this.pendingPaise,
    required this.eligiblePaise,
    required this.paidPaise,
    required this.items,
    this.next = '',
  });

  final String refCode, next;
  final int pendingPaise, eligiblePaise, paidPaise;
  final List<FoodCommissionEntry> items;

  static FoodCommissionsSummary parse(Map<String, dynamic> r) => FoodCommissionsSummary(
    refCode: asStr(r['refCode'], 32),
    pendingPaise: _paise(r['pendingPaise']),
    eligiblePaise: _paise(r['eligiblePaise']),
    paidPaise: _paise(r['paidPaise']),
    items: asList(r['items']).map(FoodCommissionEntry.parse).whereType<FoodCommissionEntry>().toList(),
    next: asStr(r['next'], 40),
  );
}
