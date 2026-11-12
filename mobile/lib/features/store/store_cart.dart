import 'package:flutter/foundation.dart';

import '../../core/prefs.dart';
import 'store_logic.dart';

/// What happened when an item's quantity was set.
enum StoreCartChange {
  /// Done as asked.
  done,

  /// Already [storeMaxLines] different items; nothing added.
  full,

  /// Asked for more than the store has (or the per-item limit); set to the most allowed.
  capped,
}

/// The NeighborDoor store cart, kept on the phone apart from the shop cart (Prefs key 'storeCart').
/// One store per cart; [storeCartNormalize] cleans what is read back.
class StoreCart extends ChangeNotifier {
  StoreCart({Prefs? prefs, String key = prefsKey}) : _prefs = prefs ?? Prefs.instance, _key = key {
    _data = storeCartNormalize(_prefs.get(_key));
  }

  static const prefsKey = 'storeCart';
  static final StoreCart instance = StoreCart();

  final Prefs _prefs;
  final String _key;
  late StoreCartData _data;

  StoreCartData get data => _data;
  String get store => _data.store;
  List<StoreCartLine> get lines => _data.items;
  bool get isEmpty => _data.isEmpty;
  bool get isNotEmpty => _data.isNotEmpty;
  int get count => _data.count;
  int get total => _data.total;
  int qtyOf(String id) => _data.qtyOf(id);

  /// Sets [it]'s quantity in the cart of [store] (0 removes it).
  StoreCartChange set(String store, StoreCartItem it, int qty) {
    final r = storeCartSet(_data, store, it, qty);
    if (r.full) return StoreCartChange.full;
    _replace(r.cart);
    return r.capped ? StoreCartChange.capped : StoreCartChange.done;
  }

  /// One more / one less of a line already in the cart.
  StoreCartChange change(String store, StoreCartItem it, int delta) => set(store, it, qtyOf(it.id) + delta);

  /// Follows the server's quote (names, prices; with [fix] drops and trims what can't be bought).
  void sync(List<StoreQuoteFix> quote, {bool fix = false}) => _replace(storeSyncCart(_data, quote, fix: fix));

  /// Clears the cart when the customer is near a different store now. True when something was cleared.
  bool keepOnly(String store) {
    if (_data.isEmpty || _data.store == store) return false;
    _replace(StoreCartData.empty);
    return true;
  }

  void clear() => _replace(StoreCartData.empty);

  void _replace(StoreCartData next) {
    if (next == _data) return;
    _data = next;
    _prefs.set(_key, next.isEmpty ? null : next.toJson());
    notifyListeners();
  }
}
