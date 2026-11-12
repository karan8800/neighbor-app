import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/geo.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../maps/place_picker.dart';
import '../maps/place_search.dart';
import 'bazaar_api.dart';
import 'cart.dart';
import 'order_models.dart';
import 'order_screen.dart';

/// Opens the cart / checkout page.
Future<void> openCart(BuildContext context, {Cart? cart, BazaarClient? client}) =>
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => CartScreen(cart: cart, client: client)));

/// The cart and checkout in one page: lines with steppers, the server's live quote (prices,
/// availability, delivery fee), delivery or pickup, cash or UPI, the delivery address and point,
/// a note, the bill and "Place order". The server re-checks everything when the order is placed;
/// its errors are shown as they are (shop_closed, own_shop, too_far; cart_changed re-quotes).
class CartScreen extends StatefulWidget {
  const CartScreen({super.key, this.cart, this.client, this.store});
  final Cart? cart;
  final BazaarClient? client;

  /// Where the default delivery point comes from (the current nearby area); the app's store by default.
  final AppStore? store;
  @override
  State<CartScreen> createState() => _CartScreenState();
}

class _CartScreenState extends State<CartScreen> {
  Cart get _cart => widget.cart ?? Cart.instance;
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  AppStore get _store => widget.store ?? AppStore.instance;

  final _address = TextEditingController(), _landmark = TextEditingController(), _note = TextEditingController();
  String _fulfilment = 'delivery', _payment = 'cash';
  double? _lat, _lng;
  String _area = '';
  String _gpsStatus = '';
  int _gpsSeq = 0;

  Quote? _quote;
  String _quoteError = '';
  bool _quoting = false;
  int _seq = 0;
  Timer? _debounce;

  /// The delivery charge from the last delivery quote, for the "Delivery ₹20" chip while pickup is chosen.
  int? _deliveryFee;

  @override
  void initState() {
    super.initState();
    final me = _store.me;
    if (me.hasLocation) {
      _lat = me.lat;
      _lng = me.lng;
      _area = me.area;
    }
    _cart.addListener(_cartChanged);
    unawaited(_requote());
    unawaited(_loadFee());
  }

  /// The delivery charge from /auth/config, so the chooser says "Delivery ₹20" before the quote.
  Future<void> _loadFee() async {
    try {
      final fee = await _client.orderDeliveryFee();
      if (!mounted || fee == null || _deliveryFee != null) return;
      setState(() => _deliveryFee = fee);
    } on ApiException {
      // the quote's fee takes over
    }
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
    _debounce?.cancel();
    _debounce = Timer(const Duration(milliseconds: 300), () => unawaited(_requote()));
  }

  Map<String, dynamic> _body() => {
        ..._cart.toRequest(),
        'fulfilment': _fulfilment,
        'payment': _payment,
        'address': _address.text.trim(),
        'landmark': _landmark.text.trim(),
        if (_fulfilment == 'delivery' && _lat != null && _lng != null) ...{'lat': _lat, 'lng': _lng},
        'note': _note.text.trim(),
      };

