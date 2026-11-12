import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../bazaar/bazaar_api.dart';
import '../bazaar/bazaar_models.dart';
import '../bazaar/bazaar_widgets.dart';
import '../search/search_api.dart';
import 'store_cart.dart';
import 'store_checkout.dart';
import 'store_logic.dart';
import 'store_models.dart';

// The NeighborDoor store on the bazaar home: the nearest store serves the customer and shops are
// never shown. GET /store answers {store: null} where no store covers the customer; then the
// bazaar home stays as it is.

/// One more / one less of [it] in the store cart, with the website's words when a limit is hit.
void storeCartStep(BuildContext context, StoreCart cart, String store, StoreCartItem it, int delta) {
  final r = cart.change(store, it, delta);
  if (r == StoreCartChange.full) {
    showToast(context, 'You can order up to $storeMaxLines different items at once.');
  } else if (r == StoreCartChange.capped && delta > 0) {
    final max = it.maxQty;
    showToast(context, max != null && max < storeMaxQty ? 'Only $max available right now.' : 'You can add up to $storeMaxQty of one item.');
  }
}

/// "Add", or "− 2 +" once the item is in the store cart. [big]: the full-width one on the item sheet.
class StoreStepper extends StatelessWidget {
  const StoreStepper({super.key, required this.store, required this.item, this.cart, this.big = false});
  final String store;
  final StoreCartItem item;
  final StoreCart? cart;
  final bool big;

  @override
  Widget build(BuildContext context) {
    final cart = this.cart ?? StoreCart.instance;
    final c = context.c;
    final h = big ? 48.0 : 34.0;
    return ListenableBuilder(
      listenable: cart,
      builder: (context, _) {
        final qty = cart.store == store ? cart.qtyOf(item.id) : 0;
        if (qty == 0) {
          return SizedBox(
            height: h,
            width: big ? double.infinity : null,
            child: FilledButton.tonal(
              style: FilledButton.styleFrom(
                padding: EdgeInsets.symmetric(horizontal: big ? 20 : 14),
                minimumSize: Size(64, h),
                backgroundColor: c.accent.withValues(alpha: .14),
                foregroundColor: c.accent,
                textStyle: TextStyle(fontWeight: FontWeight.w800, fontSize: big ? 16 : 13.5),
              ),
              onPressed: () => storeCartStep(context, cart, store, item, 1),
              child: Text(big ? 'Add to cart · ${inr(item.price)}' : 'Add', overflow: TextOverflow.ellipsis),
            ),
          );
        }
        return StoreQtyStepper(
          qty: qty,
          big: big,
          name: item.name,
          onChange: (d) => storeCartStep(context, cart, store, item, d),
        );
      },
    );
  }
}

/// The − qty + control.
class StoreQtyStepper extends StatelessWidget {
  const StoreQtyStepper({super.key, required this.qty, required this.onChange, this.name = '', this.big = false});
  final int qty;
  final String name;
  final bool big;
  final ValueChanged<int> onChange;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final h = big ? 48.0 : 34.0;
    Widget btn(IconData icon, String tip, int d) => SizedBox(
          width: h,
          height: h,
          child: IconButton(tooltip: tip, padding: EdgeInsets.zero, iconSize: big ? 22 : 18, color: c.onAccent, onPressed: () => onChange(d), icon: Icon(icon)),
        );
    return Container(
      height: h,
      width: big ? double.infinity : null,
      decoration: BoxDecoration(color: c.accent, borderRadius: BorderRadius.circular(big ? 12 : 9)),
      child: Row(mainAxisSize: MainAxisSize.min, mainAxisAlignment: MainAxisAlignment.center, children: [
        btn(Icons.remove_rounded, 'Remove one', -1),
        ConstrainedBox(
          constraints: BoxConstraints(minWidth: big ? 40 : 24),
          child: Text(
            '$qty',
            textAlign: TextAlign.center,
            style: TextStyle(color: c.onAccent, fontWeight: FontWeight.w900, fontSize: big ? 17 : 14, fontFeatures: const [FontFeature.tabularFigures()]),
          ),
        ),
        btn(Icons.add_rounded, 'Add one', 1),
      ]),
    );
  }
}

