import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../ui/theme.dart';
import '../api.dart';
import '../models.dart';
import '../theme.dart';
import '../widgets.dart';

void openFoodCommissions(BuildContext context, {FoodApi? api}) =>
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => FoodCommissionsScreen(api: api))));

/// Shows pending, eligible and paid creator commissions earned from verified reels and share links.
class FoodCommissionsScreen extends StatefulWidget {
  const FoodCommissionsScreen({super.key, this.api});
  final FoodApi? api;

  @override
  State<FoodCommissionsScreen> createState() => _FoodCommissionsScreenState();
}

class _FoodCommissionsScreenState extends State<FoodCommissionsScreen> {
  late final FoodApi _api = widget.api ?? FoodApi.instance;
  final List<FoodCommissionEntry> _items = [];
  int _pending = 0, _eligible = 0, _paid = 0;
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
      final sum = await _api.commissions(after: reset ? '' : _next);
      if (!mounted) return;
      setState(() {
        _pending = sum.pendingPaise;
        _eligible = sum.eligiblePaise;
        _paid = sum.paidPaise;
        if (reset) _items.clear();
        _items.addAll(sum.items);
        _next = sum.next;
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
    final c = context.c, tt = context.tt;
    return Scaffold(
      appBar: AppBar(title: const Text('Commission Earned')),
      body: _first
          ? const LoadState()
          : _error != null && _items.isEmpty
          ? LoadState(error: _error, onRetry: () => _load(reset: true))
          : RefreshIndicator(
              onRefresh: () => _load(reset: true),
              child: ListView(
                padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x2, Sp.side, Sp.x6),
                children: [
                  Row(
                    children: [
                      Expanded(child: _Stat('Pending', rupees(_pending), c.warn)),
                      const SizedBox(width: Sp.x2),
                      Expanded(child: _Stat('Eligible', rupees(_eligible), c.accent)),
                      const SizedBox(width: Sp.x2),
                      Expanded(child: _Stat('Paid', rupees(_paid), c.ok)),
                    ],
                  ),
                  const SizedBox(height: Sp.x3),
                  FoodCard(
                    child: Text(
                      'Commission comes from NeighborDoor’s fee — never from the restaurant’s food price. It moves from Pending to Eligible only after the restaurant is paid out for that delivered order.',
                      style: tt.bodySmall?.copyWith(color: c.muted),
                    ),
                  ),
                  const SizedBox(height: Sp.x4),
                  Text('History', style: tt.titleMedium),
                  const SizedBox(height: Sp.x2),
                  if (_items.isEmpty)
                    const FoodEmpty(
                      icon: Icons.payments_outlined,
                      title: 'No commissions yet',
                      body: 'Share a dish, share a restaurant, or make a reel on a delivered order to earn when others order.',
                    )
                  else ...[
                    for (final e in _items) ...[
                      FoodCard(
                        child: Row(
                          children: [
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Row(
                                    children: [
                                      Tag(e.sourceLabel),
                                      const SizedBox(width: Sp.x2),
                                      Tag(
                                        e.statusLabel,
                                        color: e.status == 'paid' ? c.ok : e.status == 'eligible' ? c.accent : c.warn,
                                      ),
                                    ],
                                  ),
                                  const SizedBox(height: 6),
                                  Text('${e.orderRef} · ${e.restaurantName}', maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.titleSmall),
                                  if (e.createdAt != null)
                                    Text(
                                      MaterialLocalizations.of(context).formatMediumDate(e.createdAt!),
                                      style: tt.bodySmall?.copyWith(color: c.muted),
                                    ),
                                ],
                              ),
                            ),
                            const SizedBox(width: Sp.x2),
                            Text(rupees(e.amountPaise), style: tt.titleMedium),
                          ],
                        ),
                      ),
                      const SizedBox(height: Sp.x2),
                    ],
                    if (_next.isNotEmpty)
                      Center(
                        child: _loading
                            ? const Padding(padding: EdgeInsets.all(Sp.x3), child: CircularProgressIndicator())
                            : TextButton(onPressed: _load, child: const Text('Show older')),
                      ),
                  ],
                ],
              ),
            ),
    );
  }
}

class _Stat extends StatelessWidget {
  const _Stat(this.label, this.value, this.tint);
  final String label, value;
  final Color tint;

  @override
  Widget build(BuildContext context) {
    final tt = context.tt;
    return FoodCard(
      padding: const EdgeInsets.all(Sp.x3),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(label, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.bodySmall?.copyWith(color: context.c.muted)),
          const SizedBox(height: 4),
          FittedBox(
            fit: BoxFit.scaleDown,
            alignment: Alignment.centerLeft,
            child: Text(value, style: tt.titleLarge?.copyWith(color: tint, fontWeight: FontWeight.w700)),
          ),
        ],
      ),
    );
  }
}
