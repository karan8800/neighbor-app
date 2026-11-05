import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../bazaar/bazaar_api.dart';
import '../bazaar/bazaar_models.dart';
import '../bazaar/cart_screen.dart';
import '../bazaar/order_models.dart';
import '../bazaar/order_screen.dart';

// The Seller Hub's Orders tab (GET /me/shop/orders?view=) and one order with its buttons
// (POST /me/shop/orders/{id} {action, reason, otp}). The server decides which buttons exist
// (`actions`); a stale tap gets 409 wrong_step and the order is reloaded.

/// An order the hub should open as soon as it can (a tapped "New order" notification).
/// The hub listens and clears it.
final ValueNotifier<String?> hubOpenOrder = ValueNotifier<String?>(null);

/// The Orders tab: today's numbers, the New / Preparing / Ready / Done queues and their rows.
class HubOrdersTab extends StatefulWidget {
  const HubOrdersTab({super.key, this.client, this.store});
  final BazaarClient? client;
  final AppStore? store;
  @override
  State<HubOrdersTab> createState() => _HubOrdersTabState();
}

class _HubOrdersTabState extends State<HubOrdersTab> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  AppStore get _store => widget.store ?? AppStore.instance;
  String _view = 'new';
  HubOrdersPage? _page;
  String _error = '';
  bool _loading = true;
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
    final view = _view;
    try {
      final p = await _client.shopOrders(view: view);
      if (!mounted || my != _seq) return;
      setState(() {
        _page = p;
        _error = '';
        _loading = false;
      });
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() {
        _loading = false;
        _error = e.message;
      });
    }
  }

  void _pick(String view) {
    if (view == _view) return;
    setState(() {
      _view = view;
      _loading = true;
    });
    unawaited(_load());
  }

  Future<void> _open(Order o) async {
    await Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => HubOrderScreen(id: o.id, order: o, client: widget.client, store: widget.store)));
    if (mounted) unawaited(_load());
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final p = _page;
    final list = p == null || p.view != _view ? const <Order>[] : p.items;
    return RefreshIndicator(
      onRefresh: _load,
      child: ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
        children: [
          Row(children: [
            Expanded(child: HubStat(label: "Today's orders", value: '${p?.todayOrders ?? 0}')),
            gap8,
            Expanded(child: HubStat(label: "Today's sales", value: inr(p?.todaySales ?? 0))),
            gap8,
            Expanded(child: HubStat(label: 'Pending', value: '${p?.pending ?? 0}')),
          ]),
          gap16,
          Wrap(spacing: 8, runSpacing: 8, children: [
            for (final v in hubViews)
              ChoiceChip(
                // Done counts today's finished orders (the server's counts.done)
                label: Text(p == null ? v.label : '${v.label} ${p.count(v.id)}'),
                selected: _view == v.id,
                selectedColor: c.accent.withValues(alpha: .18),
                onSelected: (_) => _pick(v.id),
              ),
          ]),
          gap16,
          if (_error.isNotEmpty && p == null)
            EmptyState(icon: Icons.wifi_off_rounded, title: _error, actions: [OutlinedButton(onPressed: _load, child: const Text('Try again'))])
          else if (_loading && list.isEmpty)
            const Padding(padding: EdgeInsets.all(32), child: Center(child: CircularProgressIndicator()))
          else if (list.isEmpty)
            p != null && p.count('pending') == 0 && _view == 'new'
                ? const EmptyState(icon: Icons.receipt_long_outlined, title: 'No orders yet', body: "When customers order from your shop, they'll show up here.")
                : const EmptyState(icon: Icons.inbox_outlined, title: 'Nothing here right now')
          else
            for (final o in list) ...[
              HubOrderRow(order: o, onTap: () => unawaited(_open(o))),
              gap8,
            ],
        ],
      ),
    );
  }
}

/// A number box at the top of the Orders tab.
class HubStat extends StatelessWidget {
  const HubStat({super.key, required this.label, required this.value});
  final String label, value;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(10, 12, 10, 12),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          FittedBox(
            fit: BoxFit.scaleDown,
            alignment: Alignment.centerLeft,
            child: Text(value, style: const TextStyle(fontWeight: FontWeight.w900, fontSize: 22)),
          ),
          const SizedBox(height: 2),
          Text(label, maxLines: 2, style: TextStyle(color: c.muted, fontSize: 12.5)),
        ]),
      ),
    );
  }
}

