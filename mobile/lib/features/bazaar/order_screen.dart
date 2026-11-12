import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../store/store_models.dart';
import '../store/store_order_screen.dart';
import 'bazaar_api.dart';
import 'bazaar_widgets.dart';
import 'cart_screen.dart';
import 'order_models.dart';

// The customer's side of a bazaar order: one order (live), and the "My orders" list.

/// Opens one order; [order] is shown right away when already known (after placing it).
Future<void> openOrder(BuildContext context, String id, {Order? order, BazaarClient? client}) =>
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => OrderScreen(id: id, order: order, client: client)));

/// Opens "My orders".
Future<void> openMyOrders(BuildContext context, {BazaarClient? client}) =>
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => MyOrdersScreen(client: client)));

/// The colour of an order status everywhere.
Color orderStatusColor(NColors c, String status) => switch (status) {
      'placed' => c.warn,
      'delivered' => c.ok,
      'cancelled' || 'rejected' => c.danger,
      _ => c.accent,
    };

/// One order as the customer sees it: the status stepper, the delivery code, items and bill,
/// the shop, how to pay, and "Cancel order" while that's still allowed. Refetched whenever the
/// server says the order changed (the `order` event over the WebSocket).
class OrderScreen extends StatefulWidget {
  const OrderScreen({super.key, required this.id, this.order, this.client, this.store});
  final String id;
  final Order? order;
  final BazaarClient? client;
  final AppStore? store;
  @override
  State<OrderScreen> createState() => _OrderScreenState();
}

class _OrderScreenState extends State<OrderScreen> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  AppStore get _store => widget.store ?? AppStore.instance;
  Order? _o;
  String _error = '';
  bool _loading = false;
  int _seq = 0;
  StreamSubscription<String>? _sub;

  @override
  void initState() {
    super.initState();
    _o = widget.order;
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
    if (_o == null) setState(() => _loading = true);
    try {
      final o = await _client.myOrder(widget.id);
      if (!mounted || my != _seq) return;
      setState(() {
        _o = o;
        _error = '';
        _loading = false;
      });
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      // an order number from a notification can be a NeighborDoor store order
      if (_o == null && e.code == 'not_found' && await _openStoreOrder(my)) return;
      if (!mounted || my != _seq) return;
      setState(() {
        _loading = false;
        if (_o == null) _error = e.message;
      });
    }
  }

  /// Shows [widget.id] as a store order instead, when it is one. True when it did.
  Future<bool> _openStoreOrder(int my) async {
    try {
      final so = await _client.storeOrder(widget.id);
      if (!mounted || my != _seq) return true;
      await Navigator.of(context).pushReplacement(
        MaterialPageRoute<void>(builder: (_) => StoreOrderScreen(id: so.id, order: so, client: widget.client, store: widget.store)),
      );
      return true;
    } on ApiException {
      return false;
    }
  }

  bool _cancelling = false;

  /// "Cancel order" with an optional reason (POST /orders/{id}/cancel). The question comes
  /// first, the request (with the button busy) after it.
  Future<void> _cancel() async {
    if (_cancelling) return;
    final reason = await askReason(context, title: 'Cancel this order?', body: 'The shop will be told. Tell them why (optional).', ok: 'Cancel order', required: false);
    if (reason == null || !mounted) return;
    setState(() => _cancelling = true);
    try {
      final o = await _client.cancelOrder(widget.id, reason: reason);
      if (!mounted) return;
      setState(() => _o = o);
      showToast(context, 'Order cancelled');
    } on ApiException catch (e) {
      if (!mounted || e.isAuthLost) return;
      showToast(context, e.message);
      unawaited(_load()); // too_late / closed: show where the order really is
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
                  OrderStatusHeader(order: o, customer: true),
                  if (o.isDelivery && o.open && o.otp.isNotEmpty) ...[gap12, _OtpBox(otp: o.otp)],
                  gap16,
                  const FieldLabel('Items'),
                  gap8,
                  OrderItems(order: o),
                  gap12,
                  BillCard(rows: [('Items', o.subtotal), ('Delivery fee', o.deliveryFee)], total: o.total),
                  gap16,
                  const FieldLabel('Shop'),
                  gap8,
                  _ShopCard(order: o),
                  gap16,
                  const FieldLabel('Payment'),
                  gap8,
                  Text(
                    o.payMethod == 'upi' ? (o.isPaid ? 'UPI · Paid' : 'UPI · Not paid yet') : (o.isPaid ? 'Cash · Paid' : (o.isDelivery ? 'Cash on delivery' : 'Cash at the shop')),
                    style: const TextStyle(fontWeight: FontWeight.w700),
                  ),
                  if (o.payTo.isNotEmpty) ...[
                    gap8,
                    Text('Pay ${inr(o.total)} to this UPI ID. The shop marks it paid when the money arrives.', style: TextStyle(color: c.muted, fontSize: 13.5)),
                    gap8,
                    CopyRow(o.payTo, label: 'UPI ID'),
                  ],
                  if (o.isDelivery && o.address.isNotEmpty) ...[
                    gap16,
                    const FieldLabel('Deliver to'),
                    gap8,
                    Text(o.address),
                    if (o.landmark.isNotEmpty) Text('Landmark: ${o.landmark}', style: TextStyle(color: c.muted)),
                  ],
                  if (o.note.isNotEmpty) ...[gap16, const FieldLabel('Your note'), gap8, Text(o.note)],
                  gap16,
                  OrderTimeline(order: o),
                  if (o.canCancel) ...[
                    gap16,
                    ActionButton(label: 'Cancel order', icon: Icons.close_rounded, outlined: true, color: c.danger, busy: _cancelling, onPressed: _cancelling ? null : () => unawaited(_cancel())),
                    gap8,
                    const Hint('You can cancel until the shop starts packing (2 minutes after it accepts).'),
                  ],
                ],
              ),
            ),
    );
  }
}

