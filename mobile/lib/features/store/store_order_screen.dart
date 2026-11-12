import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../bazaar/bazaar_api.dart';
import '../bazaar/cart_screen.dart';
import '../bazaar/order_screen.dart';
import 'store_logic.dart';
import 'store_models.dart';

/// Opens one NeighborDoor store order; [order] is shown right away when already known.
Future<void> openStoreOrder(BuildContext context, String id, {StoreOrder? order, BazaarClient? client}) =>
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => StoreOrderScreen(id: id, order: order, client: client)));

/// The colour of a store order's status.
Color storeOrderColor(NColors c, String status) => switch (status) {
      'placed' => c.warn,
      'delivered' => c.ok,
      'cancelled' => c.danger,
      _ => c.accent,
    };

/// One store order for the customer: progress, the delivery code, the captain, the lines (what a
/// shop couldn't supply is shown as not charged), the bill, UPI to NeighborDoor, the address and
/// "Cancel order" while nothing is packed. Refetched on every `order` event.
class StoreOrderScreen extends StatefulWidget {
  const StoreOrderScreen({super.key, required this.id, this.order, this.client, this.store});
  final String id;
  final StoreOrder? order;
  final BazaarClient? client;
  final AppStore? store;
  @override
  State<StoreOrderScreen> createState() => _StoreOrderScreenState();
}

class _StoreOrderScreenState extends State<StoreOrderScreen> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  AppStore get _store => widget.store ?? AppStore.instance;
  StoreOrder? _o;
  String _error = '';
  bool _loading = false, _cancelling = false;
  int _seq = 0;
  StreamSubscription<String>? _sub;

  @override
  void initState() {
    super.initState();
    _o = widget.order;
    _loading = _o == null;
    _sub = _store.ordersChanged.listen((id) {
      if (id == widget.id || id.isEmpty) unawaited(_load());
    });
    unawaited(_load());
  }

  @override
  void dispose() {
    unawaited(_sub?.cancel());
    super.dispose();
  }

  Future<void> _load() async {
    final my = ++_seq;
    try {
      final o = await _client.storeOrder(widget.id);
      if (!mounted || my != _seq) return;
      setState(() {
        _o = o;
        _error = '';
        _loading = false;
      });
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() {
        _loading = false;
        if (_o == null) _error = e.message;
      });
    }
  }

  /// "Cancel order" with an optional reason (POST /store/orders/{id}/cancel).
  Future<void> _cancel() async {
    if (_cancelling) return;
    final reason = await askReason(context, title: 'Cancel this order?', body: 'Tell us why (optional).', ok: 'Yes, cancel order', required: false);
    if (reason == null || !mounted) return;
    setState(() => _cancelling = true);
    try {
      final o = await _client.cancelStoreOrder(widget.id, reason: reason);
      if (!mounted) return;
      setState(() => _o = o);
      showToast(context, 'Order cancelled.');
    } on ApiException catch (e) {
      if (!mounted || e.isAuthLost) return;
      showToast(context, e.message);
      unawaited(_load()); // too late: show where the order really is
    } finally {
      if (mounted) setState(() => _cancelling = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final o = _o;
    return Scaffold(
      appBar: AppBar(title: Text('Order ${widget.id}')),
      body: o == null
          ? (_loading || _error.isEmpty
              ? const Center(child: CircularProgressIndicator())
              : ListView(children: [
                  EmptyState(icon: Icons.receipt_long_outlined, title: _error, actions: [OutlinedButton(onPressed: _load, child: const Text('Try again'))]),
                ]))
          : RefreshIndicator(
              onRefresh: _load,
              child: ListView(
                physics: const AlwaysScrollableScrollPhysics(),
                padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
                children: [
                  Row(children: [
                    const Text('⚡', style: TextStyle(fontSize: 20)),
                    gap8,
                    Expanded(child: Text('NeighborDoor · ${o.statusLabel}', style: context.tt.titleLarge)),
                  ]),
                  if (o.createdAt > 0) Text('Placed ${ago(o.createdAt)} · ${dateTime(o.createdAt)}', style: TextStyle(color: c.muted, fontSize: 12.5)),
                  gap12,
                  if (o.cancelled)
                    Banner2(
                      color: c.danger,
                      icon: Icons.cancel_outlined,
                      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                        Text(storeCancelText(o.cancelledBy), style: const TextStyle(fontWeight: FontWeight.w800)),
                        if (o.cancelReason.isNotEmpty) Text(o.cancelReason),
                      ]),
                    )
                  else
                    StoreOrderStepper(status: o.status),
                  if (o.open && o.otp.isNotEmpty) ...[gap12, StoreOtpBox(otp: o.otp)],
                  if (o.open && o.hasRider) ...[
                    gap12,
                    Banner2(
                      color: c.accent,
                      icon: Icons.two_wheeler_rounded,
                      child: Text.rich(TextSpan(children: [
                        TextSpan(text: o.riderName.isEmpty ? 'Your captain' : o.riderName, style: const TextStyle(fontWeight: FontWeight.w800)),
                        TextSpan(text: ' (${o.riderNumber}) ${o.status == 'picked' ? 'is bringing your order.' : 'is collecting your order from the shops.'}'),
                      ])),
                    ),
                  ],
                  gap12,
                  Wrap(spacing: 6, runSpacing: 6, children: [
                    Pill('Delivery', color: c.accent, icon: Icons.two_wheeler_outlined),
                    Pill(storePayLabel(o), color: o.isPaid ? c.ok : null),
                  ]),
                  gap16,
                  const FieldLabel('Items'),
                  gap8,
                  StoreOrderLines(order: o),
                  gap12,
                  BillCard(rows: [('Items', o.subtotal), ('Delivery fee', o.deliveryFee)], total: o.total),
                  if (o.payMethod == 'upi' && !o.isPaid && o.open) ...[
                    gap16,
                    if (o.payTo.isNotEmpty) ...[
                      const FieldLabel('Pay by UPI'),
                      gap8,
                      CopyRow(o.payTo, label: 'UPI ID'),
                      gap8,
                      Text('Pay NeighborDoor. After you pay, we mark the order as paid.', style: TextStyle(color: c.muted, fontSize: 13.5)),
                    ] else
                      Text("UPI isn't set up yet. Please pay the captain in cash.", style: TextStyle(color: c.muted, fontSize: 13.5)),
                  ],
                  gap16,
                  const FieldLabel('Delivering to'),
                  gap8,
                  Text(o.address),
                  if (o.landmark.isNotEmpty) Text(o.landmark, style: TextStyle(color: c.muted)),
                  if (o.note.isNotEmpty) ...[gap16, const FieldLabel('Your note'), gap8, Text(o.note)],
                  if (o.canCancel) ...[
                    gap16,
                    ActionButton(label: 'Cancel order', icon: Icons.close_rounded, outlined: true, color: c.danger, busy: _cancelling, onPressed: _cancelling ? null : () => unawaited(_cancel())),
                  ],
                ],
              ),
            ),
    );
  }
}