/// "Cash · Unpaid", "UPI · Paid".
String paymentChip(Order o) => '${o.payMethod == 'upi' ? 'UPI' : 'Cash'} · ${o.isPaid ? 'Paid' : 'Unpaid'}';

/// One order in a queue: ND-id, time ago, customer · area, the items, total, delivery/pickup, payment.
class HubOrderRow extends StatelessWidget {
  const HubOrderRow({super.key, required this.order, required this.onTap});
  final Order order;
  final VoidCallback onTap;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final o = order;
    final who = [if (o.customerName.isNotEmpty) o.customerName, if (o.customerArea.isNotEmpty) o.customerArea].join(' · ');
    return Card(
      margin: EdgeInsets.zero,
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Row(children: [
              Expanded(child: Text('${o.id} · ${ago(o.createdAt)}', maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w800))),
              Text(inr(o.total), style: const TextStyle(fontWeight: FontWeight.w900, fontFeatures: [FontFeature.tabularFigures()])),
            ]),
            if (who.isNotEmpty) Text(who, maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 13)),
            const SizedBox(height: 4),
            Text(orderItemsSummary(o.items), maxLines: 2, overflow: TextOverflow.ellipsis),
            const SizedBox(height: 8),
            Wrap(spacing: 6, runSpacing: 6, children: [
              Pill(
                o.isDelivery ? (o.distanceM == null ? 'Delivery' : 'Delivery · ${fmtDistance(o.distanceM!)}') : 'Pickup',
                color: c.accent,
                icon: o.isDelivery ? Icons.two_wheeler_outlined : Icons.storefront_outlined,
              ),
              Pill(paymentChip(o), color: o.isPaid ? c.ok : c.muted),
              if (o.status != 'placed') Pill(o.statusLabel, color: orderStatusColor(c, o.status)),
            ]),
          ]),
        ),
      ),
    );
  }
}

/// One order for the shop: items, bill, where to deliver, the note, the timeline and the buttons
/// the server allows now (Accept, Mark packed / Ready for pickup, Out for delivery, Delivered,
/// Reject, Mark paid).
class HubOrderScreen extends StatefulWidget {
  const HubOrderScreen({super.key, required this.id, this.order, this.client, this.store});
  final String id;
  final Order? order;
  final BazaarClient? client;
  final AppStore? store;
  @override
  State<HubOrderScreen> createState() => _HubOrderScreenState();
}

