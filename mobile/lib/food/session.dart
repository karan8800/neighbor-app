import 'dart:async';

import 'package:flutter/foundation.dart';

import '../core/api.dart';
import '../core/json.dart';
import '../core/prefs.dart';
import '../core/store.dart';
import 'api.dart';
import 'models.dart';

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
  FoodSession({FoodApi? api, AppStore? store, Prefs? prefs}) : _api = api ?? FoodApi.instance, _store = store, _prefs = prefs;
  static final FoodSession instance = FoodSession(store: AppStore.instance, prefs: Prefs.instance);

  static const _pollEvery = Duration(seconds: 12);
  static const _addressKey = 'food:address';

  final FoodApi _api;
  final AppStore? _store;
  final Prefs? _prefs;

  DeliveryPoint? point;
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
  bool _fetching = false, _again = false;
  int _generation = 0;

  /// Starts with the food screens and stops with them (logout, or the switch going off).
  void start() {
    _generation++;
    _events ??= _store?.foodEvents.listen(_onEvent);
    final me = _store?.me;
    if (point == null && me != null && me.lat != null && me.lng != null) {
      point = DeliveryPoint(lat: me.lat!, lng: me.lng!, title: me.area.isEmpty ? 'Your location' : me.area);
    }
    unawaited(loadAddresses());
    unawaited(refreshOrders());
  }

  void stop() {
    _generation++;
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
      final saved = _prefs?.get(_addressKey);
      final current = point?.addressId ?? (saved is String ? saved : null);
      final keep = list.where((a) => a.id == current).firstOrNull;
      if (keep != null) {
        point = DeliveryPoint.of(keep);
      } else if (point?.addressId != null) {
        point = list.isEmpty ? null : DeliveryPoint.of(list.first); // the chosen address was removed
      } else if (point == null && list.isNotEmpty) {
        point = DeliveryPoint.of(list.first);
      }
      notifyListeners();
    } on ApiException {
      // browsing still works with the point we have; the address sheet loads the list again
    }
  }

  void useAddress(FoodAddress a) {
    point = DeliveryPoint.of(a);
    _prefs?.set(_addressKey, a.id);
    notifyListeners();
  }

  /// Browse around a point that is not a saved address (current location).
  void usePoint(double lat, double lng, String title) {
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
      point = addresses.isEmpty ? null : DeliveryPoint.of(addresses.first);
      _prefs?.set(_addressKey, point?.addressId);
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
