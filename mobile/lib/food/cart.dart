import 'dart:math';

import 'package:flutter/foundation.dart';

import '../core/json.dart';
import '../core/prefs.dart';
import 'models.dart';

/// The cart: dishes of one restaurant, kept on the phone. It holds what the customer chose, never a price
/// to charge: the bill always comes from the server's quote.
class FoodCart extends ChangeNotifier {
  FoodCart({Prefs? prefs}) : _prefs = prefs;
  static final FoodCart instance = FoodCart(prefs: Prefs.instance);

  static const maxQty = 50, maxDishes = 50, maxTipPaise = 100000;
  static const _key = 'food:cart';

  final Prefs? _prefs;
  final Map<String, FoodDish> _dishes = {};
  final Map<String, int> _qty = {};
  String restaurantId = '', restaurantName = '';
  String sourceReelId = '', shareRef = '', shareKind = '';
  String _pendingShareRef = '', _pendingShareKind = '', _pendingShareDishId = '', _pendingShareRestId = '';
  String _note = '';
  int _tip = 0;
  String? _attemptKey;

  bool get isEmpty => _qty.isEmpty;
  int get count => _qty.values.fold(0, (a, b) => a + b);
  List<FoodDish> get dishes => _dishes.values.toList(growable: false);
  Map<String, int> get quantities => Map.unmodifiable(_qty);
  int qtyOf(String dishId) => _qty[dishId] ?? 0;
  String get note => _note;
  int get tipPaise => _tip;

  /// The dishes' menu prices added up, for the cart bar only ("2 items · ₹288").
  int get itemTotalPaise => _dishes.values.fold(0, (a, d) => a + d.pricePaise * qtyOf(d.id));

  /// Adding this dish would mix two restaurants: the app asks "Replace cart?" first.
  bool needsReplace(FoodDish d) => !isEmpty && d.restaurantId != restaurantId;

  /// Sets how many of a dish are in the cart (0 removes it). Returns false when the dish belongs to
  /// another restaurant or the cart is full; the cart is then unchanged.
  bool setQty(FoodDish d, int qty) {
    if (d.restaurantId.isEmpty || needsReplace(d)) return false;
    final q = qty.clamp(0, maxQty);
    if (q == 0) {
      _qty.remove(d.id);
      _dishes.remove(d.id);
      if (_qty.isEmpty) _reset();
    } else {
      if (!_qty.containsKey(d.id) && _qty.length >= maxDishes) return false;
      restaurantId = d.restaurantId;
      restaurantName = d.restaurantName;
      _dishes[d.id] = d;
      _qty[d.id] = q;
      _applyPendingShare(d);
    }
    _changed();
    return true;
  }

  bool add(FoodDish d) => setQty(d, qtyOf(d.id) + 1);

  /// Empties the cart and starts it again with this dish ("Yes, replace cart").
  void replaceWith(FoodDish d) {
    _reset();
    setQty(d, 1);
  }

  /// Stores reel or share attribution for the current restaurant's order.
  void setAttribution({String reelId = '', String ref = '', String kind = ''}) {
    sourceReelId = reelId.trim();
    shareRef = ref.trim();
    shareKind = kind.trim();
    _changed(newAttempt: false);
  }

  /// Remembers a shared dish or restaurant referral link until the user adds a matching item.
  void rememberShare({required String ref, required String kind, String dishId = '', String restaurantId = ''}) {
    if (ref.trim().isEmpty || (kind != 'dish' && kind != 'restaurant')) return;
    _pendingShareRef = ref.trim();
    _pendingShareKind = kind;
    _pendingShareDishId = dishId.trim();
    _pendingShareRestId = restaurantId.trim();
  }

  void _applyPendingShare(FoodDish d) {
    if (_pendingShareRef.isEmpty) return;
    final matches = (_pendingShareKind == 'dish' && d.id == _pendingShareDishId) ||
        (_pendingShareKind == 'restaurant' && d.restaurantId == _pendingShareRestId);
    if (!matches) return;
    sourceReelId = '';
    shareRef = _pendingShareRef;
    shareKind = _pendingShareKind;
    _pendingShareRef = _pendingShareKind = _pendingShareDishId = _pendingShareRestId = '';
  }

  set note(String v) {
    _note = v.length > 200 ? v.substring(0, 200) : v;
    _changed(newAttempt: false);
  }

  set tipPaise(int v) {
    _tip = v.clamp(0, maxTipPaise);
    _changed();
  }

  void clear() {
    _reset();
    _changed();
  }

  /// Drops dishes the server says no longer exist or cannot be ordered.
  void remove(String dishId) {
    final d = _dishes[dishId];
    if (d != null) setQty(d, 0);
  }

  void _reset() {
    _dishes.clear();
    _qty.clear();
    restaurantId = restaurantName = sourceReelId = shareRef = shareKind = _note = '';
    _tip = 0;
  }

  /// One key per checkout attempt: tapping "Proceed to pay" twice, or again after a lost answer, returns the
  /// same order instead of making a second one. Any change to the cart starts a new attempt.
  String attemptKey() => _attemptKey ??= newAttemptKey();

  /// The order made with the present key has ended (409 `order_closed`): the next tap starts again.
  void forgetAttempt() {
    _attemptKey = null;
    _save();
  }

  static String newAttemptKey([Random? random]) {
    const chars = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789';
    final r = random ?? Random.secure();
    return List.generate(32, (_) => chars[r.nextInt(chars.length)]).join();
  }

  void _changed({bool newAttempt = true}) {
    if (newAttempt) _attemptKey = null;
    _save();
    notifyListeners();
  }

  void _save() => _prefs?.set(_key, isEmpty ? null : toJson());

  Map<String, Object?> toJson() => {
    'restaurantId': restaurantId,
    'restaurantName': restaurantName,
    if (sourceReelId.isNotEmpty) 'sourceReelId': sourceReelId,
    if (shareRef.isNotEmpty) 'shareRef': shareRef,
    if (shareKind.isNotEmpty) 'shareKind': shareKind,
    'note': _note,
    'tip': _tip,
    'key': _attemptKey,
    'lines': [
      for (final d in _dishes.values) {'dish': d.toJson(), 'qty': qtyOf(d.id)},
    ],
  };

  /// Reads a saved cart. Anything that does not look right is dropped: a damaged file gives an empty cart.
  void restore([Object? saved]) {
    final d = asMap(saved ?? _prefs?.get(_key));
    _reset();
    _attemptKey = null;
    final rid = asId(d['restaurantId']);
    if (rid != null) {
      for (final l in asList(d['lines']).take(maxDishes)) {
        final m = asMap(l);
        final dish = FoodDish.parse(m['dish']);
        final q = asInt(m['qty'], 0, 0, maxQty);
        if (dish == null || q == 0 || dish.restaurantId != rid) continue;
        _dishes[dish.id] = dish;
        _qty[dish.id] = q;
      }
      if (_qty.isNotEmpty) {
        restaurantId = rid;
        restaurantName = asStr(d['restaurantName'], 80);
        sourceReelId = asId(d['sourceReelId']) ?? '';
        shareRef = asStr(d['shareRef'], 32);
        shareKind = asStr(d['shareKind'], 20);
        _note = asStr(d['note'], 200);
        _tip = asInt(d['tip'], 0, 0, maxTipPaise);
        final k = d['key'];
        if (k is String && RegExp(r'^[A-Za-z0-9_-]{8,64}$').hasMatch(k)) _attemptKey = k;
      }
    }
    notifyListeners();
  }
}
