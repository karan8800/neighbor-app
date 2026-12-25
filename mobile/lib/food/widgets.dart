import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';

import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'cart.dart';
import 'models.dart';
import 'reels/food_share.dart';
import 'theme.dart';

/// Shared pieces of the food screens.

/// The one main action of a screen. Shows progress and cannot be tapped twice while it runs.
class CtaButton extends StatefulWidget {
  const CtaButton({super.key, required this.label, required this.onPressed, this.expand = true});
  final String label;
  final Future<void> Function()? onPressed;
  final bool expand;

  @override
  State<CtaButton> createState() => _CtaButtonState();
}

class _CtaButtonState extends State<CtaButton> {
  bool _busy = false;

  Future<void> _run() async {
    if (_busy || widget.onPressed == null) return;
    setState(() => _busy = true);
    try {
      await widget.onPressed!();
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final f = context.fc;
    final button = FilledButton(
      style: FilledButton.styleFrom(backgroundColor: f.cta, foregroundColor: f.onCta, disabledBackgroundColor: context.c.sunk, disabledForegroundColor: context.c.muted),
      onPressed: widget.onPressed == null ? null : _run,
      child: _busy
          ? SizedBox(width: 22, height: 22, child: CircularProgressIndicator(strokeWidth: 2.5, color: f.onCta))
          : Text(widget.label, textAlign: TextAlign.center, maxLines: 1, overflow: TextOverflow.ellipsis),
    );
    return widget.expand ? SizedBox(width: double.infinity, child: button) : button;
  }
}

/// The Indian FSSAI veg (green dot) / non-veg (brown-red triangle) mark every dish carries.
class VegMark extends StatelessWidget {
  const VegMark(this.isVeg, {super.key, this.size = 16});
  final bool isVeg;
  final double size;

  @override
  Widget build(BuildContext context) {
    final color = isVeg ? context.fc.veg : context.fc.nonVeg;
    return Semantics(
      label: isVeg ? 'Vegetarian' : 'Non-vegetarian',
      child: Container(
        width: size,
        height: size,
        decoration: BoxDecoration(border: Border.all(color: color, width: 1.5), borderRadius: BorderRadius.circular(3)),
        alignment: Alignment.center,
        child: isVeg
            ? Container(
                width: size * .46,
                height: size * .46,
                decoration: BoxDecoration(color: color, shape: BoxShape.circle),
              )
            : CustomPaint(size: Size.square(size * .5), painter: _TrianglePainter(color)),
      ),
    );
  }
}

class _TrianglePainter extends CustomPainter {
  const _TrianglePainter(this.color);
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final path = Path()
      ..moveTo(size.width / 2, 0)
      ..lineTo(size.width, size.height)
      ..lineTo(0, size.height)
      ..close();
    canvas.drawPath(path, Paint()..color = color);
  }

  @override
  bool shouldRepaint(_TrianglePainter old) => old.color != color;
}

/// A restaurant's square rounded logo uploaded from the partner panel, or its initial when none is set.
class RestaurantLogo extends StatelessWidget {
  const RestaurantLogo({super.key, required this.logo, required this.name, this.size = 36});
  final String logo;
  final String name;
  final double size;

  @override
  Widget build(BuildContext context) {
    if (logo.isNotEmpty) {
      return AuthImage(
        logo,
        width: size,
        height: size,
        radius: Rd.s,
        placeholderIcon: Icons.storefront_rounded,
      );
    }
    final f = context.fc;
    final trimmed = name.trim();
    final initial = trimmed.isEmpty ? '?' : trimmed.characters.first.toUpperCase();
    return Container(
      width: size,
      height: size,
      decoration: BoxDecoration(
        color: f.tint,
        borderRadius: BorderRadius.circular(Rd.s),
      ),
      padding: const EdgeInsets.all(2),
      alignment: Alignment.center,
      child: FittedBox(
        fit: BoxFit.scaleDown,
        child: Text(
          initial,
          style: TextStyle(color: f.onTint, fontWeight: FontWeight.w700, fontSize: size * 0.48, height: 1),
        ),
      ),
    );
  }
}

