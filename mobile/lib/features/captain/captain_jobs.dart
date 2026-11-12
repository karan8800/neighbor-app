import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../store/store_logic.dart';
import '../store/store_models.dart';
import 'captain_api.dart';

// The captain's deliveries (captain_jobs.go): offers near them, their one active job with a bag per
// shop (each needs the shop's pickup code), the drop with the customer's 4-digit code, and their
// NeighborDoor account.

/// How often the list is refreshed while the captain is online or has a job.
const captainJobsEvery = Duration(seconds: 20);

/// Bumped by a tapped "Delivery near you" notification; the jobs reload.
final ValueNotifier<int> captainJobsPing = ValueNotifier<int>(0);

final RegExp _fourDigits = RegExp(r'^\d{4}$');

class CaptainJobs extends StatefulWidget {
  const CaptainJobs({super.key, required this.online, this.refresh = 0, this.client, this.store, this.onDelivered, this.every = captainJobsEvery});

  /// The captain's Online switch; offline shows "You're offline" and stops the polling (unless a job is active).
  final bool online;

  /// Bumped by the screen's pull-to-refresh.
  final int refresh;
  final CaptainClient? client;
  final AppStore? store;

  /// After a delivery: today's numbers changed.
  final VoidCallback? onDelivered;
  final Duration every;

  @override
  State<CaptainJobs> createState() => _CaptainJobsState();
}