/// "Cash on delivery", "UPI · Not paid yet", "UPI · Paid".
String storePayLabel(StoreOrder o) => o.payMethod == 'upi' ? (o.isPaid ? 'UPI · Paid' : 'UPI · Not paid yet') : (o.isPaid ? 'Cash · Paid' : 'Cash on delivery');

/// Placed → Packing → Packed → On the way → Delivered.
class StoreOrderStepper extends StatelessWidget {
  const StoreOrderStepper({super.key, required this.status});
  final String status;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final at = storeStep(status);
    return Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
      for (var i = 0; i < storeSteps.length; i++)
        Expanded(
          child: Column(children: [
            Row(children: [
              Expanded(child: Container(height: 3, color: i == 0 ? Colors.transparent : (i <= at ? c.accent : c.line))),
              Container(
                width: 22,
                height: 22,
                decoration: BoxDecoration(shape: BoxShape.circle, color: i <= at ? c.accent : c.surface, border: Border.all(color: i <= at ? c.accent : c.line, width: 2)),
                child: i < at
                    ? Icon(Icons.check_rounded, size: 14, color: c.onAccent)
                    : (i == at ? Center(child: Container(width: 8, height: 8, decoration: BoxDecoration(shape: BoxShape.circle, color: c.onAccent))) : null),
              ),
              Expanded(child: Container(height: 3, color: i == storeSteps.length - 1 ? Colors.transparent : (i < at ? c.accent : c.line))),
            ]),
            const SizedBox(height: 4),
            Text(
              storeSteps[i].$2,
              textAlign: TextAlign.center,
              maxLines: 2,
              style: TextStyle(fontSize: 11, height: 1.1, fontWeight: i == at ? FontWeight.w900 : FontWeight.w600, color: i <= at ? c.ink : c.muted),
            ),
          ]),
        ),
    ]);
  }
}