/// The status row: the stepper (Placed → Accepted → …) or, for a cancelled/rejected order, the
/// reason. Used by the customer's screen and the Seller Hub.
class OrderStatusHeader extends StatelessWidget {
  const OrderStatusHeader({super.key, required this.order, required this.customer});
  final Order order;

  /// Wording from the customer's side ("by you") or the shop's ("by the customer").
  final bool customer;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final o = order;
    if (o.ended) {
      final who = o.status == 'cancelled' ? (customer ? 'Cancelled by you' : 'Cancelled by the customer') : (customer ? "The shop couldn't take this order" : 'Rejected by you');
      return Banner2(
        color: c.danger,
        icon: Icons.cancel_outlined,
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(who, style: const TextStyle(fontWeight: FontWeight.w800)),
          if (o.cancelReason.isNotEmpty) Text('Reason: ${o.cancelReason}'),
          if (o.closedAt != null) Text(dateTime(o.closedAt!), style: TextStyle(color: c.muted, fontSize: 12.5)),
        ]),
      );
    }
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      Row(children: [
        Expanded(child: Text(o.statusLabel, style: context.tt.titleLarge)),
        Pill(o.isDelivery ? 'Delivery' : 'Pickup', color: c.accent, icon: o.isDelivery ? Icons.two_wheeler_outlined : Icons.storefront_outlined),
      ]),
      Text('Placed ${ago(o.createdAt)} · ${dateTime(o.createdAt)}', style: TextStyle(color: c.muted, fontSize: 12.5)),
      gap12,
      OrderStepper(order: o),
    ]);
  }
}

