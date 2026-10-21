import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/format.dart';
import '../../core/json.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/nav.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../deals/pay_panel.dart';
import 'account_bits.dart';
import 'person_sheet.dart';

// ------------------------------------------------------------------ data (GET /me/history)

class _HistPerson {
  const _HistPerson(this.id, this.name);
  final String id, name;

  static _HistPerson? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']);
    if (id == null) return null;
    final n = asStr(d['name'], 30);
    return _HistPerson(id, n.isEmpty ? 'Neighbor' : n);
  }
}

class _HistPay {
  const _HistPay({
    required this.method,
    required this.state,
    required this.amount,
    required this.ref,
    required this.paidAt,
    required this.confirmedAt,
    required this.fee,
    required this.feePaid,
    required this.feePaidAt,
  });
  final String method, state, ref;
  final int amount, paidAt, confirmedAt, fee, feePaidAt;
  final bool feePaid;

  bool get feeDue => fee > 0 && !feePaid;

  static _HistPay? parse(Object? v) {
    final d = asMap(v);
    if (d.isEmpty) return null;
    final ref = d['ref'] is String && RegExp(r'^[A-Za-z0-9]{1,30}$').hasMatch(d['ref'] as String) ? d['ref'] as String : '';
    final amount = asInt(d['amount'], 0, 0, 100000);
    return _HistPay(
      method: d['method'] == 'upi' || d['method'] == 'razorpay' ? d['method'] as String : 'cash',
      state: pickOf<String>(d['state'], const ['paid', 'confirmed', 'notreceived'], 'paid'),
      amount: amount,
      ref: ref,
      paidAt: _ts(d['paidAt']),
      confirmedAt: _ts(d['confirmedAt']),
      fee: asInt(d['fee'], 0, 0, amount),
      feePaid: asBool(d['feePaid']),
      feePaidAt: _ts(d['feePaidAt']),
    );
  }
}

int _ts(Object? v) => asInt(v, 0, 0, DateTime.now().millisecondsSinceEpoch + 86400000);

class _HistItem {
  const _HistItem({
    required this.id,
    required this.kind,
    required this.title,
    required this.toName,
    required this.area,
    required this.price,
    required this.status,
    required this.createdAt,
    required this.dealAt,
    required this.deliveredAt,
    required this.doneAt,
    required this.by,
    required this.helper,
    required this.rating,
    required this.pay,
  });
  final String id, kind, title, toName, area, status;
  final int price, createdAt, dealAt, deliveredAt, doneAt;
  final _HistPerson by, helper;
  final int? rating;
  final _HistPay? pay;

  /// Ride to Sector 15 · Helmet (rent) · Rajma chawal
  String get name => kind == 'bike'
      ? 'Ride to ${toName.isEmpty ? 'destination' : toName}'
      : kind == 'rent'
          ? '$title (rent)'
          : title;

  static _HistItem? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']);
    final kind = d['kind'];
    final by = _HistPerson.parse(d['by']), helper = _HistPerson.parse(d['helper']);
    if (id == null || kind is! String || !kinds.contains(kind) || by == null || helper == null) return null;
    final r = d['rating'];
    return _HistItem(
      id: id,
      kind: kind,
      title: asStr(d['title'], 80),
      toName: asStr(d['toName'], 60),
      area: asStr(d['area'], 60),
      price: asInt(d['price'], 0, 0, 100000),
      status: d['status'] == 'done' ? 'done' : 'accepted',
      createdAt: _ts(d['createdAt']),
      dealAt: _ts(d['dealAt']),
      deliveredAt: _ts(d['deliveredAt']),
      doneAt: _ts(d['doneAt']),
      by: by,
      helper: helper,
      rating: r is num ? asInt(r, 5, 1, 5) : null,
      pay: _HistPay.parse(d['pay']),
    );
  }
}

class _Expired {
  const _Expired({required this.id, required this.kind, required this.title, required this.toName, required this.price, required this.createdAt, required this.expiredAt});
  final String id, kind, title, toName;
  final int price, createdAt, expiredAt;

  static _Expired? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']);
    final kind = d['kind'];
    if (id == null || kind is! String || !requestKinds.contains(kind)) return null;
    return _Expired(
      id: id,
      kind: kind,
      title: asStr(d['title'], 80),
      toName: asStr(d['toName'], 60),
      price: asInt(d['price'], 0, 0, 100000),
      createdAt: _ts(d['createdAt']),
      expiredAt: _ts(d['expiredAt']),
    );
  }
}

