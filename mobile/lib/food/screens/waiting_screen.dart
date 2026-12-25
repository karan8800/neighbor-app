import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../features/maps/map_bits.dart';
import '../../features/support/support_screen.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../api.dart';
import '../cart.dart';
import '../models.dart';
import '../reels/make_reel_screen.dart';
import '../session.dart';
import '../theme.dart';
import '../widgets.dart';
import 'cart_screen.dart';
import 'orders_screen.dart';
import 'pay_screen.dart';

/// "7:45 pm"
String foodClock(BuildContext context, DateTime t) => TimeOfDay.fromDateTime(t).format(context);

/// Puts an earlier order's dishes back in the cart. Prices and availability are checked again by the
/// server's quote in the cart.
Future<void> reorder(BuildContext context, FoodOrder o, {FoodCart? cart}) async {
  final c = cart ?? FoodCart.instance;
  final dishes = [
    for (final i in o.items)
      if (!i.removed && i.itemId.isNotEmpty)
        (
          FoodDish(
            id: i.itemId,
            name: i.name,
            pricePaise: i.totalPaise ~/ i.qty,
            isVeg: i.isVeg,
            portion: i.portion,
            restaurantId: o.restaurantId,
            restaurantName: o.restaurantName,
          ),
          i.qty,
        ),
  ];
  if (dishes.isEmpty || o.restaurantId.isEmpty) {
    showToast(context, "These dishes can't be ordered again.");
    return;
  }
  if (c.needsReplace(dishes.first.$1) && !await confirmReplaceCart(context, c, dishes.first.$1)) return;
  c.clear();
  for (final (d, q) in dishes) {
    c.setQty(d, q);
  }
  if (context.mounted) openCart(context);
}

/// The Waiting tab: the order in progress, from payment to the door.
class FoodWaitingScreen extends StatefulWidget {
  const FoodWaitingScreen({super.key, this.api, this.session});
  final FoodApi? api;
  final FoodSession? session;

  @override
  State<FoodWaitingScreen> createState() => _FoodWaitingScreenState();
}

class _FoodWaitingScreenState extends State<FoodWaitingScreen> {
  late final FoodApi _api = widget.api ?? FoodApi.instance;
  late final FoodSession _session = widget.session ?? FoodSession.instance;
  Timer? _tick;

  @override
  void initState() {
    super.initState();
    _session.addListener(_onSession);
    _onSession();
  }

  @override
  void dispose() {
    _session.removeListener(_onSession);
    _tick?.cancel();
    super.dispose();
  }

  void _onSession() {
    // a countdown runs only while the customer has a choice to make
    final counting = _session.active?.awaitingChoice ?? false;
    if (counting && _tick == null) {
      _tick = Timer.periodic(const Duration(seconds: 1), (_) {
        if (mounted) setState(() {});
      });
    } else if (!counting) {
      _tick?.cancel();
      _tick = null;
    }
    if (mounted) setState(() {});
  }

  Future<void> _do(Future<FoodOrder> Function() call, {String? success}) async {
    try {
      final o = await call();
      _session.follow(o);
      if (mounted && success != null) showToast(context, success);
    } on ApiException catch (e) {
      if (!mounted || e.isAuthLost) return;
      showToast(context, e.message);
      unawaited(_session.refreshActive());
    }
  }

  Future<void> _cancel(FoodOrder o) async {
    final back = o.cancelRefundPaise;
    final body = o.awaitingPayment
        ? 'Nothing has been charged.'
        : back == null
        ? 'Your refund is worked out when you cancel.'
        : back >= o.bill.toPay
        ? 'You get the full ${rupees(back)} back.'
        : back > 0
        ? 'The food is already being cooked, so you get ${rupees(back)} back out of ${rupees(o.bill.toPay)}.'
        : 'The food is already being cooked, so nothing can be refunded now.';
    if (!await confirm(context, title: 'Cancel this order?', body: body, ok: 'Cancel order', cancel: 'Keep my order', danger: true)) return;
    await _do(() => _api.cancel(o.id), success: 'Order cancelled.');
  }