/// The store's header: "NeighborDoor delivery", the area and the fee, and "My orders".
class StoreHeader extends StatelessWidget {
  const StoreHeader({super.key, required this.store, this.fee, required this.onOrders});
  final StoreInfo store;
  final int? fee;
  final VoidCallback onOrders;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final sub = [
      if (store.place.isNotEmpty) store.place,
      if (fee != null) fee! > 0 ? 'Delivery ${inr(fee!)}' : 'Free delivery',
    ].join(' · ');
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(14, 10, 6, 10),
        child: Row(children: [
          Container(
            width: 40,
            height: 40,
            alignment: Alignment.center,
            decoration: BoxDecoration(color: c.accent.withValues(alpha: .13), borderRadius: BorderRadius.circular(12)),
            child: const Text('⚡', style: TextStyle(fontSize: 20)),
          ),
          gap12,
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              const Text('NeighborDoor delivery', maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(fontWeight: FontWeight.w900, fontSize: 15.5)),
              if (sub.isNotEmpty) Text(sub, maxLines: 2, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 13)),
            ]),
          ),
          TextButton(onPressed: onOrders, child: const Text('My orders')),
        ]),
      ),
    );
  }
}

/// One store item: photo, name, unit, price (and MRP), and Add / the stepper. No shop anywhere.
class StoreItemTile extends StatelessWidget {
  const StoreItemTile({super.key, required this.store, required this.item, this.cart});
  final String store;
  final StoreItem item;
  final StoreCart? cart;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final it = item;
    return Card(
      margin: EdgeInsets.zero,
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: () => showStoreItem(context, store: store, item: it, cart: cart),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          AspectRatio(
            aspectRatio: 1,
            child: Stack(fit: StackFit.expand, children: [
              if (it.photo.isNotEmpty)
                LayoutBuilder(builder: (ctx, box) => AuthImage(it.photo, radius: 0, width: box.maxWidth, height: box.maxHeight))
              else
                Container(color: c.sunk, alignment: Alignment.center, child: Text(bazaarCat(it.category).emoji, style: const TextStyle(fontSize: 40))),
              if (it.off > 0)
                Positioned(
                  left: 6,
                  top: 6,
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                    decoration: BoxDecoration(color: const Color(0xFF1D7A4B), borderRadius: BorderRadius.circular(99)),
                    child: Text('${it.off}% off', style: const TextStyle(color: Colors.white, fontWeight: FontWeight.w800, fontSize: 11)),
                  ),
                ),
            ]),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(10, 8, 10, 10),
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(it.name, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700, height: 1.2)),
              if (it.unit.isNotEmpty) Text(it.unit, maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 12.5)),
              const SizedBox(height: 4),
              PriceLine(price: it.price, mrp: it.mrp),
              const SizedBox(height: 8),
              Align(alignment: Alignment.centerLeft, child: StoreStepper(store: store, item: it.cartItem, cart: cart)),
            ]),
          ),
        ]),
      ),
    );
  }
}

/// Two items per row; each card takes its natural height.
class StoreItemGrid extends StatelessWidget {
  const StoreItemGrid({super.key, required this.store, required this.items, this.cart});
  final String store;
  final List<StoreItem> items;
  final StoreCart? cart;
  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(builder: (ctx, box) {
      const gap = 10.0;
      final w = ((box.maxWidth - gap) / 2).floorToDouble();
      return Wrap(spacing: gap, runSpacing: gap, children: [
        for (final it in items) SizedBox(width: w, child: StoreItemTile(key: ValueKey(it.id), store: store, item: it, cart: cart)),
      ]);
    });
  }
}

/// The store on the bazaar home: header, "Shop by category", "Everything we deliver" and "Load more".
class StoreHomeContent extends StatelessWidget {
  const StoreHomeContent({
    super.key,
    required this.store,
    required this.fee,
    required this.categories,
    required this.items,
    required this.more,
    required this.onMore,
    required this.onCategory,
    required this.onOrders,
    this.cart,
  });
  final StoreInfo store;
  final int? fee;
  final List<(String, int)> categories;
  final List<StoreItem> items;
  final bool more;
  final Future<void> Function() onMore;
  final ValueChanged<String> onCategory;
  final VoidCallback onOrders;
  final StoreCart? cart;

