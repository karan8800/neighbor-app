import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/format.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../account/payout_screen.dart';
import '../auth/profile_screen.dart';
import '../chats/chat_api.dart';
import '../chats/chat_screen.dart';
import 'deal_bits.dart';

/// Payment for a deal that is on (accepted/done): pay by UPI app or cash, mark paid,
/// confirm received, and the app fee for the earner. Shows nothing when there's nothing to pay.
class PayPanel extends StatelessWidget {
  const PayPanel({super.key, required this.post});
  final Post post;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post;
    final ride = p.kind == 'bike';
    if (!p.inDeal || p.price <= 0) return const SizedBox.shrink();
    final payer = p.payer, payee = p.payee, me = s.me.id, pay = p.pay, w = s.canWrite;
    if (me == null || (me != payer && me != payee)) return const SizedBox.shrink();
    final how = switch (pay?.method) { 'upi' => 'UPI', 'razorpay' => 'online (Razorpay)', _ => 'cash' };
    final head = Row(children: [
      Expanded(child: Text('PAYMENT', style: TextStyle(color: c.muted, fontWeight: FontWeight.w800, fontSize: 12, letterSpacing: .6))),
      Text(inr(p.price), style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 18, fontFeatures: [FontFeature.tabularFigures()])),
    ]);

    if (pay?.state == 'confirmed') {
      Widget? fee;
      if (me == payee && pay!.fee > 0) {
        fee = pay.feePaid
            ? Text('✓ App fee ${inr(pay.fee)} paid to ${s.config.adminName}. Thank you!', style: TextStyle(color: c.ok, fontWeight: FontWeight.w700))
            : Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
                Row(children: [
                  Expanded(child: Text('App fee (${_pct(pay.fee, pay.amount)}% of ${inr(pay.amount)})')),
                  Text(inr(pay.fee), style: const TextStyle(fontWeight: FontWeight.w800, fontFeatures: [FontFeature.tabularFigures()])),
                ]),
                gap8,
                Hint('You promised this to the app for the order. It goes to ${s.config.adminName} (Admin).'),
                gap12,
                AsyncButton(
                  label: 'Pay app fee ${inr(pay.fee)}',
                  color: c.danger,
                  onPressed: w ? () => _feeSheet(context, p) : null,
                ),
              ]);
      }
      return _Box(children: [
        Row(children: [
          Icon(Icons.check_circle_rounded, color: c.ok),
          const SizedBox(width: 8),
          Expanded(child: Text(ride ? (p.status == 'done' ? 'Ride completed' : 'Payment received') : 'Order completed', style: context.tt.titleMedium)),
        ]),
        gap8,
        Text('${inr(pay!.amount)} paid by $how, received by ${me == payee ? 'you' : s.nameOf(payee)}'),
        if (ride && p.status != 'done') ...[
          gap8,
          const Hint('The ride stays booked until the passenger taps Mark done after the trip.'),
        ],
        if (fee != null) ...[
          gap12,
          Container(padding: const EdgeInsets.all(12), decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(12)), child: fee),
        ],
      ]);
    }

    // Receiving payment does not finish a ride or release its seat.
    if (me == payee) {
      if (pay?.state == 'paid') {
        return _Box(children: [
          head,
          gap8,
          Text.rich(TextSpan(children: [
            TextSpan(text: '${s.nameOf(payer)} says they paid ${inr(pay!.amount)} by $how', style: const TextStyle(fontWeight: FontWeight.w700)),
            TextSpan(text: '${pay.ref.isNotEmpty ? ' (ref ${pay.ref})' : ''}. ${pay.method == 'upi' ? 'Check your UPI app' : 'Check the cash'}, then tap below.'),
          ])),
          gap12,
          AsyncButton(label: ride ? '✓ Payment received' : '✓ Payment received · Complete order', onPressed: w ? () => _payeeConfirm(context, p, pay.method) : null),
          gap8,
          AsyncButton(label: "I didn't get it", outlined: true, small: true, onPressed: w ? () => _payeeNotReceived(context, p) : null),
        ]);
      }
      final myUpi = s.me.upi;
      return _Box(children: [
        head,
        if (pay?.state == 'notreceived') ...[gap8, Text('You marked the last payment as not received.', style: TextStyle(color: c.warn, fontWeight: FontWeight.w700))],
        gap8,
        Text('${s.nameOf(payer)} will pay you ${inr(p.price)}. ${ride ? 'When the money reaches you, confirm it below. The ride stays booked until the passenger taps Mark done after the trip.' : 'When the money reaches you, tap one button and the order is complete for both of you.'}'
            '${myUpi.isNotEmpty ? '' : ' Add your UPI ID to your profile so they can pay online.'}'),
        gap12,
        if (myUpi.isEmpty) ...[
          OutlinedButton.icon(
            onPressed: () => Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const ProfileScreen())),
            icon: const Icon(Icons.account_balance_wallet_outlined, size: 18),
            label: const Text('Add UPI ID'),
          ),
          gap8,
        ],
        if (s.config.online) ...[
          if (s.people[me]?.payOnline == true)
            Hint(ride ? 'They can also pay online in the app; payment is confirmed automatically. The ride stays booked until the passenger taps Mark done after the trip.' : 'They can also pay online in the app; then the order completes by itself.', icon: Icons.verified_outlined)
          else
            TextButton.icon(
              onPressed: () => Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const PayoutScreen())),
              icon: const Icon(Icons.account_balance_outlined, size: 18),
              label: const Text('Get paid online in the app (set up once)'),
            ),
          gap8,
        ],
        AsyncButton(label: '✓ Got ${inr(p.price)} on UPI${ride ? '' : ' · Complete order'}', onPressed: w ? () => _payeeConfirm(context, p, 'upi') : null),
        gap8,
        AsyncButton(label: '✓ Got ${inr(p.price)} in cash${ride ? '' : ' · Complete order'}', outlined: true, onPressed: w ? () => _payeeConfirm(context, p, 'cash') : null),
      ]);
    }

    if (pay?.state == 'paid') {
      return _Box(children: [
        head,
        gap8,
        Text('✓ You paid ${inr(pay!.amount)} by $how${pay.ref.isNotEmpty ? ' (ref ${pay.ref})' : ''}. '
            'Waiting for ${s.nameOf(payee)} to confirm. ${ride ? 'The ride stays booked until you tap Mark done after the trip.' : 'The order completes as soon as they do.'}'),
      ]);
    }
    return _Box(children: [
      head,
      if (pay?.state == 'notreceived') ...[
        gap8,
        Text("${s.nameOf(payee)} hasn't received your last payment. Please check and try again.", style: TextStyle(color: c.warn, fontWeight: FontWeight.w700)),
      ],
      gap8,
      Text('Pay ${s.nameOf(payee)} for the ${forWhat(p)}.'),
      gap12,
      if (s.config.online && s.people[payee]?.payOnline == true) ...[
        AsyncButton(
          label: 'Pay ${inr(p.price)} online · UPI, card, netbanking',
          icon: Icons.lock_outline_rounded,
          onPressed: w ? () => payOnline(context, p) : null,
        ),
        gap8,
        Hint(ride ? 'Secured by Razorpay. Your ride stays booked after payment. Tap Mark done after the trip.' : 'Secured by Razorpay. The order completes as soon as you pay.'),
        gap12,
      ],
      Row(children: [
        Expanded(
          child: (s.config.online && s.people[payee]?.payOnline == true)
              ? OutlinedButton.icon(
                  onPressed: w ? () => upiPaySheet(context, p) : null,
                  icon: const Icon(Icons.qr_code_rounded, size: 18),
                  label: const Text('Pay by UPI app'),
                )
              : FilledButton.icon(
                  onPressed: w ? () => upiPaySheet(context, p) : null,
                  icon: const Icon(Icons.qr_code_rounded, size: 18),
                  label: const Text('Pay online (UPI)'),
                ),
        ),
        gap8,
        Expanded(child: AsyncButton(label: 'I paid in cash', outlined: true, onPressed: w ? () => _payerCash(context, p) : null)),
      ]),
    ]);
  }
}

