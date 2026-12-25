import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../ui/theme.dart';
import '../api.dart';
import '../models.dart';
import '../reels/make_reel_screen.dart';
import '../theme.dart';
import '../widgets.dart';
import 'waiting_screen.dart';

void openOrderHistory(BuildContext context) => unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const FoodOrdersScreen())));

void openOrder(BuildContext context, FoodOrder o) => unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => FoodOrderScreen(order: o))));

String _date(BuildContext context, DateTime? t) {
  if (t == null) return '';
  return '${MaterialLocalizations.of(context).formatMediumDate(t)}, ${foodClock(context, t)}';
}

/// One order as a card in a list.
class OrderSummaryCard extends StatelessWidget {
  const OrderSummaryCard(this.order, {super.key, this.onTap});
  final FoodOrder order;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final o = order;
    final good = o.status == 'delivered';
    return Material(
      color: c.surface,
      borderRadius: BorderRadius.circular(Rd.l),
      child: InkWell(
        borderRadius: BorderRadius.circular(Rd.l),
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.all(Sp.x4),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Expanded(child: Text(o.restaurantName, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.titleSmall)),
                  const SizedBox(width: Sp.x2),
                  Flexible(child: Tag(foodStep(o).title, color: o.isFinal ? (good ? c.ok : c.muted) : null)),
                ],
              ),
              const SizedBox(height: 4),
              Text('${o.ref} · ${_date(context, o.placedAt ?? o.createdAt)}', style: tt.bodySmall?.copyWith(color: c.muted)),
              const SizedBox(height: 4),
              Row(
                children: [
                  Expanded(
                    child: Text(
                      o.items.isEmpty ? '' : o.items.map((i) => '${i.qty} × ${i.name}').join(', '),
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                      style: tt.bodySmall,
                    ),
                  ),
                  const SizedBox(width: Sp.x2),
                  Text(rupees(o.bill.toPay), style: tt.titleSmall),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// The dishes of an order. A dish the kitchen could not make is struck through.
class OrderItemsCard extends StatelessWidget {
  const OrderItemsCard(this.order, {super.key});
  final FoodOrder order;

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    return FoodCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(order.restaurantName, style: tt.titleMedium),
          const SizedBox(height: Sp.x2),
          for (final i in order.items)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 3),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Padding(padding: const EdgeInsets.only(top: 3), child: VegMark(i.isVeg, size: 14)),
                  const SizedBox(width: Sp.x2),
                  Expanded(
                    child: Text(
                      '${i.qty} × ${i.name}${i.removed ? ' (not available, refunded)' : ''}',
                      style: tt.bodyMedium?.copyWith(decoration: i.removed ? TextDecoration.lineThrough : null, color: i.removed ? c.muted : null),
                    ),
                  ),
                  Text(rupees(i.totalPaise), style: tt.bodyMedium?.copyWith(color: i.removed ? c.muted : null)),
                ],
              ),
            ),
          if (order.note.isNotEmpty) ...[
            const SizedBox(height: Sp.x2),
            Text('Your note: ${order.note}', style: tt.bodySmall?.copyWith(color: c.muted)),
          ],
          if (order.addressLine.isNotEmpty) ...[
            const SizedBox(height: Sp.x2),
            Text('Deliver to: ${order.addressLine}', style: tt.bodySmall?.copyWith(color: c.muted)),
          ],
        ],
      ),
    );
  }
}

/// Order history, newest first.
class FoodOrdersScreen extends StatefulWidget {
  const FoodOrdersScreen({super.key, this.api});
  final FoodApi? api;

  @override
  State<FoodOrdersScreen> createState() => _FoodOrdersScreenState();
}

class _FoodOrdersScreenState extends State<FoodOrdersScreen> {
  late final FoodApi _api = widget.api ?? FoodApi.instance;
  final List<FoodOrder> _orders = [];
  String _next = '';
  bool _loading = false, _first = true;
  String? _error;

  @override
  void initState() {
    super.initState();
    unawaited(_load(reset: true));
  }

