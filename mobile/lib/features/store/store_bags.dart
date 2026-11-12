import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../bazaar/bazaar_api.dart';
import 'store_logic.dart';
import 'store_models.dart';

// The Seller Hub's "Bags" tab: the shop's part of NeighborDoor store orders (GET /me/shop/bags) and
// what NeighborDoor owes the shop (GET /me/shop/ledger). A bag never shows the customer, the address
// or the order total: only what to pack, the shop's share and the pickup code for the captain.

/// How many bags are still to pack (the badge on the tab).
final ValueNotifier<int> hubBagsToPack = ValueNotifier<int>(0);

/// Set by a tapped "New NeighborDoor order to pack" notification; the hub opens the Bags tab.
final ValueNotifier<bool> hubOpenBags = ValueNotifier<bool>(false);

class HubBagsTab extends StatefulWidget {
  const HubBagsTab({super.key, this.client, this.store});
  final BazaarClient? client;
  final AppStore? store;
  @override
  State<HubBagsTab> createState() => _HubBagsTabState();
}

class _HubBagsTabState extends State<HubBagsTab> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  AppStore get _store => widget.store ?? AppStore.instance;
  List<Bag>? _bags;
  Ledger? _ledger;
  String _error = '';
  int _seq = 0, _toPack = 0;

  /// The bag whose "What can't you supply?" box is open.
  String _asking = '';
  final _reason = TextEditingController();
  StreamSubscription<String>? _sub;

  @override
  void initState() {
    super.initState();
    _sub = _store.ordersChanged.listen((_) => unawaited(_load()));
    hubOpenBags.addListener(_onOpen);
    unawaited(_load());
  }

  @override
  void dispose() {
    unawaited(_sub?.cancel());
    hubOpenBags.removeListener(_onOpen);
    _reason.dispose();
    super.dispose();
  }

  void _onOpen() {
    if (hubOpenBags.value) unawaited(_load());
  }

  Future<void> _load() async {
    final my = ++_seq;
    final had = _bags != null;
    final ledger = _client.shopLedger().then<Ledger?>((l) => l).onError<ApiException>((_, _) => null);
    try {
      final page = await _client.shopBags();
      final l = await ledger;
      if (!mounted || my != _seq) return;
      final before = _toPack;
      setState(() {
        _bags = page.items;
        _toPack = page.toPack;
        _ledger = l;
        _error = '';
      });
      hubBagsToPack.value = page.toPack;
      if (had && page.toPack > before) showToast(context, '📦 New NeighborDoor bag to pack! Open Bags.');
    } on ApiException catch (e) {
      await ledger;
      if (!mounted || my != _seq || e.isAuthLost || e.isWrongSide) return;
      setState(() => _error = e.message);
    }
  }

  /// POST /me/shop/bags/{order} {action, reason}.
  Future<void> _send(Bag b, String action) async {
    final reason = _reason.text.trim();
    if (action == 'cant_supply' && reason.runes.length < 3) {
      showToast(context, 'Say what you can\'t supply (for example: atta finished).');
      return;
    }
    try {
      await _client.shopBagAction(b.order, action, reason: reason.length > 200 ? reason.substring(0, 200) : reason);
      if (!mounted) return;
      setState(() {
        _asking = '';
        _reason.clear();
      });
      showToast(context, action == 'packed' ? 'Packed. A captain will come for it with this order number.' : "Okay. We'll try another shop for those items.");
    } on ApiException catch (e) {
      if (!mounted || e.isAuthLost) return;
      setState(() => _asking = '');
      showToast(context, e.message);
    }
    await _load();
  }

  void _ask(Bag b) => setState(() {
        _asking = b.order;
        _reason.clear();
      });

  @override
  Widget build(BuildContext context) {
    final bags = _bags;
    final ledger = _ledger;
    return RefreshIndicator(
      onRefresh: _load,
      child: ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
        children: [
          if (ledger != null) ...[_LedgerCard(ledger: ledger), gap12],
          if (_error.isNotEmpty && bags == null)
            EmptyState(icon: Icons.wifi_off_rounded, title: "Couldn't load bags", body: _error, actions: [OutlinedButton(onPressed: _load, child: const Text('Try again'))])
          else if (bags == null)
            const Padding(padding: EdgeInsets.all(32), child: Center(child: CircularProgressIndicator()))
          else if (bags.isEmpty)
            const EmptyState(
              icon: Icons.shopping_bag_outlined,
              title: 'No bags yet',
              body: 'When your shop is part of a NeighborDoor store, items customers order from the store show up here to pack.',
            )
          else
            for (final b in bags) ...[
              BagCard(
                bag: b,
                asking: _asking == b.order,
                reason: _reason,
                onPacked: () => _send(b, 'packed'),
                onAsk: () => _ask(b),
                onCantSupply: () => _send(b, 'cant_supply'),
                onBack: () => setState(() => _asking = ''),
              ),
              gap12,
            ],
        ],
      ),
    );
  }
}

/// "NEIGHBORDOOR ACCOUNT": the balance and the last 5 rows.
class _LedgerCard extends StatelessWidget {
  const _LedgerCard({required this.ledger});
  final Ledger ledger;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final rows = ledger.items.take(5).toList();
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          const FieldLabel('NeighborDoor account'),
          const SizedBox(height: 4),
          Text(ledgerBalanceText(ledger.balance), style: TextStyle(fontWeight: FontWeight.w900, fontSize: 18, color: ledger.balance < 0 ? c.danger : c.ink)),
          gap8,
          if (rows.isEmpty)
            Text('Your share of every delivered bag is added here. NeighborDoor pays it out every week.', style: TextStyle(color: c.muted, fontSize: 13.5))
          else
            for (final r in rows)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Row(children: [
                  Expanded(
                    child: Text(
                      [ledgerKindLabel(r.kind), if (r.order.isNotEmpty) r.order, if (r.note.isNotEmpty) r.note].join(' · '),
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(fontSize: 13.5),
                    ),
                  ),
                  gap8,
                  Text('${r.amount < 0 ? '−' : '+'}${inr(r.amount.abs())}', style: const TextStyle(fontWeight: FontWeight.w800, fontFeatures: [FontFeature.tabularFigures()])),
                ]),
              ),
        ]),
      ),
    );
  }
}