class _HubOrderScreenState extends State<HubOrderScreen> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  AppStore get _store => widget.store ?? AppStore.instance;
  Order? _o;
  String _error = '';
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
    try {
      final o = await _client.shopOrder(widget.id);
      if (!mounted || my != _seq) return;
      setState(() {
        _o = o;
        _error = '';
      });
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() {
        if (_o == null) _error = e.message;
      });
    }
  }

  /// The action whose request is running (its button shows a spinner; the others are disabled).
  String? _busy;

  /// Runs one of the order's buttons. Reject asks for a reason; Delivered on a delivery order
  /// asks for the customer's 4-digit code. The question comes first, the request after it.
  Future<void> _act(String action) async {
    final o = _o;
    if (o == null || _busy != null) return;
    var reason = '', otp = '';
    if (action == 'reject') {
      final r = await askReason(context, title: 'Reject this order?', body: 'The customer will see your reason.', ok: 'Reject order');
      if (r == null || !mounted) return;
      reason = r;
    } else if (action == 'delivered' && o.isDelivery) {
      final code = await showDialog<String>(context: context, builder: (ctx) => const OtpDialog());
      if (code == null || !mounted) return;
      otp = code;
    }
    setState(() => _busy = action);
    try {
      final next = await _client.shopOrderAction(widget.id, action, reason: reason, otp: otp);
      if (!mounted) return;
      setState(() => _o = next);
      showToast(context, switch (action) {
        'accept' => 'Order accepted',
        'ready' => o.isDelivery ? 'Marked packed' : 'Ready for pickup',
        'out' => 'Out for delivery',
        'delivered' => 'Order delivered',
        'reject' => 'Order rejected',
        'paid' => 'Marked paid',
        _ => 'Done',
      });
    } on ApiException catch (e) {
      if (!mounted || e.isAuthLost) return;
      showToast(context, e.message);
      // wrong_step: the order moved on (another device, or the customer cancelled)
      if (e.code == 'wrong_step') unawaited(_load());
    } finally {
      if (mounted) setState(() => _busy = null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final o = _o;
    return Scaffold(
      appBar: AppBar(title: Text('Order ${widget.id}')),
      body: o == null
          ? (_error.isEmpty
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
                  OrderStatusHeader(order: o, customer: false),
                  gap12,
                  Wrap(spacing: 6, runSpacing: 6, children: [
                    Pill(paymentChip(o), color: o.isPaid ? c.ok : c.muted),
                    if (o.isDelivery && o.distanceM != null) Pill(fmtDistance(o.distanceM!), icon: Icons.place_outlined),
                  ]),
                  gap16,
                  const FieldLabel('Customer'),
                  gap8,
                  Text([if (o.customerName.isNotEmpty) o.customerName, if (o.customerArea.isNotEmpty) o.customerArea].join(' · '), style: const TextStyle(fontWeight: FontWeight.w700)),
                  if (o.isDelivery) ...[
                    gap16,
                    const FieldLabel('Deliver to'),
                    gap8,
                    Text(o.address.isEmpty ? '—' : o.address),
                    if (o.landmark.isNotEmpty) Text('Landmark: ${o.landmark}', style: TextStyle(color: c.muted)),
                    if (o.dropLat != null && o.dropLng != null) ...[
                      gap8,
                      OutlinedButton.icon(
                        onPressed: () => openLink(context, googleMapsDirections(o.dropLat!, o.dropLng!)),
                        icon: const Icon(Icons.directions_outlined, size: 18),
                        label: const Text('Get directions'),
                      ),
                    ],
                  ],
                  if (o.note.isNotEmpty) ...[gap16, const FieldLabel("Customer's note"), gap8, Text(o.note)],
                  gap16,
                  const FieldLabel('Items'),
                  gap8,
                  OrderItems(order: o),
                  gap12,
                  BillCard(rows: [('Items', o.subtotal), ('Delivery fee', o.deliveryFee)], total: o.total),
                  gap16,
                  OrderTimeline(order: o),
                  if (o.actions.isNotEmpty) ...[
                    gap24,
                    for (final a in o.actions) ...[
                      ActionButton(
                        label: sellerActionLabel(a, o.fulfilment),
                        icon: _icon(a),
                        outlined: a == 'reject' || a == 'paid',
                        color: a == 'reject' ? c.danger : (a == 'paid' ? c.ok : null),
                        busy: _busy == a,
                        onPressed: _busy != null ? null : () => unawaited(_act(a)),
                      ),
                      gap8,
                    ],
                    if (o.actions.contains('delivered') && o.isDelivery) const Hint('Ask the customer for their 4-digit code before you mark it delivered.', icon: Icons.lock_outline_rounded),
                  ],
                ],
              ),
            ),
    );
  }

  IconData _icon(String a) => switch (a) {
        'accept' => Icons.check_rounded,
        'ready' => Icons.inventory_2_outlined,
        'out' => Icons.two_wheeler_outlined,
        'delivered' => Icons.task_alt_rounded,
        'reject' => Icons.close_rounded,
        _ => Icons.currency_rupee_rounded,
      };
}

/// "Ask the customer for their code": a 4-digit field; returns the code.
class OtpDialog extends StatefulWidget {
  const OtpDialog({super.key});
  @override
  State<OtpDialog> createState() => _OtpDialogState();
}

class _OtpDialogState extends State<OtpDialog> {
  final _t = TextEditingController();
  @override
  void dispose() {
    _t.dispose();
    super.dispose();
  }

  void _ok() {
    final code = _t.text.trim();
    if (code.length != 4) {
      showToast(context, 'The delivery code has 4 digits.');
      return;
    }
    Navigator.pop(context, code);
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
        title: const Text('Delivery code'),
        content: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
          const Text('Ask the customer for their code'),
          gap12,
          TextField(
            controller: _t,
            autofocus: true,
            keyboardType: TextInputType.number,
            maxLength: 4,
            inputFormatters: [FilteringTextInputFormatter.digitsOnly],
            textAlign: TextAlign.center,
            style: const TextStyle(fontSize: 24, letterSpacing: 8, fontWeight: FontWeight.w800),
            decoration: const InputDecoration(counterText: '', hintText: '••••'),
            onSubmitted: (_) => _ok(),
          ),
        ]),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Back')),
          FilledButton(onPressed: _ok, child: const Text('Delivered')),
        ],
      );
}