/// Opens Razorpay's checkout for this deal in the browser. The app refreshes when you come back.
Future<void> payOnline(BuildContext context, Post p) async {
  try {
    final r = await Api.instance.post('/posts/${p.id}/pay/online');
    final path = r['url'] is String ? r['url'] as String : '';
    if (!path.startsWith('/pay/')) throw ApiException('unknown', "Couldn't start the payment. Try again.");
    if (!context.mounted) return;
    final opened = await openLink(context, Uri.parse(AppConfig.apiBase).resolve(path), failText: "Couldn't open the payment page. Install or update Chrome and try again.");
    if (opened) toast('Finish the payment in the browser, then come back to NeighborDoor.');
  } on ApiException catch (e) {
    if (!e.isAuthLost) toast(e.message);
  }
}

String _pct(int fee, int amount) {
  final v = (fee / (amount < 1 ? 1 : amount) * 1000).round() / 10;
  return v == v.roundToDouble() ? v.round().toString() : v.toString();
}

class _Box extends StatelessWidget {
  const _Box({required this.children});
  final List<Widget> children;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Container(
      margin: const EdgeInsets.symmetric(vertical: 8),
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(color: c.surface, borderRadius: BorderRadius.circular(14), border: Border.all(color: c.line)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, mainAxisSize: MainAxisSize.min, children: children),
    );
  }
}

