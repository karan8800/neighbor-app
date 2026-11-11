import 'package:flutter/material.dart';

import '../../core/format.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'bazaar_api.dart';
import 'bazaar_models.dart';
import 'cart.dart';
import 'cart_widgets.dart';
import 'product_screen.dart';
import 'shop_screen.dart';

/// Opens a product page.
Future<void> openProduct(BuildContext context, String id, {BazaarClient? client, Cart? cart}) =>
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => ProductScreen(id: id, client: client, cart: cart)));

/// Opens a shop page.
Future<void> openShop(BuildContext context, String id, {BazaarClient? client, Cart? cart}) =>
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => ShopScreen(id: id, client: client, cart: cart)));

/// The shop's logo, or its first letter in a coloured circle.
class ShopLogo extends StatelessWidget {
  const ShopLogo({super.key, required this.logo, required this.name, this.size = 48});
  final String logo, name;
  final double size;
  @override
  Widget build(BuildContext context) {
    if (logo.isNotEmpty) {
      return AuthImage(logo, width: size, height: size, radius: size / 2, placeholderIcon: Icons.storefront_outlined);
    }
    final letter = name.isEmpty ? '?' : name.characters.first.toUpperCase();
    return CircleAvatar(
      radius: size / 2,
      backgroundColor: avatarColor(name),
      child: Text(letter, style: TextStyle(color: Colors.white, fontWeight: FontWeight.w800, fontSize: size * .42)),
    );
  }
}

/// ₹price, MRP struck through and "% off".
class PriceLine extends StatelessWidget {
  const PriceLine({super.key, required this.price, this.mrp, this.big = false});
  final int price;
  final int? mrp;
  final bool big;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final off = discountPct(price, mrp);
    return Wrap(spacing: 6, crossAxisAlignment: WrapCrossAlignment.center, children: [
      Text(inr(price), style: TextStyle(fontWeight: FontWeight.w900, fontSize: big ? 24 : 16, fontFeatures: const [FontFeature.tabularFigures()])),
      if (mrp != null && mrp! > price)
        Text(inr(mrp!), style: TextStyle(color: c.muted, decoration: TextDecoration.lineThrough, fontSize: big ? 15 : 12.5)),
      if (off > 0) Text('$off% off', style: TextStyle(color: c.ok, fontWeight: FontWeight.w800, fontSize: big ? 15 : 12.5)),
    ]);
  }
}

/// One product in a grid: photo, name, unit, price, MRP, the shop's distance and the cart's
/// "Add" / stepper.
class ProductTile extends StatelessWidget {
  const ProductTile({super.key, required this.product, this.showShop = true, this.onOpen, this.client, this.shop, this.cart});
  final ProductCard product;
  final bool showShop;
  final VoidCallback? onOpen;
  final BazaarClient? client;

  /// The shop the product is sold by when the card doesn't say (the shop page).
  final CartShop? shop;
  final Cart? cart;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final p = product;
    final shop = p.shop;
    final shopLine = [
      if (shop != null) shop.name,
      if (shop?.distanceM != null) fmtDistance(shop!.distanceM!),
    ].join(' · ');
    final card = Card(
      margin: EdgeInsets.zero,
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: () {
          onOpen?.call();
          openProduct(context, p.id, client: client, cart: cart);
        },
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          AspectRatio(
            aspectRatio: 1,
            child: Stack(fit: StackFit.expand, children: [
              if (p.photo.isNotEmpty)
                LayoutBuilder(builder: (ctx, box) => AuthImage(p.photo, radius: 0, width: box.maxWidth, height: box.maxHeight))
              else
                Container(color: c.sunk, alignment: Alignment.center, child: Text(bazaarCat(p.category).emoji, style: const TextStyle(fontSize: 40))),
              if (p.off > 0)
                Positioned(
                  left: 6,
                  top: 6,
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                    decoration: BoxDecoration(color: const Color(0xFF1D7A4B), borderRadius: BorderRadius.circular(99)),
                    child: Text('${p.off}% off', style: const TextStyle(color: Colors.white, fontWeight: FontWeight.w800, fontSize: 11)),
                  ),
                ),
              if (!p.inStock)
                Container(
                  color: Colors.black45,
                  alignment: Alignment.center,
                  child: const Text('Out of stock', style: TextStyle(color: Colors.white, fontWeight: FontWeight.w800)),
                ),
            ]),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(10, 8, 10, 10),
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(p.name, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700, height: 1.2)),
              if (p.unit.isNotEmpty) Text(p.unit, maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 12.5)),
              const SizedBox(height: 4),
              PriceLine(price: p.price, mrp: p.mrp),
              if (showShop && shopLine.isNotEmpty)
                Padding(
                  padding: const EdgeInsets.only(top: 2),
                  child: Text(shopLine, maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 12)),
                ),
              const SizedBox(height: 8),
              Align(alignment: Alignment.centerLeft, child: CartStepper(product: p, shop: this.shop, cart: cart)),
            ]),
          ),
        ]),
      ),
    );
    // out of stock: the card is dimmed and its "Add" stays disabled
    return p.inStock ? card : Opacity(opacity: .62, child: card);
  }
}