  /// POST /orders/quote for the cart as it is now; an older answer is ignored.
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
      final q = await _client.quote(_body());
      if (!mounted || my != _seq) return;
      setState(() {
        _quote = q;
        _quoting = false;
        if (_fulfilment == 'delivery') _deliveryFee = q.deliveryFee;
      });
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() {
        _quoting = false;
        _quoteError = e.message;
      });
    }
  }

  void _setFulfilment(String v) {
    if (v == _fulfilment) return;
    setState(() => _fulfilment = v);
    unawaited(_requote());
  }

  /// Removes the lines that can't be bought and trims the ones with too few left, then re-quotes.
  void _fix() {
    final q = _quote;
    if (q == null) return;
    final n = fixCart(_cart, q);
    showToast(context, n == 0 ? 'Your cart is up to date.' : 'Cart updated.');
  }

  void _setPlace(double lat, double lng, String area) {
    _gpsSeq++;
    setState(() {
      _lat = lat;
      _lng = lng;
      _area = area.length > 80 ? area.substring(0, 80) : area;
    });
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

  /// The checks the server makes first, so the person sees the problem without a round trip.
  String? _check() {
    if (_cart.isEmpty) return 'Your cart is empty.';
    if (_fulfilment == 'delivery') {
      if (_address.text.trim().runes.length < 5) return 'Add your delivery address.';
      if (_lat == null || _lng == null) return 'Set your delivery location on the map.';
      if (_landmark.text.trim().runes.length > 80) return 'Keep the landmark under 80 letters.';
    }
    if (_note.text.trim().runes.length > 200) return 'Keep the note under 200 letters.';
    return null;
  }

  Future<void> _place() async {
    final problem = _check();
    if (problem != null) {
      showToast(context, problem);
      return;
    }
    if (!_store.canWrite) {
      showToast(context, 'Your account is paused. You can browse, but not order.');
      return;
    }
    try {
      // with the subtotal of the quote on screen: if prices changed meanwhile, the server refuses (cart_changed)
      final q = _quote;
      final o = await _client.placeOrder({..._body(), if (q != null && q.ok && q.subtotal > 0) 'expectSubtotal': q.subtotal});
      if (!mounted) return;
      _cart.clear();
      showToast(context, 'Order placed · ${o.id}');
      await Navigator.of(context).pushReplacement(MaterialPageRoute<void>(builder: (_) => OrderScreen(id: o.id, order: o, client: widget.client)));
    } on ApiException catch (e) {
      if (!mounted || e.isAuthLost) return;
      showToast(context, e.message);
      // the shop changed something meanwhile: show the new prices and problems
      if (e.code == 'cart_changed' || e.code == 'shop_closed') unawaited(_requote());
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final cart = _cart;
    final q = _quote;
    return Scaffold(
      appBar: AppBar(title: const Text('Your cart')),
      body: cart.isEmpty
          ? ListView(children: [
              EmptyState(
                icon: Icons.shopping_bag_outlined,
                title: 'Your cart is empty',
                body: 'Add items from a shop near you.',
                actions: [FilledButton(onPressed: () => Navigator.of(context).maybePop(), child: const Text('Browse shops'))],
              ),
            ])
          : ListView(
              padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
              children: [
                Row(children: [
                  Icon(Icons.storefront_outlined, color: c.muted, size: 20),
                  gap8,
                  Expanded(child: Text('From ${cart.shop?.name ?? ''}', maxLines: 1, overflow: TextOverflow.ellipsis, style: context.tt.titleMedium)),
                  if (_quoting) const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2)),
                ]),
                gap12,
                if (_quoteError.isNotEmpty) ...[
                  Banner2(
                    icon: Icons.wifi_off_rounded,
                    child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                      Text(_quoteError),
                      gap8,
                      OutlinedButton(onPressed: _requote, child: const Text('Try again')),
                    ]),
                  ),
                  gap12,
                ],
                if (q != null && !q.isOpen) ...[
                  Banner2(color: c.danger, icon: Icons.storefront_outlined, child: const Text('This shop is closed right now. Try again when it opens.')),
                  gap12,
                ],
                if (q != null && q.problems.isNotEmpty) ...[
                  Banner2(
                    icon: Icons.info_outline_rounded,
                    child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                      const Text('Some items in your cart changed. Fix the cart to continue.'),
                      gap8,
                      FilledButton.tonal(onPressed: _fix, child: const Text('Fix cart')),
                    ]),
                  ),
                  gap12,
                ],
                for (final l in cart.lines) ...[
                  _CartLineRow(line: l, quoted: _quotedLine(q, l.product), cart: cart),
                  gap8,
                ],
                gap8,
                const FieldLabel('How do you want it?'),
                gap8,
                Wrap(spacing: 8, runSpacing: 8, children: [
                  ChoiceChip(
                    label: Text(_deliveryFee == null ? 'Delivery' : 'Delivery ${inr(_deliveryFee!)}'),
                    avatar: const Icon(Icons.two_wheeler_outlined, size: 18),
                    selected: _fulfilment == 'delivery',
                    selectedColor: c.accent.withValues(alpha: .18),
                    onSelected: (_) => _setFulfilment('delivery'),
                  ),
                  ChoiceChip(
                    label: const Text('Pickup Free'),
                    avatar: const Icon(Icons.storefront_outlined, size: 18),
                    selected: _fulfilment == 'pickup',
                    selectedColor: c.accent.withValues(alpha: .18),
                    onSelected: (_) => _setFulfilment('pickup'),
                  ),
                ]),
                gap16,
                ChoiceChips<String>(
                  label: 'Payment',
                  options: const ['cash', 'upi'],
                  value: _payment,
                  labelOf: (v) => v == 'cash' ? 'Cash' : 'UPI',
                  onChanged: (v) => setState(() => _payment = v),
                ),
                if (_payment == 'upi') ...[gap8, const Hint("You'll get the shop's UPI ID after you place the order.", icon: Icons.qr_code_2_rounded)],
                if (_fulfilment == 'delivery') ...[
                  gap16,
                  const FieldLabel('Delivery address'),
                  gap8,
                  TextField(
                    controller: _address,
                    maxLength: 200,
                    minLines: 1,
                    maxLines: 3,
                    textCapitalization: TextCapitalization.sentences,
                    decoration: const InputDecoration(labelText: 'Address', hintText: 'House / flat, street, sector', counterText: ''),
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
                    label: 'Or search the place',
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
                    Banner2(
                      color: c.accent,
                      icon: Icons.place_rounded,
                      child: Text(_area.isEmpty ? 'Location set' : _area, style: const TextStyle(fontWeight: FontWeight.w800)),
                    ),
                  ],
                  gap8,
                  const Hint('Shops deliver within 5 km.', icon: Icons.info_outline_rounded),
                ],
                gap16,
                TextField(
                  controller: _note,
                  maxLength: 200,
                  minLines: 1,
                  maxLines: 3,
                  textCapitalization: TextCapitalization.sentences,
                  decoration: const InputDecoration(labelText: 'Note for the shop (optional)', hintText: 'Ring the bell twice', counterText: ''),
                ),
                gap16,
                const FieldLabel('Bill'),
                gap8,
                // the server's numbers once quoted (its fee is 0 for pickup); the cart's own until then
                _Bill(
                  items: q?.subtotal ?? cart.total,
                  deliveryFee: q?.deliveryFee ?? (_fulfilment == 'delivery' ? (_deliveryFee ?? 0) : 0),
                  total: q?.total ?? (cart.total + (_fulfilment == 'delivery' ? (_deliveryFee ?? 0) : 0)),
                ),
                gap16,
                AsyncButton(
                  label: 'Place order',
                  icon: Icons.check_rounded,
                  onPressed: q == null || !q.ok || _quoting ? null : _place,
                ),
                if (q != null && !q.ok && q.isOpen && q.problems.isEmpty) ...[
                  gap8,
                  const Hint('This shop is not taking orders right now.'),
                ],
              ],
            ),
    );
  }

  QuoteLine? _quotedLine(Quote? q, String productId) {
    if (q == null) return null;
    for (final l in q.lines) {
      if (l.card.id == productId) return l;
    }
    return null;
  }
}

