import 'package:flutter/material.dart';

import '../../core/format.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'bazaar_api.dart';
import 'bazaar_models.dart';
import 'cart.dart';
import 'cart_screen.dart';

// The cart's buttons: "Add" / the + − stepper on product cards and pages, the sticky bar at the
// bottom of the bazaar screens, and the "Start a new cart?" question.

/// Puts one of [p] in the cart. When the cart holds another shop's items it asks
/// "Your cart has items from `<shop>`. Start a new cart?" first. Returns true when something was added.
Future<bool> addToCart(BuildContext context, ProductCard p, CartShop shop, {Cart? cart}) async {
  final c = cart ?? Cart.instance;
  switch (c.add(p, shop)) {
    case CartAddResult.added:
      return true;
    case CartAddResult.tooMany:
      showToast(context, 'You can order up to $cartMaxLines different items at once.');
      return false;
    case CartAddResult.maxQty:
      showToast(context, 'You can order up to $cartMaxQty of one item.');
      return false;
    case CartAddResult.otherShop:
      final ok = await confirm(
        context,
        title: 'Start a new cart?',
        body: 'Your cart has items from ${c.shop?.name ?? 'another shop'}. Start a new cart?',
        ok: 'Start new cart',
        cancel: 'Keep cart',
      );
      if (!ok) return false;
      c.startNew(p, shop);
      return true;
  }
}

/// The shop a product belongs to, for the cart: the card's own shop, or the page's shop.
CartShop? cartShopOf(ProductCard p, [CartShop? fallback]) {
  final s = p.shop;
  if (s != null) return CartShop(id: s.id, name: s.name);
  return fallback;
}

/// "Add" when the product isn't in the cart, else "− 2 +". Out of stock: disabled "Add".
class CartStepper extends StatelessWidget {
  const CartStepper({super.key, required this.product, this.shop, this.cart, this.big = false});
  final ProductCard product;

  /// Where the product is sold when the card doesn't carry its shop (the shop page).
  final CartShop? shop;
  final Cart? cart;

  /// The full-width version on the product page.
  final bool big;

  @override
  Widget build(BuildContext context) {
    final cart = this.cart ?? Cart.instance;
    final c = context.c;
    final shop = cartShopOf(product, this.shop);
    final h = big ? 48.0 : 34.0;
    return ListenableBuilder(
      listenable: cart,
      builder: (context, _) {
        final qty = shop != null && cart.shop?.id == shop.id ? cart.qtyOf(product.id) : 0;
        if (qty == 0) {
          // "Add": disabled while out of stock (or when the card doesn't know its shop)
          return SizedBox(
            height: h,
            width: big ? double.infinity : null,
            child: FilledButton.tonal(
              style: FilledButton.styleFrom(
                padding: EdgeInsets.symmetric(horizontal: big ? 20 : 14),
                minimumSize: Size(big ? 64 : 64, h),
                backgroundColor: c.accent.withValues(alpha: .14),
                foregroundColor: c.accent,
                textStyle: TextStyle(fontWeight: FontWeight.w800, fontSize: big ? 16 : 13.5),
              ),
              onPressed: shop == null || !product.inStock ? null : () => addToCart(context, product, shop, cart: cart),
              child: Text(big ? 'Add to cart' : 'Add'),
            ),
          );
        }
        Widget btn(IconData icon, String tip, VoidCallback onTap) => SizedBox(
              width: h,
              height: h,
              child: IconButton(
                tooltip: tip,
                padding: EdgeInsets.zero,
                iconSize: big ? 22 : 18,
                color: c.onAccent,
                onPressed: onTap,
                icon: Icon(icon),
              ),
            );
        return Container(
          height: h,
          width: big ? double.infinity : null,
          decoration: BoxDecoration(color: c.accent, borderRadius: BorderRadius.circular(big ? 12 : 9)),
          child: Row(mainAxisSize: MainAxisSize.min, mainAxisAlignment: MainAxisAlignment.center, children: [
            btn(Icons.remove_rounded, 'Remove one', () => cart.setQty(product.id, qty - 1)),
            ConstrainedBox(
              constraints: BoxConstraints(minWidth: big ? 40 : 24),
              child: Text(
                '$qty',
                textAlign: TextAlign.center,
                style: TextStyle(color: c.onAccent, fontWeight: FontWeight.w900, fontSize: big ? 17 : 14, fontFeatures: const [FontFeature.tabularFigures()]),
              ),
            ),
            btn(Icons.add_rounded, 'Add one', () => addToCart(context, product, shop!, cart: cart)),
          ]),
        );
      },
    );
  }
}

/// The bar at the bottom of the bazaar screens while the cart has items:
/// "3 items · ₹273" and "View cart". Nothing when the cart is empty.
class CartBar extends StatelessWidget {
  const CartBar({super.key, this.cart, this.client});
  final Cart? cart;
  final BazaarClient? client;

  @override
  Widget build(BuildContext context) {
    final cart = this.cart ?? Cart.instance;
    final c = context.c;
    return ListenableBuilder(
      listenable: cart,
      builder: (context, _) {
        if (cart.isEmpty) return const SizedBox.shrink();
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
                onTap: () => openCart(context, cart: cart, client: client),
                child: Padding(
                  padding: const EdgeInsets.fromLTRB(16, 12, 12, 12),
                  child: Row(children: [
                    Icon(Icons.shopping_bag_outlined, color: c.onAccent),
                    gap12,
                    Expanded(
                      child: Text(
                        '$n ${plural(n, 'item', 'items')} · ${inr(cart.total)}',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(color: c.onAccent, fontWeight: FontWeight.w800, fontSize: 15),
                      ),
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