/// A dish photo, or a plain plate when the restaurant has not added one yet.
class DishImage extends StatelessWidget {
  const DishImage(this.fileId, {super.key, this.radius = Rd.m, this.width, this.height});
  final String fileId;
  final double radius;
  final double? width, height;

  @override
  Widget build(BuildContext context) {
    if (fileId.isNotEmpty) return AuthImage(fileId, radius: radius, width: width, height: height, placeholderIcon: Icons.restaurant_rounded);
    final c = context.c;
    return ClipRRect(
      borderRadius: BorderRadius.circular(radius),
      child: Container(
        width: width,
        height: height,
        color: c.sunk,
        alignment: Alignment.center,
        child: Icon(Icons.restaurant_rounded, color: c.muted, size: 28),
      ),
    );
  }
}

/// − 1 +
class QtyStepper extends StatelessWidget {
  const QtyStepper({super.key, required this.qty, required this.onChanged, this.compact = false});
  final int qty;
  final ValueChanged<int> onChanged;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final f = context.fc;
    Widget btn(IconData icon, String label, int to) => IconButton(
      onPressed: to > FoodCart.maxQty ? null : () => onChanged(to),
      icon: Icon(icon, size: 18),
      color: f.onTint,
      tooltip: label,
      constraints: BoxConstraints(minWidth: compact ? 36 : 44, minHeight: compact ? 36 : 44),
      padding: EdgeInsets.zero,
      visualDensity: VisualDensity.compact,
    );
    return Container(
      decoration: BoxDecoration(color: f.tint, borderRadius: BorderRadius.circular(Rd.pill)),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          btn(Icons.remove_rounded, 'One less', qty - 1),
          ConstrainedBox(
            constraints: const BoxConstraints(minWidth: 20),
            child: Text(
              '$qty',
              textAlign: TextAlign.center,
              style: TextStyle(color: f.onTint, fontWeight: FontWeight.w700, fontSize: 15),
            ),
          ),
          btn(Icons.add_rounded, 'One more', qty + 1),
        ],
      ),
    );
  }
}

/// "Replace items in cart?": one order is one restaurant.
Future<bool> confirmReplaceCart(BuildContext context, FoodCart cart, FoodDish dish) => confirm(
  context,
  title: 'Replace items in cart?',
  body: 'Your cart has food from ${cart.restaurantName}. One order comes from one restaurant. Replace it with ${dish.name} from ${dish.restaurantName}?',
  ok: 'Yes, replace cart',
  cancel: 'No, keep my cart',
);

/// Adds a dish to the cart, asking first when the cart holds another restaurant's food.
Future<void> addToCart(BuildContext context, FoodDish dish, {FoodCart? cart}) async {
  final c = cart ?? FoodCart.instance;
  if (!dish.orderable) return;
  if (c.needsReplace(dish)) {
    if (await confirmReplaceCart(context, c, dish)) c.replaceWith(dish);
    return;
  }
  if (!c.add(dish) && context.mounted) showToast(context, 'Your cart is full. Remove a dish to add another.');
}

/// ADD, or the stepper once the dish is in the cart, or why it cannot be ordered.
class AddButton extends StatelessWidget {
  const AddButton(this.dish, {super.key, this.cart, this.large = false});
  final FoodDish dish;
  final FoodCart? cart;
  final bool large;

  @override
  Widget build(BuildContext context) {
    final c = cart ?? FoodCart.instance;
    return ListenableBuilder(
      listenable: c,
      builder: (context, _) {
        if (!dish.orderable) {
          return Text(dish.available ? 'Closed now' : 'Not available', style: TextStyle(color: context.c.muted, fontWeight: FontWeight.w600, fontSize: 13));
        }
        final qty = c.restaurantId == dish.restaurantId ? c.qtyOf(dish.id) : 0;
        if (qty > 0) return QtyStepper(qty: qty, compact: !large, onChanged: (q) => c.setQty(dish, q));
        if (large) return CtaButton(label: 'ADD TO CART', expand: false, onPressed: () => addToCart(context, dish, cart: c));
        final col = context.c;
        return FilledButton(
          style: FilledButton.styleFrom(
            backgroundColor: col.accent,
            foregroundColor: col.onAccent,
            minimumSize: const Size(64, 34),
            tapTargetSize: MaterialTapTargetSize.shrinkWrap,
            padding: const EdgeInsets.symmetric(horizontal: Sp.x3),
            shape: const StadiumBorder(),
            textStyle: const TextStyle(fontFamily: 'DMSans', fontWeight: FontWeight.w700, fontSize: 13),
          ),
          onPressed: () => addToCart(context, dish, cart: c),
          child: const Text('ADD +'),
        );
      },
    );
  }
}