class _CaptainJobsState extends State<CaptainJobs> with WidgetsBindingObserver {
  CaptainClient get _client => widget.client ?? CaptainClient.instance;
  AppStore get _store => widget.store ?? AppStore.instance;
  JobsPage? _data;
  Ledger? _ledger;
  String _error = '';
  int _seq = 0;
  Timer? _timer;
  StreamSubscription<String>? _sub;
  bool _front = true;
  final Map<String, TextEditingController> _codes = {};
  final TextEditingController _otp = TextEditingController();

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _sub = _store.ordersChanged.listen((_) => unawaited(_load()));
    captainJobsPing.addListener(_onPing);
    _timer = Timer.periodic(widget.every, (_) => _tick());
    unawaited(_load());
  }

  @override
  void didUpdateWidget(CaptainJobs old) {
    super.didUpdateWidget(old);
    if (old.online != widget.online || old.refresh != widget.refresh) unawaited(_load());
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    captainJobsPing.removeListener(_onPing);
    _timer?.cancel();
    unawaited(_sub?.cancel());
    for (final t in _codes.values) {
      t.dispose();
    }
    _otp.dispose();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    _front = state == AppLifecycleState.resumed;
    if (_front) unawaited(_load());
  }

  void _onPing() => unawaited(_load());

  /// Polls only in front, and only while online or with a job to finish.
  void _tick() {
    if (_front && (widget.online || _data?.active != null)) unawaited(_load());
  }

  Future<void> _load() async {
    final my = ++_seq;
    final ledger = _client.ledger().onError<ApiException>((_, _) => null);
    try {
      final r = await _client.jobs();
      final l = await ledger;
      if (!mounted || my != _seq) return;
      final prev = _data;
      setState(() {
        _data = r;
        _ledger = l;
        _error = '';
      });
      // only offers that arrive while the screen is open
      if (prev != null && r.active == null && r.offers.length > prev.offers.length) showToast(context, '🛵 New delivery near you!');
    } on ApiException catch (e) {
      await ledger;
      if (!mounted || my != _seq || e.isAuthLost || e.isWrongSide) return;
      setState(() => _error = e.message);
    }
  }

  TextEditingController _codeFor(String shop) => _codes.putIfAbsent(shop, TextEditingController.new);

  /// POST /me/captain/jobs/{id}; errors are shown as the server words them.
  Future<void> _act(Job j, String action, {String shop = ''}) async {
    var code = '', otp = '';
    if (action == 'pickup') {
      code = _codeFor(shop).text.trim();
      if (!_fourDigits.hasMatch(code)) {
        showToast(context, "Enter the shop's 4-digit pickup code.");
        return;
      }
    }
    if (action == 'deliver') {
      otp = _otp.text.trim();
      if (!_fourDigits.hasMatch(otp)) {
        showToast(context, "Enter the customer's 4-digit code.");
        return;
      }
    }
    try {
      final r = await _client.jobAction(j.id, action, shop: shop, code: code, otp: otp);
      if (!mounted) return;
      FocusManager.instance.primaryFocus?.unfocus();
      showToast(
        context,
        switch (action) {
          'accept' => "It's yours! Go to the shops and collect the bags.",
          'pickup' => r?.status == 'picked' ? 'All bags picked up. Now deliver it.' : 'Bag picked up.',
          _ => 'Delivered. Nice work!',
        },
      );
      if (action == 'pickup') _codeFor(shop).clear();
      if (action == 'deliver') {
        _otp.clear();
        widget.onDelivered?.call();
      }
    } on ApiException catch (e) {
      if (!mounted || e.isAuthLost) return;
      showToast(context, e.message);
      if (e.code == 'wrong_code' || e.code == 'otp_wrong') return;
    }
    await _load();
  }

  @override
  Widget build(BuildContext context) {
    final d = _data;
    final ledger = _ledger;
    final acct = ledger == null ? null : _AccountCard(ledger: ledger);
    if (d == null) {
      if (_error.isNotEmpty) {
        return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          ?acct,
          EmptyState(icon: Icons.wifi_off_rounded, title: "Couldn't load deliveries", body: _error, actions: [OutlinedButton(onPressed: _load, child: const Text('Try again'))]),
        ]);
      }
      return const Padding(padding: EdgeInsets.all(32), child: Center(child: CircularProgressIndicator()));
    }
    final active = d.active;
    if (active != null) {
      return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Text('Your delivery', style: context.tt.titleMedium),
        gap8,
        _ActiveJob(
          job: active,
          codeFor: _codeFor,
          otp: _otp,
          onPickup: (shop) => _act(active, 'pickup', shop: shop),
          onDeliver: () => _act(active, 'deliver'),
        ),
        if (acct != null) ...[gap12, acct],
      ]);
    }
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      if (d.offers.isNotEmpty) ...[
        Text('Deliveries near you', style: context.tt.titleMedium),
        gap8,
        for (final j in d.offers) ...[_OfferCard(job: j, onAccept: () => _act(j, 'accept')), gap8],
      ] else if (widget.online)
        const EmptyState(icon: Icons.delivery_dining_outlined, title: 'No deliveries right now', body: 'Stay online. Deliveries near you will show up here.')
      else
        const EmptyState(icon: Icons.delivery_dining_outlined, title: "You're offline", body: 'Go online to get deliveries near you.'),
      if (acct != null) ...[gap12, acct],
    ]);
  }
}

/// "YOUR NEIGHBORDOOR ACCOUNT": fees added, cash collected taken off.
class _AccountCard extends StatelessWidget {
  const _AccountCard({required this.ledger});
  final Ledger ledger;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          const FieldLabel('Your NeighborDoor account'),
          const SizedBox(height: 4),
          Text(ledgerBalanceText(ledger.balance), style: TextStyle(fontWeight: FontWeight.w900, fontSize: 18, color: ledger.balance < 0 ? c.danger : c.ink)),
          gap8,
          Text('Delivery fees are added; cash you collect is taken off. Settle with NeighborDoor every day.', style: TextStyle(color: c.muted, fontSize: 13.5)),
        ]),
      ),
    );
  }
}