  Future<void> _pay(FoodOrder o) async {
    try {
      final placed = await _api.order(o.id);
      if (!mounted) return;
      _session.follow(placed.order);
      if (placed.order.awaitingPayment) unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => FoodPayScreen(placed: placed))));
    } on ApiException catch (e) {
      if (mounted && !e.isAuthLost) showToast(context, e.message);
    }
  }

  @override
  Widget build(BuildContext context) {
    final tt = context.tt;
    final o = _session.active;
    return SafeArea(
      bottom: false,
      child: RefreshIndicator(
        onRefresh: () => o == null ? _session.refreshOrders() : _session.refreshActive(),
        child: ListView(
          physics: const AlwaysScrollableScrollPhysics(),
          padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x3, Sp.side, Sp.x6),
          children: [
            Row(
              children: [
                Expanded(child: Text('Waiting', style: tt.headlineMedium)),
                if (o != null) Flexible(child: Tag('Order ${o.ref}')),
              ],
            ),
            const SizedBox(height: Sp.x3),
            if (o == null) ..._idle(context) else ..._order(context, o),
          ],
        ),
      ),
    );
  }

  List<Widget> _idle(BuildContext context) {
    final c = context.c, tt = context.tt;
    final last = _session.last;
    return [
      if (!_session.ordersLoaded)
        const LoadState()
      else if (last == null)
        FoodEmpty(
          icon: Icons.schedule_rounded,
          title: 'Nothing on the way',
          body: 'When you order, you can follow your food here, from the kitchen to your door.',
          action: 'Explore food',
          onAction: () => foodTab.value = FoodTab.home,
        )
      else ...[
        Text('No order on the way right now.', style: tt.bodyLarge?.copyWith(color: c.muted)),
        const SizedBox(height: Sp.x4),
        Text('Your last order', style: tt.titleMedium),
        const SizedBox(height: Sp.x2),
        OrderSummaryCard(last, onTap: () => openOrder(context, last)),
        if (last.status == 'delivered' && !last.hasReel) ...[
          const SizedBox(height: Sp.x2),
          SizedBox(
            width: double.infinity,
            child: OutlinedButton.icon(
              onPressed: () => openMakeReel(context, last, api: _api),
              icon: const Icon(Icons.videocam_outlined, size: 18),
              label: const Text('Make reel on this food'),
            ),
          ),
        ],
        const SizedBox(height: Sp.x3),
        CtaButton(label: 'Reorder', onPressed: () => reorder(context, last)),
        const SizedBox(height: Sp.x2),
        SizedBox(
          width: double.infinity,
          child: TextButton(onPressed: () => openOrderHistory(context), child: const Text('See all your orders')),
        ),
      ],
    ];
  }

  List<Widget> _order(BuildContext context, FoodOrder o) {
    final c = context.c, tt = context.tt;
    final step = foodStep(o);
    final riderLat = _session.riderLat ?? o.rider?.lat, riderLng = _session.riderLng ?? o.rider?.lng;
    final onTheWay = o.status == 'picked_up' || o.status == 'arrived';
    return [
      FoodCard(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Tag(step.title, color: o.status == 'arrived' ? c.ok : null),
            const SizedBox(height: Sp.x3),
            Text(step.detail, style: tt.bodyLarge),
            if (o.promisedAt != null && !o.awaitingPayment) ...[
              const SizedBox(height: Sp.x3),
              Text('ARRIVING BY', style: tt.labelSmall?.copyWith(color: c.muted, letterSpacing: .4)),
              Text(foodClock(context, o.promisedAt!), style: tt.headlineSmall),
            ],
            const SizedBox(height: Sp.x4),
            _Progress(o.status),
          ],
        ),
      ),
      if (o.awaitingPayment) ...[
        const SizedBox(height: Sp.x3),
        CtaButton(label: 'Pay ${rupees(o.bill.toPay)}', onPressed: () => _pay(o)),
      ],
      if (o.awaitingChoice) ...[const SizedBox(height: Sp.x3), _choice(context, o)],
      if (onTheWay && o.deliveryOtp.isNotEmpty) ...[
        const SizedBox(height: Sp.x3),
        FoodCard(
          child: Column(
            children: [
              Text('Your delivery code', style: tt.bodyMedium?.copyWith(color: c.muted)),
              Text(o.deliveryOtp.split('').join(' '), style: tt.headlineMedium?.copyWith(letterSpacing: 4)),
              Text('Tell it to the delivery partner only when the sealed bag is in your hands.', textAlign: TextAlign.center, style: tt.bodySmall?.copyWith(color: c.muted)),
            ],
          ),
        ),
      ],
      if (onTheWay && riderLat != null && riderLng != null && o.dropLat != null && o.dropLng != null) ...[
        const SizedBox(height: Sp.x3),
        ClipRRect(
          borderRadius: BorderRadius.circular(Rd.l),
          child: RouteMap(
            height: 220,
            stops: [
              MapStop(riderLat, riderLng, color: c.accent, label: 'Rider', icon: Icons.delivery_dining_rounded),
              MapStop(o.dropLat!, o.dropLng!, color: c.ok, label: 'You', icon: Icons.home_rounded),
            ],
          ),
        ),
      ],
      if (o.rider != null && o.rider!.name.isNotEmpty) ...[
        const SizedBox(height: Sp.x3),
        FoodCard(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text('Delivery partner', style: tt.bodySmall?.copyWith(color: c.muted)),
              Text(o.rider!.name, style: tt.titleMedium),
              const SizedBox(height: Sp.x3),
              Row(
                children: [
                  if (o.rider!.phone.isNotEmpty) ...[
                    Expanded(child: _SoftButton(label: 'Call', icon: Icons.call_rounded, onTap: () => openLink(context, Uri(scheme: 'tel', path: o.rider!.phone)))),
                    const SizedBox(width: Sp.x3),
                  ],
                  Expanded(child: _SoftButton(label: 'Help', icon: Icons.support_agent_rounded, onTap: () => openSupport(context))),
                ],
              ),
            ],
          ),
        ),
      ] else if (!o.awaitingPayment) ...[
        const SizedBox(height: Sp.x3),
        _SoftButton(label: 'Help with this order', icon: Icons.support_agent_rounded, onTap: () => openSupport(context)),
      ],
      if (o.sealPhoto.isNotEmpty) ...[
        const SizedBox(height: Sp.x3),
        FoodCard(
          child: Row(
            children: [
              InkWell(onTap: () => openPhoto(context, o.sealPhoto), child: AuthImage(o.sealPhoto, width: 72, height: 72)),
              const SizedBox(width: Sp.x3),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text('Your bag is sealed', style: tt.titleSmall),
                    Text('This is the photo the restaurant took. The seal should look the same at your door.', style: tt.bodySmall?.copyWith(color: c.muted)),
                  ],
                ),
              ),
            ],
          ),
        ),
      ],
      const SizedBox(height: Sp.x3),
      OrderItemsCard(o),
      const SizedBox(height: Sp.x3),
      BillCard(o.bill, totalLabel: o.awaitingPayment ? 'To pay' : 'Paid', refundedPaise: o.refundedPaise),
      if (o.canCancel && !o.awaitingChoice) ...[
        const SizedBox(height: Sp.x2),
        SizedBox(
          width: double.infinity,
          child: TextButton(
            style: TextButton.styleFrom(foregroundColor: c.danger),
            onPressed: () => _cancel(o),
            child: const Text('Cancel order'),
          ),
        ),
      ],
    ];
  }

  Widget _choice(BuildContext context, FoodOrder o) {
    final c = context.c, tt = context.tt;
    final gone = o.items.where((i) => i.removed).toList();
    final left = o.holdUntil!.difference(DateTime.now());
    final secs = left.isNegative ? 0 : left.inSeconds;
    return FoodCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('${o.restaurantName} cannot make:', style: tt.titleSmall),
          for (final i in gone) Text('• ${i.qty} × ${i.name} (${rupees(i.totalPaise)})'),
          const SizedBox(height: Sp.x2),
          Text(
            'Send the rest and get the money for ${gone.length == 1 ? 'this dish' : 'these dishes'} back, or cancel the whole order for a full refund.',
            style: tt.bodyMedium?.copyWith(color: c.muted),
          ),
          const SizedBox(height: Sp.x2),
          Text(
            'Choose in ${secs ~/ 60}:${(secs % 60).toString().padLeft(2, '0')}. With no answer the order is cancelled and refunded in full.',
            style: tt.bodySmall?.copyWith(color: c.warn),
          ),
          const SizedBox(height: Sp.x3),
          CtaButton(label: 'Send the rest', onPressed: () => _do(() => _api.choose(o.id, 'send_rest'), success: 'Done. The restaurant is cooking the rest.')),
          const SizedBox(height: Sp.x2),
          SizedBox(
            width: double.infinity,
            child: OutlinedButton(
              onPressed: () => _do(() => _api.choose(o.id, 'cancel'), success: 'Order cancelled. Your money is being returned in full.'),
              child: const Text('Cancel the whole order'),
            ),
          ),
        ],
      ),
    );
  }
}

