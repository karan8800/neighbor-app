import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/geo.dart';
import '../../core/json.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../bazaar/bazaar_api.dart';
import '../bazaar/cart_screen.dart';
import '../bazaar/order_models.dart';
import '../maps/place_picker.dart';
import '../maps/place_search.dart';
import 'store_cart.dart';
import 'store_home.dart';
import 'store_logic.dart';
import 'store_models.dart';
import 'store_order_screen.dart';

/// Opens the store cart / checkout.
Future<void> openStoreCheckout(BuildContext context, {required StoreInfo store, int? fee, StoreCart? cart, BazaarClient? client}) =>
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => StoreCheckoutScreen(store: store, fee: fee, cart: cart, client: client)));

/// The store cart and checkout: lines with steppers, the server's live quote (POST /store/quote) with
/// stock problems and "Fix cart", the delivery address and point, cash or UPI to NeighborDoor, a note
/// for the captain, the bill and "Place order". The server picks the shops and re-checks everything.
class StoreCheckoutScreen extends StatefulWidget {
  const StoreCheckoutScreen({super.key, required this.store, this.fee, this.cart, this.client, this.appStore, this.debounce = const Duration(milliseconds: 350)});
  final StoreInfo store;

  /// The delivery fee GET /store gave, shown until the quote answers.
  final int? fee;
  final StoreCart? cart;
  final BazaarClient? client;

  /// Where the default delivery point comes from; the app's store by default.
  final AppStore? appStore;
  final Duration debounce;
  @override
  State<StoreCheckoutScreen> createState() => _StoreCheckoutScreenState();
}

class _StoreCheckoutScreenState extends State<StoreCheckoutScreen> {
  StoreCart get _cart => widget.cart ?? StoreCart.instance;
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  AppStore get _app => widget.appStore ?? AppStore.instance;

  final _address = TextEditingController(), _landmark = TextEditingController(), _note = TextEditingController();
  String _payment = 'cash';
  double? _lat, _lng;
  String _area = '', _gpsStatus = '';
  int _gpsSeq = 0;

  StoreQuote? _quote;
  String _quoteError = '';
  bool _quoting = false, _syncing = false;
  int _seq = 0;
  Timer? _debounce;

  @override
  void initState() {
    super.initState();
    final me = _app.me;
    if (me.hasLocation) {
      _lat = me.lat;
      _lng = me.lng;
      _area = me.area.isEmpty ? 'Your area' : '${me.area} (your area)';
    }
    _cart.addListener(_cartChanged);
    _quoting = _cart.isNotEmpty;
    _debounce = Timer(Duration.zero, () => unawaited(_requote()));
  }

  @override
  void dispose() {
    _cart.removeListener(_cartChanged);
    _debounce?.cancel();
    _address.dispose();
    _landmark.dispose();
    _note.dispose();
    super.dispose();
  }

  void _cartChanged() {
    if (!mounted) return;
    setState(() {});
    if (!_syncing) _requoteSoon();
  }

  StoreCheckout get _checkout => StoreCheckout(payment: _payment, address: _address.text, landmark: _landmark.text, note: _note.text, lat: _lat, lng: _lng);

  /// Quotes after a short pause, so a run of + taps sends one request.
  void _requoteSoon() {
    _debounce?.cancel();
    setState(() => _quoting = _cart.isNotEmpty);
    _debounce = Timer(widget.debounce, () => unawaited(_requote()));
  }