// ------------------------------------------------------------------ payment actions

/// POST /posts/{id}/pay. Toasts go through [say] because the card changes as soon as the feed reloads.
Future<bool> _pay(BuildContext context, Post p, Map<String, dynamic> body, String done) async {
  final say = toaster(context);
  if (!AppStore.instance.canWrite) {
    say('You can only view this page right now.');
    return false;
  }
  final r = await dealAction(say, () => Api.instance.post('/posts/${p.id}/pay', body));
  if (r == null) return false;
  say(done);
  return true;
}

Future<void> _payerCash(BuildContext context, Post p) =>
    _pay(context, p, {'role': 'payer', 'method': 'cash', 'ref': ''}, 'Marked as paid in cash. ${AppStore.instance.nameOf(p.payee)} will confirm.');

Future<void> _payeeConfirm(BuildContext context, Post p, String method) {
  final feeLikely = (p.pay?.fee ?? 0) > 0 || (method == 'upi' && AppStore.instance.config.feeNow > 0);
  return _pay(context, p, {'role': 'payee', 'state': 'confirmed', 'method': method},
      '${p.kind == 'bike' ? '${inr(p.price)} received. The ride stays booked until the passenger taps Mark done after the trip.' : '✅ Order completed. ${inr(p.price)} received.'}${feeLikely ? ' Please pay the app fee from the order card.' : ''}');
}

Future<void> _payeeNotReceived(BuildContext context, Post p) =>
    _pay(context, p, {'role': 'payee', 'state': 'notreceived', 'method': ''}, "${AppStore.instance.nameOf(p.payer)} will see that it hasn't arrived.");

/// The payer's UPI sheet: open a UPI app with the amount filled in, then tell the payee.
Future<void> upiPaySheet(BuildContext context, Post p) async {
  final s = AppStore.instance;
  if (!p.inDeal) {
    showToast(context, 'Payment opens once the deal is confirmed.');
    return;
  }
  if (p.payer != s.me.id) {
    showToast(context, 'Only the person paying can mark this as paid.');
    return;
  }
  final payee = p.payee;
  final vpa = s.people[payee]?.upi ?? '';
  // the thread between the poster and the other neighbor
  final thread = p.kind == 'sell' ? s.me.id! : payee!;
  final outer = context;
  await showAppSheet<void>(context, builder: (ctx) {
    if (vpa.isEmpty) {
      return SheetBody(title: 'Pay ${s.nameOf(payee)}', subtitle: '${inr(p.price)} for the ${forWhat(p)}', children: [
        Text("${s.nameOf(payee)} hasn't added a UPI ID yet. Ask them in chat, or pay in cash."),
        gap16,
        OutlinedButton.icon(
          onPressed: () {
            Navigator.pop(ctx);
            if (outer.mounted) openChat(outer, postId: p.id, helperId: thread);
          },
          icon: const Icon(Icons.chat_bubble_outline_rounded, size: 18),
          label: const Text('Ask in chat'),
        ),
      ]);
    }
    return UpiPayBody(
      title: 'Pay ${s.nameOf(payee)}',
      subtitle: '${inr(p.price)} for the ${forWhat(p)}',
      rows: [(forWhat(p), inr(p.price)), ('You pay', inr(p.price))],
      vpa: vpa,
      link: upiLink(vpa, s.nameOf(payee), p.price, 'NeighborDoor: ${forWhat(p)}'),
      appNote: 'Pay with any UPI app (GPay, PhonePe, Paytm, BHIM). The amount fills in automatically.',
      paidHint: 'Paid in your UPI app? Tap this to close and tell ${s.nameOf(payee)}.',
      paidLabel: "I've paid ${inr(p.price)}",
      onPaid: (ref) async {
        final say = toaster(outer);
        final r = await runAction(ctx, () => Api.instance.post('/posts/${p.id}/pay', {'role': 'payer', 'method': 'upi', 'ref': ref}));
        if (r == null) return;
        await sendAutoMessage(say, p.id, thread, "I've paid ${inr(p.price)} by UPI${ref.isNotEmpty ? ' (ref $ref)' : ''}. Please confirm when you get it.");
        if (ctx.mounted) Navigator.pop(ctx);
        say('Marked as paid. ${s.nameOf(payee)} will confirm.');
      },
    );
  });
}