class _SoftButton extends StatelessWidget {
  const _SoftButton({required this.label, required this.icon, required this.onTap});
  final String label;
  final IconData icon;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final f = context.fc;
    return FilledButton.icon(
      style: FilledButton.styleFrom(backgroundColor: f.tint, foregroundColor: f.onTint),
      onPressed: onTap,
      icon: Icon(icon, size: 18),
      label: Text(label),
    );
  }
}

/// Placed → Cooking → Packed → On the way → Delivered
class _Progress extends StatelessWidget {
  const _Progress(this.status);
  final String status;

  static const _steps = ['Placed', 'Cooking', 'Packed', 'On the way', 'Delivered'];

  int get _at => switch (status) {
    'placed' => 0,
    'accepted' => 1,
    'ready' => 2,
    'picked_up' || 'arrived' => 3,
    'delivered' => 4,
    _ => -1,
  };

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final at = _at;
    if (at < 0) return const SizedBox.shrink();
    return Semantics(
      label: 'Step ${at + 1} of ${_steps.length}: ${_steps[at]}',
      child: ExcludeSemantics(
        child: Column(
          children: [
            Row(
              children: [
                for (var i = 0; i < _steps.length; i++) ...[
                  if (i > 0) Expanded(child: Container(height: 3, color: i <= at ? c.accent : c.line)),
                  Container(
                    width: 12,
                    height: 12,
                    decoration: BoxDecoration(color: i <= at ? c.accent : c.line, shape: BoxShape.circle),
                  ),
                ],
              ],
            ),
            const SizedBox(height: 6),
            Row(
              mainAxisAlignment: MainAxisAlignment.spaceBetween,
              children: [
                Text(_steps.first, style: context.tt.labelSmall?.copyWith(color: c.muted)),
                Text(_steps[at], style: context.tt.labelSmall?.copyWith(color: c.accent, fontWeight: FontWeight.w700)),
                Text(_steps.last, style: context.tt.labelSmall?.copyWith(color: c.muted)),
              ],
            ),
          ],
        ),
      ),
    );
  }
}