/// An offer: what it pays, where to collect, how far the drop is, cash or paid, and Accept.
class _OfferCard extends StatelessWidget {
  const _OfferCard({required this.job, required this.onAccept});
  final Job job;
  final Future<void> Function() onAccept;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final j = job;
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          Row(children: [
            Expanded(child: Text('Earn ${inr(j.pay)}', style: const TextStyle(fontWeight: FontWeight.w900, fontSize: 17, fontFeatures: [FontFeature.tabularFigures()]))),
            if (j.offeredAt > 0) Text(ago(j.offeredAt), style: TextStyle(color: c.muted, fontSize: 12.5)),
          ]),
          const SizedBox(height: 4),
          Text(
            '${j.bagCount} ${plural(j.bagCount, 'pickup', 'pickups')} at store ${j.storeCode} (${j.storePlace}) · drop about ${kmText(j.dropKm)} km away',
            style: TextStyle(color: c.muted, fontSize: 13.5),
          ),
          const SizedBox(height: 4),
          if (j.collect > 0)
            Text.rich(TextSpan(children: [
              const TextSpan(text: 'Cash order: ', style: TextStyle(fontWeight: FontWeight.w800)),
              TextSpan(text: 'collect ${inr(j.collect)}'),
            ]))
          else
            Text('Paid order · no cash to collect', style: TextStyle(color: c.muted)),
          gap12,
          AsyncButton(label: 'Accept', icon: Icons.check_rounded, onPressed: onAccept),
        ]),
      ),
    );
  }
}

/// The captain's own job: the next step, cash, the bags with their pickup codes, the drop and "Delivered".
class _ActiveJob extends StatelessWidget {
  const _ActiveJob({required this.job, required this.codeFor, required this.otp, required this.onPickup, required this.onDeliver});
  final Job job;
  final TextEditingController Function(String shop) codeFor;
  final TextEditingController otp;
  final Future<void> Function(String shop) onPickup;
  final Future<void> Function() onDeliver;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final j = job;
    final locked = j.lockedAt(DateTime.now().millisecondsSinceEpoch);
    final drop = j.drop;
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          Row(children: [
            Expanded(child: Text(j.order, style: const TextStyle(fontWeight: FontWeight.w900, fontSize: 16, fontFeatures: [FontFeature.tabularFigures()]))),
            Pill('Earn ${inr(j.pay)}', color: c.ok),
          ]),
          gap8,
          if (j.nextText.isNotEmpty) Text(j.nextText, style: const TextStyle(fontWeight: FontWeight.w800)),
          gap8,
          if (j.collect > 0)
            Banner2(
              icon: Icons.payments_outlined,
              child: Text.rich(TextSpan(children: [
                TextSpan(text: 'Collect ${inr(j.collect)} in cash', style: const TextStyle(fontWeight: FontWeight.w800)),
                const TextSpan(text: ' from the customer.'),
              ])),
            )
          else
            Text("Already paid. Don't collect money.", style: TextStyle(color: c.muted)),
          if (locked) ...[
            gap8,
            Banner2(color: c.danger, icon: Icons.lock_clock_outlined, child: Text('Too many wrong codes. Try again after ${clock(j.lockedUntil)}.')),
          ],
          gap8,
          Text('From NeighborDoor store ${j.storeCode} · ${j.storePlace}', style: TextStyle(color: c.muted, fontSize: 12.5)),
          for (final b in j.bags) ...[gap12, _BagRow(job: j, bag: b, locked: locked, code: codeFor(b.shopCode), onPickup: () => onPickup(b.shopCode))],
          if (drop != null) ...[
            gap16,
            Container(
              padding: const EdgeInsets.all(12),
              decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(12)),
              child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
                Text('Deliver to ${drop.name}', style: const TextStyle(fontWeight: FontWeight.w800)),
                if (drop.address.isNotEmpty) Text(drop.address),
                if (drop.landmark.isNotEmpty) Text(drop.landmark, style: TextStyle(color: c.muted, fontSize: 13)),
                if (drop.note.isNotEmpty) Text('Note: ${drop.note}', style: TextStyle(color: c.muted, fontSize: 13)),
                if (drop.lat != null && drop.lng != null) ...[
                  gap8,
                  Align(
                    alignment: Alignment.centerLeft,
                    child: OutlinedButton.icon(
                      onPressed: () => unawaited(openLink(context, googleMapsDirections(drop.lat!, drop.lng!))),
                      icon: const Icon(Icons.map_outlined, size: 18),
                      label: const Text('Open in Maps'),
                    ),
                  ),
                ],
              ]),
            ),
          ],
          if (j.status == 'picked') ...[
            gap16,
            const FieldLabel("Customer's 4-digit code"),
            gap8,
            TextField(
              controller: otp,
              enabled: !locked,
              keyboardType: TextInputType.number,
              maxLength: 4,
              inputFormatters: [FilteringTextInputFormatter.digitsOnly],
              autofillHints: const [AutofillHints.oneTimeCode],
              textAlign: TextAlign.center,
              style: const TextStyle(fontSize: 22, fontWeight: FontWeight.w900, letterSpacing: 8),
              decoration: const InputDecoration(hintText: '••••', counterText: ''),
            ),
            gap8,
            AsyncButton(label: 'Delivered', icon: Icons.check_circle_outline_rounded, onPressed: locked ? null : onDeliver),
          ],
        ]),
      ),
    );
  }
}

