import 'package:flutter/material.dart';

import '../../core/geo.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';

/// What a payment is for, in words ("ride to Sector 15", "Paneer rent").
String forWhat(Post p) => switch (p.kind) {
      'bike' => 'ride to ${p.toName}',
      'rent' => '${p.title} rent',
      _ => p.title,
    };

/// Finished deals and average stars for a neighbor in one section (server reputation, else counted here).
({int n, double? avg}) helperRep(AppStore s, String uid, [String kind = 'food']) {
  final rep = s.people[uid]?.rep[kind];
  if (rep != null) {
    final avg = rep.avg;
    return (n: rep.n.clamp(0, 1000000), avg: avg == null || avg < 1 || avg > 5 ? null : avg);
  }
  var n = 0, sum = 0, rated = 0;
  for (final q in s.posts.values) {
    if (q.kind == kind && q.helper == uid && q.status == 'done') {
      n++;
      if (q.rating != null) {
        sum += q.rating!;
        rated++;
      }
    }
  }
  return (n: n, avg: rated > 0 ? sum / rated : null);
}

const repWords = {
  'food': ['New cook', 'meal cooked', 'meals cooked'],
  'bike': ['New rider', 'ride given', 'rides given'],
  'rent': ['New lender', 'item lent', 'items lent'],
};

/// "★ 4.6 · 12 meals cooked", or "New cook".
String repText(AppStore s, String uid, [String kind = 'food']) {
  final r = helperRep(s, uid, kind);
  final w = repWords[kind] ?? repWords['food']!;
  if (r.n == 0) return w[0];
  return '${r.avg != null ? '★ ${r.avg!.toStringAsFixed(1)} · ' : ''}${r.n} ${r.n == 1 ? w[1] : w[2]}';
}

/// How far a neighbor's home is from the post, or null when unknown.
double? distBetween(AppStore s, String uid, Post p) {
  if (uid == s.me.id) return s.me.hasLocation ? kmBetween(s.me.lat!, s.me.lng!, p.lat, p.lng) : null;
  final pp = s.people[uid];
  return pp != null && pp.lat != null && pp.lng != null ? kmBetween(pp.lat!, pp.lng!, p.lat, p.lng) : null;
}

/// upi://pay link with the amount filled in.
Uri upiLink(String vpa, String name, int amount, String note) {
  // cut by whole characters, so an emoji in a dish name is never split in half
  String cut(String v, int n) => v.characters.length > n ? v.characters.take(n).toString() : v;
  final q = [
    ['pa', vpa],
    ['pn', cut(name, 40)],
    ['am', amount.toStringAsFixed(2)],
    ['cu', 'INR'],
    ['tn', cut(note, 50)],
  ];
  return Uri.parse('upi://pay?${q.map((e) => '${e[0]}=${Uri.encodeComponent(e[1])}').join('&')}');
}

final RegExp _refOk = RegExp(r'^[A-Za-z0-9]{6,30}$');

/// The body of a "pay by UPI" sheet: what it's for, the UPI app button, the UPI ID to copy,
/// an optional reference number and the "I've paid" button. [onPaid] gets the reference.
class UpiPayBody extends StatefulWidget {
  const UpiPayBody({
    super.key,
    required this.title,
    required this.subtitle,
    required this.rows,
    required this.vpa,
    required this.link,
    required this.appNote,
    required this.paidHint,
    required this.paidLabel,
    required this.onPaid,
  });
  final String title, subtitle, vpa, appNote, paidHint, paidLabel;
  final List<(String, String)> rows; // breakdown lines; the last one is the total
  final Uri link;
  final Future<void> Function(String ref) onPaid;

  @override
  State<UpiPayBody> createState() => _UpiPayBodyState();
}

class _UpiPayBodyState extends State<UpiPayBody> with WidgetsBindingObserver {
  final _ref = TextEditingController();
  final _paidKey = GlobalKey();
  bool _wentToApp = false, _pulse = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _ref.dispose();
    super.dispose();
  }

  // Coming back from GPay/PhonePe: point at the button that finishes the step.
  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state != AppLifecycleState.resumed || !_wentToApp || !mounted) return;
    _wentToApp = false;
    setState(() => _pulse = true);
    final ctx = _paidKey.currentContext;
    if (ctx != null) Scrollable.ensureVisible(ctx, duration: const Duration(milliseconds: 300), alignment: 1);
  }

  Future<void> _paid() async {
    final ref = _ref.text.replaceAll(RegExp(r'\s+'), '');
    if (ref.isNotEmpty && !_refOk.hasMatch(ref)) {
      showToast(context, 'The reference should be letters and numbers only');
      return;
    }
    await widget.onPaid(ref);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final s = context.store;
    return SheetBody(title: widget.title, subtitle: widget.subtitle, children: [
      Container(
        padding: const EdgeInsets.all(14),
        decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(14)),
        child: Column(children: [
          for (var i = 0; i < widget.rows.length; i++)
            Padding(
              padding: EdgeInsets.only(top: i == 0 ? 0 : 6),
              child: Row(children: [
                Expanded(
                    child: Text(widget.rows[i].$1,
                        style: TextStyle(fontWeight: i == widget.rows.length - 1 ? FontWeight.w800 : FontWeight.w500, color: i == widget.rows.length - 1 ? c.ink : c.muted))),
                Text(widget.rows[i].$2,
                    style: TextStyle(fontWeight: i == widget.rows.length - 1 ? FontWeight.w800 : FontWeight.w600, fontFeatures: const [FontFeature.tabularFigures()])),
              ]),
            ),
        ]),
      ),
      gap16,
      FilledButton.icon(
        onPressed: () async {
          _wentToApp = true;
          final ok = await openLink(context, widget.link, failText: 'No UPI app found on this phone. Copy the UPI ID and pay from any UPI app.');
          if (!ok) _wentToApp = false;
        },
        icon: const Icon(Icons.account_balance_wallet_outlined),
        label: const Text('Pay with UPI app'),
      ),
      gap8,
      Hint(widget.appNote),
      gap12,
      CopyRow(widget.vpa, label: 'UPI ID'),
      gap8,
      Theme(
        data: Theme.of(context).copyWith(dividerColor: Colors.transparent),
        child: ExpansionTile(
          tilePadding: EdgeInsets.zero,
          title: const Text('Add UPI reference number (optional)', style: TextStyle(fontSize: 14.5, fontWeight: FontWeight.w600)),
          children: [
            TextField(
              controller: _ref,
              maxLength: 30,
              keyboardType: TextInputType.visiblePassword,
              decoration: const InputDecoration(labelText: 'UPI reference / UTR', hintText: '12-digit number from your UPI app', counterText: ''),
            ),
            gap8,
          ],
        ),
      ),
      gap8,
      Hint(widget.paidHint),
      gap8,
      AnimatedContainer(
        key: _paidKey,
        duration: const Duration(milliseconds: 400),
        decoration: BoxDecoration(
          borderRadius: BorderRadius.circular(16),
          boxShadow: _pulse ? [BoxShadow(color: c.accent.withValues(alpha: .45), blurRadius: 14, spreadRadius: 2)] : const [],
        ),
        child: AsyncButton(label: widget.paidLabel, icon: Icons.check_rounded, onPressed: s.canWrite ? _paid : null),
      ),
    ]);
  }
}
