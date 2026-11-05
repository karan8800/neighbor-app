import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/store.dart';
import '../../ui/nav.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../accounts/account_switcher.dart';
import '../maps/nearby_sheet.dart';
import 'bazaar_api.dart';
import 'bazaar_models.dart';
import 'bazaar_search.dart';
import 'bazaar_widgets.dart';

/// The bazaar home (GET /bazaar): search, categories, shops near you and fresh products, then
/// the neighbor sections. Shown on the Home tab when the server's shopHome flag is on.
class BazaarHome extends StatefulWidget {
  const BazaarHome({super.key, this.top = const [], required this.onNeighborRequests, this.client, this.store});

  /// Boxes that must stay on Home (admin notice, app fee, confirmations).
  final List<Widget> top;
  final VoidCallback onNeighborRequests;
  final BazaarClient? client;

  /// Watched for area changes (reloads the bazaar); the app's store by default.
  final AppStore? store;

  @override
  State<BazaarHome> createState() => _BazaarHomeState();
}

class _BazaarHomeState extends State<BazaarHome> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  AppStore get _store => widget.store ?? AppStore.instance;
  BazaarHomeData? _data;
  ApiException? _error;
  bool _loading = true;
  int _seq = 0;
  String _place = '';

  @override
  void initState() {
    super.initState();
    _place = _placeKey();
    _store.addListener(_onStore);
    unawaited(_load());
  }

  @override
  void dispose() {
    _store.removeListener(_onStore);
    super.dispose();
  }

  String _placeKey() {
    final me = _store.me;
    return '${me.lat},${me.lng}';
  }

  void _onStore() {
    final k = _placeKey();
    if (k == _place || !mounted) return;
    _place = k;
    unawaited(_load());
  }

  Future<void> _load() async {
    final my = ++_seq;
    setState(() => _loading = true);
    try {
      final d = await _client.home();
      if (!mounted || my != _seq) return;
      setState(() {
        _data = d;
        _error = null;
        _loading = false;
      });
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() {
        _error = e;
        _loading = false;
      });
    }
  }

  Future<void> _refresh() async {
    unawaited(loadShopHome());
    await Future.wait([_load(), _store.refresh()]);
  }

  void _search({String q = '', String cat = ''}) => Navigator.of(context).push(
        MaterialPageRoute<void>(builder: (_) => BazaarSearchScreen(query: q, cat: cat, client: widget.client)),
      );

  // customers start a shop from "What would you like to do?" (the shop has its own Seller Hub side)
  void _openMyShop() => unawaited(showStartBusiness(context, bazaar: widget.client));

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final d = _data;
    final err = _error;
    return RefreshIndicator(
      onRefresh: _refresh,
      child: ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
        children: [
          _SearchBox(onTap: () => _search()),
          for (final w in widget.top) w,
          gap12,
          if (d == null && _loading)
            const Padding(padding: EdgeInsets.all(32), child: Center(child: CircularProgressIndicator()))
          else if (d == null && err != null)
            err.code == 'no_location'
                ? EmptyState(
                    icon: Icons.place_outlined,
                    title: err.message,
                    actions: [FilledButton(onPressed: () => showNearbySheet(context), child: const Text('Set your area'))],
                  )
                : EmptyState(icon: Icons.wifi_off_rounded, title: err.message, actions: [OutlinedButton(onPressed: _load, child: const Text('Try again'))])
          else if (d != null) ..._content(d, c),
          gap24,
          _NeighborHelp(onRequests: widget.onNeighborRequests),
        ],
      ),
    );
  }

  List<Widget> _content(BazaarHomeData d, NColors c) {
    if (d.empty) {
      return [
        EmptyState(
          icon: Icons.storefront_outlined,
          title: 'No shops near you yet. Know a shop owner? Tell them to sell on NeighborDoor.',
          actions: [FilledButton(onPressed: _openMyShop, child: const Text('Open your own shop'))],
        ),
      ];
    }
    return [
      if (d.wider) ...[const Hint(widerNote, icon: Icons.info_outline_rounded), gap12],
      if (d.categories.isNotEmpty) ...[
        Text('Shop by category', style: context.tt.titleMedium),
        gap8,
        Wrap(
          spacing: 4,
          runSpacing: 4,
          children: [
            for (final k in d.categories) CategoryTile(cat: bazaarCat(k.$1), onTap: () => _search(cat: k.$1)),
          ],
        ),
        gap16,
      ],
      if (d.shops.isNotEmpty) ...[
        Text('Shops near you', style: context.tt.titleMedium),
        gap8,
        ShopRow(shops: d.shops, client: widget.client),
        gap16,
      ],
      if (d.fresh.isNotEmpty) ...[
        Text('Fresh near you', style: context.tt.titleMedium),
        gap8,
        ProductGrid(products: d.fresh, client: widget.client),
      ],
    ];
  }
}

class _SearchBox extends StatelessWidget {
  const _SearchBox({required this.onTap});
  final VoidCallback onTap;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Semantics(
      button: true,
      label: 'Search',
      child: Material(
        color: c.surface,
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14), side: BorderSide(color: c.line)),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: onTap,
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 14),
            child: Row(children: [
              Icon(Icons.search_rounded, color: c.muted),
              gap12,
              Expanded(child: Text(searchHint, maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 15))),
            ]),
          ),
        ),
      ),
    );
  }
}

/// "Help from neighbors": the four sections and the old home feed.
class _NeighborHelp extends StatelessWidget {
  const _NeighborHelp({required this.onRequests});
  final VoidCallback onRequests;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    const items = [('bike', 'Bike'), ('food', 'Food'), ('rent', 'Rent'), ('sell', 'Secondhand')];
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      Text('Help from neighbors', style: context.tt.titleMedium),
      gap8,
      Row(children: [
        for (var i = 0; i < items.length; i++) ...[
          if (i > 0) gap8,
          Expanded(
            child: Material(
              color: c.kind(items[i].$1).withValues(alpha: .12),
              borderRadius: BorderRadius.circular(14),
              clipBehavior: Clip.antiAlias,
              child: InkWell(
                onTap: () => AppNav.instance.go(items[i].$1),
                child: Padding(
                  padding: const EdgeInsets.symmetric(vertical: 12, horizontal: 4),
                  child: Column(children: [
                    Icon(kindIcon(items[i].$1), color: c.kind(items[i].$1)),
                    const SizedBox(height: 4),
                    FittedBox(
                      fit: BoxFit.scaleDown,
                      child: Text(items[i].$2, maxLines: 1, style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 12.5)),
                    ),
                  ]),
                ),
              ),
            ),
          ),
        ],
      ]),
      gap8,
      OutlinedButton.icon(
        onPressed: onRequests,
        icon: const Icon(Icons.volunteer_activism_outlined, size: 20),
        label: const Text('See neighbor requests'),
      ),
    ]);
  }
}