  @override
  Widget build(BuildContext context) {
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      StoreHeader(store: store, fee: fee, onOrders: onOrders),
      gap16,
      if (categories.isNotEmpty) ...[
        Text('Shop by category', style: context.tt.titleMedium),
        gap8,
        Wrap(spacing: 4, runSpacing: 4, children: [
          for (final k in categories) CategoryTile(cat: bazaarCat(k.$1), onTap: () => onCategory(k.$1)),
        ]),
        gap16,
      ],
      if (items.isNotEmpty) ...[
        Text('Everything we deliver', style: context.tt.titleMedium),
        gap8,
        StoreItemGrid(store: store.code, items: items, cart: cart),
        if (more) ...[gap12, AsyncButton(label: 'Load more', outlined: true, onPressed: onMore)],
      ] else
        const EmptyState(
          icon: Icons.shopping_basket_outlined,
          title: 'Nothing to order right now',
          body: 'The shops of this store are closed or out of stock. Please check again a little later.',
        ),
    ]);
  }
}

/// The bar at the bottom while the store cart has items: "3 items · ₹273", "NeighborDoor delivery",
/// "View cart". Nothing when it's empty.
class StoreCartBar extends StatelessWidget {
  const StoreCartBar({super.key, required this.store, this.fee, this.cart, this.client});
  final StoreInfo store;
  final int? fee;
  final StoreCart? cart;
  final BazaarClient? client;

  @override
  Widget build(BuildContext context) {
    final cart = this.cart ?? StoreCart.instance;
    final c = context.c;
    return ListenableBuilder(
      listenable: cart,
      builder: (context, _) {
        if (cart.isEmpty || cart.store != store.code) return const SizedBox.shrink();
        final n = cart.count;
        return SafeArea(
          top: false,
          child: Padding(
            padding: const EdgeInsets.fromLTRB(12, 6, 12, 10),
            child: Material(
              color: c.accent,
              elevation: 4,
              borderRadius: BorderRadius.circular(14),
              clipBehavior: Clip.antiAlias,
              child: InkWell(
                onTap: () => openStoreCheckout(context, store: store, fee: fee, cart: cart, client: client),
                child: Padding(
                  padding: const EdgeInsets.fromLTRB(16, 8, 12, 8),
                  child: Row(children: [
                    Icon(Icons.shopping_bag_outlined, color: c.onAccent),
                    gap12,
                    Expanded(
                      child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
                        Text(
                          '$n ${plural(n, 'item', 'items')} · ${inr(cart.total)}',
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(color: c.onAccent, fontWeight: FontWeight.w800, fontSize: 15),
                        ),
                        Text('NeighborDoor delivery', maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.onAccent, fontSize: 12.5)),
                      ]),
                    ),
                    Text('View cart', style: TextStyle(color: c.onAccent, fontWeight: FontWeight.w800)),
                    Icon(Icons.chevron_right_rounded, color: c.onAccent),
                  ]),
                ),
              ),
            ),
          ),
        );
      },
    );
  }
}

/// One item's sheet: photo, price, brand and unit, "Delivered by NeighborDoor", details and Add.
Future<void> showStoreItem(BuildContext context, {required String store, required StoreItem item, StoreCart? cart}) => showAppSheet<void>(
      context,
      builder: (ctx) {
        final c = ctx.c;
        final it = item;
        return SheetBody(
          title: it.name,
          subtitle: '${bazaarCat(it.category).emoji} ${bazaarCat(it.category).label}',
          children: [
            if (it.photo.isNotEmpty) ...[
              Center(child: AuthImage(it.photo, width: 220, height: 220, radius: 14)),
              gap12,
            ],
            PriceLine(price: it.price, mrp: it.mrp, big: true),
            gap8,
            Wrap(spacing: 6, runSpacing: 6, children: [
              if (it.brand.isNotEmpty) Pill(it.brand),
              if (it.unit.isNotEmpty) Pill(it.unit),
              Pill('Delivered by NeighborDoor', color: c.ok),
            ]),
            if (it.details.isNotEmpty) ...[gap12, Text(it.details)],
            gap16,
            StoreStepper(store: store, item: it.cartItem, cart: cart, big: true),
          ],
        );
      },
    );

/// Search the store (GET /store?q&cat&offset&limit=40): typed words and a category, with "Load more".
class StoreSearchScreen extends StatefulWidget {
  const StoreSearchScreen({super.key, required this.store, this.fee, this.query = '', this.cat = '', this.client, this.cart, this.debounce = const Duration(milliseconds: 250)});
  final StoreInfo store;
  final int? fee;
  final String query, cat;
  final BazaarClient? client;
  final StoreCart? cart;
  final Duration debounce;
  @override
  State<StoreSearchScreen> createState() => _StoreSearchScreenState();
}

