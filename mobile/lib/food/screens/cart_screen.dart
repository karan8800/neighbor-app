import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../api.dart';
import '../cart.dart';
import '../models.dart';
import '../session.dart';
import '../theme.dart';
import '../widgets.dart';
import 'address.dart';
import 'pay_screen.dart';
import 'restaurant_screen.dart';

void openCart(BuildContext context) => unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const FoodCartScreen())));

/// Your cart: dishes, cooking note, tip, the server's bill, the address and "Proceed to pay".
class FoodCartScreen extends StatefulWidget {
  const FoodCartScreen({super.key, this.api, this.cart, this.session});
  final FoodApi? api;
  final FoodCart? cart;
  final FoodSession? session;

  @override
  State<FoodCartScreen> createState() => _FoodCartScreenState();
}

class _FoodCartScreenState extends State<FoodCartScreen> {
  static const _tips = [0, 1000, 2000, 3000, 5000];

  late final FoodApi _api = widget.api ?? FoodApi.instance;
  late final FoodCart _cart = widget.cart ?? FoodCart.instance;
  late final FoodSession _session = widget.session ?? FoodSession.instance;
  late final _note = TextEditingController(text: _cart.note);
  Timer? _debounce;
  FoodQuote? _quote;
  String? _quoteError;
  bool _quoting = false;
  int _asked = 0;
  String _quotedFor = '';

  @override
  void initState() {
    super.initState();
    _cart.addListener(_changed);
    _session.addListener(_changed);
    _askQuote();
  }

  @override
  void dispose() {
    _cart.removeListener(_changed);
    _session.removeListener(_changed);
    _debounce?.cancel();
    _note.dispose();
    super.dispose();
  }

  /// What the bill depends on. The note does not change it.
  String _billKey() {
    final p = _session.point;
    final lines = _cart.quantities.entries.map((e) => '${e.key}x${e.value}').join(',');
    return '${_cart.restaurantId}|$lines|${_cart.tipPaise}|${p?.lat},${p?.lng}';
  }

  void _changed() {
    if (!mounted) return;
    setState(() {});
    if (_billKey() != _quotedFor) {
      _debounce?.cancel();
      _debounce = Timer(const Duration(milliseconds: 300), _askQuote);
    }
  }

  Future<void> _askQuote() async {
    final p = _session.point;
    final key = _billKey();
    _quotedFor = key;
    final asked = ++_asked;
    if (_cart.isEmpty || p == null) {
      setState(() {
        _quote = null;
        _quoteError = null;
        _quoting = false;
      });
      return;
    }
    setState(() => _quoting = true);
    try {
      final q = await _api.quote(restaurantId: _cart.restaurantId, lat: p.lat, lng: p.lng, qty: _cart.quantities, tipPaise: _cart.tipPaise);
      if (!mounted || asked != _asked) return;
      setState(() {
        _quote = q;
        _quoteError = null;
        _quoting = false;
      });
    } on ApiException catch (e) {
      if (!mounted || asked != _asked) return;
      setState(() {
        _quote = null;
        _quoteError = e.message;
        _quoting = false;
      });
    }
  }