/// A gallery card: clean square photo, veg/non-veg mark beside name + portion pill, restaurant, price and ADD +.
class DishCard extends StatelessWidget {
  const DishCard(this.dish, {super.key, required this.onTap, this.cart});
  final FoodDish dish;
  final VoidCallback onTap;
  final FoodCart? cart;

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final portion = dish.portion.trim();
    final restaurant = dish.restaurantName.trim();
    final stacked = MediaQuery.textScalerOf(context).scale(1) > 1.35;
    final portionPill = portion.isEmpty
        ? null
        : Container(
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
            decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(Rd.pill)),
            child: Text(
              portion,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: tt.labelSmall?.copyWith(color: c.muted, fontWeight: FontWeight.w600),
            ),
          );
    return Opacity(
      opacity: dish.orderable ? 1 : .55,
      child: Material(
        color: c.surface,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(Rd.l),
          side: BorderSide(color: c.line),
        ),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: onTap,
          child: Padding(
            padding: const EdgeInsets.all(Sp.x2),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                AspectRatio(aspectRatio: 1, child: DishImage(dish.photo, radius: Rd.m)),
                const SizedBox(height: Sp.x2),
                if (stacked) ...[
                  Row(
                    children: [
                      VegMark(dish.isVeg, size: 14),
                      const SizedBox(width: 5),
                      Expanded(
                        child: Text(dish.name, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.titleSmall),
                      ),
                    ],
                  ),
                  if (portionPill != null) ...[const SizedBox(height: 3), portionPill],
                ] else
                  Row(
                    children: [
                      VegMark(dish.isVeg, size: 14),
                      const SizedBox(width: 5),
                      Expanded(
                        child: Text(dish.name, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.titleSmall),
                      ),
                      if (portionPill != null) ...[
                        const SizedBox(width: 5),
                        ConstrainedBox(constraints: const BoxConstraints(maxWidth: 56), child: portionPill),
                      ],
                    ],
                  ),
                if (restaurant.isNotEmpty) ...[
                  const SizedBox(height: 3),
                  Row(
                    children: [
                      Icon(Icons.storefront_outlined, size: 13, color: c.warn),
                      const SizedBox(width: 4),
                      Expanded(
                        child: Text(
                          restaurant,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: tt.bodySmall?.copyWith(color: c.warn, fontWeight: FontWeight.w500),
                        ),
                      ),
                      const SizedBox(width: 4),
                      Semantics(
                        button: true,
                        label: 'Share ${dish.name}',
                        child: InkWell(
                          borderRadius: BorderRadius.circular(Rd.pill),
                          onTap: () => unawaited(FoodShare.shareDish(context, dish)),
                          child: Padding(
                            padding: const EdgeInsets.all(1),
                            child: Icon(Icons.share_outlined, size: 15, color: c.muted),
                          ),
                        ),
                      ),
                    ],
                  ),
                ],
                const Spacer(),
                Row(
                  crossAxisAlignment: CrossAxisAlignment.center,
                  children: [
                    // Price is never truncated; ADD + / stepper scales down only on very tight widths.
                    Text(rupees(dish.pricePaise), maxLines: 1, style: tt.titleMedium),
                    const SizedBox(width: Sp.x2),
                    Expanded(
                      child: FittedBox(fit: BoxFit.scaleDown, alignment: Alignment.centerRight, child: AddButton(dish, cart: cart)),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// The grid every dish list uses: two cards a row on a phone, more on a wide screen, sized tightly to the
/// square photo so cards never waste vertical space or overflow on wider phones.
SliverGridDelegate dishGrid(BuildContext context) {
  final scale = MediaQuery.textScalerOf(context).scale(1).clamp(1.0, 2.0);
  final gridW = math.max(0.0, MediaQuery.sizeOf(context).width - Sp.side * 2);
  final cols = math.max(1, (gridW / (220 + Sp.x3)).ceil());
  final cardW = (gridW - Sp.x3 * (cols - 1)) / cols;
  final photoH = math.max(96.0, cardW - Sp.x2 * 2);
  final stacked = scale > 1.35;
  final textH = stacked ? 56 * scale + 6 : 42 * scale;
  final bottomH = math.max(36.0, 24 * scale);
  final chrome = stacked ? 38.0 : 34.0;
  return SliverGridDelegateWithMaxCrossAxisExtent(
    maxCrossAxisExtent: 220,
    mainAxisSpacing: Sp.x3,
    crossAxisSpacing: Sp.x3,
    mainAxisExtent: photoH + chrome + textH + bottomH,
  );
}

/// A menu row: text on the left, photo and ADD on the right.
class DishRow extends StatelessWidget {
  const DishRow(this.dish, {super.key, required this.onTap, this.cart});
  final FoodDish dish;
  final VoidCallback onTap;
  final FoodCart? cart;

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    return Opacity(
      opacity: dish.orderable ? 1 : .55,
      child: InkWell(
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.symmetric(vertical: Sp.x3),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    VegMark(dish.isVeg),
                    const SizedBox(height: 6),
                    Text(dish.name, style: tt.titleMedium),
                    const SizedBox(height: 2),
                    Text('${rupees(dish.pricePaise)} · ${dish.portion}', style: tt.bodyMedium),
                    if (dish.description.isNotEmpty) ...[
                      const SizedBox(height: 4),
                      Text(dish.description, maxLines: 2, overflow: TextOverflow.ellipsis, style: tt.bodySmall?.copyWith(color: c.muted)),
                    ],
                  ],
                ),
              ),
              const SizedBox(width: Sp.x3),
              Column(
                children: [
                  DishImage(dish.photo, width: 104, height: 84),
                  const SizedBox(height: Sp.x2),
                  AddButton(dish, cart: cart),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// "2 items · ₹288 · View cart", shown above the tab bar while the cart holds something.
class CartBar extends StatelessWidget {
  const CartBar({super.key, required this.onOpen, this.cart});
  final VoidCallback onOpen;
  final FoodCart? cart;

  @override
  Widget build(BuildContext context) {
    final cart = this.cart ?? FoodCart.instance;
    return ListenableBuilder(
      listenable: cart,
      builder: (context, _) {
        if (cart.isEmpty) return const SizedBox.shrink();
        final dark = Theme.of(context).brightness == Brightness.dark;
        final bg = dark ? context.c.sunk : context.c.ink, fg = dark ? context.c.ink : context.c.bg;
        final n = cart.count;
        return Padding(
          padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x2),
          child: Material(
            color: bg,
            borderRadius: BorderRadius.circular(Rd.l),
            child: InkWell(
              borderRadius: BorderRadius.circular(Rd.l),
              onTap: onOpen,
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: Sp.x4, vertical: Sp.x3),
                child: Row(
                  children: [
                    Expanded(
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            '$n ${n == 1 ? 'item' : 'items'} · ${rupees(cart.itemTotalPaise)}',
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(color: fg, fontWeight: FontWeight.w700, fontSize: 15),
                          ),
                          Text(
                            'From ${cart.restaurantName}',
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(color: fg.withValues(alpha: .75), fontSize: 12.5),
                          ),
                        ],
                      ),
                    ),
                    Text('View cart', style: TextStyle(color: fg, fontWeight: FontWeight.w700)),
                    Icon(Icons.chevron_right_rounded, color: fg),
                  ],
                ),
              ),
            ),
          ),
        );
      },
    );
  }
}

/// The bill, line by line. Nothing is hidden: what is listed is what is charged.
class BillCard extends StatelessWidget {
  const BillCard(this.bill, {super.key, this.totalLabel = 'To pay', this.refundedPaise = 0});
  final FoodBill bill;
  final String totalLabel;
  final int refundedPaise;

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    Widget line(String k, int paise, {bool bold = false, Color? color}) => Padding(
      padding: const EdgeInsets.symmetric(vertical: 5),
      child: Row(
        children: [
          Expanded(
            child: Text(k, style: (bold ? tt.titleSmall : tt.bodyMedium)?.copyWith(color: color ?? (bold ? c.ink : c.muted))),
          ),
          Text(rupees(paise), style: (bold ? tt.titleSmall : tt.bodyMedium)?.copyWith(color: color)),
        ],
      ),
    );
    return FoodCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('Bill details', style: tt.titleMedium),
          const SizedBox(height: Sp.x2),
          line('Item total', bill.itemTotal),
          if (bill.foodTax > 0) line('GST on food', bill.foodTax),
          line('Delivery fee', bill.deliveryFee),
          line('Platform fee', bill.platformFee),
          if (bill.platformGst > 0) line('GST on platform fee', bill.platformGst),
          if (bill.tip > 0) line('Tip for your delivery partner', bill.tip),
          const Divider(height: Sp.x4),
          line(totalLabel, bill.toPay, bold: true),
          if (refundedPaise > 0) line('Refunded', refundedPaise, color: c.ok),
        ],
      ),
    );
  }
}