  Future<void> _load({bool reset = false}) async {
    if (_loading) return;
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final (list, next) = await _api.orders(after: reset ? '' : _next);
      if (!mounted) return;
      setState(() {
        if (reset) _orders.clear();
        _orders.addAll(list);
        _next = next;
      });
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    } finally {
      if (mounted) {
        setState(() {
          _loading = false;
          _first = false;
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(title: const Text('Your orders')),
      body: _first
          ? const LoadState()
          : _orders.isEmpty
          ? (_error != null
                ? LoadState(error: _error, onRetry: () => _load(reset: true))
                : const Center(child: FoodEmpty(icon: Icons.receipt_long_outlined, title: 'No orders yet', body: 'Your orders will show here.')))
          : RefreshIndicator(
              onRefresh: () => _load(reset: true),
              child: ListView.separated(
                padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x6),
                itemCount: _orders.length + (_next.isEmpty ? 0 : 1),
                separatorBuilder: (_, _) => const SizedBox(height: Sp.x3),
                itemBuilder: (context, i) {
                  if (i == _orders.length) {
                    return Center(
                      child: _loading ? const Padding(padding: EdgeInsets.all(Sp.x3), child: CircularProgressIndicator()) : TextButton(onPressed: _load, child: Text(_error ?? 'Show older orders')),
                    );
                  }
                  return OrderSummaryCard(_orders[i], onTap: () => openOrder(context, _orders[i]));
                },
              ),
            ),
    );
  }
}

/// One finished (or running) order in full.
class FoodOrderScreen extends StatefulWidget {
  const FoodOrderScreen({super.key, required this.order, this.api});
  final FoodOrder order;
  final FoodApi? api;

  @override
  State<FoodOrderScreen> createState() => _FoodOrderScreenState();
}

class _FoodOrderScreenState extends State<FoodOrderScreen> {
  late FoodOrder _order = widget.order;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    try {
      final got = await (widget.api ?? FoodApi.instance).order(widget.order.id);
      if (mounted) setState(() => _order = got.order);
    } on ApiException {
      // the list's copy stays on screen
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final o = _order;
    final step = foodStep(o);
    return Scaffold(
      appBar: AppBar(title: Text('Order ${o.ref}')),
      bottomNavigationBar: o.isFinal
          ? SafeArea(
              child: Padding(
                padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x2, Sp.side, Sp.x3),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    if (o.status == 'delivered' && !o.hasReel) ...[
                      SizedBox(
                        width: double.infinity,
                        child: OutlinedButton.icon(
                          onPressed: () async {
                            await Navigator.of(context).push(MaterialPageRoute<bool>(builder: (_) => MakeReelScreen(order: o, api: widget.api)));
                            if (mounted) unawaited(_load());
                          },
                          icon: const Icon(Icons.videocam_outlined, size: 18),
                          label: const Text('Make reel on this food'),
                        ),
                      ),
                      const SizedBox(height: Sp.x2),
                    ],
                    CtaButton(label: 'Reorder', onPressed: () => reorder(context, o)),
                  ],
                ),
              ),
            )
          : null,
      body: RefreshIndicator(
        onRefresh: _load,
        child: ListView(
          padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x6),
          children: [
            FoodCard(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Tag(step.title, color: o.isFinal ? (o.status == 'delivered' ? c.ok : c.muted) : null),
                  const SizedBox(height: Sp.x2),
                  if (step.detail.isNotEmpty) Text(step.detail),
                  const SizedBox(height: 4),
                  Text(_date(context, o.placedAt ?? o.createdAt), style: tt.bodySmall?.copyWith(color: c.muted)),
                  if (o.refundNote.isNotEmpty) ...[
                    const SizedBox(height: Sp.x2),
                    Text(o.refundNote, style: tt.bodySmall?.copyWith(color: c.ok)),
                  ],
                ],
              ),
            ),
            const SizedBox(height: Sp.x3),
            OrderItemsCard(o),
            const SizedBox(height: Sp.x3),
            BillCard(o.bill, totalLabel: o.placedAt == null ? 'Total' : 'Paid', refundedPaise: o.refundedPaise),
          ],
        ),
      ),
    );
  }
}
