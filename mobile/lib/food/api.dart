import '../core/api.dart';
import '../core/json.dart';
import 'models.dart';

/// The customer's food calls (docs/api.md "Food v1"). One place, so every screen sends the same fields.
class FoodApi {
  FoodApi([Api? api]) : _api = api ?? Api.instance;
  final Api _api;

  static final FoodApi instance = FoodApi();

  static Map<String, String> _at(double lat, double lng) => {'lat': lat.toStringAsFixed(6), 'lng': lng.toStringAsFixed(6)};

  Future<FoodHome> home(double lat, double lng) async => FoodHome.parse(await _api.get('/food/home', _at(lat, lng)));

  Future<FoodGalleryPage> gallery(
    double lat,
    double lng, {
    String q = '',
    bool veg = false,
    bool openNow = false,
    int maxPricePaise = 0,
    String after = '',
    int limit = 30,
  }) async {
    final r = await _api.get('/food/gallery', {
      ..._at(lat, lng),
      if (q.isNotEmpty) 'q': q,
      if (veg) 'veg': '1',
      if (openNow) 'open': '1',
      if (maxPricePaise > 0) 'maxPrice': '$maxPricePaise',
      if (after.isNotEmpty) 'after': after,
      'limit': '$limit',
    });
    return FoodGalleryPage(
      served: asBool(r['served']),
      dishes: asList(r['items']).map(FoodDish.parse).whereType<FoodDish>().toList(),
      next: asStr(r['next'], 40),
      didYouMean: asStr(r['didYouMean'], 80),
    );
  }

  /// Instant autocomplete suggestions, recent searches, popular area searches and quick chips.
  Future<FoodSuggestions> suggest(double lat, double lng, {String q = ''}) async {
    final r = await _api.get('/food/suggest', {
      ..._at(lat, lng),
      if (q.isNotEmpty) 'q': q,
    });
    return FoodSuggestions(
      recent: asList(r['recent']).map((e) => asStr(e, 60)).where((s) => s.isNotEmpty).toList(),
      popular: asList(r['popular']).map((e) => asStr(e, 60)).where((s) => s.isNotEmpty).toList(),
      chips: asList(r['chips']).map((e) => asStr(e, 40)).where((s) => s.isNotEmpty).toList(),
      items: asList(r['items']).map(FoodSuggestion.parse).whereType<FoodSuggestion>().toList(),
    );
  }

  Future<FoodMenu> restaurant(String id) async {
    final r = await _api.get('/food/restaurants/$id');
    final rest = FoodRestaurant.parse(r['restaurant']);
    if (rest == null) throw ApiException('unknown', "We couldn't open this restaurant. Try again.");
    final cats = <FoodCategory>[];
    for (final c in asList(r['categories'])) {
      final m = asMap(c);
      final dishes = asList(m['items']).map((d) => FoodDish.parse(d, restaurant: rest)).whereType<FoodDish>().toList();
      if (dishes.isNotEmpty) cats.add(FoodCategory(asStr(m['name'], 60), dishes));
    }
    return FoodMenu(rest, cats);
  }

  Future<FoodDish> dish(String id) async {
    final r = await _api.get('/food/items/$id');
    final d = FoodDish.parse(r['item'], restaurant: FoodRestaurant.parse(r['restaurant']));
    if (d == null) throw ApiException('unknown', "We couldn't open this dish. Try again.");
    return d;
  }

  static List<Map<String, Object>> _lines(Map<String, int> qty) => [
    for (final e in qty.entries) {'itemId': e.key, 'qty': e.value},
  ];

  Future<FoodQuote> quote({required String restaurantId, required double lat, required double lng, required Map<String, int> qty, int tipPaise = 0}) async =>
      FoodQuote.parse(await _api.post('/food/quote', {'restaurantId': restaurantId, 'lat': lat, 'lng': lng, 'tipPaise': tipPaise, 'lines': _lines(qty)}));

  Future<List<FoodAddress>> addresses() async =>
      asList((await _api.get('/food/addresses'))['items']).map(FoodAddress.parse).whereType<FoodAddress>().toList();

