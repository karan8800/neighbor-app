import 'dart:async';

import 'package:flutter/foundation.dart';

import '../core/api.dart';
import '../core/geo.dart';
import '../core/json.dart';
import '../core/models.dart' show Place;
import '../core/prefs.dart';
import '../core/store.dart';
import 'api.dart';
import 'models.dart';

typedef FoodLocator = Future<GpsFix> Function();
typedef FoodReverser = Future<Place?> Function(double lat, double lng);

/// Where the customer wants food delivered: a saved address, or just a point while browsing.
class DeliveryPoint {
  const DeliveryPoint({required this.lat, required this.lng, required this.title, this.line = '', this.addressId});
  final double lat, lng;
  final String title, line;

  /// Set when this is a saved address; an order can only go to a saved address.
  final String? addressId;

  static DeliveryPoint of(FoodAddress a) => DeliveryPoint(lat: a.lat, lng: a.lng, title: a.title, line: a.line, addressId: a.id);
}

/// What the food screens share: the delivery point, saved addresses and the order in progress.
///
/// The order is fetched again when the server says it changed (realtime) and every [_pollEvery] as a
/// fallback, only while an order is running.
class FoodSession extends ChangeNotifier {
  FoodSession({FoodApi? api, AppStore? store, Prefs? prefs, FoodLocator? locate, FoodReverser? reverse})
    : _api = api ?? FoodApi.instance,
      _store = store,
      _prefs = prefs,
      _locate = locate,
      _reverse = reverse;
  static final FoodSession instance = FoodSession(
    store: AppStore.instance,
    prefs: Prefs.instance,
    locate: currentLocation,
    reverse: Geo.reverse,
  );

  static const _pollEvery = Duration(seconds: 12);
  static const _addressKey = 'food:address';

  final FoodApi _api;
  final AppStore? _store;
  final Prefs? _prefs;
  final FoodLocator? _locate;
  final FoodReverser? _reverse;

  DeliveryPoint? point;
  bool locating = false;
  bool get usingFallback => _usingFallback;
  List<FoodAddress> addresses = const [];
  bool addressesLoaded = false;

  /// The order that is running now (waiting for payment counts), if any.
  FoodOrder? active;

  /// The most recent order that has ended, for "Reorder".
  FoodOrder? last;
  bool ordersLoaded = false;

  /// The rider's latest position from the live channel, newer than the one inside [active].
  double? riderLat, riderLng;

  StreamSubscription<Map<String, dynamic>>? _events;
  Timer? _poll;
  bool _fetching = false, _again = false, _manualChoice = false, _usingFallback = false;
  int _generation = 0, _locationEpoch = 0;

  /// Starts with the food screens and stops with them (logout, or the switch going off).
  /// Always tries the phone's current GPS first so an old saved city/address never shows on login/open.
  void start() {
    _generation++;
    _locationEpoch++;
    _manualChoice = false;
    _usingFallback = false;
    _events ??= _store?.foodEvents.listen(_onEvent);
    if (_locate != null) {
      point = null;
      unawaited(locateCurrent());
    } else if (point == null) {
      _applyFallback(notify: false);
    }
    unawaited(loadAddresses());
    unawaited(refreshOrders());
  }

  /// Reads the phone's current GPS position and updates [point] unless the user chose a location meanwhile.
  /// If GPS fails (denied, off, timed out), falls back to a saved address or profile location.
  Future<void> locateCurrent() async {
    final locator = _locate;
    if (locator == null) return;
    final gen = _generation, epoch = ++_locationEpoch;
    _manualChoice = false;
    locating = true;
    notifyListeners();
    try {
      final fix = await locator();
      if (gen != _generation || epoch != _locationEpoch || _manualChoice) return;
      if (!validGeoPoint(fix.lat, fix.lng)) throw GpsException('Could not read your location.');
      point = DeliveryPoint(lat: fix.lat, lng: fix.lng, title: 'Current location');
      locating = false;
      _usingFallback = false;
      notifyListeners();
      final reverser = _reverse;
      if (reverser == null) return;
      try {
        final place = await reverser(fix.lat, fix.lng);
        if (gen != _generation || epoch != _locationEpoch || _manualChoice) return;
        if (place != null && place.name.isNotEmpty) {
          point = DeliveryPoint(lat: fix.lat, lng: fix.lng, title: place.name);
          notifyListeners();
        }
      } on Object {
        // Keep the GPS coordinates with the neutral title when reverse geocoding is unavailable.
      }
    } on Object {
      if (gen != _generation || epoch != _locationEpoch || _manualChoice) return;
      locating = false;
      if (point == null || _usingFallback) _applyFallback(notify: false);
      notifyListeners();
    }
  }

  void _applyFallback({bool notify = true}) {
    final me = _store?.me;
    final nearby = me?.nearby;
    if (nearby != null &&
        nearby.source == 'gps' &&
        nearby.usableAt(DateTime.now())) {
      point = DeliveryPoint(
        lat: nearby.lat!,
        lng: nearby.lng!,
        title: nearby.area.isEmpty ? 'Current location' : nearby.area,
      );
      _usingFallback = true;
    } else if (addresses.isNotEmpty) {
      final saved = _prefs?.get(_addressKey);
      final current = point?.addressId ?? (saved is String ? saved : null);
      final keep = addresses.where((a) => a.id == current).firstOrNull ?? addresses.first;
      point = DeliveryPoint.of(keep);
      _usingFallback = true;
    } else if (me != null && me.lat != null && me.lng != null) {
      point = DeliveryPoint(lat: me.lat!, lng: me.lng!, title: me.area.isEmpty ? 'Your location' : me.area);
      _usingFallback = true;
    }
    if (notify) notifyListeners();
  }