Future<void> _feeSheet(BuildContext context, Post p) async {
  final pay = p.pay;
  if (pay == null || pay.state != 'confirmed' || p.payee != AppStore.instance.me.id || pay.fee <= 0) {
    showToast(context, "There's no app fee on this order.");
    return;
  }
  if (pay.feePaid) {
    showToast(context, 'Already paid. Thank you!');
    return;
  }
  await showFeeSheet(context, postId: p.id, amount: pay.amount, fee: pay.fee, label: forWhat(p));
}

/// Pay the app fee for one completed order to the admin's UPI ID, then tell the server (POST /posts/{id}/fee).
/// Also used from Order history; [after] runs once it's recorded.
Future<void> showFeeSheet(BuildContext context, {required String postId, required int amount, required int fee, required String label, VoidCallback? after}) async {
  final s = AppStore.instance;
  final vpa = s.config.adminUpi;
  final note = 'NeighborDoor app fee: $label';
  final outer = context;
  await showAppSheet<void>(context, builder: (ctx) {
    if (vpa.isEmpty) {
      return SheetBody(title: 'Pay app fee', subtitle: '${inr(fee)} for the $label', children: const [
        Text("The admin hasn't added a UPI ID for app fees yet. You can pay later from this order card."),
      ]);
    }
    return UpiPayBody(
      title: 'Pay app fee',
      subtitle: '${inr(fee)} for the $label',
      rows: [('Order amount', inr(amount)), ('App fee to pay', inr(fee))],
      vpa: vpa,
      link: upiLink(vpa, s.config.adminName, fee, note),
      appNote: 'Tap the button to pay with any UPI app. The amount ${inr(fee)} fills in automatically.',
      paidHint: 'Paid? Tap this so ${s.config.adminName} can see it.',
      paidLabel: "I've paid ${inr(fee)}",
      onPaid: (ref) async {
        final say = toaster(outer);
        final r = await runAction(ctx, () => Api.instance.post('/posts/$postId/fee', {'ref': ref}));
        if (r == null) return;
        if (ctx.mounted) Navigator.pop(ctx);
        say('Thank you! ${s.config.adminName} will see your ${inr(fee)} app fee.');
        after?.call();
      },
    );
  });
}

// ------------------------------------------------------------------ rating

/// Stars for a finished deal (only the poster rates, once). Shows nothing when not applicable.
class RatePanel extends StatefulWidget {
  const RatePanel({super.key, required this.post});
  final Post post;
  @override
  State<RatePanel> createState() => _RatePanelState();
}

class _RatePanelState extends State<RatePanel> {
  int _busy = 0; // the star being sent

  Future<void> _rate(int stars) async {
    if (_busy != 0) return;
    if (!AppStore.instance.canWrite) {
      showToast(context, 'You can only view this page right now.');
      return;
    }
    setState(() => _busy = stars);
    try {
      final say = toaster(context);
      final r = await dealAction(say, () => Api.instance.post('/posts/${widget.post.id}/actions', {'action': 'rate', 'stars': stars}));
      if (r != null) say('Thanks for rating!');
    } finally {
      if (mounted) setState(() => _busy = 0);
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = widget.post;
    if (p.kind == 'sell' || p.status != 'done' || p.by != s.me.id || p.helper == null) return const SizedBox.shrink();
    final name = s.nameOf(p.helper);
    if (p.rating != null) {
      final n = p.rating!;
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 8),
        child: Text.rich(TextSpan(children: [
          TextSpan(text: 'You rated $name '),
          TextSpan(text: '${'★' * n}${'☆' * (5 - n)}', style: TextStyle(color: c.warn, fontWeight: FontWeight.w800, letterSpacing: 1)),
        ])),
      );
    }
    final q = switch (p.kind) {
      'bike' => 'How was your ride with $name?',
      'rent' => 'How was borrowing from $name?',
      _ => "How was $name's food?",
    };
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 8),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        FieldLabel(q),
        const SizedBox(height: 4),
        Row(children: [
          for (var n = 1; n <= 5; n++)
            _busy == n
                ? const SizedBox(width: 48, height: 48, child: Padding(padding: EdgeInsets.all(14), child: CircularProgressIndicator(strokeWidth: 2.4)))
                : IconButton(
                    tooltip: '$n star${n > 1 ? 's' : ''}',
                    iconSize: 34,
                    color: c.warn,
                    icon: const Icon(Icons.star_rounded),
                    onPressed: _busy == 0 && s.canWrite ? () => _rate(n) : null,
                  ),
        ]),
      ]),
    );
  }
}