/// One cart line: photo, name, unit, price (the server's when quoted), a problem label, − qty + and remove.
class _CartLineRow extends StatelessWidget {
  const _CartLineRow({required this.line, required this.quoted, required this.cart});
  final CartLine line;
  final QuoteLine? quoted;
  final Cart cart;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final l = line;
    final q = quoted;
    final price = q?.card.price ?? l.price;
    final problem = q?.problemLabel ?? '';
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.all(10),
        child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          if (l.photo.isNotEmpty)
            AuthImage(l.photo, width: 52, height: 52, radius: 10)
          else
            Container(width: 52, height: 52, decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(10)), child: Icon(Icons.shopping_basket_outlined, color: c.muted)),
          gap12,
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(l.name, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700)),
              Text(
                [if (l.unit.isNotEmpty) l.unit, '${inr(price)} each'].join(' · '),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(color: c.muted, fontSize: 12.5),
              ),
              if (problem.isNotEmpty) Text(problem, style: TextStyle(color: c.danger, fontWeight: FontWeight.w800, fontSize: 12.5)),
              const SizedBox(height: 6),
              Row(children: [
                _Stepper(qty: l.qty, onChanged: (n) => cart.setQty(l.product, n)),
                const Spacer(),
                Text(inr(price * l.qty), style: const TextStyle(fontWeight: FontWeight.w900, fontFeatures: [FontFeature.tabularFigures()])),
                IconButton(
                  tooltip: 'Remove',
                  visualDensity: VisualDensity.compact,
                  icon: Icon(Icons.delete_outline_rounded, color: c.muted, size: 20),
                  onPressed: () => cart.remove(l.product),
                ),
              ]),
            ]),
          ),
        ]),
      ),
    );
  }
}