  void stop() {
    _generation++;
    _locationEpoch++;
    locating = false;
    _manualChoice = false;
    _usingFallback = false;
    unawaited(_events?.cancel());
    _events = null;
    _poll?.cancel();
    _poll = null;
    point = null;
    addresses = const [];
    addressesLoaded = ordersLoaded = false;
    active = last = null;
    riderLat = riderLng = null;
  }

  // ---------------------------------------------------------------- addresses

  Future<void> loadAddresses() async {
    final gen = _generation;
    try {
      final list = await _api.addresses();
      if (gen != _generation) return;
      addresses = list;
      addressesLoaded = true;
      if (!locating) {
        if (point?.addressId != null) {
          final keep = list.where((a) => a.id == point!.addressId).firstOrNull;
          point = keep != null ? DeliveryPoint.of(keep) : (list.isEmpty ? null : DeliveryPoint.of(list.first));
        } else if (!_manualChoice && (point == null || _usingFallback)) {
          _applyFallback(notify: false);
        }
      }
      notifyListeners();
    } on ApiException {
      // browsing still works with the point we have; the address sheet loads the list again
    }
  }

  void useAddress(FoodAddress a) {
    _locationEpoch++;
    _manualChoice = true;
    _usingFallback = false;
    locating = false;
    point = DeliveryPoint.of(a);
    _prefs?.set(_addressKey, a.id);
    notifyListeners();
  }

  /// Browse around a point that is not a saved address (current location).
  void usePoint(double lat, double lng, String title) {
    _locationEpoch++;
    _manualChoice = true;
    _usingFallback = false;
    locating = false;
    point = DeliveryPoint(lat: lat, lng: lng, title: title);
    _prefs?.set(_addressKey, null);
    notifyListeners();
  }

  void addressAdded(FoodAddress a) {
    addresses = [a, ...addresses.where((x) => x.id != a.id)];
    useAddress(a);
  }

  Future<void> removeAddress(String id) async {
    await _api.removeAddress(id);
    addresses = addresses.where((a) => a.id != id).toList();
    if (point?.addressId == id) {
      if (addresses.isNotEmpty) {
        point = DeliveryPoint.of(addresses.first);
        _prefs?.set(_addressKey, point?.addressId);
      } else {
        point = null;
        _manualChoice = false;
        _usingFallback = false;
        _prefs?.set(_addressKey, null);
        if (_locate != null) unawaited(locateCurrent());
      }
    }
    notifyListeners();
  }

  // ---------------------------------------------------------------- the order in progress

  /// Finds the running order (and the last finished one) from the first page of the customer's orders.
  Future<void> refreshOrders() async {
    final gen = _generation;
    try {
      final (list, _) = await _api.orders();
      if (gen != _generation) return;
      final now = DateTime.now();
      final running = list.where((o) => o.isLive || (o.awaitingPayment && (o.payBy == null || o.payBy!.isAfter(now)))).firstOrNull;
      last = list.where((o) => o.isFinal && o.status != 'expired').firstOrNull;
      ordersLoaded = true;
      if (running == null) {
        _setActive(null);
      } else {
        _setActive(running);
        unawaited(refreshActive()); // the list has no rider, code or refund amounts
      }
    } on ApiException {
      if (gen == _generation) notifyListeners();
    }
  }

  /// Follow this order (just placed or just paid).
  void follow(FoodOrder o) {
    if (o.isFinal) {
      if (active?.id == o.id) _setActive(null);
      if (o.status != 'expired') last = o;
      notifyListeners();
    } else {
      _setActive(o);
    }
  }

  Future<void> refreshActive() async {
    final id = active?.id;
    if (id == null) return;
    if (_fetching) {
      _again = true;
      return;
    }
    _fetching = true;
    final gen = _generation;
    try {
      final got = await _api.order(id);
      if (gen != _generation || active?.id != id) return;
      follow(got.order);
    } on ApiException {
      // keep what is on screen; the next poll or event tries again
    } finally {
      _fetching = false;
      if (_again) {
        _again = false;
        unawaited(refreshActive());
      }
    }
  }

  void _setActive(FoodOrder? o) {
    final changedOrder = active?.id != o?.id;
    active = o;
    if (changedOrder || o?.rider == null) riderLat = riderLng = null;
    _poll?.cancel();
    _poll = o == null ? null : Timer.periodic(_pollEvery, (_) => unawaited(refreshActive()));
    notifyListeners();
  }

  void _onEvent(Map<String, dynamic> ev) {
    final id = asStr(ev['food'], 60);
    if (ev['type'] == 'food_loc') {
      final loc = asList(ev['loc']);
      final lat = loc.length == 2 ? asLat(loc[0]) : null, lng = loc.length == 2 ? asLng(loc[1]) : null;
      if (id == active?.id && lat != null && lng != null) {
        riderLat = lat;
        riderLng = lng;
        notifyListeners();
      }
      return;
    }
    if (id == active?.id) {
      unawaited(refreshActive());
    } else {
      unawaited(refreshOrders()); // an order this phone did not know about (placed on another device)
    }
  }

  @override
  void dispose() {
    stop();
    super.dispose();
  }
}

/// The food app's tabs. Profile is not a tab: it opens from the round button at the top of Home.
enum FoodTab { home, reels, deals, waiting }

/// Which tab is showing; screens set it to send the customer somewhere ("Track order").
final ValueNotifier<FoodTab> foodTab = ValueNotifier(FoodTab.home);
