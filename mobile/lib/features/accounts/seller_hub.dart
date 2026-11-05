import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/json.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../account/account_sheet.dart';
import '../account/help_sheet.dart';
import '../bazaar/bazaar_api.dart';
import '../bazaar/bazaar_models.dart';
import '../bazaar/bazaar_widgets.dart';
import '../bazaar/my_shop.dart';
import 'accounts.dart';

/// The business side of the app for a shop (like a restaurant partner app): orders, products
/// and the shop. It replaces the whole customer app while this session is on the shop side,
/// so it never calls customer endpoints (bazaar, shops, products pages, posts, rides).
class SellerHub extends StatefulWidget {
  const SellerHub({super.key, this.client, this.accounts});
  final BazaarClient? client;
  final AccountsClient? accounts;
  @override
  State<SellerHub> createState() => _SellerHubState();
}

class _SellerHubState extends State<SellerHub> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  int _tab = 0;
  ShopInfo? _shop;
  bool _loading = true, _saving = false;
  String _error = '';
  int _seq = 0;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    final my = ++_seq;
    try {
      final s = await _client.myShop();
      if (!mounted || my != _seq) return;
      setState(() {
        _shop = s;
        _loading = false;
        _error = '';
      });
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() {
        _loading = false;
        _error = e.message;
      });
    }
  }

  void _go(int i) {
    setState(() => _tab = i);
    if (i == 2) unawaited(_load()); // counts change as products are added
  }

  Future<void> _editShop() async {
    final saved = await Navigator.of(context).push<bool>(
      MaterialPageRoute(
        builder: (_) => ShopFormScreen(shop: _shop, client: widget.client),
      ),
    );
    if (saved == true && mounted) await _load();
  }

  /// "Open now": PUT /me/shop with the whole shop, only isOpen changed.
  Future<void> _setOpen(bool open) async {
    final s = _shop;
    if (s == null || _saving) return;
    final d = shopDraftOf(s)..isOpen = open;
    final problem = d.check();
    if (problem != null) {
      showToast(context, problem);
      return;
    }
    setState(() => _saving = true);
    final r = await runAction(
      context,
      () => _client.saveShop(d),
      refresh: false,
      success: open ? 'Your shop is open' : 'Your shop is closed now',
    );
    if (!mounted) return;
    setState(() {
      _saving = false;
      if (r != null) _shop = r;
    });
  }

  Future<void> _menu(String v) async {
    switch (v) {
      case 'customer':
        await switchSide(
          context,
          'customer',
          client: widget.accounts,
          success: 'Switched to your customer account',
        );
      case 'help':
        await showHelpSheet(context);
      case 'logout':
        await confirmLogout(context);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final s = _shop;
    return PopScope(
      // back goes to Orders first, then leaves the app; it never opens the customer side
      canPop: _tab == 0,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop) setState(() => _tab = 0);
      },
      child: Scaffold(
        appBar: AppBar(
          automaticallyImplyLeading: false,
          titleSpacing: 12,
          title: Row(
            children: [
              ShopLogo(logo: s?.logo ?? '', name: s?.name ?? 'Shop', size: 36),
              gap8,
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(
                      s?.name ?? 'Seller Hub',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(
                        fontWeight: FontWeight.w900,
                        fontSize: 17,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 8,
                        vertical: 1,
                      ),
                      decoration: BoxDecoration(
                        color: c.sell.withValues(alpha: .15),
                        borderRadius: BorderRadius.circular(99),
                      ),
                      child: Text(
                        'Seller',
                        style: TextStyle(
                          color: c.sell,
                          fontSize: 11,
                          fontWeight: FontWeight.w800,
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            ],
          ),
          actions: [
            if (s != null)
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(
                    s.isOpen ? 'Open now' : 'Closed',
                    style: TextStyle(
                      fontSize: 12,
                      fontWeight: FontWeight.w700,
                      color: s.isOpen ? c.ok : c.muted,
                    ),
                  ),
                  Switch(
                    value: s.isOpen,
                    onChanged: _saving ? null : (v) => unawaited(_setOpen(v)),
                  ),
                ],
              ),
            PopupMenuButton<String>(
              tooltip: 'Menu',
              onSelected: (v) => unawaited(_menu(v)),
              itemBuilder: (_) => const [
                PopupMenuItem(
                  value: 'customer',
                  child: ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: Icon(Icons.swap_horiz_rounded),
                    title: Text('Switch to customer account'),
                  ),
                ),
                PopupMenuItem(
                  value: 'help',
                  child: ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: Icon(Icons.help_outline_rounded),
                    title: Text('Help & contact'),
                  ),
                ),
                PopupMenuItem(
                  value: 'logout',
                  child: ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: Icon(Icons.logout_rounded),
                    title: Text('Log out'),
                  ),
                ),
              ],
            ),
          ],
        ),
        body: _body(s),
        bottomNavigationBar: s == null
            ? null
            : NavigationBar(
                selectedIndex: _tab,
                onDestinationSelected: _go,
                destinations: const [
                  NavigationDestination(
                    icon: Icon(Icons.receipt_long_outlined),
                    selectedIcon: Icon(Icons.receipt_long_rounded),
                    label: 'Orders',
                  ),
                  NavigationDestination(
                    icon: Icon(Icons.inventory_2_outlined),
                    selectedIcon: Icon(Icons.inventory_2_rounded),
                    label: 'Products',
                  ),
                  NavigationDestination(
                    icon: Icon(Icons.storefront_outlined),
                    selectedIcon: Icon(Icons.storefront_rounded),
                    label: 'Shop',
                  ),
                ],
              ),
      ),
    );
  }

  Widget _body(ShopInfo? s) {
    if (s == null) {
      if (_loading) return const Center(child: CircularProgressIndicator());
      return ListView(
        padding: const EdgeInsets.all(16),
        children: [
          if (_error.isNotEmpty)
            EmptyState(
              icon: Icons.wifi_off_rounded,
              title: _error,
              actions: [
                OutlinedButton(
                  onPressed: () {
                    setState(() => _loading = true);
                    unawaited(_load());
                  },
                  child: const Text('Try again'),
                ),
              ],
            )
          else
            EmptyState(
              icon: Icons.storefront_outlined,
              title: 'Open your shop on NeighborDoor',
              body:
                  'List what you sell with photos and prices. $shopReachNote',
              actions: [
                FilledButton(
                  onPressed: _editShop,
                  child: const Text('Open your shop'),
                ),
              ],
            ),
        ],
      );
    }
    return IndexedStack(
      index: _tab,
      children: [
        const HubOrdersTab(),
        MyShopScreen(client: widget.client, inHub: true),
        HubShopTab(shop: s, onEdit: _editShop, onRefresh: _load),
      ],
    );
  }
}