const _roles = {
  'bike': ['Ride asked by', 'Ride given by', 'Ride completed'],
  'food': ['Ordered by', 'Cooked & delivered by', 'Delivered'],
  'rent': ['Asked by', 'Lent by', 'Completed'],
  'sell': ['Sold by', 'Bought by', 'Completed'],
};

// ------------------------------------------------------------------ the page

/// Order history: every order I made or delivered (with a bill for each), fees still to pay,
/// and requests nobody took (with "Post again").
class HistoryScreen extends StatefulWidget {
  const HistoryScreen({super.key});

  static const routeName = 'history';

  /// How many history pages are open (so other screens go back to it instead of opening another).
  static int openCount = 0;

  @override
  State<HistoryScreen> createState() => _HistoryScreenState();
}

class _HistoryScreenState extends State<HistoryScreen> {
  List<_HistItem>? _items;
  List<_Expired> _expired = const [];
  String? _error;

  @override
  void initState() {
    super.initState();
    HistoryScreen.openCount++;
    unawaited(_load());
  }

  @override
  void dispose() {
    HistoryScreen.openCount--;
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final r = await Api.instance.get('/me/history');
      if (!mounted) return;
      setState(() {
        _items = asList(r['items']).map(_HistItem.parse).whereType<_HistItem>().toList();
        _expired = asList(r['expired']).map(_Expired.parse).whereType<_Expired>().take(50).toList();
        _error = null;
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() => _error = e.isNetwork ? 'Check your internet and try again.' : e.message);
    }
  }

  Future<void> _repost(_Expired it) async {
    final s = AppStore.instance;
    if (!s.canWrite) {
      showToast(context, 'You can only view this page right now.');
      return;
    }
    final r = await runAction(context, () => Api.instance.post('/posts/${it.id}/repost'));
    if (r == null) return;
    s.lastPostAt = DateTime.now().millisecondsSinceEpoch; // the 8 s gap between new posts, like the website
    if (!mounted) return;
    final kind = asStr(r['kind'], 10);
    final k = requestKinds.contains(kind) ? kind : it.kind;
    Navigator.of(context).popUntil((route) => route.isFirst);
    AppNav.instance.go(k, sub: k == 'food' ? 'ask' : null);
    showToast(context, 'Posted again. Neighbors within ${AppConfig.radiusKm.round()} km can see it now.');
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final items = _items;
    Widget body;
    if (_error != null && items == null) {
      body = ListView(physics: const AlwaysScrollableScrollPhysics(), children: [
        EmptyState(
          icon: Icons.cloud_off_rounded,
          title: "Couldn't load your history",
          body: _error,
          actions: [OutlinedButton(onPressed: _load, child: const Text('Try again'))],
        ),
      ]);
    } else if (items == null) {
      body = ListView(physics: const AlwaysScrollableScrollPhysics(), children: [
        Padding(
          padding: const EdgeInsets.all(32),
          child: Column(children: [
            const CircularProgressIndicator(),
            gap12,
            Text('Loading your orders…', style: TextStyle(color: c.muted)),
          ]),
        ),
      ]);
    } else {
      final unpaid = items.where((it) => it.pay?.feeDue ?? false).toList();
      final unpaidSum = unpaid.fold<int>(0, (t, it) => t + it.pay!.fee);
      body = ListView(physics: const AlwaysScrollableScrollPhysics(), padding: const EdgeInsets.fromLTRB(16, 4, 16, 32), children: [
        if (items.isEmpty)
          const EmptyState(icon: Icons.receipt_long_outlined, title: 'No orders yet', body: 'When you order something or help a neighbor, the bill shows up here.')
        else ...[
          if (unpaid.isNotEmpty) ...[
            _FeeBox(
              color: c.food,
              children: [
                Row(children: [
                  Expanded(child: Text('App fee not paid on ${unpaid.length} ${plural(unpaid.length, 'order', 'orders')}', style: TextStyle(color: c.food, fontWeight: FontWeight.w800))),
                  Text(inr(unpaidSum), style: TextStyle(color: c.food, fontWeight: FontWeight.w800, fontFeatures: const [FontFeature.tabularFigures()])),
                ]),
                Text('Tap "Pay now" on each order below.', style: TextStyle(color: c.muted, fontSize: 13.5)),
              ],
            ),
            gap12,
          ],
          for (final it in items) ...[_HistRow(item: it, onTap: () => _bill(it)), gap8],
        ],
        if (_expired.isNotEmpty) ...[
          gap16,
          Row(children: [
            Text('Requests nobody took', style: context.tt.titleMedium),
            gap8,
            Pill('${_expired.length}'),
          ]),
          gap8,
          for (final it in _expired) ...[_ExpiredRow(item: it, onRepost: () => _repost(it)), gap8],
        ],
      ]);
    }
    return Scaffold(
      appBar: AppBar(
        title: const Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
          Text('Order history'),
          Text('Every order you made or delivered', style: TextStyle(fontSize: 13, fontWeight: FontWeight.w500)),
        ]),
      ),
      body: RefreshIndicator(onRefresh: _load, child: body),
    );
  }

  Future<void> _bill(_HistItem it) => showAppSheet<void>(context, builder: (ctx) => _BillSheet(item: it, onFeePaid: _load));
}