/// One bag to collect: the shop, its code, address and bag number, directions, and the pickup control.
class _BagRow extends StatelessWidget {
  const _BagRow({required this.job, required this.bag, required this.locked, required this.code, required this.onPickup});
  final Job job;
  final JobBag bag;
  final bool locked;
  final TextEditingController code;
  final Future<void> Function() onPickup;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final b = bag;
    final Widget control;
    if (b.status == 'picked') {
      control = Pill('✓ Picked up', color: c.ok);
    } else if (b.status != 'packed') {
      control = const Pill('Still packing');
    } else if (job.status == 'assigned') {
      control = Row(children: [
        SizedBox(
          width: 110,
          child: TextField(
            controller: code,
            enabled: !locked,
            keyboardType: TextInputType.number,
            maxLength: 4,
            inputFormatters: [FilteringTextInputFormatter.digitsOnly],
            textAlign: TextAlign.center,
            style: const TextStyle(fontSize: 18, fontWeight: FontWeight.w900, letterSpacing: 6),
            decoration: const InputDecoration(hintText: '••••', counterText: '', isDense: true, labelText: 'Code'),
          ),
        ),
        gap8,
        Expanded(child: AsyncButton(label: 'Picked up', small: true, onPressed: locked ? null : onPickup)),
      ]);
    } else {
      control = const SizedBox.shrink();
    }
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(border: Border.all(color: c.line), borderRadius: BorderRadius.circular(12)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Wrap(spacing: 6, runSpacing: 4, crossAxisAlignment: WrapCrossAlignment.center, children: [
          Text(b.shop.isEmpty ? 'Shop' : b.shop, style: const TextStyle(fontWeight: FontWeight.w800)),
          Pill(b.shopCode, color: c.sell),
        ]),
        if (b.address.isNotEmpty) Text(b.address, style: TextStyle(color: c.muted, fontSize: 13)),
        Text('Bag ${b.code} · ${b.items} items', style: TextStyle(color: c.muted, fontSize: 12.5, fontFeatures: const [FontFeature.tabularFigures()])),
        if (b.lat != null && b.lng != null)
          Align(
            alignment: Alignment.centerLeft,
            child: TextButton(
              style: TextButton.styleFrom(padding: EdgeInsets.zero, minimumSize: const Size(48, 36)),
              onPressed: () => unawaited(openLink(context, googleMapsDirections(b.lat!, b.lng!))),
              child: const Text('Directions to the shop'),
            ),
          ),
        gap8,
        Align(alignment: Alignment.centerLeft, child: control),
      ]),
    );
  }
}