/// A white card with the design's radius and padding.
class FoodCard extends StatelessWidget {
  const FoodCard({super.key, required this.child, this.padding = const EdgeInsets.all(Sp.x4)});
  final Widget child;
  final EdgeInsetsGeometry padding;

  @override
  Widget build(BuildContext context) => Container(
    width: double.infinity,
    decoration: BoxDecoration(color: context.c.surface, borderRadius: BorderRadius.circular(Rd.l)),
    padding: padding,
    child: child,
  );
}

/// A small rounded label ("ON THE WAY", "ORDER ND-100042").
class Tag extends StatelessWidget {
  const Tag(this.text, {super.key, this.color});
  final String text;
  final Color? color;

  @override
  Widget build(BuildContext context) {
    final f = context.fc;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: Sp.x3, vertical: 6),
      decoration: BoxDecoration(color: color?.withValues(alpha: .14) ?? f.tint, borderRadius: BorderRadius.circular(Rd.pill)),
      child: Text(
        text.toUpperCase(),
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
        style: TextStyle(color: color ?? f.onTint, fontWeight: FontWeight.w700, fontSize: 11.5, letterSpacing: .3),
      ),
    );
  }
}

/// Loading, or what went wrong with a way to try again.
class LoadState extends StatelessWidget {
  const LoadState({super.key, this.error, this.onRetry});
  final String? error;
  final VoidCallback? onRetry;