class _HistRow extends StatelessWidget {
  const _HistRow({required this.item, required this.onTap});
  final _HistItem item;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final it = item;
    final me = s.me.id;
    final iOrdered = it.by.id == me;
    final other = iOrdered ? it.helper : it.by;
    final role = it.kind == 'sell'
        ? (iOrdered ? 'You sold' : 'You bought')
        : iOrdered
            ? 'You ordered'
            : it.kind == 'bike'
                ? 'You gave the ride'
                : it.kind == 'food'
                    ? 'You cooked'
                    : 'You lent';
    final when = it.doneAt > 0 ? it.doneAt : (it.dealAt > 0 ? it.dealAt : it.createdAt);
    final kc = c.kind(it.kind);
    final pay = it.pay;
    return _KindCard(
      color: kc,
      onTap: onTap,
      child: Row(children: [
        _KindIcon(kind: it.kind),
        gap12,
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(it.name, style: const TextStyle(fontWeight: FontWeight.w700), maxLines: 2, overflow: TextOverflow.ellipsis),
            Text('$role · with ${other.name} · ${dateTime(when)}', style: TextStyle(color: c.muted, fontSize: 13)),
            if (it.status != 'done') Text('In progress', style: TextStyle(color: c.warn, fontSize: 13, fontWeight: FontWeight.w600)),
            if (pay != null && pay.feeDue)
              Padding(padding: const EdgeInsets.only(top: 4), child: Pill('App fee ${inr(pay.fee)} · Pay now', color: c.food)),
          ]),
        ),
        gap8,
        Text(inr(it.price), style: const TextStyle(fontWeight: FontWeight.w800, fontFeatures: [FontFeature.tabularFigures()])),
      ]),
    );
  }
}

class _ExpiredRow extends StatelessWidget {
  const _ExpiredRow({required this.item, required this.onRepost});
  final _Expired item;
  final Future<void> Function() onRepost;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final it = item;
    final kc = c.kind(it.kind);
    return _KindCard(
      color: kc,
      child: Row(children: [
        _KindIcon(kind: it.kind),
        gap12,
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(it.kind == 'bike' ? 'Ride to ${it.toName}' : it.title, style: const TextStyle(fontWeight: FontWeight.w700), maxLines: 2, overflow: TextOverflow.ellipsis),
            Text('Asked ${dateTime(it.createdAt)} · ${inr(it.price)}', style: TextStyle(color: c.muted, fontSize: 13)),
            Text('⏱ Nobody accepted · removed ${clock(it.expiredAt)}', style: TextStyle(color: c.muted, fontSize: 13)),
          ]),
        ),
        gap8,
        AsyncButton(label: 'Post again', small: true, expand: false, color: kc, onPressed: s.canWrite ? onRepost : null),
      ]),
    );
  }
}

/// A card with the section colour on its left edge (the website's .hist-row).
class _KindCard extends StatelessWidget {
  const _KindCard({required this.color, required this.child, this.onTap});
  final Color color;
  final Widget child;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Material(
      color: c.surface,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12), side: BorderSide(color: c.line)),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: Container(
          decoration: BoxDecoration(border: Border(left: BorderSide(color: color, width: 4))),
          padding: const EdgeInsets.all(12),
          child: child,
        ),
      ),
    );
  }
}

class _KindIcon extends StatelessWidget {
  const _KindIcon({required this.kind});
  final String kind;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Container(
      width: 36,
      height: 36,
      decoration: BoxDecoration(color: c.kind(kind), borderRadius: BorderRadius.circular(10)),
      child: Icon(kindIcon(kind), color: c.surface, size: 20),
    );
  }
}