  /// POST /store/quote for the cart as it is now; a late answer is ignored.
  Future<void> _requote() async {
    _debounce?.cancel();
    final my = ++_seq;
    if (_cart.isEmpty) {
      setState(() {
        _quote = null;
        _quoting = false;
        _quoteError = '';
      });
      return;
    }
    setState(() {
      _quoting = true;
      _quoteError = '';
    });
    try {
      final q = await _client.storeQuote(storeCartBody(_cart.data, _checkout));
      if (!mounted || my != _seq) return;
      _syncing = true;
      try {
        _cart.sync(q.fixes);
      } finally {
        _syncing = false;
      }
      setState(() {
        _quote = q;
        _quoting = false;
      });
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() {
        _quote = null;
        _quoting = false;
        _quoteError = e.message;
      });
    }
  }

  /// "Fix cart": drops what can't be bought and trims to what's left, then quotes again.
  void _fix() {
    final q = _quote;
    if (q == null) return;
    _cart.sync(q.fixes, fix: true);
  }

  void _setPlace(double lat, double lng, String area) {
    _gpsSeq++;
    setState(() {
      _lat = lat;
      _lng = lng;
      _area = area.length > 80 ? area.substring(0, 80) : area;
    });
    _requoteSoon(); // the fee and "too far" depend on the delivery point
  }

  Future<void> _gps() async {
    final my = ++_gpsSeq;
    setState(() => _gpsStatus = 'Finding you…');
    try {
      final g = await currentLocation();
      if (!mounted || my != _gpsSeq) return;
      final place = await Geo.reverse(g.lat, g.lng);
      if (!mounted || my != _gpsSeq) return;
      _setPlace(g.lat, g.lng, place?.areaLabel ?? 'Current location');
      if (_address.text.trim().isEmpty && (place?.full ?? '').isNotEmpty) _address.text = place!.full;
    } on GpsException catch (e) {
      if (mounted) showToast(context, e.message);
    } on ApiException catch (e) {
      if (mounted) showToast(context, e.message);
    } finally {
      if (mounted) setState(() => _gpsStatus = '');
    }
  }

  Future<void> _map() async {
    final r = await pickPlace(context, title: 'Where should it be delivered?', startLat: _lat, startLng: _lng, maxKm: 10);
    if (r == null || !mounted) return;
    final label = r.name.isNotEmpty ? r.name : (r.full.isNotEmpty ? r.full.split(', ').take(2).join(', ') : 'Pinned on map');
    _setPlace(r.lat, r.lng, label);
    if (_address.text.trim().isEmpty && r.full.isNotEmpty) _address.text = r.full;
  }

  String? _check() {
    if (_cart.isEmpty) return 'Your cart is empty.';
    if (_address.text.trim().runes.length < 5) return 'Add your delivery address.';
    if (_lat == null || _lng == null) return 'Set your delivery location.';
    return null;
  }

  Future<void> _place() async {
    final problem = _check();
    if (problem != null) {
      showToast(context, problem);
      return;
    }
    if (!_app.canWrite) {
      showToast(context, 'Your account is paused. You can browse, but not order.');
      return;
    }
    final q = _quote;
    try {
      final o = await _client.placeStoreOrder(storePlaceBody(_cart.data, _checkout, quoteOk: q?.ok == true, subtotal: q?.subtotal));
      if (!mounted) return;
      _cart.clear();
      showToast(context, 'Order placed! Shops near you are packing it.');
      await Navigator.of(context).pushReplacement(MaterialPageRoute<void>(builder: (_) => StoreOrderScreen(id: o.id, order: o, client: widget.client)));
    } on ApiException catch (e) {
      if (!mounted || e.isAuthLost) return;
      showToast(context, e.message);
      if (e.code == 'cart_changed' || e.code == 'too_far') unawaited(_requote());
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final cart = _cart;
    final q = _quote;
    final n = cart.count;
    final sub = q?.subtotal ?? cart.total;
    final fee = q?.deliveryFee ?? widget.fee;
    final total = q?.total ?? sub + (fee ?? 0);
    final problems = q == null ? 0 : cart.lines.where((l) => (q.lineOf(l.item)?.problem ?? '').isNotEmpty).length;
    return Scaffold(
      appBar: AppBar(
        title: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
          const Text('Your cart'),
          Text(
            ['NeighborDoor delivery', if (widget.store.place.isNotEmpty) widget.store.place].join(' · '),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(color: c.muted, fontSize: 12.5, fontWeight: FontWeight.w500),
          ),
        ]),
      ),
      body: cart.isEmpty
          ? ListView(children: [
              EmptyState(
                icon: Icons.shopping_bag_outlined,
                title: 'Your cart is empty',
                body: 'Add something from the store.',
                actions: [FilledButton(onPressed: () => Navigator.of(context).maybePop(), child: const Text('Back to the store'))],
              ),
            ])
          : ListView(
              padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
              children: [
                for (final l in cart.lines) ...[
                  _StoreLineRow(line: l, problem: quoteProblemLabel(q?.lineOf(l.item)?.problem ?? ''), onChange: (d) => storeCartStep(context, cart, widget.store.code, StoreCartItem.ofLine(l), d), onRemove: () => cart.set(widget.store.code, StoreCartItem.ofLine(l), 0)),
                  gap8,
                ],
                if (problems > 0) ...[
                  OutlinedButton(onPressed: _fix, child: const Text("Fix cart · remove what's not available", textAlign: TextAlign.center)),
                  gap8,
                ],
                gap8,
                const FieldLabel('Delivery address'),
                gap8,
                TextField(
                  controller: _address,
                  maxLength: 200,
                  minLines: 1,
                  maxLines: 3,
                  textCapitalization: TextCapitalization.sentences,
                  decoration: const InputDecoration(labelText: 'Address', hintText: 'House no, building, street', counterText: ''),
                ),
                gap12,
                TextField(
                  controller: _landmark,
                  maxLength: 80,
                  textCapitalization: TextCapitalization.sentences,
                  decoration: const InputDecoration(labelText: 'Landmark (optional)', hintText: 'Near the temple, opposite the park', counterText: ''),
                ),
                gap12,
                const FieldLabel('Delivery location'),
                gap8,
                AsyncButton(label: 'Use my current location', icon: Icons.my_location_rounded, outlined: true, onPressed: _gps),
                gap8,
                PlaceSearchField(
                  label: 'Or search a place or landmark',
                  hint: 'Sector, society or landmark',
                  showRecent: false,
                  nearLat: _lat,
                  nearLng: _lng,
                  onPick: (p) {
                    _setPlace(p.lat, p.lng, p.areaLabel);
                    if (_address.text.trim().isEmpty && p.full.isNotEmpty) _address.text = p.full;
                  },
                  actions: [PlaceAction('Choose on map', Icons.map_outlined, () => unawaited(_map()), sub: 'Drop a pin at your gate')],
                ),
                if (_gpsStatus.isNotEmpty) ...[gap8, Text(_gpsStatus, style: TextStyle(color: c.muted))],
                if (_lat != null && _lng != null) ...[
                  gap8,
                  Banner2(color: c.accent, icon: Icons.place_rounded, child: Text(_area.isEmpty ? 'Location set' : _area, style: const TextStyle(fontWeight: FontWeight.w800))),
                ],
                gap16,
                const FieldLabel('How will you pay'),
                gap8,
                Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Expanded(child: _PayOption(emoji: '💵', title: 'Cash', sub: 'Pay the captain', selected: _payment == 'cash', onTap: () => setState(() => _payment = 'cash'))),
                  gap8,
                  Expanded(child: _PayOption(emoji: '📲', title: 'UPI', sub: "To NeighborDoor's UPI ID", selected: _payment == 'upi', onTap: () => setState(() => _payment = 'upi'))),
                ]),
                gap16,
                const FieldLabel('Note for the captain (optional)'),
                gap8,
                TextField(
                  controller: _note,
                  maxLength: 200,
                  minLines: 1,
                  maxLines: 3,
                  textCapitalization: TextCapitalization.sentences,
                  decoration: const InputDecoration(hintText: 'Call when you arrive', counterText: ''),
                ),
                gap16,
                BillCard(rows: [('Items', sub), if (fee != null) ('Delivery fee', fee)], total: total),
                if (_quoteError.isNotEmpty) ...[
                  gap8,
                  Banner2(
                    color: c.danger,
                    icon: Icons.info_outline_rounded,
                    child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                      Text(_quoteError),
                      gap8,
                      OutlinedButton(onPressed: _requote, child: const Text('Try again')),
                    ]),
                  ),
                ],
                if (_quoting) ...[gap8, Text('Checking prices and stock…', style: TextStyle(color: c.muted))],
                gap16,
                AsyncButton(
                  label: n > 0 ? 'Place order · ${inr(total)}' : 'Place order',
                  icon: Icons.check_rounded,
                  onPressed: n == 0 || _quoting || q == null || !q.ok ? null : _place,
                ),
              ],
            ),
    );
  }
}