class _StoreSearchScreenState extends State<StoreSearchScreen> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  late final TextEditingController _q = TextEditingController(text: widget.query);
  late String _cat = isBazaarCat(widget.cat) ? widget.cat : '';
  Timer? _debounce;
  int _seq = 0, _total = 0;
  bool _loading = false, _searched = false;
  String _error = '';
  final List<StoreItem> _items = [];

  @override
  void initState() {
    super.initState();
    if (_active) unawaited(_run());
  }

  @override
  void dispose() {
    _debounce?.cancel();
    _q.dispose();
    super.dispose();
  }

  bool get _active => _q.text.trim().isNotEmpty || _cat.isNotEmpty;

  void _onChanged(String _) {
    _debounce?.cancel();
    _debounce = Timer(widget.debounce, () => unawaited(_run()));
    setState(() {});
  }

  Future<void> _run() async {
    _debounce?.cancel();
    final my = ++_seq;
    if (!_active) {
      setState(() {
        _items.clear();
        _loading = false;
        _searched = false;
        _error = '';
      });
      return;
    }
    setState(() {
      _loading = true;
      _error = '';
    });
    try {
      final r = await _client.storeHome(q: _q.text, cat: _cat);
      if (!mounted || my != _seq) return;
      setState(() {
        _items
          ..clear()
          ..addAll(r.items);
        _total = r.total;
        _loading = false;
        _searched = true;
      });
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() {
        _loading = false;
        _error = e.message;
      });
    }
  }

  Future<void> _more() async {
    final my = _seq;
    try {
      final r = await _client.storeHome(q: _q.text, cat: _cat, offset: _items.length);
      if (!mounted || my != _seq) return;
      setState(() {
        final have = {for (final x in _items) x.id};
        _items.addAll(r.items.where((x) => !have.contains(x.id)));
        _total = r.total;
      });
    } on ApiException catch (e) {
      if (mounted) showToast(context, e.message);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Scaffold(
      appBar: AppBar(
        titleSpacing: 0,
        title: TextField(
          controller: _q,
          autofocus: _cat.isEmpty && widget.query.isEmpty,
          maxLength: 80,
          textInputAction: TextInputAction.search,
          onChanged: _onChanged,
          onSubmitted: (_) => unawaited(_run()),
          decoration: InputDecoration(
            hintText: bazaarSearchHint,
            counterText: '',
            border: InputBorder.none,
            enabledBorder: InputBorder.none,
            focusedBorder: InputBorder.none,
            filled: false,
            suffixIcon: _q.text.isEmpty
                ? null
                : IconButton(
                    tooltip: 'Clear',
                    icon: const Icon(Icons.close_rounded),
                    onPressed: () {
                      _q.clear();
                      unawaited(_run());
                    },
                  ),
          ),
        ),
      ),
      body: Column(children: [
        Expanded(
          child: ListView(
            padding: const EdgeInsets.fromLTRB(16, 8, 16, 32),
            children: [
              SizedBox(
                height: 40,
                child: ListView(scrollDirection: Axis.horizontal, children: [
                  for (final k in bazaarCats)
                    Padding(
                      padding: const EdgeInsets.only(right: 6),
                      child: ChoiceChip(
                        label: Text('${k.emoji} ${k.label}'),
                        selected: _cat == k.id,
                        selectedColor: c.accent.withValues(alpha: .18),
                        onSelected: (on) {
                          setState(() => _cat = on ? k.id : '');
                          unawaited(_run());
                        },
                      ),
                    ),
                ]),
              ),
              gap12,
              if (_loading)
                const Padding(padding: EdgeInsets.all(32), child: Center(child: CircularProgressIndicator()))
              else if (_error.isNotEmpty)
                EmptyState(icon: Icons.wifi_off_rounded, title: _error, actions: [OutlinedButton(onPressed: _run, child: const Text('Try again'))])
              else if (_searched && _items.isEmpty)
                const EmptyState(icon: Icons.search_off_rounded, title: 'Nothing found', body: 'Try another word or category.')
              else if (_items.isNotEmpty) ...[
                StoreItemGrid(store: widget.store.code, items: _items, cart: widget.cart),
                if (_items.length < _total) ...[gap12, AsyncButton(label: 'Load more', outlined: true, onPressed: _more)],
              ],
            ],
          ),
        ),
        StoreCartBar(store: widget.store, fee: widget.fee, cart: widget.cart, client: widget.client),
      ]),
    );
  }
}