  Future<void> _pay() async {
    final addressId = _session.point?.addressId;
    if (addressId == null) return;
    FocusScope.of(context).unfocus();
    Future<FoodPlaced> place() => _api.place(
      restaurantId: _cart.restaurantId,
      addressId: addressId,
      qty: _cart.quantities,
      tipPaise: _cart.tipPaise,
      note: _cart.note.trim(),
      idempotencyKey: _cart.attemptKey(),
      sourceReelId: _cart.sourceReelId,
      shareRef: _cart.shareRef,
      shareKind: _cart.shareKind,
    );
    try {
      FoodPlaced placed;
      try {
        placed = await place();
      } on ApiException catch (e) {
        if (e.code != 'order_closed') rethrow;
        _cart.forgetAttempt(); // the earlier attempt's order has ended: this tap starts a new one
        placed = await place();
      }
      if (!mounted) return;
      _session.follow(placed.order);
      unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => FoodPayScreen(placed: placed))));
    } on ApiException catch (e) {
      if (!mounted || e.isAuthLost) return;
      showToast(context, e.message);
      unawaited(_askQuote()); // the menu, the hours or the distance changed: show the present state
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    if (_cart.isEmpty) {
      return Scaffold(
        appBar: AppBar(title: const Text('Your cart')),
        body: Center(
          child: FoodEmpty(
            icon: Icons.shopping_bag_outlined,
            title: 'Your cart is empty',
            body: 'Add a dish you like and it will show here.',
            action: 'Explore food',
            onAction: () => Navigator.of(context).popUntil((r) => r.isFirst),
          ),
        ),
      );
    }
    final p = _session.point;
    final quote = _quote;
    final below = quote?.belowMinimumBy ?? 0;
    final needsAddress = p?.addressId == null;
    final canPay = quote != null && below == 0 && !needsAddress && !_quoting;
    final addressCta = _session.addresses.isEmpty ? 'Add delivery address' : 'Select delivery address';
    return Scaffold(
      appBar: AppBar(
        title: const Text('Your cart'),
        actions: [
          TextButton(
            style: TextButton.styleFrom(foregroundColor: c.danger),
            onPressed: () async {
              if (await confirm(context, title: 'Empty your cart?', ok: 'Empty cart', cancel: 'Keep it', danger: true)) _cart.clear();
            },
            child: const Text('Empty cart'),
          ),
        ],
      ),
      bottomNavigationBar: SafeArea(
        child: Container(
          decoration: BoxDecoration(
            color: c.surface,
            borderRadius: const BorderRadius.vertical(top: Radius.circular(Rd.l)),
          ),
          padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x3, Sp.side, Sp.x3),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(p?.addressId == null ? 'Where should we deliver?' : 'Deliver to ${p!.title}', style: tt.titleSmall),
                        Text(
                          p?.addressId == null ? 'Add your flat number so the delivery partner finds you.' : p!.line,
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                          style: tt.bodySmall?.copyWith(color: c.muted),
                        ),
                      ],
                    ),
                  ),
                  TextButton(onPressed: () => showAddressSheet(context, session: _session), child: Text(p?.addressId == null ? 'Add address' : 'Change')),
                ],
              ),
              if (below > 0)
                Padding(
                  padding: const EdgeInsets.only(bottom: Sp.x2),
                  child: Text('Add ${rupees(below)} more to order from ${_cart.restaurantName}.', style: tt.bodySmall?.copyWith(color: c.warn)),
                ),
              if (needsAddress && (p == null || (quote != null && below == 0 && !_quoting)))
                CtaButton(label: addressCta, onPressed: () => showAddressSheet(context, session: _session))
              else
                CtaButton(label: quote == null ? 'Proceed to pay' : 'Proceed to pay ${rupees(quote.bill.toPay)}', onPressed: canPay ? _pay : null),
            ],
          ),
        ),
      ),
      body: ListView(
        padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x6),
        children: [
          FoodCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(_cart.restaurantName, style: tt.titleMedium),
                if (quote != null) Text('${metres(quote.distanceM)} away', style: tt.bodySmall?.copyWith(color: c.muted)),
              ],
            ),
          ),
          const SizedBox(height: Sp.x3),
          FoodCard(
            padding: const EdgeInsets.symmetric(horizontal: Sp.x4, vertical: Sp.x2),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                for (final (i, d) in _cart.dishes.indexed) ...[
                  if (i > 0) const Divider(),
                  Padding(
                    padding: const EdgeInsets.symmetric(vertical: Sp.x2),
                    child: Row(
                      children: [
                        DishImage(d.photo, width: 52, height: 52),
                        const SizedBox(width: Sp.x3),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Row(
                                children: [
                                  VegMark(d.isVeg, size: 14),
                                  const SizedBox(width: 6),
                                  Expanded(child: Text(d.name, maxLines: 2, overflow: TextOverflow.ellipsis, style: tt.titleSmall)),
                                ],
                              ),
                              Text(
                                _cart.qtyOf(d.id) > 1
                                    ? '${rupees(d.pricePaise)} each · ${rupees(d.pricePaise * _cart.qtyOf(d.id))}'
                                    : (d.portion.trim().isEmpty ? rupees(d.pricePaise) : '${rupees(d.pricePaise)} · ${d.portion.trim()}'),
                                style: tt.bodySmall?.copyWith(color: c.muted),
                              ),
                            ],
                          ),
                        ),
                        const SizedBox(width: Sp.x2),
                        QtyStepper(qty: _cart.qtyOf(d.id), compact: true, onChanged: (q) => _cart.setQty(d, q)),
                      ],
                    ),
                  ),
                ],
                const Divider(),
                TextButton.icon(
                  style: TextButton.styleFrom(padding: EdgeInsets.zero),
                  onPressed: () => openRestaurant(context, _cart.restaurantId),
                  icon: const Icon(Icons.add_rounded, size: 18),
                  label: const Text('Add more from this restaurant'),
                ),
              ],
            ),
          ),
          const SizedBox(height: Sp.x3),
          TextField(
            controller: _note,
            maxLength: 200,
            minLines: 1,
            maxLines: 3,
            textCapitalization: TextCapitalization.sentences,
            onChanged: (v) => _cart.note = v,
            decoration: const InputDecoration(hintText: 'Add a cooking note (for example: less spicy)', prefixIcon: Icon(Icons.edit_note_rounded), counterText: ''),
          ),
          const SizedBox(height: Sp.x3),
          FoodCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('Tip your delivery partner', style: tt.titleMedium),
                Text('The whole tip goes to them.', style: tt.bodySmall?.copyWith(color: c.muted)),
                const SizedBox(height: Sp.x2),
                Wrap(
                  spacing: Sp.x2,
                  children: [
                    for (final t in _tips)
                      ChoiceChip(label: Text(t == 0 ? 'No tip' : rupees(t)), selected: _cart.tipPaise == t, onSelected: (_) => _cart.tipPaise = t),
                  ],
                ),
              ],
            ),
          ),
          const SizedBox(height: Sp.x3),
          if (quote != null)
            Opacity(opacity: _quoting ? .6 : 1, child: BillCard(quote.bill))
          else if (_quoteError != null)
            FoodCard(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text("This order can't be placed right now", style: tt.titleSmall?.copyWith(color: c.danger)),
                  const SizedBox(height: 4),
                  Text(_quoteError!),
                  TextButton(onPressed: _askQuote, child: const Text('Check again')),
                ],
              ),
            )
          else if (p == null)
            const FoodCard(child: Text('Choose where to deliver to see your bill.'))
          else
            const FoodCard(child: Center(child: Padding(padding: EdgeInsets.all(Sp.x2), child: CircularProgressIndicator()))),
          const SizedBox(height: Sp.x3),
          Text(
            'No hidden charges: what you see above is what you pay. You can cancel for a full refund until the restaurant accepts.',
            style: tt.bodySmall?.copyWith(color: c.muted),
          ),
        ],
      ),
    );
  }
}