/// The 4-digit code the customer tells the captain.
class StoreOtpBox extends StatelessWidget {
  const StoreOtpBox({super.key, required this.otp});
  final String otp;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Container(
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(color: c.accent.withValues(alpha: .10), borderRadius: BorderRadius.circular(14), border: Border.all(color: c.accent.withValues(alpha: .35))),
      child: Row(children: [
        Icon(Icons.lock_outline_rounded, color: c.accent),
        gap12,
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text('Your delivery code', style: TextStyle(color: c.muted, fontSize: 12.5, fontWeight: FontWeight.w700)),
            Semantics(
              label: 'Delivery code ${otp.split('').join(' ')}',
              child: ExcludeSemantics(
                child: Text(otp.split('').join(' '), style: TextStyle(fontSize: 28, fontWeight: FontWeight.w900, color: c.accent, letterSpacing: 2, fontFeatures: const [FontFeature.tabularFigures()])),
              ),
            ),
            const Text('Share this code with the captain when your order arrives', style: TextStyle(fontSize: 13)),
          ]),
        ),
      ]),
    );
  }
}

/// The lines of a store order; what no shop could supply is struck through and costs ₹0.
class StoreOrderLines extends StatelessWidget {
  const StoreOrderLines({super.key, required this.order});
  final StoreOrder order;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Column(children: [
      for (final l in order.items)
        Padding(
          padding: const EdgeInsets.only(bottom: 8),
          child: Row(children: [
            if (l.photo.isNotEmpty)
              Opacity(opacity: l.unavailable ? .5 : 1, child: AuthImage(l.photo, width: 40, height: 40, radius: 8))
            else
              Container(width: 40, height: 40, decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(8)), child: Icon(Icons.shopping_basket_outlined, size: 20, color: c.muted)),
            gap12,
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text(
                  '${l.qty}× ${l.name}',
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(fontWeight: FontWeight.w700, decoration: l.unavailable ? TextDecoration.lineThrough : null, color: l.unavailable ? c.muted : null),
                ),
                if (l.unavailable)
                  Text('Not available · not charged', style: TextStyle(color: c.danger, fontWeight: FontWeight.w700, fontSize: 12.5))
                else if (l.unit.isNotEmpty)
                  Text(l.unit, style: TextStyle(color: c.muted, fontSize: 12.5)),
              ]),
            ),
            gap8,
            Text(inr(l.unavailable ? 0 : l.lineTotal), style: const TextStyle(fontWeight: FontWeight.w800, fontFeatures: [FontFeature.tabularFigures()])),
          ]),
        ),
    ]);
  }
}

/// A store order in "My orders": "⚡ NeighborDoor", the number, items, when, its status and total.
class StoreOrderRow extends StatelessWidget {
  const StoreOrderRow({super.key, required this.order, required this.onTap});
  final StoreOrder order;
  final VoidCallback onTap;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final o = order;
    return Card(
      margin: EdgeInsets.zero,
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Row(children: [
            Container(
              width: 40,
              height: 40,
              alignment: Alignment.center,
              decoration: BoxDecoration(color: c.accent.withValues(alpha: .13), shape: BoxShape.circle),
              child: const Text('⚡', style: TextStyle(fontSize: 18)),
            ),
            gap12,
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                const Text('⚡ NeighborDoor', maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(fontWeight: FontWeight.w800)),
                Text(
                  '${o.id} · ${o.count} ${plural(o.count, 'item', 'items')} · ${ago(o.createdAt)}',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(color: c.muted, fontSize: 12.5),
                ),
                const SizedBox(height: 4),
                Pill(o.statusLabel, color: storeOrderColor(c, o.status)),
              ]),
            ),
            gap8,
            Text(inr(o.total), style: const TextStyle(fontWeight: FontWeight.w900, fontFeatures: [FontFeature.tabularFigures()])),
          ]),
        ),
      ),
    );
  }
}