/// The same shop as a draft, for saving one change (like Open now).
ShopDraft shopDraftOf(ShopInfo s) => ShopDraft(
  name: s.name,
  category: s.category,
  about: s.about,
  address: s.address,
  area: s.area,
  hours: s.hours,
  logo: s.logo,
  lat: s.lat,
  lng: s.lng,
  isOpen: s.isOpen,
);

// ---------------------------------------------------------------- orders

/// The order steps a seller works through.
const orderStages = <({String id, String label})>[
  (id: 'new', label: 'New'),
  (id: 'preparing', label: 'Preparing'),
  (id: 'ready', label: 'Ready'),
  (id: 'done', label: 'Done'),
];

/// One customer order for the shop (orders arrive in the next phase).
class HubOrder {
  const HubOrder({
    required this.id,
    required this.status,
    this.total = 0,
    this.at = 0,
  });
  final String id, status;
  final int total;

  /// When it was placed (ms since epoch).
  final int at;

  /// Which step it is on: new, preparing, ready or done.
  String get stage => orderStage(status);

  static HubOrder? parse(Object? v) {
    final m = asMap(v);
    final id = asId(m['id']);
    if (id == null) return null;
    return HubOrder(
      id: id,
      status: asStr(m['status'], 30),
      total: asInt(m['total'], 0, 0),
      at: asInt(m['at'], 0, 0),
    );
  }
}

String orderStage(String status) => switch (status) {
  'accepted' || 'preparing' || 'packing' => 'preparing',
  'ready' || 'picked' || 'out_for_delivery' => 'ready',
  'done' ||
  'delivered' ||
  'completed' ||
  'cancelled' ||
  'rejected' ||
  'declined' => 'done',
  _ => 'new',
};

/// Orders by step (every step present, newest first in each).
Map<String, List<HubOrder>> groupOrders(Iterable<HubOrder> orders) {
  final out = {for (final s in orderStages) s.id: <HubOrder>[]};
  for (final o in orders) {
    out[o.stage]!.add(o);
  }
  for (final l in out.values) {
    l.sort((a, b) => b.at.compareTo(a.at));
  }
  return out;
}

/// Today's orders, today's sales (cancelled ones don't count) and orders still to finish.
({int orders, int sales, int pending}) ordersSummary(
  Iterable<HubOrder> orders,
  DateTime now,
) {
  var count = 0, sales = 0, pending = 0;
  for (final o in orders) {
    final t = DateTime.fromMillisecondsSinceEpoch(o.at);
    final today =
        t.year == now.year && t.month == now.month && t.day == now.day;
    final dropped = const {
      'cancelled',
      'rejected',
      'declined',
    }.contains(o.status);
    if (today) {
      count++;
      if (!dropped) sales += o.total;
    }
    if (o.stage != 'done') pending++;
  }
  return (orders: count, sales: sales, pending: pending);
}

class HubOrdersTab extends StatefulWidget {
  const HubOrdersTab({super.key, this.orders = const []});
  final List<HubOrder> orders;
  @override
  State<HubOrdersTab> createState() => _HubOrdersTabState();
}