  @override
  Widget build(BuildContext context) {
    if (error == null) return const Center(child: Padding(padding: EdgeInsets.all(Sp.x8), child: CircularProgressIndicator()));
    return Center(
      child: Padding(
        padding: const EdgeInsets.all(Sp.x8),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(Icons.cloud_off_rounded, size: 40, color: context.c.muted),
            const SizedBox(height: Sp.x3),
            Text(error!, textAlign: TextAlign.center),
            if (onRetry != null) ...[const SizedBox(height: Sp.x3), OutlinedButton(onPressed: onRetry, child: const Text('Try again'))],
          ],
        ),
      ),
    );
  }
}

/// A message for an empty or unavailable state, with one optional action.
class FoodEmpty extends StatelessWidget {
  const FoodEmpty({super.key, required this.icon, required this.title, this.body = '', this.action, this.onAction});
  final IconData icon;
  final String title, body;
  final String? action;
  final VoidCallback? onAction;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.symmetric(horizontal: Sp.x8, vertical: Sp.x8),
    child: Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(icon, size: 44, color: context.c.muted),
        const SizedBox(height: Sp.x3),
        Text(title, textAlign: TextAlign.center, style: context.tt.titleMedium),
        if (body.isNotEmpty) ...[
          const SizedBox(height: 6),
          Text(body, textAlign: TextAlign.center, style: context.tt.bodyMedium?.copyWith(color: context.c.muted)),
        ],
        if (action != null) ...[const SizedBox(height: Sp.x4), FilledButton(onPressed: onAction, child: Text(action!))],
      ],
    ),
  );
}