/// Placed → Accepted → Packed → On the way → Delivered (pickup: Placed → Accepted → Ready → Picked up).
class OrderStepper extends StatelessWidget {
  const OrderStepper({super.key, required this.order});
  final Order order;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final steps = orderSteps(order.fulfilment);
    final at = orderStepIndex(order);
    return Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
      for (var i = 0; i < steps.length; i++)
        Expanded(
          child: Column(children: [
            Row(children: [
              Expanded(child: Container(height: 3, color: i == 0 ? Colors.transparent : (i <= at ? c.accent : c.line))),
              Container(
                width: 22,
                height: 22,
                decoration: BoxDecoration(
                  shape: BoxShape.circle,
                  color: i <= at ? c.accent : c.surface,
                  border: Border.all(color: i <= at ? c.accent : c.line, width: 2),
                ),
                child: i < at
                    ? Icon(Icons.check_rounded, size: 14, color: c.onAccent)
                    : (i == at ? Center(child: Container(width: 8, height: 8, decoration: BoxDecoration(shape: BoxShape.circle, color: c.onAccent))) : null),
              ),
              Expanded(child: Container(height: 3, color: i == steps.length - 1 ? Colors.transparent : (i < at ? c.accent : c.line))),
            ]),
            const SizedBox(height: 4),
            Text(
              steps[i].$2,
              textAlign: TextAlign.center,
              maxLines: 2,
              style: TextStyle(fontSize: 11, height: 1.1, fontWeight: i == at ? FontWeight.w900 : FontWeight.w600, color: i <= at ? c.ink : c.muted),
            ),
          ]),
        ),
    ]);
  }
}

/// The 4-digit code the customer tells whoever delivers.
class _OtpBox extends StatelessWidget {
  const _OtpBox({required this.otp});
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
            Text(otp.split('').join(' '), style: TextStyle(fontSize: 28, fontWeight: FontWeight.w900, color: c.accent, letterSpacing: 2, fontFeatures: const [FontFeature.tabularFigures()])),
            const Text('Share this code when your order arrives', style: TextStyle(fontSize: 13)),
          ]),
        ),
      ]),
    );
  }
}

/// The lines of an order: photo, name, unit, qty × price and the line total.
class OrderItems extends StatelessWidget {
  const OrderItems({super.key, required this.order});
  final Order order;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Column(children: [
      for (final l in order.items)
        Padding(
          padding: const EdgeInsets.only(bottom: 8),
          child: Row(children: [
            if (l.photo.isNotEmpty)
              AuthImage(l.photo, width: 40, height: 40, radius: 8)
            else
              Container(width: 40, height: 40, decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(8)), child: Icon(Icons.shopping_basket_outlined, size: 20, color: c.muted)),
            gap12,
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text(l.name, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700)),
                Text([if (l.unit.isNotEmpty) l.unit, '${l.qty} × ${inr(l.price)}'].join(' · '), style: TextStyle(color: c.muted, fontSize: 12.5)),
              ]),
            ),
            gap8,
            Text(inr(l.lineTotal), style: const TextStyle(fontWeight: FontWeight.w800, fontFeatures: [FontFeature.tabularFigures()])),
          ]),
        ),
    ]);
  }
}

/// When each step happened.
class OrderTimeline extends StatelessWidget {
  const OrderTimeline({super.key, required this.order});
  final Order order;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final o = order;
    final rows = <(String, int?)>[
      ('Placed', o.createdAt),
      ('Accepted', o.acceptedAt),
      (o.isDelivery ? 'Packed' : 'Ready', o.readyAt),
      if (o.isDelivery) ('On the way', o.outAt),
      (o.isDelivery ? 'Delivered' : 'Picked up', o.deliveredAt),
      if (o.paidAt != null) ('Paid', o.paidAt),
      if (o.ended) (o.status == 'cancelled' ? 'Cancelled' : 'Rejected', o.closedAt),
    ].where((r) => r.$2 != null && r.$2! > 0).toList();
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      const FieldLabel('Timeline'),
      gap8,
      for (final r in rows)
        Padding(
          padding: const EdgeInsets.only(bottom: 4),
          child: Row(children: [
            Icon(Icons.check_circle_outline_rounded, size: 16, color: c.ok),
            gap8,
            Expanded(child: Text(r.$1, style: const TextStyle(fontWeight: FontWeight.w700))),
            Text(dateTime(r.$2!), style: TextStyle(color: c.muted, fontSize: 12.5)),
          ]),
        ),
    ]);
  }
}