  /// Saves an address. `served` says whether we deliver there.
  Future<(FoodAddress, bool)> addAddress({required String label, required String flat, String landmark = '', required String area, required double lat, required double lng}) async {
    final r = await _api.post('/food/addresses', {'label': label, 'flat': flat, if (landmark.isNotEmpty) 'landmark': landmark, 'area': area, 'lat': lat, 'lng': lng});
    final a = FoodAddress.parse(r);
    if (a == null) throw ApiException('unknown', "We couldn't save this address. Try again.");
    return (a, asBool(r['served']));
  }

  Future<void> removeAddress(String id) => _api.delete('/food/addresses/$id');

  /// Creates the order (or returns the one this key already made) with what the payment needs.
  Future<FoodPlaced> place({
    required String restaurantId,
    required String addressId,
    required Map<String, int> qty,
    required String idempotencyKey,
    int tipPaise = 0,
    String note = '',
    String sourceReelId = '',
    String shareRef = '',
    String shareKind = '',
  }) async => FoodPlaced.parse(
    await _api.post('/food/orders', {
      'restaurantId': restaurantId,
      'addressId': addressId,
      'tipPaise': tipPaise,
      if (note.isNotEmpty) 'note': note,
      if (sourceReelId.isNotEmpty) 'sourceReelId': sourceReelId,
      if (shareRef.isNotEmpty) 'shareRef': shareRef,
      if (shareKind.isNotEmpty) 'shareKind': shareKind,
      'lines': _lines(qty),
      'idempotencyKey': idempotencyKey,
    }),
  );

  /// One order, with `checkout` while it is waiting for payment.
  Future<FoodPlaced> order(String id) async => FoodPlaced.parse(await _api.get('/food/orders/$id'));

  Future<(List<FoodOrder>, String)> orders({String after = ''}) async {
    final r = await _api.get('/food/orders', after.isEmpty ? null : {'after': after});
    return (asList(r['items']).map(FoodOrder.parse).whereType<FoodOrder>().toList(), asStr(r['next'], 40));
  }

  Future<FoodOrder> cancel(String id, {String reason = ''}) async => _order(await _api.post('/food/orders/$id/cancel', {if (reason.isNotEmpty) 'reason': reason}));

  /// The customer's answer when a dish cannot be made: `send_rest` or `cancel`.
  Future<FoodOrder> choose(String id, String choice) async => _order(await _api.post('/food/orders/$id/choice', {'choice': choice}));

  /// Deals near a point. The list is the server's choice for this customer; an empty list is normal.
  Future<List<FoodDeal>> deals(double lat, double lng) async =>
      asList((await _api.get('/food/deals', _at(lat, lng)))['deals']).map(FoodDeal.parse).whereType<FoodDeal>().toList();

  /// The bill for a deal delivered to one of the customer's addresses, at the price right now.
  Future<FoodDealQuote> dealQuote(String id, {required String addressId, int tipPaise = 0}) async {
    final r = await _api.post('/food/deals/$id/quote', {'addressId': addressId, 'tipPaise': tipPaise});
    final deal = FoodDeal.parse(r['deal']);
    if (deal == null) throw ApiException('deal_gone', 'This deal has just gone. Deals come and go quickly.');
    return FoodDealQuote(deal: deal, bill: FoodBill.parse(r['bill']));
  }

  /// Buys a deal: an order waiting for payment, with the price fixed from now on.
  Future<FoodPlaced> buyDeal(String id, {required String addressId, required String idempotencyKey, int tipPaise = 0}) async =>
      FoodPlaced.parse(await _api.post('/food/deals/$id/order', {'addressId': addressId, 'tipPaise': tipPaise, 'idempotencyKey': idempotencyKey}));

  /// Active promotional, sponsor and affiliate banners for this area (up to 8).
  Future<List<FoodBanner>> banners(double lat, double lng) async =>
      asList((await _api.get('/food/banners', _at(lat, lng)))['items']).map(FoodBanner.parse).whereType<FoodBanner>().toList();

  /// Records first-party impressions for shown banners in one batched request.
  Future<void> bannerSeen(List<String> ids) async {
    if (ids.isEmpty) return;
    await _api.post('/food/banners/seen', {'ids': ids.take(8).toList()});
  }

  /// Logs a tap on a banner and returns its latest destination from the server.
  Future<FoodBannerAction> bannerClick(String id) async {
    final r = await _api.post('/food/banners/$id/click');
    return FoodBannerAction(
      actionType: asStr(r['actionType'], 20).toLowerCase(),
      actionTarget: asStr(r['actionTarget'], 500),
    );
  }

