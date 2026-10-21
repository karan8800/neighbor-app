import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../deals/deal_bits.dart';
import 'account_bits.dart';

/// Money I earned as the receiver, and the NeighborDoor fee I owe on online payments (from the feed).
({int online, int cash, int fees, int count, int claimed, int verified, int due, int pendingCheck}) earningsOf(AppStore s) {
  final e = s.earnings;
  return (
    online: e.online,
    cash: e.cash,
    fees: e.fees,
    count: e.count,
    claimed: e.claimed,
    verified: e.verified,
    due: e.due,
    pendingCheck: (e.claimed - e.verified).clamp(0, 1 << 30),
  );
}

/// A small "Your earnings" card (shows nothing until I've been paid at least once).
class EarningsCard extends StatelessWidget {
  const EarningsCard({super.key, this.onTap});
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final e = earningsOf(s);
    if (e.count == 0) return const SizedBox.shrink();
    return Material(
      color: Color.alphaBlend(c.accent.withValues(alpha: .08), c.surface),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14), side: BorderSide(color: c.accent.withValues(alpha: .4))),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap ?? () => showEarningsSheet(context),
        child: Padding(
          padding: const EdgeInsets.all(14),
          child: Row(children: [
            Icon(Icons.account_balance_wallet_outlined, color: c.accent, size: 28),
            gap12,
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text('Your earnings', style: TextStyle(color: c.muted, fontSize: 13)),
                Text(inr(e.online + e.cash), style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 20, fontFeatures: [FontFeature.tabularFigures()])),
                e.due > 0
                    ? Text('NeighborDoor fee due: ${inr(e.due)}', style: TextStyle(color: c.food, fontWeight: FontWeight.w700, fontSize: 13))
                    : Text('No fees due', style: TextStyle(color: c.muted, fontSize: 13)),
              ]),
            ),
            Icon(Icons.chevron_right_rounded, color: c.muted),
          ]),
        ),
      ),
    );
  }
}

/// What I earned helping neighbors, the fee breakdown, and paying the fee that's due.
Future<void> showEarningsSheet(BuildContext context) => showAppSheet<void>(context, builder: (ctx) => const _EarningsSheet());

class _EarningsSheet extends StatelessWidget {
  const _EarningsSheet();

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final e = earningsOf(s);
    final adminUpi = s.config.adminUpi;
    const figs = [FontFeature.tabularFigures()];

    Widget stat(String v, String l) => Expanded(
          child: Container(
            padding: const EdgeInsets.all(10),
            decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(12)),
            child: Column(children: [
              Text(v, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 19, fontFeatures: figs)),
              Text(l, textAlign: TextAlign.center, style: TextStyle(color: c.muted, fontSize: 12.5)),
            ]),
          ),
        );
    Widget line(String l, String v, {bool total = false}) => Padding(
          padding: const EdgeInsets.symmetric(vertical: 3),
          child: Row(children: [
            Expanded(child: Text(l, style: TextStyle(fontWeight: total ? FontWeight.w700 : FontWeight.w400))),
            gap8,
            Text(v, style: TextStyle(fontWeight: total ? FontWeight.w700 : FontWeight.w500, fontFeatures: figs)),
          ]),
        );

    final List<Widget> pay;
    if (e.due > 0 && adminUpi.isNotEmpty) {
      final link = upiLink(adminUpi, s.config.adminName, e.due, 'NeighborDoor fee');
      pay = [
        CopyRow(adminUpi, label: 'UPI ID'),
        gap8,
        OutlinedButton.icon(
          onPressed: () => openLink(context, link, failText: 'No UPI app found on this phone. Copy the UPI ID and pay from any UPI app.'),
          icon: const Icon(Icons.account_balance_wallet_outlined, size: 18),
          label: const Text('Open UPI app'),
        ),
        gap8,
        AsyncButton(
          label: "I've paid ${inr(e.due)}",
          icon: Icons.check_rounded,
          onPressed: s.canWrite
              ? () async {
                  final amount = e.due;
                  final r = await runAction(context, () => Api.instance.post('/me/dues', {'amount': amount}));
                  if (r == null || !context.mounted) return;
                  Navigator.pop(context);
                  showToast(context, 'Thanks! The admin will verify your payment.');
                }
              : null,
        ),
      ];
    } else if (e.due > 0) {
      pay = [Text("The admin hasn't added a UPI ID for fees yet. You can pay later.", style: TextStyle(color: c.muted))];
    } else {
      pay = [Text("You're all settled. Cash payments have no fee.", style: TextStyle(color: c.muted))];
    }

    return SheetBody(title: 'Your earnings', subtitle: 'Money you received from neighbors', children: [
      Row(children: [
        stat(inr(e.online), 'online (UPI)'),
        gap8,
        stat(inr(e.cash), 'cash'),
        gap8,
        stat('${e.count}', 'payments'),
      ]),
      gap16,
      line('NeighborDoor fee on online payments (now ${pctText(s.config.feeNow)}%)', inr(e.fees)),
      line("You've paid", inr(e.claimed)),
      if (e.pendingCheck > 0) line('Waiting for admin to verify', inr(e.pendingCheck)),
      Divider(height: 14, color: c.line),
      line('Fee due now', inr(e.due), total: true),
      gap16,
      ...pay,
    ]);
  }
}
