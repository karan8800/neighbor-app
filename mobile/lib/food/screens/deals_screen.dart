import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../api.dart';
import '../cart.dart';
import '../models.dart';
import '../session.dart';
import '../theme.dart';
import '../widgets.dart';
import 'address.dart';
import 'pay_screen.dart';

/// The Deals tab: food that is already cooked, at a lower price (docs/designs/food-deals.md).
///
/// The server decides which deals this customer sees and what each costs right now. The app shows the menu
/// price and the price to pay, and never a timer: a deal is simply there, or gone.
class FoodDealsScreen extends StatefulWidget {
  const FoodDealsScreen({super.key, required this.onExplore, this.api, this.session});
  final VoidCallback onExplore;
  final FoodApi? api;
  final FoodSession? session;

  @override
  State<FoodDealsScreen> createState() => _FoodDealsScreenState();
}

class _FoodDealsScreenState extends State<FoodDealsScreen> {
  late final FoodApi _api = widget.api ?? FoodApi.instance;
  late final FoodSession _session = widget.session ?? FoodSession.instance;
  List<FoodDeal>? _deals;
  String? _error;
  String _loadedFor = '';
  int _load = 0;

  @override
  void initState() {
    super.initState();
    _session.addListener(_onSession);
    foodTab.addListener(_onTab);
    unawaited(_fetch());
  }

  @override
  void dispose() {
    _session.removeListener(_onSession);
    foodTab.removeListener(_onTab);
    super.dispose();
  }

  String _keyOf(DeliveryPoint? p) => p == null ? '' : '${p.lat.toStringAsFixed(5)},${p.lng.toStringAsFixed(5)}';

  void _onSession() {
    if (_keyOf(_session.point) != _loadedFor) unawaited(_fetch()); // the delivery point changed
  }

  // Deals come and go, so the list is asked for again every time the tab is opened.
  void _onTab() {
    if (foodTab.value == FoodTab.deals) unawaited(_fetch());
  }

  Future<void> _fetch() async {
    final p = _session.point;
    final load = ++_load;
    _loadedFor = _keyOf(p);
    if (p == null) {
      setState(() {
        _deals = const [];
        _error = null;
      });
      return;
    }
    try {
      final deals = await _api.deals(p.lat, p.lng);
      if (!mounted || load != _load) return;
      setState(() {
        _deals = deals;
        _error = null;
      });
    } on ApiException catch (e) {
      if (!mounted || load != _load || e.isAuthLost) return;
      setState(() => _error = e.message);
    }
  }