/// One bag: its code and status, what to pack with the shop's share, the pickup code, and the buttons.
class BagCard extends StatelessWidget {
  const BagCard({
    super.key,
    required this.bag,
    required this.asking,
    required this.reason,
    required this.onPacked,
    required this.onAsk,
    required this.onCantSupply,
    required this.onBack,
  });
  final Bag bag;
  final bool asking;
  final TextEditingController reason;
  final Future<void> Function() onPacked, onCantSupply;
  final VoidCallback onAsk, onBack;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final b = bag;
    final tone = switch (bagTone(b.status)) {
      BagTone.ok => c.ok,
      BagTone.bad => c.danger,
      BagTone.plain => b.status == 'placed' ? c.warn : null,
    };
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          Row(children: [
            Expanded(child: Text(b.code.isEmpty ? b.order : b.code, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w900, fontFeatures: [FontFeature.tabularFigures()]))),
            gap8,
            Flexible(child: Pill(bagStatusLabel(b.status), color: tone)),
          ]),
          gap8,
          for (final it in b.items)
            Padding(
              padding: const EdgeInsets.only(bottom: 4),
              child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Expanded(
                  child: Text.rich(TextSpan(children: [
                    TextSpan(text: '${it.qty}× ', style: const TextStyle(fontWeight: FontWeight.w800)),
                    TextSpan(text: it.name),
                    if (it.unit.isNotEmpty) TextSpan(text: ' ${it.unit}', style: TextStyle(color: c.muted, fontSize: 12.5)),
                  ])),
                ),
                gap8,
                Text(inr(it.share), style: const TextStyle(fontFeatures: [FontFeature.tabularFigures()])),
              ]),
            ),
          Divider(color: c.line, height: 16),
          Row(children: [
            Expanded(
              child: Text(
                [if (b.createdAt > 0) ago(b.createdAt), if (b.rider.isNotEmpty) 'Captain ${b.rider}'].join(' · '),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(color: c.muted, fontSize: 12.5),
              ),
            ),
            Text('Your share ${inr(b.share)}', style: const TextStyle(fontWeight: FontWeight.w900, fontFeatures: [FontFeature.tabularFigures()])),
          ]),
          if (b.status == 'rejected' && b.rejectReason.isNotEmpty) ...[
            gap8,
            Text('You said: “${b.rejectReason}”', style: TextStyle(color: c.muted, fontSize: 13)),
          ],
          if (b.pickupCode.isNotEmpty) ...[
            gap12,
            Container(
              padding: const EdgeInsets.all(12),
              decoration: BoxDecoration(color: c.accent.withValues(alpha: .10), borderRadius: BorderRadius.circular(12), border: Border.all(color: c.accent.withValues(alpha: .35))),
              child: Column(children: [
                Text('PICKUP CODE', style: TextStyle(color: c.muted, fontSize: 12, fontWeight: FontWeight.w800, letterSpacing: .6)),
                Semantics(
                  label: 'Pickup code ${b.pickupCode.split('').join(' ')}',
                  child: ExcludeSemantics(
                    child: Text(b.pickupCode, style: TextStyle(fontSize: 28, fontWeight: FontWeight.w900, color: c.accent, letterSpacing: 4, fontFeatures: const [FontFeature.tabularFigures()])),
                  ),
                ),
                Text('Read it out to the NeighborDoor captain who shows order ${b.order}.', textAlign: TextAlign.center, style: const TextStyle(fontSize: 13)),
              ]),
            ),
          ],
          if (asking) ...[
            gap12,
            const FieldLabel("What can't you supply?"),
            gap8,
            TextField(
              controller: reason,
              autofocus: true,
              maxLength: 200,
              textCapitalization: TextCapitalization.sentences,
              decoration: const InputDecoration(hintText: 'Atta finished', counterText: ''),
            ),
            gap8,
            Text("We'll try another shop for these items.", style: TextStyle(color: c.muted, fontSize: 13)),
            gap8,
            Row(children: [
              Expanded(child: AsyncButton(label: "Can't supply", color: c.danger, onPressed: onCantSupply)),
              gap8,
              Expanded(child: OutlinedButton(style: OutlinedButton.styleFrom(minimumSize: const Size(64, 48)), onPressed: onBack, child: const Text('Back'))),
            ]),
          ] else if (b.actions.isNotEmpty) ...[
            gap12,
            Row(children: [
              if (b.actions.contains('packed')) Expanded(child: AsyncButton(label: bagActionLabel('packed'), icon: Icons.inventory_2_outlined, onPressed: onPacked)),
              if (b.actions.contains('packed') && b.actions.contains('cant_supply')) gap8,
              if (b.actions.contains('cant_supply'))
                Expanded(
                  child: OutlinedButton(
                    style: OutlinedButton.styleFrom(minimumSize: const Size(64, 48)),
                    onPressed: onAsk,
                    child: Text(bagActionLabel('cant_supply'), overflow: TextOverflow.ellipsis),
                  ),
                ),
            ]),
          ],
        ]),
      ),
    );
  }
}