class _HubOrdersTabState extends State<HubOrdersTab> {
  String _stage = 'new';

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final groups = groupOrders(widget.orders);
    final sum = ordersSummary(widget.orders, DateTime.now());
    final list = groups[_stage]!;
    return ListView(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
      children: [
        Row(
          children: [
            Expanded(
              child: _Stat(label: "Today's orders", value: '${sum.orders}'),
            ),
            gap8,
            Expanded(
              child: _Stat(label: "Today's sales", value: inr(sum.sales)),
            ),
            gap8,
            Expanded(
              child: _Stat(label: 'Pending', value: '${sum.pending}'),
            ),
          ],
        ),
        gap16,
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            for (final s in orderStages)
              ChoiceChip(
                label: Text('${s.label} ${groups[s.id]!.length}'),
                selected: _stage == s.id,
                selectedColor: c.accent.withValues(alpha: .18),
                onSelected: (_) => setState(() => _stage = s.id),
              ),
          ],
        ),
        gap16,
        if (widget.orders.isEmpty)
          const EmptyState(
            icon: Icons.receipt_long_outlined,
            title: 'No orders yet',
            body:
                "When customers order from your shop, they'll show up here.",
          )
        else if (list.isEmpty)
          const EmptyState(
            icon: Icons.inbox_outlined,
            title: 'Nothing here right now',
          )
        else
          for (final o in list) ...[
            Card(
              margin: EdgeInsets.zero,
              child: ListTile(
                title: Text('Order ${o.id}'),
                subtitle: Text(o.at > 0 ? clock(o.at) : ''),
                trailing: Text(
                  inr(o.total),
                  style: const TextStyle(fontWeight: FontWeight.w800),
                ),
              ),
            ),
            gap8,
          ],
      ],
    );
  }
}

class _Stat extends StatelessWidget {
  const _Stat({required this.label, required this.value});
  final String label, value;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(10, 12, 10, 12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            FittedBox(
              fit: BoxFit.scaleDown,
              alignment: Alignment.centerLeft,
              child: Text(
                value,
                style: const TextStyle(
                  fontWeight: FontWeight.w900,
                  fontSize: 22,
                ),
              ),
            ),
            const SizedBox(height: 2),
            Text(
              label,
              maxLines: 2,
              style: TextStyle(color: c.muted, fontSize: 12.5),
            ),
          ],
        ),
      ),
    );
  }
}

// ---------------------------------------------------------------- shop

class HubShopTab extends StatelessWidget {
  const HubShopTab({
    super.key,
    required this.shop,
    required this.onEdit,
    required this.onRefresh,
  });
  final ShopInfo shop;
  final VoidCallback onEdit;
  final Future<void> Function() onRefresh;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final s = shop;
    Widget line(IconData icon, String text) => Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Icon(icon, size: 18, color: c.muted),
          gap8,
          Expanded(child: Text(text)),
        ],
      ),
    );
    return RefreshIndicator(
      onRefresh: onRefresh,
      child: ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
        children: [
          Card(
            margin: EdgeInsets.zero,
            child: Padding(
              padding: const EdgeInsets.all(14),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Row(
                    children: [
                      ShopLogo(logo: s.logo, name: s.name, size: 52),
                      gap12,
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(s.name, style: context.tt.titleMedium),
                            Text(
                              bazaarCat(s.category).label,
                              style: TextStyle(color: c.muted, fontSize: 13),
                            ),
                          ],
                        ),
                      ),
                    ],
                  ),
                  if (s.address.isNotEmpty || s.area.isNotEmpty)
                    line(
                      Icons.place_outlined,
                      [
                        s.address,
                        s.area,
                      ].where((x) => x.isNotEmpty).join(' · '),
                    ),
                  if (s.hours.isNotEmpty)
                    line(Icons.schedule_rounded, s.hours),
                  gap12,
                  Wrap(
                    spacing: 6,
                    runSpacing: 6,
                    children: [
                      s.isOpen
                          ? Pill('Open', color: c.ok)
                          : Pill('Closed now', color: c.danger),
                      s.verified
                          ? Pill(
                              'Verified',
                              color: c.ok,
                              icon: Icons.verified_outlined,
                            )
                          : const Pill('Not verified yet'),
                      Pill(
                        '${s.products} ${s.products == 1 ? 'product' : 'products'}',
                      ),
                      Pill('${s.live} in stock', color: c.accent),
                    ],
                  ),
                  gap12,
                  OutlinedButton.icon(
                    onPressed: onEdit,
                    icon: const Icon(Icons.edit_outlined, size: 18),
                    label: const Text('Edit shop'),
                  ),
                ],
              ),
            ),
          ),
          gap8,
          const Hint(
            'Customers see your shop when they are within 3 km.',
            icon: Icons.place_outlined,
          ),
        ],
      ),
    );
  }
}