class _FeeBox extends StatelessWidget {
  const _FeeBox({required this.color, required this.children});
  final Color color;
  final List<Widget> children;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: Color.alphaBlend(color.withValues(alpha: .08), c.surface),
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: color, width: 1.5),
      ),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, spacing: 8, children: children),
    );
  }
}

// ------------------------------------------------------------------ the bill for one order

class _BillSheet extends StatelessWidget {
  const _BillSheet({required this.item, required this.onFeePaid});
  final _HistItem item;
  final Future<void> Function() onFeePaid;

  String _payText(_HistPay pay) => pay.state == 'confirmed'
      ? '✓ Paid by ${pay.method == 'upi' ? 'UPI' : pay.method == 'razorpay' ? 'online (Razorpay)' : 'cash'}'
      : pay.state == 'paid'
          ? 'Marked paid, waiting'
          : 'Not received';

  String _paySub(_HistPay pay) => [
        if (pay.confirmedAt > 0) 'Received ${dateTime(pay.confirmedAt)}' else if (pay.paidAt > 0) 'Paid ${dateTime(pay.paidAt)}',
        if (pay.ref.isNotEmpty) 'Ref ${pay.ref}',
      ].join(' · ');

  /// The bill as plain text (for copying into a message or email).
  String _billText(AppStore s) {
    final it = item;
    final r = _roles[it.kind] ?? _roles['food']!;
    final me = s.me.id;
    String who(_HistPerson p) => p.id == me ? 'You' : p.name;
    final pay = it.pay;
    final payer = it.kind == 'sell' ? it.helper : it.by, payee = it.kind == 'sell' ? it.by : it.helper;
    final lines = <String>[
      '${AppConfig.appName} · Order ${orderNo(it.id)}',
      it.name,
      if (it.area.isNotEmpty) it.area,
      it.status == 'done' ? 'Order completed' : 'In progress',
      '',
      '${r[0]}: ${who(it.by)} (${dateTime(it.createdAt)})',
      '${r[1]}: ${who(it.helper)}${it.dealAt > 0 ? ' (accepted ${dateTime(it.dealAt)})' : ''}',
      '${r[2]}: ${it.deliveredAt > 0 || it.doneAt > 0 ? dateTime(it.deliveredAt > 0 ? it.deliveredAt : it.doneAt) : 'Not yet'}',
      'Payment: ${pay != null ? _payText(pay).replaceAll('✓ ', '') : it.price > 0 ? 'Not paid yet' : 'Free'}${pay != null && _paySub(pay).isNotEmpty ? ' (${_paySub(pay)})' : ''}',
      if (it.rating != null) 'Rating: ${'★' * it.rating!}${'☆' * (5 - it.rating!)}',
      'Amount${payer.id == me ? ' you paid' : payee.id == me ? ' you received' : ''}: ${inr(pay != null ? pay.amount : it.price)}',
    ];
    return lines.join('\n');
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final it = item;
    final me = s.me.id;
    final r = _roles[it.kind] ?? _roles['food']!;
    final pay = it.pay;
    final kc = c.kind(it.kind);
    final payer = it.kind == 'sell' ? it.helper : it.by, payee = it.kind == 'sell' ? it.by : it.helper;
    final done = it.status == 'done';
    final finished = it.deliveredAt > 0 ? it.deliveredAt : it.doneAt;

    Widget row(String label, Widget value, [String sub = '']) => Container(
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
          decoration: BoxDecoration(border: Border(bottom: BorderSide(color: c.line))),
          child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Expanded(child: Text(label, style: TextStyle(color: c.muted))),
            gap12,
            Flexible(
              child: Column(crossAxisAlignment: CrossAxisAlignment.end, children: [
                DefaultTextStyle.merge(style: const TextStyle(fontWeight: FontWeight.w600), textAlign: TextAlign.right, child: value),
                if (sub.isNotEmpty) Text(sub, textAlign: TextAlign.right, style: TextStyle(color: c.muted, fontSize: 12.5)),
              ]),
            ),
          ]),
        );
    Widget person(_HistPerson p) => InkWell(
          onTap: () => showPersonSheet(context, p.id),
          child: Text(p.id == me ? 'You' : p.name, style: TextStyle(color: c.accent, fontWeight: FontWeight.w700, decoration: TextDecoration.underline, decorationColor: c.accent)),
        );

    Widget? fee;
    if (pay != null && pay.fee > 0) {
      final pct = pctText(pay.fee / (pay.amount < 1 ? 1 : pay.amount) * 100);
      final head = 'App fee ($pct% of ${inr(pay.amount)})';
      fee = pay.feePaid
          ? _FeeBox(color: c.accent, children: [
              Row(children: [
                Expanded(child: Text(head, style: TextStyle(color: c.accent, fontWeight: FontWeight.w800))),
                Text(inr(pay.fee), style: TextStyle(color: c.accent, fontWeight: FontWeight.w800)),
              ]),
              Text('✓ Paid to ${s.config.adminName} ${dateTime(pay.feePaidAt)}', style: TextStyle(color: c.muted, fontSize: 13.5)),
            ])
          : _FeeBox(color: c.food, children: [
              Row(children: [
                Expanded(child: Text(head, style: TextStyle(color: c.food, fontWeight: FontWeight.w800))),
                Text(inr(pay.fee), style: TextStyle(color: c.food, fontWeight: FontWeight.w800)),
              ]),
              Text('Not paid yet. You promised this to the app for this order.', style: TextStyle(color: c.food, fontWeight: FontWeight.w700, fontSize: 13.5)),
              AsyncButton(
                label: 'Pay now ${inr(pay.fee)}',
                color: c.danger,
                onPressed: s.canWrite
                    ? () async {
                        final nav = Navigator.of(context);
                        final bill = ModalRoute.of(context);
                        await showFeeSheet(context, postId: it.id, amount: pay.amount, fee: pay.fee, label: it.name, after: () {
                          // close this (now outdated) bill, but never anything else, then reload the list
                          if (bill != null && bill.isActive) bill.isCurrent ? nav.pop() : nav.removeRoute(bill);
                          unawaited(onFeePaid());
                        });
                      }
                    : null,
              ),
            ]);
    }

    return SheetBody(
      kind: it.kind == 'dish' ? 'food' : it.kind,
      title: 'Order ${orderNo(it.id)}',
      subtitle: kindInfo[it.kind]?.label ?? '',
      children: [
        Container(
          clipBehavior: Clip.antiAlias,
          decoration: BoxDecoration(borderRadius: BorderRadius.circular(14), border: Border.all(color: c.line)),
          child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
            Container(
              padding: const EdgeInsets.all(14),
              decoration: BoxDecoration(color: Color.alphaBlend(kc.withValues(alpha: .10), c.surface), border: Border(bottom: BorderSide(color: c.line))),
              child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Expanded(
                  child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                    Text(it.name, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 16.5)),
                    if (it.area.isNotEmpty) Text(it.area, style: TextStyle(color: c.muted, fontSize: 13)),
                  ]),
                ),
                gap8,
                done ? Pill('Order completed', color: c.ok) : const Pill('In progress'),
              ]),
            ),
            row(r[0], person(it.by), dateTime(it.createdAt)),
            row(r[1], person(it.helper), it.dealAt > 0 ? 'Accepted ${dateTime(it.dealAt)}' : ''),
            row(r[2], Text(finished > 0 ? dateTime(finished) : 'Not yet')),
            if (pay != null) row('Payment', Text(_payText(pay)), _paySub(pay)) else row('Payment', Text(it.price > 0 ? 'Not paid yet' : 'Free')),
            if (it.rating != null) row('Rating', Text('${'★' * it.rating!}${'☆' * (5 - it.rating!)}', style: TextStyle(color: c.sell))),
            Container(
              color: c.sunk,
              padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
              child: Row(children: [
                Expanded(
                  child: Text('Amount${payer.id == me ? ' you paid' : payee.id == me ? ' you received' : ''}',
                      style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 16)),
                ),
                Text(inr(pay != null ? pay.amount : it.price), style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 16, fontFeatures: [FontFeature.tabularFigures()])),
              ]),
            ),
          ]),
        ),
        if (fee != null) ...[gap12, fee],
        gap16,
        OutlinedButton.icon(
          onPressed: () async {
            await Clipboard.setData(ClipboardData(text: _billText(s)));
            if (context.mounted) showToast(context, 'Bill copied. Paste it in a message or email.');
          },
          icon: const Icon(Icons.copy_rounded, size: 18),
          label: const Text('Copy bill'),
        ),
        gap8,
        OutlinedButton.icon(
          onPressed: () => openLink(context, mailtoUri(AppConfig.helpEmail, subject: 'Problem with order ${orderNo(it.id)}'), failText: 'No email app found. Write to ${AppConfig.helpEmail}'),
          icon: const Icon(Icons.report_outlined, size: 18),
          label: const Text('Report a problem with this order'),
        ),
        gap8,
        TextButton(onPressed: () => Navigator.pop(context), child: const Text('← All orders')),
      ],
    );
  }
}
