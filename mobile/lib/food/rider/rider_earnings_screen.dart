import 'dart:async';

import 'package:flutter/material.dart';

import '../../ui/theme.dart';
import '../models.dart';
import '../theme.dart';
import '../widgets.dart';
import 'rider_api.dart';
import 'rider_models.dart';

/// Ledger history for a rider (`GET /v1/food/rider/earnings`). What is listed here is exactly what will be paid.
class FoodRiderEarningsScreen extends StatefulWidget {
  const FoodRiderEarningsScreen({super.key, this.api});
  final FoodRiderApi? api;

  @override
  State<FoodRiderEarningsScreen> createState() => _FoodRiderEarningsScreenState();
}

class _FoodRiderEarningsScreenState extends State<FoodRiderEarningsScreen> {
  late final FoodRiderApi _api = widget.api ?? FoodRiderApi.instance;
  final List<FoodRiderEarning> _items = [];
  String _next = '';
  bool _loading = true, _loadingMore = false;
  String _error = '';

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load({bool more = false}) async {
    if (more && (_loadingMore || _next.isEmpty)) return;
    setState(() {
      if (more) {
        _loadingMore = true;
      } else {
        _loading = true;
        _error = '';
      }
    });
    try {
      final page = await _api.earnings(after: more ? _next : '');
      if (!mounted) return;
      setState(() {
        if (!more) _items.clear();
        _items.addAll(page.items);
        _next = page.next;
        _error = '';
      });
    } on Object {
      if (!mounted) return;
      setState(() => _error = 'Could not load earnings. Pull down to try again.');
    } finally {
      if (mounted) {
        setState(() {
          _loading = false;
          _loadingMore = false;
        });
      }
    }
  }

  String _formatTime(DateTime? at) {
    if (at == null) return '';
    final h = at.hour % 12 == 0 ? 12 : at.hour % 12;
    final m = at.minute.toString().padLeft(2, '0');
    final ap = at.hour >= 12 ? 'pm' : 'am';
    return '${at.day}/${at.month} · $h:$m $ap';
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    return Scaffold(
      appBar: AppBar(title: const Text('Rider earnings')),
      body: RefreshIndicator(
        onRefresh: _load,
        child: _loading && _items.isEmpty
            ? const Center(child: CircularProgressIndicator())
            : _error.isNotEmpty && _items.isEmpty
            ? ListView(
                children: [
                  FoodEmpty(icon: Icons.wifi_off_rounded, title: 'Could not load earnings', body: _error, action: 'Try again', onAction: () => unawaited(_load())),
                ],
              )
            : _items.isEmpty
            ? ListView(
                children: const [
                  FoodEmpty(
                    icon: Icons.account_balance_wallet_outlined,
                    title: 'No earnings yet',
                    body: 'Completed deliveries, tips and wait bonuses appear here.',
                  ),
                ],
              )
            : ListView.separated(
                padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x2, Sp.side, Sp.x6),
                itemCount: _items.length + (_next.isNotEmpty ? 1 : 0),
                separatorBuilder: (_, _) => const SizedBox(height: Sp.x2),
                itemBuilder: (context, i) {
                  if (i == _items.length) {
                    return OutlinedButton(
                      onPressed: _loadingMore ? null : () => unawaited(_load(more: true)),
                      child: _loadingMore
                          ? const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(strokeWidth: 2))
                          : const Text('Load more'),
                    );
                  }
                  final e = _items[i];
                  return FoodCard(
                    padding: const EdgeInsets.symmetric(horizontal: Sp.x4, vertical: Sp.x3),
                    child: Row(
                      children: [
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(riderEarningLabel(e.kind), style: tt.titleSmall),
                              Text(
                                [e.ref, _formatTime(e.at)].where((s) => s.isNotEmpty).join(' · '),
                                style: tt.bodySmall?.copyWith(color: c.muted),
                              ),
                            ],
                          ),
                        ),
                        Text(
                          '${e.amountPaise < 0 ? '−' : '+'}${rupees(e.amountPaise.abs())}',
                          style: tt.titleSmall?.copyWith(color: e.amountPaise < 0 ? c.danger : c.ok),
                        ),
                      ],
                    ),
                  );
                },
              ),
      ),
    );
  }
}