/// Two products per row; each card takes its natural height (no overflow with big text).
class ProductGrid extends StatelessWidget {
  const ProductGrid({super.key, required this.products, this.showShop = true, this.onOpen, this.client, this.shop, this.cart});
  final List<ProductCard> products;
  final bool showShop;
  final void Function(ProductCard p)? onOpen;
  final BazaarClient? client;
  final CartShop? shop;
  final Cart? cart;
  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(builder: (ctx, box) {
      const gap = 10.0;
      final w = ((box.maxWidth - gap) / 2).floorToDouble();
      return Wrap(spacing: gap, runSpacing: gap, children: [
        for (final p in products)
          SizedBox(
            width: w,
            child: ProductTile(key: ValueKey(p.id), product: p, showShop: showShop, client: client, shop: shop, cart: cart, onOpen: onOpen == null ? null : () => onOpen!(p)),
          ),
      ]);
    });
  }
}

/// A shop in the "Shops near you" row.
class ShopChip extends StatelessWidget {
  const ShopChip({super.key, required this.shop, this.width = 132, this.onOpen, this.client, this.cart});
  final ShopCard shop;
  final double width;
  final VoidCallback? onOpen;
  final BazaarClient? client;
  final Cart? cart;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final s = shop;
    return SizedBox(
      width: width,
      child: Card(
        margin: EdgeInsets.zero,
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: () {
            onOpen?.call();
            openShop(context, s.id, client: client, cart: cart);
          },
          child: Padding(
            padding: const EdgeInsets.all(10),
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              ShopLogo(logo: s.logo, name: s.name, size: 44),
              const SizedBox(height: 6),
              Text(s.name, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w800)),
              Text(bazaarCat(s.category).label, maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 12)),
              if (s.code.isNotEmpty)
                Text(s.code, maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.sell, fontSize: 12, fontWeight: FontWeight.w800, letterSpacing: .4)),
              Text(
                [if (s.distanceM != null) fmtDistance(s.distanceM!), if (!s.isOpen) 'Closed now'].join(' · '),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(color: s.isOpen ? c.muted : c.danger, fontSize: 12, fontWeight: s.isOpen ? FontWeight.w400 : FontWeight.w700),
              ),
            ]),
          ),
        ),
      ),
    );
  }
}

/// The shop's NeighborDoor code, large, as the seller writes it on the board outside the shop.
class ShopCodeBoard extends StatelessWidget {
  const ShopCodeBoard({super.key, required this.code});
  final String code;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
      decoration: BoxDecoration(
        color: c.sell.withValues(alpha: .08),
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: c.sell.withValues(alpha: .6), width: 1.5),
      ),
      child: Column(children: [
        Text('YOUR NEIGHBORDOOR CODE', style: TextStyle(color: c.muted, fontSize: 11, fontWeight: FontWeight.w700, letterSpacing: .8)),
        FittedBox(
          fit: BoxFit.scaleDown,
          child: Text(code, style: TextStyle(color: c.sell, fontSize: 30, fontWeight: FontWeight.w900, letterSpacing: 1.5)),
        ),
        const SizedBox(height: 2),
        Text(
          'Write it on the board outside your shop. Riders find your shop by it, and customers can search it.',
          textAlign: TextAlign.center,
          style: TextStyle(color: c.muted, fontSize: 12.5),
        ),
      ]),
    );
  }
}

/// A horizontal row of shops.
class ShopRow extends StatelessWidget {
  const ShopRow({super.key, required this.shops, this.onOpen, this.client, this.cart});
  final List<ShopCard> shops;
  final void Function(ShopCard s)? onOpen;
  final BazaarClient? client;
  final Cart? cart;
  @override
  Widget build(BuildContext context) {
    // tall enough for the text at 1.3x font scale
    final scale = MediaQuery.textScalerOf(context).scale(1).clamp(1.0, 1.6);
    return SizedBox(
      height: 64 + 70 * scale,
      child: ListView.separated(
        scrollDirection: Axis.horizontal,
        itemCount: shops.length,
        separatorBuilder: (_, _) => gap8,
        itemBuilder: (ctx, i) => ShopChip(shop: shops[i], client: client, cart: cart, onOpen: onOpen == null ? null : () => onOpen!(shops[i])),
      ),
    );
  }
}

/// A category tile: emoji and label.
class CategoryTile extends StatelessWidget {
  const CategoryTile({super.key, required this.cat, required this.onTap, this.width = 76});
  final BazaarCat cat;
  final VoidCallback onTap;
  final double width;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return SizedBox(
      width: width,
      child: InkWell(
        borderRadius: BorderRadius.circular(14),
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.symmetric(vertical: 6, horizontal: 2),
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            Container(
              width: 52,
              height: 52,
              alignment: Alignment.center,
              decoration: BoxDecoration(color: c.accent.withValues(alpha: .10), borderRadius: BorderRadius.circular(16)),
              child: Text(cat.emoji, style: const TextStyle(fontSize: 26)),
            ),
            const SizedBox(height: 4),
            Text(cat.label, textAlign: TextAlign.center, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontSize: 11.5, fontWeight: FontWeight.w600, height: 1.15)),
          ]),
        ),
      ),
    );
  }
}

/// Category chips for filtering (with "All").
class CatChips extends StatelessWidget {
  const CatChips({super.key, required this.ids, required this.value, required this.onChanged});
  final List<String> ids;
  final String value;
  final ValueChanged<String> onChanged;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return SingleChildScrollView(
      scrollDirection: Axis.horizontal,
      child: Row(children: [
        for (final id in ['', ...ids])
          Padding(
            padding: const EdgeInsets.only(right: 8),
            child: ChoiceChip(
              label: Text(id.isEmpty ? 'All' : '${bazaarCat(id).emoji} ${bazaarCat(id).label}'),
              selected: value == id,
              selectedColor: c.accent.withValues(alpha: .18),
              onSelected: (_) => onChanged(id),
            ),
          ),
      ]),
    );
  }
}
