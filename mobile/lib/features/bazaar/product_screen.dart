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

/// One product (GET /products/{id}): photos, price, details, its shop and "Add to cart".
class ProductScreen extends StatefulWidget {
  const ProductScreen({super.key, required this.id, this.client, this.cart});
  final String id;
  final BazaarClient? client;
  final Cart? cart;
  @override
  State<ProductScreen> createState() => _ProductScreenState();
}

class _ProductScreenState extends State<ProductScreen> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  ProductCard? _p;
  String _error = '';
  bool _loading = true;
  final _pager = PageController();
  int _page = 0;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void dispose() {
    _pager.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = '';
    });
    try {
      final p = await _client.product(widget.id);
      if (!mounted) return;
      setState(() {
        _p = p;
        _loading = false;
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _error = e.status == 404 ? 'This product is not available right now.' : e.message;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final p = _p;
    return Scaffold(
      appBar: AppBar(title: Text(p?.name ?? 'Product', maxLines: 1, overflow: TextOverflow.ellipsis)),
      body: p == null
          ? (_loading
              ? const Center(child: CircularProgressIndicator())
              : ListView(children: [
                  EmptyState(icon: Icons.inventory_2_outlined, title: _error, actions: [OutlinedButton(onPressed: _load, child: const Text('Try again'))]),
                ]))
          : ListView(
              padding: const EdgeInsets.only(bottom: 24),
              children: [
                _photos(p),
                Padding(
                  padding: const EdgeInsets.fromLTRB(16, 14, 16, 0),
                  child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
                    if (p.brand.isNotEmpty)
                      Text(p.brand.toUpperCase(), style: TextStyle(color: c.muted, fontWeight: FontWeight.w800, fontSize: 12, letterSpacing: .6)),
                    Text(p.name, style: context.tt.titleLarge),
                    if (p.unit.isNotEmpty) Text(p.unit, style: TextStyle(color: c.muted)),
                    gap8,
                    PriceLine(price: p.price, mrp: p.mrp, big: true),
                    gap8,
                    Align(
                      alignment: Alignment.centerLeft,
                      child: p.inStock ? Pill('In stock', color: c.ok, icon: Icons.check_rounded) : Pill('Out of stock', color: c.danger),
                    ),
                    gap8,
                    Text('${bazaarCat(p.category).emoji} ${bazaarCat(p.category).label}', style: TextStyle(color: c.muted)),
                    if (p.details.isNotEmpty) ...[
                      gap16,
                      const FieldLabel('Details'),
                      gap8,
                      Text(p.details),
                    ],
                    if (p.shop != null) ...[
                      gap16,
                      const FieldLabel('Sold by'),
                      gap8,
                      _ShopCardRow(shop: p.shop!, onTap: () => openShop(context, p.shop!.id, client: widget.client, cart: widget.cart)),
                    ],
                    gap24,
                    // "Add to cart", then − 1 + (out of stock stays disabled)
                    CartStepper(product: p, cart: widget.cart, big: true),
                  ]),
                ),
              ],
            ),
      bottomNavigationBar: CartBar(cart: widget.cart, client: widget.client),
    );
  }

  Widget _photos(ProductCard p) {
    final c = context.c;
    final photos = p.photos;
    if (photos.isEmpty) {
      return AspectRatio(
        aspectRatio: 4 / 3,
        child: Container(color: c.sunk, alignment: Alignment.center, child: Text(bazaarCat(p.category).emoji, style: const TextStyle(fontSize: 72))),
      );
    }
    return AspectRatio(
      aspectRatio: 1,
      child: Stack(children: [
        LayoutBuilder(
          builder: (ctx, box) => PageView.builder(
            controller: _pager,
            itemCount: photos.length,
            onPageChanged: (i) => setState(() => _page = i),
            itemBuilder: (ctx, i) => GestureDetector(
              onTap: () => openPhoto(context, photos[i]),
              child: AuthImage(photos[i], radius: 0, width: box.maxWidth, height: box.maxHeight, fit: BoxFit.contain),
            ),
          ),
        ),
        if (photos.length > 1)
          Positioned(
            bottom: 10,
            left: 0,
            right: 0,
            child: Row(mainAxisAlignment: MainAxisAlignment.center, children: [
              for (var i = 0; i < photos.length; i++)
                Container(
                  width: i == _page ? 18 : 7,
                  height: 7,
                  margin: const EdgeInsets.symmetric(horizontal: 3),
                  decoration: BoxDecoration(color: i == _page ? c.accent : Colors.black26, borderRadius: BorderRadius.circular(99)),
                ),
            ]),
          ),
        if (!p.inStock)
          Positioned(
            left: 10,
            top: 10,
            child: Container(
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
              decoration: BoxDecoration(color: Colors.black54, borderRadius: BorderRadius.circular(99)),
              child: const Text('Out of stock', style: TextStyle(color: Colors.white, fontWeight: FontWeight.w800)),
            ),
          ),
      ]),
    );
  }
}

class _ShopCardRow extends StatelessWidget {
  const _ShopCardRow({required this.shop, required this.onTap});
  final ShopCard shop;
  final VoidCallback onTap;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final s = shop;
    final sub = [
      if (s.code.isNotEmpty) s.code,
      bazaarCat(s.category).label,
      if (s.area.isNotEmpty) s.area,
      if (s.distanceM != null) fmtDistance(s.distanceM!),
    ].join(' · ');
    return Card(
      margin: EdgeInsets.zero,
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Row(children: [
            ShopLogo(logo: s.logo, name: s.name, size: 44),
            gap12,
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text(s.name, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w800)),
                Text(sub, maxLines: 2, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 13)),
                if (!s.isOpen) Text('Closed now', style: TextStyle(color: c.danger, fontSize: 12.5, fontWeight: FontWeight.w700)),
              ]),
            ),
            const Icon(Icons.chevron_right_rounded),
          ]),
        ),
      ),
    );
  }
}