  Future<void> _open(FoodDeal deal) async {
    await Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => FoodDealScreen(deal: deal, api: _api, session: _session)));
    if (mounted) unawaited(_fetch()); // bought, or gone meanwhile: show what is there now
  }

  @override
  Widget build(BuildContext context) {
    final deals = _deals;
    return SafeArea(
      bottom: false,
      child: RefreshIndicator(
        onRefresh: _fetch,
        child: CustomScrollView(
          physics: const AlwaysScrollableScrollPhysics(),
          slivers: [
            SliverPadding(
              padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x4, Sp.side, Sp.x2),
              sliver: SliverList.list(
                children: [
                  Text('Deals', style: context.tt.headlineMedium),
                  Text('Freshly cooked food at a lower price.', style: context.tt.bodyMedium?.copyWith(color: context.c.muted)),
                ],
              ),
            ),
            if (deals == null)
              SliverFillRemaining(hasScrollBody: false, child: LoadState(error: _error, onRetry: _fetch))
            else if (deals.isEmpty)
              SliverFillRemaining(
                hasScrollBody: false,
                child: Center(
                  child: FoodEmpty(
                    icon: Icons.local_offer_outlined,
                    title: 'No deals near you right now',
                    body: 'Deals come and go, so look again later.',
                    action: 'Explore food',
                    onAction: widget.onExplore,
                  ),
                ),
              )
            else
              SliverPadding(
                padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x2, Sp.side, Sp.x6),
                sliver: SliverList.separated(
                  itemCount: deals.length,
                  separatorBuilder: (_, _) => const SizedBox(height: Sp.x3),
                  itemBuilder: (_, i) => DealCard(deals[i], onTap: () => _open(deals[i])),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

/// "₹189" struck through, then "₹132".
class DealPrice extends StatelessWidget {
  const DealPrice(this.deal, {super.key, this.large = false});
  final FoodDeal deal;
  final bool large;

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    return Semantics(
      label: '${rupees(deal.pricePaise)}, menu price ${rupees(deal.menuPaise)}',
      excludeSemantics: true,
      child: Wrap(
        crossAxisAlignment: WrapCrossAlignment.center,
        spacing: Sp.x2,
        children: [
          Text(rupees(deal.pricePaise), style: (large ? tt.titleLarge : tt.titleMedium)?.copyWith(fontWeight: FontWeight.w800)),
          if (deal.menuPaise > deal.pricePaise)
            Text(rupees(deal.menuPaise), style: tt.bodyMedium?.copyWith(color: c.muted, decoration: TextDecoration.lineThrough)),
        ],
      ),
    );
  }
}

class DealCard extends StatelessWidget {
  const DealCard(this.deal, {super.key, required this.onTap});
  final FoodDeal deal;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    return Material(
      color: c.surface,
      borderRadius: BorderRadius.circular(Rd.l),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.all(Sp.x3),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              DishImage(deal.photo, width: 84, height: 84),
              const SizedBox(width: Sp.x3),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Padding(padding: const EdgeInsets.only(top: 3), child: VegMark(deal.items.every((x) => x.isVeg), size: 14)),
                        const SizedBox(width: 6),
                        Expanded(child: Text(deal.title, maxLines: 2, overflow: TextOverflow.ellipsis, style: tt.titleSmall)),
                      ],
                    ),
                    const SizedBox(height: 2),
                    Text(
                      '${deal.restaurantName} · ${metres(deal.distanceM)}',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: tt.bodySmall?.copyWith(color: c.muted),
                    ),
                    const SizedBox(height: Sp.x2),
                    DealPrice(deal),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// One deal: what is in the bag, the bill from the server, the address and "Proceed to pay".
class FoodDealScreen extends StatefulWidget {
  const FoodDealScreen({super.key, required this.deal, this.api, this.session, this.openPage});
  final FoodDeal deal;
  final FoodApi? api;
  final FoodSession? session;

  /// Opens the payment page; tests replace it.
  final Future<bool> Function(BuildContext context, Uri uri)? openPage;

  @override
  State<FoodDealScreen> createState() => _FoodDealScreenState();
}

class _FoodDealScreenState extends State<FoodDealScreen> {
  static const _tips = [0, 1000, 2000, 3000, 5000];

  late final FoodApi _api = widget.api ?? FoodApi.instance;
  late final FoodSession _session = widget.session ?? FoodSession.instance;
  late FoodDeal _deal = widget.deal;
  // One key for this visit: tapping "Proceed to pay" twice returns the same order instead of a second one.
  final String _attempt = FoodCart.newAttemptKey();
  FoodBill? _bill;
  String? _error;
  bool _quoting = false;
  int _tip = 0;
  int _asked = 0;
  String _quotedFor = '';

  @override
  void initState() {
    super.initState();
    _session.addListener(_changed);
    unawaited(_askQuote());
  }

  @override
  void dispose() {
    _session.removeListener(_changed);
    super.dispose();
  }

  String _billKey() => '${_session.point?.addressId}|$_tip';

  void _changed() {
    if (!mounted) return;
    setState(() {});
    if (_billKey() != _quotedFor) unawaited(_askQuote());
  }

  Future<void> _askQuote() async {
    final addressId = _session.point?.addressId;
    _quotedFor = _billKey();
    final asked = ++_asked;
    if (addressId == null) {
      setState(() {
        _bill = null;
        _error = null;
        _quoting = false;
      });
      return;
    }
    setState(() => _quoting = true);
    try {
      final q = await _api.dealQuote(_deal.id, addressId: addressId, tipPaise: _tip);
      if (!mounted || asked != _asked) return;
      setState(() {
        _deal = q.deal;
        _bill = q.bill;
        _error = null;
        _quoting = false;
      });
    } on ApiException catch (e) {
      if (!mounted || asked != _asked || e.isAuthLost) return;
      setState(() {
        _bill = null;
        _error = e.message;
        _quoting = false;
      });
    }
  }

  Future<void> _pay() async {
    final addressId = _session.point?.addressId;
    if (addressId == null) return;
    try {
      final placed = await _api.buyDeal(_deal.id, addressId: addressId, tipPaise: _tip, idempotencyKey: _attempt);
      if (!mounted) return;
      _session.follow(placed.order);
      // A deal is not in the cart, so the payment page gets a cart of its own and the customer's cart stays.
      unawaited(Navigator.of(context).pushReplacement(MaterialPageRoute<void>(builder: (_) => FoodPayScreen(placed: placed, api: _api, cart: FoodCart(), session: _session, openPage: widget.openPage))));
    } on ApiException catch (e) {
      if (!mounted || e.isAuthLost) return;
      showToast(context, e.message);
      unawaited(_askQuote()); // gone, or the price moved: show what is true now
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final p = _session.point;
    final bill = _bill;
    final canPay = bill != null && p?.addressId != null && !_quoting;
    return Scaffold(
      appBar: AppBar(title: const Text('Deal')),
      bottomNavigationBar: SafeArea(
        child: Container(
          decoration: BoxDecoration(
            color: c.surface,
            borderRadius: const BorderRadius.vertical(top: Radius.circular(Rd.l)),
          ),
          padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x3, Sp.side, Sp.x3),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(p?.addressId == null ? 'Where should we deliver?' : 'Deliver to ${p!.title}', style: tt.titleSmall),
                        Text(
                          p?.addressId == null ? 'Add your flat number so the delivery partner finds you.' : p!.line,
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                          style: tt.bodySmall?.copyWith(color: c.muted),
                        ),
                      ],
                    ),
                  ),
                  TextButton(onPressed: () => showAddressSheet(context, session: _session), child: Text(p?.addressId == null ? 'Add address' : 'Change')),
                ],
              ),
              CtaButton(label: bill == null ? 'Proceed to pay' : 'Proceed to pay ${rupees(bill.toPay)}', onPressed: canPay ? _pay : null),
            ],
          ),
        ),
      ),
      body: ListView(
        padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x6),
        children: [
          FoodCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if (_deal.photo.isNotEmpty) ...[DishImage(_deal.photo, width: double.infinity, height: 160), const SizedBox(height: Sp.x3)],
                Text(_deal.restaurantName, style: tt.titleMedium),
                Text('${metres(_deal.distanceM)} away', style: tt.bodySmall?.copyWith(color: c.muted)),
                const SizedBox(height: Sp.x2),
                DealPrice(_deal, large: true),
              ],
            ),
          ),
          const SizedBox(height: Sp.x3),
          FoodCard(
            padding: const EdgeInsets.symmetric(horizontal: Sp.x4, vertical: Sp.x2),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                for (final (i, x) in _deal.items.indexed) ...[
                  if (i > 0) const Divider(),
                  Padding(
                    padding: const EdgeInsets.symmetric(vertical: Sp.x2),
                    child: Row(
                      children: [
                        VegMark(x.isVeg, size: 14),
                        const SizedBox(width: Sp.x2),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(x.name, maxLines: 2, overflow: TextOverflow.ellipsis, style: tt.titleSmall),
                              if (x.portion.isNotEmpty) Text(x.portion, style: tt.bodySmall?.copyWith(color: c.muted)),
                            ],
                          ),
                        ),
                        Text('× ${x.qty}', style: tt.titleSmall),
                      ],
                    ),
                  ),
                ],
              ],
            ),
          ),
          const SizedBox(height: Sp.x3),
          FoodCard(
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Icon(Icons.info_outline_rounded, size: 20, color: c.muted),
                const SizedBox(width: Sp.x2),
                const Expanded(child: Text('This food is already cooked and packed, so it costs less. It comes as it is: dishes cannot be changed.')),
              ],
            ),
          ),
          const SizedBox(height: Sp.x3),
          FoodCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('Tip your delivery partner', style: tt.titleMedium),
                Text('The whole tip goes to them.', style: tt.bodySmall?.copyWith(color: c.muted)),
                const SizedBox(height: Sp.x2),
                Wrap(
                  spacing: Sp.x2,
                  children: [
                    for (final t in _tips)
                      ChoiceChip(
                        label: Text(t == 0 ? 'No tip' : rupees(t)),
                        selected: _tip == t,
                        onSelected: (_) {
                          setState(() => _tip = t);
                          unawaited(_askQuote());
                        },
                      ),
                  ],
                ),
              ],
            ),
          ),
          const SizedBox(height: Sp.x3),
          if (bill != null)
            Opacity(opacity: _quoting ? .6 : 1, child: BillCard(bill))
          else if (_error != null)
            FoodCard(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text("This deal can't be ordered right now", style: tt.titleSmall?.copyWith(color: c.danger)),
                  const SizedBox(height: 4),
                  Text(_error!),
                  TextButton(onPressed: () => Navigator.of(context).maybePop(), child: const Text('Back to deals')),
                ],
              ),
            )
          else if (p?.addressId == null)
            const FoodCard(child: Text('Add your address to see your bill.'))
          else
            const FoodCard(child: Center(child: Padding(padding: EdgeInsets.all(Sp.x2), child: CircularProgressIndicator()))),
          const SizedBox(height: Sp.x3),
          Text('No hidden charges: what you see above is what you pay.', style: tt.bodySmall?.copyWith(color: c.muted)),
        ],
      ),
    );
  }
}