  /// Public live food reels feed, newest first.
  Future<FoodReelsPage> reels({String after = '', int limit = 10}) async {
    final r = await _api.get('/food/reels', {
      if (after.isNotEmpty) 'after': after,
      'limit': '$limit',
    });
    return FoodReelsPage(
      enabled: asBool(r['enabled']),
      items: asList(r['items']).map(FoodReel.parse).whereType<FoodReel>().toList(),
      next: asStr(r['next'], 40),
    );
  }

  /// The signed-in user's own reels across uploading/review/live/rejected.
  Future<FoodReelsPage> myReels({String after = '', int limit = 20}) async {
    final r = await _api.get('/food/reels/mine', {
      if (after.isNotEmpty) 'after': after,
      'limit': '$limit',
    });
    return FoodReelsPage(
      enabled: asBool(r['enabled']),
      items: asList(r['items']).map(FoodReel.parse).whereType<FoodReel>().toList(),
      next: asStr(r['next'], 40),
    );
  }

  /// Reserves an upload slot for a verified delivered-order MP4 reel (3–30 s, <= 40 MB).
  Future<FoodReelUpload> createReel({
    required String orderId,
    required int bytes,
    required int durationMs,
    String caption = '',
    String itemId = '',
  }) async {
    final r = await _api.post('/food/reels', {
      'orderId': orderId,
      'bytes': bytes,
      'durationMs': durationMs,
      'contentType': 'video/mp4',
      if (caption.isNotEmpty) 'caption': caption,
      if (itemId.isNotEmpty) 'itemId': itemId,
    });
    try {
      return FoodReelUpload.parse(r);
    } on FormatException {
      throw ApiException('unknown', "Couldn't prepare the video upload. Please try again.");
    }
  }

  Future<FoodReel> reelUploaded(String id) async {
    final reel = FoodReel.parse(await _api.post('/food/reels/$id/uploaded'));
    if (reel == null) throw ApiException('unknown', "Couldn't verify the uploaded video.");
    return reel;
  }

  Future<void> deleteReel(String id) => _api.delete('/food/reels/$id');

  /// The signed-in user's share link code and Commission Earned history.
  Future<FoodCommissionsSummary> commissions({String after = ''}) async =>
      FoodCommissionsSummary.parse(await _api.get('/food/me/commissions', after.isEmpty ? null : {'after': after}));

  static FoodOrder _order(Map<String, dynamic> r) {
    final o = FoodOrder.parse(r['order']);
    if (o == null) throw ApiException('unknown', "That didn't go through. Please try again.");
    return o;
  }
}

class FoodHome {
  const FoodHome({required this.served, this.area = '', this.ordersPaused = false, this.restaurants = const []});
  final bool served, ordersPaused;
  final String area;
  final List<FoodRestaurant> restaurants;

  static FoodHome parse(Map<String, dynamic> r) => FoodHome(
    served: asBool(r['served']),
    area: asStr(r['area'], 60),
    ordersPaused: asBool(r['ordersPaused']),
    restaurants: asList(r['restaurants']).map(FoodRestaurant.parse).whereType<FoodRestaurant>().toList(),
  );
}

class FoodGalleryPage {
  const FoodGalleryPage({required this.served, required this.dishes, required this.next, this.didYouMean = ''});
  final bool served;
  final List<FoodDish> dishes;
  final String next, didYouMean;
}

class FoodSuggestions {
  const FoodSuggestions({
    this.recent = const [],
    this.popular = const [],
    this.chips = const [],
    this.items = const [],
  });
  final List<String> recent, popular, chips;
  final List<FoodSuggestion> items;
}

class FoodMenu {
  const FoodMenu(this.restaurant, this.categories);
  final FoodRestaurant restaurant;
  final List<FoodCategory> categories;
}

class FoodPlaced {
  const FoodPlaced(this.order, this.checkout);
  final FoodOrder order;
  final FoodCheckout? checkout;

  static FoodPlaced parse(Map<String, dynamic> r) {
    final o = FoodOrder.parse(r['order']);
    if (o == null) throw ApiException('unknown', "That didn't go through. Please try again.");
    return FoodPlaced(o, FoodCheckout.parse(r['checkout']));
  }
}

class FoodBannerAction {
  const FoodBannerAction({required this.actionType, this.actionTarget = ''});
  final String actionType, actionTarget;
}