/// The shop on a customer's order; the address is shown for pickup.
class _ShopCard extends StatelessWidget {
  const _ShopCard({required this.order});
  final Order order;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final s = order.shop;
    return Card(
      margin: EdgeInsets.zero,
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: s.id.isEmpty ? null : () => openShop(context, s.id),
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Row(children: [
            ShopLogo(logo: s.logo, name: s.name, size: 44),
            gap12,
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text(s.name, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w800)),
                if (s.code.isNotEmpty || s.area.isNotEmpty)
                  Text([if (s.code.isNotEmpty) s.code, if (s.area.isNotEmpty) s.area].join(' · '),
                      maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 13)),
                if (!order.isDelivery && s.address.isNotEmpty) Text('Pick up at: ${s.address}', style: const TextStyle(fontSize: 13)),
              ]),
            ),
            Icon(Icons.chevron_right_rounded, color: c.muted),
          ]),
        ),
      ),
    );
  }
}

/// A dialog that asks for a reason and returns it (empty allowed unless [required]).
class _ReasonDialog extends StatefulWidget {
  const _ReasonDialog({required this.title, required this.body, required this.ok, required this.required});
  final String title, body, ok;
  final bool required;
  @override
  State<_ReasonDialog> createState() => _ReasonDialogState();
}

class _ReasonDialogState extends State<_ReasonDialog> {
  final _t = TextEditingController();
  @override
  void dispose() {
    _t.dispose();
    super.dispose();
  }

  void _ok() {
    final r = _t.text.trim();
    if (widget.required && r.runes.length < 3) {
      showToast(context, 'Tell the customer why (for example: item out of stock).');
      return;
    }
    Navigator.pop(context, r);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return AlertDialog(
      title: Text(widget.title),
      content: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text(widget.body),
        gap12,
        TextField(
          controller: _t,
          autofocus: true,
          maxLength: 200,
          minLines: 1,
          maxLines: 3,
          textCapitalization: TextCapitalization.sentences,
          decoration: InputDecoration(labelText: widget.required ? 'Reason' : 'Reason (optional)', counterText: ''),
        ),
      ]),
      actions: [
        TextButton(onPressed: () => Navigator.pop(context), child: const Text('Back')),
        FilledButton(style: FilledButton.styleFrom(backgroundColor: c.danger, foregroundColor: Colors.white), onPressed: _ok, child: Text(widget.ok)),
      ],
    );
  }
}

/// A full-width button whose action asks a question first (a dialog) and is busy only during
/// the request itself; [AsyncButton] would spin while the dialog is open.
class ActionButton extends StatelessWidget {
  const ActionButton({super.key, required this.label, required this.onPressed, this.icon, this.color, this.outlined = false, this.busy = false});
  final String label;
  final VoidCallback? onPressed;
  final IconData? icon;
  final Color? color;
  final bool outlined, busy;

  @override
  Widget build(BuildContext context) {
    const size = Size(64, 48);
    final child = busy
        ? const SizedBox(width: 20, height: 20, child: CircularProgressIndicator(strokeWidth: 2.4))
        : Row(mainAxisSize: MainAxisSize.min, children: [
            if (icon != null) ...[Icon(icon, size: 20), const SizedBox(width: 8)],
            Flexible(child: Text(label, overflow: TextOverflow.ellipsis)),
          ]);
    final Widget b = outlined
        ? OutlinedButton(onPressed: onPressed, style: OutlinedButton.styleFrom(minimumSize: size, foregroundColor: color), child: child)
        : FilledButton(
            onPressed: onPressed,
            style: FilledButton.styleFrom(
              minimumSize: size,
              backgroundColor: color,
              foregroundColor: color == null ? null : (ThemeData.estimateBrightnessForColor(color!) == Brightness.dark ? Colors.white : Colors.black),
            ),
            child: child,
          );
    return SizedBox(width: double.infinity, child: b);
  }
}

/// Asks for a reason; null when dismissed. Required reasons need 3+ letters (the server's rule).
Future<String?> askReason(BuildContext context, {required String title, required String body, required String ok, bool required = true}) =>
    showDialog<String>(context: context, builder: (ctx) => _ReasonDialog(title: title, body: body, ok: ok, required: required));

// ---------------------------------------------------------------- my orders