class _Stepper extends StatelessWidget {
  const _Stepper({required this.qty, required this.onChanged});
  final int qty;
  final ValueChanged<int> onChanged;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    Widget btn(IconData icon, String tip, VoidCallback onTap) => SizedBox(
          width: 32,
          height: 32,
          child: IconButton(tooltip: tip, padding: EdgeInsets.zero, iconSize: 18, color: c.onAccent, onPressed: onTap, icon: Icon(icon)),
        );
    return Container(
      height: 32,
      decoration: BoxDecoration(color: c.accent, borderRadius: BorderRadius.circular(9)),
      child: Row(mainAxisSize: MainAxisSize.min, children: [
        btn(Icons.remove_rounded, 'Remove one', () => onChanged(qty - 1)),
        ConstrainedBox(
          constraints: const BoxConstraints(minWidth: 24),
          child: Text('$qty', textAlign: TextAlign.center, style: TextStyle(color: c.onAccent, fontWeight: FontWeight.w900, fontFeatures: const [FontFeature.tabularFigures()])),
        ),
        btn(Icons.add_rounded, 'Add one', () => onChanged(qty + 1)),
      ]),
    );
  }
}

/// Items / Delivery fee / Total, the same breakdown the order keeps.
class _Bill extends StatelessWidget {
  const _Bill({required this.items, required this.deliveryFee, required this.total});
  final int items, deliveryFee, total;
  @override
  Widget build(BuildContext context) => BillCard(rows: [('Items', items), ('Delivery fee', deliveryFee)], total: total);
}

/// A small bill: rows of (label, amount) and a bold total. Shared with the order screens.
class BillCard extends StatelessWidget {
  const BillCard({super.key, required this.rows, required this.total});
  final List<(String, int)> rows;
  final int total;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    Widget row(String label, String value, {bool bold = false}) => Padding(
          padding: const EdgeInsets.symmetric(vertical: 3),
          child: Row(children: [
            Expanded(child: Text(label, style: TextStyle(color: bold ? c.ink : c.muted, fontWeight: bold ? FontWeight.w900 : FontWeight.w500))),
            Text(value, style: TextStyle(fontWeight: bold ? FontWeight.w900 : FontWeight.w700, fontSize: bold ? 17 : 14, fontFeatures: const [FontFeature.tabularFigures()])),
          ]),
        );
    return Container(
      padding: const EdgeInsets.fromLTRB(14, 10, 14, 10),
      decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(12)),
      child: Column(children: [
        for (final r in rows) row(r.$1, r.$2 == 0 && r.$1 != 'Items' ? 'Free' : inr(r.$2)),
        Divider(color: c.line, height: 12),
        row('Total', inr(total), bold: true),
      ]),
    );
  }
}
