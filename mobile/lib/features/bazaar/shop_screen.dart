import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'bazaar_api.dart';
import 'bazaar_models.dart';
import 'bazaar_widgets.dart';
import 'cart.dart';
import 'cart_widgets.dart';

/// One shop (GET /shops/{id}): its header and products, filtered by category, with the cart bar.
class ShopScreen extends StatefulWidget {
  const ShopScreen({super.key, required this.id, this.client, this.cart});
  final String id;
  final BazaarClient? client;
  final Cart? cart;
  @override
  State<ShopScreen> createState() => _ShopScreenState();
}

class _ShopScreenState extends State<ShopScreen> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  ShopPage? _page;
  String _error = '';
  bool _loading = true;
  String _cat = '';

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = '';
    });
    try {
      final p = await _client.shop(widget.id);
      if (!mounted) return;
      setState(() {
        _page = p;
        _loading = false;
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _error = e.status == 404 ? 'This shop is not available right now.' : e.message;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final pg = _page;
    if (pg == null) {
      return Scaffold(
        appBar: AppBar(title: const Text('Shop')),
        body: _loading
            ? const Center(child: CircularProgressIndicator())
            : ListView(children: [
                EmptyState(icon: Icons.storefront_outlined, title: _error, actions: [OutlinedButton(onPressed: _load, child: const Text('Try again'))]),
              ]),
      );
    }
    final s = pg.shop;
    final cats = <String>[];
    for (final p in pg.products) {
      if (!cats.contains(p.category)) cats.add(p.category);
    }
    final cat = cats.contains(_cat) ? _cat : '';
    final list = pg.products.where((p) => cat.isEmpty || p.category == cat).toList();
    final sub = [
      if (s.code.isNotEmpty) s.code,
      bazaarCat(s.category).label,
      if (s.area.isNotEmpty) s.area,
      if (s.distanceM != null) fmtDistance(s.distanceM!),
    ].join(' · ');
    return Scaffold(
      appBar: AppBar(title: Text(s.name, maxLines: 1, overflow: TextOverflow.ellipsis)),
      body: RefreshIndicator(
        onRefresh: _load,
        child: ListView(
          physics: const AlwaysScrollableScrollPhysics(),
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
          children: [
            Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
              ShopLogo(logo: s.logo, name: s.name, size: 64),
              gap12,
              Expanded(
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text(s.name, style: context.tt.titleLarge),
                  Text(sub, style: TextStyle(color: c.muted)),
                  const SizedBox(height: 6),
                  Wrap(spacing: 6, runSpacing: 6, children: [
                    s.isOpen ? Pill('Open', color: c.ok) : Pill('Closed now', color: c.danger),
                    if (s.hours.isNotEmpty) Pill(s.hours, icon: Icons.schedule_rounded),
                  ]),
                ]),
              ),
            ]),
            if (s.about.isNotEmpty) ...[gap12, Text(s.about)],
            if (pg.mine) ...[gap12, const Hint('This is your shop. Customers see it like this.', icon: Icons.storefront_outlined)],
            gap16,
            if (cats.length > 1) ...[CatChips(ids: cats, value: cat, onChanged: (v) => setState(() => _cat = v)), gap12],
            if (list.isEmpty)
              const EmptyState(icon: Icons.inventory_2_outlined, title: 'No products here yet')
            else
              // the shop page's cards don't carry their shop: pass it for the cart
              ProductGrid(products: list, showShop: false, client: widget.client, cart: widget.cart, shop: CartShop(id: s.id, name: s.name)),
          ],
        ),
      ),
      bottomNavigationBar: CartBar(cart: widget.cart, client: widget.client),
    );
  }
}