/// One row of "My orders": a shop order or a NeighborDoor store order.
class MyOrderEntry {
  const MyOrderEntry.shop(Order this.shop) : store = null;
  const MyOrderEntry.store(StoreOrder this.store) : shop = null;
  final Order? shop;
  final StoreOrder? store;

  String get id => shop?.id ?? store!.id;
  int get createdAt => shop?.createdAt ?? store!.createdAt;
  bool get open => shop?.open ?? store!.open;
}

/// GET /orders and GET /store/orders together, newest first. A store-orders failure (an older
/// server) leaves just the shop orders.
Future<List<MyOrderEntry>> loadMyOrderEntries(BazaarClient client) async {
  final stores = client.storeOrders().onError<ApiException>((_, _) => const <StoreOrder>[]);
  final shops = await client.myOrders();
  final list = [for (final o in shops) MyOrderEntry.shop(o), for (final o in await stores) MyOrderEntry.store(o)];
  final seen = <String>{};
  list.retainWhere((e) => seen.add(e.id));
  list.sort((a, b) => b.createdAt.compareTo(a.createdAt));
  return list;
}

/// Opens a row of "My orders" on its own screen.
Future<void> openOrderEntry(BuildContext context, MyOrderEntry e, {BazaarClient? client}) {
  final s = e.store;
  if (s != null) return openStoreOrder(context, s.id, order: s, client: client);
  return openOrder(context, e.id, order: e.shop, client: client);
}

/// "My orders": every order I placed, newest first (GET /orders and GET /store/orders), kept live.
class MyOrdersScreen extends StatefulWidget {
  const MyOrdersScreen({super.key, this.client, this.store});
  final BazaarClient? client;
  final AppStore? store;
  @override
  State<MyOrdersScreen> createState() => _MyOrdersScreenState();
}

class _MyOrdersScreenState extends State<MyOrdersScreen> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  AppStore get _store => widget.store ?? AppStore.instance;
  List<MyOrderEntry>? _orders;
  String _error = '';
  int _seq = 0;
  StreamSubscription<String>? _sub;

  @override
  void initState() {
    super.initState();
    _sub = _store.ordersChanged.listen((_) => unawaited(_load()));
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
      final l = await loadMyOrderEntries(_client);
      if (!mounted || my != _seq) return;
      setState(() {
        _orders = l;
        _error = '';
      });
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() => _error = e.message);
    }
  }

  @override
  Widget build(BuildContext context) {
    final list = _orders;
    return Scaffold(
      appBar: AppBar(title: const Text('My orders')),
      body: list == null
          ? (_error.isEmpty
              ? const Center(child: CircularProgressIndicator())
              : ListView(children: [
                  EmptyState(icon: Icons.wifi_off_rounded, title: _error, actions: [OutlinedButton(onPressed: _load, child: const Text('Try again'))]),
                ]))
          : RefreshIndicator(
              onRefresh: _load,
              child: ListView(
                physics: const AlwaysScrollableScrollPhysics(),
                padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
                children: [
                  if (list.isEmpty)
                    const EmptyState(icon: Icons.receipt_long_outlined, title: 'No orders yet', body: 'Orders you place from shops near you will show up here.')
                  else
                    for (final e in list) ...[
                      if (e.store != null)
                        StoreOrderRow(order: e.store!, onTap: () => openOrderEntry(context, e, client: widget.client))
                      else
                        OrderRow(order: e.shop!, onTap: () => openOrderEntry(context, e, client: widget.client)),
                      gap8,
                    ],
                ],
              ),
            ),
    );
  }
}

/// One order in a list: status, shop, items and total, when.
class OrderRow extends StatelessWidget {
  const OrderRow({super.key, required this.order, required this.onTap});
  final Order order;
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
            ShopLogo(logo: o.shop.logo, name: o.shop.name, size: 40),
            gap12,
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text(o.shop.name, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w800)),
                Text(
                  '${o.id} · ${o.count} ${plural(o.count, 'item', 'items')} · ${ago(o.createdAt)}',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(color: c.muted, fontSize: 12.5),
                ),
                const SizedBox(height: 4),
                Pill(o.statusLabel, color: orderStatusColor(c, o.status)),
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
