import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../api.dart';
import '../cart.dart';
import '../models.dart';
import '../session.dart';
import '../theme.dart';
import '../widgets.dart';

/// The server's payment page for this order, on this app's own server and nowhere else.
Uri foodPayUri(FoodCheckout checkout) => Uri.parse(AppConfig.apiBase).resolve(checkout.payUrl);

/// Payment: opens the Razorpay page in the browser and waits for the server to say the order is paid.
/// The app never decides that a payment worked; it only asks the server for the order's status.
class FoodPayScreen extends StatefulWidget {
  const FoodPayScreen({super.key, required this.placed, this.api, this.cart, this.session, this.openPage});
  final FoodPlaced placed;
  final FoodApi? api;
  final FoodCart? cart;
  final FoodSession? session;

  /// Opens the payment page; tests replace it.
  final Future<bool> Function(BuildContext context, Uri uri)? openPage;

  @override
  State<FoodPayScreen> createState() => _FoodPayScreenState();
}

class _FoodPayScreenState extends State<FoodPayScreen> with WidgetsBindingObserver {
  static const _every = Duration(seconds: 3);

  late final FoodApi _api = widget.api ?? FoodApi.instance;
  late final FoodCart _cart = widget.cart ?? FoodCart.instance;
  late final FoodSession _session = widget.session ?? FoodSession.instance;
  late FoodOrder _order = widget.placed.order;
  late FoodCheckout? _checkout = widget.placed.checkout;
  Timer? _timer;
  bool _checking = false, _opened = false, _done = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _timer = Timer.periodic(_every, (_) => unawaited(_check()));
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      if (_order.awaitingPayment) {
        unawaited(_open());
      } else {
        _settle(_order); // this key's order was already paid (a repeated tap after a lost answer)
      }
    });
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _timer?.cancel();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) unawaited(_check()); // back from the browser
  }

  Future<void> _open() async {
    final checkout = _checkout;
    if (checkout == null) {
      showToast(context, 'Payment is not available right now. Nothing was charged. Please try again in a moment.');
      return;
    }
    final open = widget.openPage ?? (BuildContext c, Uri u) => openLink(c, u, failText: "We couldn't open the payment page. Tap “Open payment page” to try again.");
    final ok = await open(context, foodPayUri(checkout));
    if (mounted) setState(() => _opened = ok);
  }

  Future<void> _check() async {
    if (_checking || _done) return;
    _checking = true;
    try {
      final got = await _api.order(_order.id);
      if (!mounted) return;
      setState(() {
        _order = got.order;
        _checkout = got.checkout ?? _checkout;
      });
      _settle(got.order);
    } on ApiException {
      // no connection for a moment: the next tick asks again
    } finally {
      _checking = false;
    }
  }

  void _settle(FoodOrder o) {
    if (_done || o.awaitingPayment) return;
    _done = true;
    _timer?.cancel();
    _session.follow(o);
    if (o.isFinal) {
      _cart.forgetAttempt(); // the cart stays, so the customer can try again
      setState(() {});
      return;
    }
    _cart.clear();
    unawaited(Navigator.of(context).pushReplacement(MaterialPageRoute<void>(builder: (_) => FoodOrderPlacedScreen(order: o))));
  }

  Future<void> _cancel() async {
    if (!await confirm(context, title: 'Cancel this order?', body: 'Nothing has been charged. Your cart stays as it is.', ok: 'Cancel order', cancel: 'Keep it', danger: true)) return;
    try {
      final o = await _api.cancel(_order.id);
      if (!mounted) return;
      setState(() => _order = o);
      _settle(o);
    } on ApiException catch (e) {
      if (!mounted || e.isAuthLost) return;
      showToast(context, e.message);
      unawaited(_check()); // it may have been paid in the meantime
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final ended = _order.isFinal;
    final step = foodStep(_order);
    return Scaffold(
      appBar: AppBar(title: const Text('Payment')),
      body: SafeArea(
        child: Padding(
          padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x4, Sp.side, Sp.x4),
          child: Column(
            children: [
              FoodCard(
                child: Column(
                  children: [
                    Text('To pay', style: tt.bodyMedium?.copyWith(color: c.muted)),
                    Text(rupees(_order.bill.toPay), style: tt.headlineMedium),
                    Text('${_order.restaurantName} · ${_order.ref}', textAlign: TextAlign.center, style: tt.bodySmall?.copyWith(color: c.muted)),
                  ],
                ),
              ),
              const Spacer(),
              if (ended) ...[
                Icon(Icons.info_outline_rounded, size: 44, color: c.muted),
                const SizedBox(height: Sp.x3),
                Text(step.title, textAlign: TextAlign.center, style: tt.titleLarge),
                const SizedBox(height: 6),
                Text(
                  _order.refundedPaise > 0 ? 'Your payment of ${rupees(_order.refundedPaise)} is being returned in full.' : 'Nothing was charged. Your cart is still saved.',
                  textAlign: TextAlign.center,
                  style: tt.bodyMedium?.copyWith(color: c.muted),
                ),
              ] else ...[
                const SizedBox(width: 44, height: 44, child: CircularProgressIndicator(strokeWidth: 4)),
                const SizedBox(height: Sp.x4),
                Text('Finish the payment in your browser', textAlign: TextAlign.center, style: tt.titleLarge),
                const SizedBox(height: 6),
                Text(
                  'Pay with UPI, a card or netbanking on the page that opened. Then come back here: this screen moves on by itself.',
                  textAlign: TextAlign.center,
                  style: tt.bodyMedium?.copyWith(color: c.muted),
                ),
              ],
              const Spacer(),
              if (ended)
                CtaButton(label: 'Back to cart', onPressed: () async => Navigator.of(context).pop())
              else ...[
                CtaButton(label: _opened ? 'Open payment page again' : 'Open payment page', onPressed: _open),
                const SizedBox(height: Sp.x2),
                SizedBox(
                  width: double.infinity,
                  child: TextButton(
                    style: TextButton.styleFrom(foregroundColor: c.danger),
                    onPressed: _cancel,
                    child: const Text('Cancel this order'),
                  ),
                ),
                Text(
                  'If money leaves your account and the order is not made, it comes back to you automatically.',
                  textAlign: TextAlign.center,
                  style: tt.bodySmall?.copyWith(color: c.muted),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}

/// "Order placed": what was ordered and where it goes. Moves on to tracking after a few seconds.
class FoodOrderPlacedScreen extends StatefulWidget {
  const FoodOrderPlacedScreen({super.key, required this.order, this.forward = const Duration(seconds: 3)});
  final FoodOrder order;
  final Duration forward;

  @override
  State<FoodOrderPlacedScreen> createState() => _FoodOrderPlacedScreenState();
}

class _FoodOrderPlacedScreenState extends State<FoodOrderPlacedScreen> {
  Timer? _timer;

  @override
  void initState() {
    super.initState();
    _timer = Timer(widget.forward, _track);
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  void _track() {
    _timer?.cancel();
    if (!mounted) return;
    foodTab.value = FoodTab.waiting;
    Navigator.of(context).popUntil((r) => r.isFirst);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final o = widget.order;
    return Scaffold(
      body: SafeArea(
        child: Padding(
          padding: const EdgeInsets.all(Sp.side),
          child: Column(
            children: [
              const Spacer(),
              Icon(Icons.check_circle_rounded, size: 72, color: c.ok),
              const SizedBox(height: Sp.x4),
              Text('Order placed', style: tt.headlineMedium),
              const SizedBox(height: 6),
              Text('${o.ref} · ${o.restaurantName}', textAlign: TextAlign.center, style: tt.bodyLarge?.copyWith(color: c.muted)),
              const SizedBox(height: Sp.x5),
              FoodCard(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    for (final i in o.items) Text('${i.qty} × ${i.name}', style: tt.bodyMedium),
                    const Divider(height: Sp.x5),
                    Row(
                      children: [
                        Expanded(child: Text('Paid', style: tt.titleSmall)),
                        Text(rupees(o.bill.toPay), style: tt.titleSmall),
                      ],
                    ),
                    if (o.addressLine.isNotEmpty) ...[
                      const SizedBox(height: Sp.x2),
                      Text('Deliver to: ${o.addressLine}', style: tt.bodySmall?.copyWith(color: c.muted)),
                    ],
                  ],
                ),
              ),
              const SizedBox(height: Sp.x3),
              Text('The restaurant is looking at your order now.', textAlign: TextAlign.center, style: tt.bodySmall?.copyWith(color: c.muted)),
              const Spacer(),
              CtaButton(label: 'Track order', onPressed: () async => _track()),
            ],
          ),
        ),
      ),
    );
  }
}