/// One store cart line: photo, name, unit · price, a stock problem, Remove, − qty + and the line total.
class _StoreLineRow extends StatelessWidget {
  const _StoreLineRow({required this.line, required this.problem, required this.onChange, required this.onRemove});
  final StoreCartLine line;
  final String problem;
  final ValueChanged<int> onChange;
  final VoidCallback onRemove;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final l = line;
    final photo = okFileId(l.photo);
    return Card(
      margin: EdgeInsets.zero,
      shape: problem.isEmpty ? null : RoundedRectangleBorder(borderRadius: BorderRadius.circular(12), side: BorderSide(color: c.danger.withValues(alpha: .5))),
      child: Padding(
        padding: const EdgeInsets.all(10),
        child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          if (photo)
            AuthImage(l.photo, width: 52, height: 52, radius: 10)
          else
            Container(width: 52, height: 52, alignment: Alignment.center, decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(10)), child: const Text('🛍️', style: TextStyle(fontSize: 22))),
          gap12,
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(l.name, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700)),
              Text([if (l.unit.isNotEmpty) l.unit, inr(l.price)].join(' · '), maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 12.5)),
              if (problem.isNotEmpty) Text(problem, style: TextStyle(color: c.danger, fontWeight: FontWeight.w800, fontSize: 12.5)),
              const SizedBox(height: 6),
              Row(children: [
                StoreQtyStepper(qty: l.qty, name: l.name, onChange: onChange),
                const Spacer(),
                Text(inr(l.lineTotal), style: const TextStyle(fontWeight: FontWeight.w900, fontFeatures: [FontFeature.tabularFigures()])),
              ]),
              Align(
                alignment: Alignment.centerLeft,
                child: TextButton(
                  style: TextButton.styleFrom(padding: EdgeInsets.zero, minimumSize: const Size(48, 32), foregroundColor: c.muted),
                  onPressed: onRemove,
                  child: const Text('Remove'),
                ),
              ),
            ]),
          ),
        ]),
      ),
    );
  }
}

/// A payment choice card ("💵 Cash · Pay the captain").
class _PayOption extends StatelessWidget {
  const _PayOption({required this.emoji, required this.title, required this.sub, required this.selected, required this.onTap});
  final String emoji, title, sub;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Semantics(
      selected: selected,
      button: true,
      child: Material(
        color: selected ? c.accent.withValues(alpha: .12) : c.surface,
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12), side: BorderSide(color: selected ? c.accent : c.line, width: selected ? 2 : 1)),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: onTap,
          child: Padding(
            padding: const EdgeInsets.all(10),
            child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(emoji, style: const TextStyle(fontSize: 18)),
              gap8,
              Expanded(
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text(title, style: const TextStyle(fontWeight: FontWeight.w800)),
                  Text(sub, style: TextStyle(color: c.muted, fontSize: 12)),
                ]),
              ),
              if (selected) Icon(Icons.check_circle_rounded, color: c.accent, size: 18),
            ]),
          ),
        ),
      ),
    );
  }
}
