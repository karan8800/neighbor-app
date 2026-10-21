import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/json.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';

/// "Get paid online": a Razorpay payout account (UPI ID or bank account) for the money people pay
/// you in the app. Razorpay checks the name and PAN; NeighborDoor keeps only a masked line.
class PayoutScreen extends StatefulWidget {
  const PayoutScreen({super.key});
  @override
  State<PayoutScreen> createState() => _PayoutScreenState();
}

class _PayoutScreenState extends State<PayoutScreen> {
  Map<String, dynamic>? _st;
  String? _error;
  String _method = 'upi';
  final _name = TextEditingController();
  final _pan = TextEditingController();
  late final TextEditingController _vpa = TextEditingController(text: AppStore.instance.me.upi);
  final _acct = TextEditingController();
  final _acct2 = TextEditingController();
  final _ifsc = TextEditingController();

  static final _panRe = RegExp(r'^[A-Z]{3}P[A-Z][0-9]{4}[A-Z]$');
  static final _ifscRe = RegExp(r'^[A-Z]{4}0[A-Z0-9]{6}$');

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void dispose() {
    for (final c in [_name, _pan, _vpa, _acct, _acct2, _ifsc]) {
      c.dispose();
    }
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final r = await Api.instance.get('/me/payout');
      if (mounted) setState(() => _st = r);
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    }
  }

  Future<void> _save() async {
    final name = _name.text.trim(), pan = _pan.text.replaceAll(' ', '').toUpperCase();
    if (name.length < 4) return showToast(context, 'Enter your full name exactly as on your PAN card');
    if (!_panRe.hasMatch(pan)) return showToast(context, 'Enter your personal PAN (like ABCPE1234F)');
    final body = <String, dynamic>{'name': name, 'pan': pan, 'method': _method};
    if (_method == 'upi') {
      final vpa = _vpa.text.trim();
      if (!okUpi(vpa)) return showToast(context, "That UPI ID doesn't look right. It should look like name@bank.");
      body['vpa'] = vpa;
    } else {
      final a = _acct.text.replaceAll(' ', ''), ifsc = _ifsc.text.replaceAll(' ', '').toUpperCase();
      if (!RegExp(r'^[0-9]{5,20}$').hasMatch(a) || a != _acct2.text.replaceAll(' ', '')) {
        return showToast(context, 'The two account numbers must match (digits only)');
      }
      if (!_ifscRe.hasMatch(ifsc)) return showToast(context, 'Enter the 11-character IFSC (like HDFC0001234)');
      body['account'] = a;
      body['ifsc'] = ifsc;
    }
    final r = await runAction(context, () => Api.instance.put('/me/payout', body));
    if (r == null || !mounted) return;
    showToast(context, r['ready'] == true ? 'Online payments are on. Buyers can now pay you in the app.' : 'Details sent. Razorpay is checking them.');
    setState(() => _st = r);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final s = context.store;
    final st = _st;
    Widget body;
    if (_error != null) {
      body = EmptyState(title: "Couldn't load", body: _error, icon: Icons.cloud_off_rounded, actions: [
        OutlinedButton(
            onPressed: () {
              setState(() => _error = null);
              unawaited(_load());
            },
            child: const Text('Try again')),
      ]);
    } else if (st == null) {
      body = const Center(child: Padding(padding: EdgeInsets.all(40), child: CircularProgressIndicator()));
    } else if (st['enabled'] != true) {
      body = const EmptyState(title: "Online payments aren't on yet", body: 'Take payments by UPI or cash for now.', icon: Icons.payments_outlined);
    } else if (asStr(st['status']) != 'none') {
      final status = asStr(st['status']);
      final (icon, color, title) = switch (status) {
        'ready' => (Icons.check_circle_rounded, c.ok, 'Ready'),
        'review' => (Icons.hourglass_top_rounded, c.warn, 'Being checked'),
        _ => (Icons.error_outline_rounded, c.danger, 'Needs attention'),
      };
      body = Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Banner2(
          color: color,
          icon: icon,
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(title, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 16)),
            gap8,
            Text(asStr(st['name'], 120), style: const TextStyle(fontWeight: FontWeight.w700)),
            Text(asStr(st['dest'], 80)),
            gap8,
            Text(asStr(st['message'], 300), style: TextStyle(color: c.muted)),
          ]),
        ),
        gap16,
        const Hint('To change where the money goes, write to ${AppConfig.helpEmail}.'),
        if (status != 'ready') ...[gap16, AsyncButton(label: 'Check again', outlined: true, onPressed: _load)],
      ]);
    } else {
      final fee = s.config.fee;
      body = Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Text(
          'Payments go through Razorpay. You get the price minus the ${fee == fee.roundToDouble() ? fee.round() : fee}% app fee, '
          "in Razorpay's normal settlement time (usually 1-2 working days). Razorpay needs your PAN to verify you.",
          style: TextStyle(color: c.muted),
        ),
        gap16,
        TextField(controller: _name, maxLength: 120, textCapitalization: TextCapitalization.characters, decoration: const InputDecoration(labelText: 'Full name (exactly as on PAN)', counterText: '')),
        gap12,
        TextField(
          controller: _pan,
          maxLength: 10,
          textCapitalization: TextCapitalization.characters,
          inputFormatters: [FilteringTextInputFormatter.allow(RegExp(r'[A-Za-z0-9]'))],
          decoration: const InputDecoration(labelText: 'PAN', hintText: 'ABCPE1234F', counterText: ''),
        ),
        gap16,
        SegmentedButton<String>(
          segments: const [
            ButtonSegment(value: 'upi', label: Text('UPI ID'), icon: Icon(Icons.qr_code_2_rounded)),
            ButtonSegment(value: 'bank', label: Text('Bank account'), icon: Icon(Icons.account_balance_outlined)),
          ],
          selected: {_method},
          onSelectionChanged: (v) => setState(() => _method = v.first),
        ),
        gap16,
        if (_method == 'upi')
          TextField(
            controller: _vpa,
            maxLength: 100,
            autocorrect: false,
            keyboardType: TextInputType.emailAddress,
            decoration: const InputDecoration(labelText: 'UPI ID (in your name)', hintText: 'yourname@okaxis', counterText: ''),
          )
        else ...[
          TextField(controller: _acct, maxLength: 20, keyboardType: TextInputType.number, inputFormatters: [FilteringTextInputFormatter.digitsOnly], decoration: const InputDecoration(labelText: 'Account number', counterText: '')),
          gap12,
          TextField(controller: _acct2, maxLength: 20, keyboardType: TextInputType.number, inputFormatters: [FilteringTextInputFormatter.digitsOnly], decoration: const InputDecoration(labelText: 'Account number again', counterText: '')),
          gap12,
          TextField(
            controller: _ifsc,
            maxLength: 11,
            textCapitalization: TextCapitalization.characters,
            inputFormatters: [FilteringTextInputFormatter.allow(RegExp(r'[A-Za-z0-9]'))],
            decoration: const InputDecoration(labelText: 'IFSC', hintText: 'HDFC0001234', counterText: ''),
          ),
        ],
        gap12,
        const Hint('Your PAN and bank details go straight to Razorpay. NeighborDoor keeps only a masked line like "UPI ra****@okaxis".', icon: Icons.shield_outlined),
        gap24,
        AsyncButton(label: 'Set up online payments', onPressed: s.canWrite ? _save : null),
      ]);
    }
    return Scaffold(
      appBar: AppBar(title: const Text('Get paid online')),
      body: SafeArea(child: ListView(padding: const EdgeInsets.fromLTRB(20, 8, 20, 32), children: [body])),
    );
  }
}
