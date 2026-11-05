import 'package:flutter/material.dart';

import '../../core/config.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/nav.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../rent/deal_card.dart';
import '../search/search_api.dart';
import '../search/search_box.dart';
import 'item_sheet.dart';
import 'market_cards.dart';
import 'saved.dart';
import 'sell_form.dart';

const _sorts = [('new', 'Newest'), ('near', 'Nearest'), ('low', 'Price: low to high'), ('high', 'Price: high to low')];
const _sortShort = {'new': 'Newest', 'near': 'Nearest', 'low': 'Lowest price', 'high': 'Highest price'};

/// Requests (offers) on my items that are still for sale, newest first (the website's `myRequests`).
List<({Post p, String h, Offer o})> myRequests(AppStore s) {
  final out = <({Post p, String h, Offer o})>[];
  for (final p in s.posts.values) {
    if (p.kind != 'sell' || p.by != s.me.id || p.status != 'open') continue;
    p.offers.forEach((h, o) => out.add((p: p, h: h, o: o)));
  }
  out.sort((a, b) => b.o.at.compareTo(a.o.at));
  return out;
}

/// Market tab: a search box, then the inner tabs Buy (what neighbors are selling) and Sell (my items
/// and buyers' requests).
///
/// A search (GET /search?scope=market) shows matching items in the Buy grid's [MarketCard]s in place
/// of both tabs until the × button; the category chips and sort belong to the live Buy list only.
class MarketScreen extends StatefulWidget {
  const MarketScreen({super.key, this.searchClient});

  /// Tests pass a fake; the app uses the real server.
  final SearchClient? searchClient;
  @override
  State<MarketScreen> createState() => _MarketScreenState();
}

class _MarketScreenState extends State<MarketScreen> {
  final _nav = AppNav.instance;
  final _scroll = ScrollController();
  String _cat = 'all';
  String _sort = 'new';
  String _lastTab = '';

  /// The tab picked automatically when the person hasn't chosen one (Sell when buyers are waiting).
  String? _auto;

  @override
  void initState() {
    super.initState();
    _lastTab = _nav.tab;
    _nav.addListener(_onNav);
    savedRev.addListener(_onSaved);
    showPurchases.addListener(_onPurchases);
  }

  @override
  void dispose() {
    _nav.removeListener(_onNav);
    savedRev.removeListener(_onSaved);
    showPurchases.removeListener(_onPurchases);
    _scroll.dispose();
    super.dispose();
  }

  void _onNav() {
    if (_nav.tab == 'sell' && _lastTab != 'sell') _auto = null; // choose again each time the tab opens
    _lastTab = _nav.tab;
    if (mounted) setState(() {});
  }

  void _onSaved() {
    if (mounted) setState(() {});
  }

  void _onPurchases() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (_scroll.hasClients) _scroll.animateTo(0, duration: const Duration(milliseconds: 300), curve: Curves.easeOut);
    });
  }

  void _setTab(String t) => _nav.setSub('sell', t == 'sell' ? 'sell' : 'buy');

  @override
  Widget build(BuildContext context) {
    return SectionSearch(scope: 'market', client: widget.searchClient, builder: _build);
  }

  Widget _build(BuildContext context, SectionSearchState search) {
    final s = context.store;
    final c = context.c;
    final reqs = myRequests(s);
    final picked = _nav.sub('sell');
    String tab;
    if (picked == 'buy' || picked == 'sell') {
      tab = picked!;
    } else if (s.loaded) {
      tab = _auto ??= reqs.isNotEmpty ? 'sell' : 'buy';
    } else {
      tab = 'buy';
    }
    final all = s.visibleOthers('sell').where((p) => p.status == 'open').toList();

    final slivers = <Widget>[
      SliverToBoxAdapter(
        child: SectionHeader(
          kind: 'sell',
          title: 'Marketplace',
          subtitle: 'Buy and sell secondhand things with neighbors within ${AppConfig.radiusKm.toStringAsFixed(0)} km. Meet nearby, check it, then pay.',
        ),
      ),
      SliverToBoxAdapter(child: search.bar(context)),
      if (search.active)
        SliverList.list(children: search.results(context, (posts) => _ResultGrid(posts: posts)))
      else ...[
        SliverToBoxAdapter(
          child: Padding(
            padding: const EdgeInsets.fromLTRB(16, 0, 16, 12),
            child: SegmentedButton<String>(
              showSelectedIcon: false,
              style: ButtonStyle(
                backgroundColor: WidgetStateProperty.resolveWith((st) => st.contains(WidgetState.selected) ? c.sell.withValues(alpha: .16) : null),
              ),
              segments: [
                ButtonSegment(value: 'buy', icon: const Icon(Icons.shopping_cart_outlined), label: Text('Buy${all.isNotEmpty ? ' ${all.length}' : ''}')),
                ButtonSegment(value: 'sell', icon: const Icon(Icons.sell_outlined), label: Text('Sell${reqs.isNotEmpty ? ' ${reqs.length}' : ''}')),
              ],
              selected: {tab},
              onSelectionChanged: (v) => _setTab(v.first),
            ),
          ),
        ),
        if (tab == 'buy') ..._buyPane(context, s, all) else ..._sellPane(context, s, reqs),
      ],
      const SliverToBoxAdapter(child: SizedBox(height: 32)),
    ];
    return RefreshIndicator(
      onRefresh: s.refresh,
      // pull-to-refresh must work even when the lists are short or empty
      child: CustomScrollView(controller: _scroll, physics: const AlwaysScrollableScrollPhysics(), slivers: slivers),
    );
  }

  // ---------------------------------------------------------------- Buy

  List<Widget> _buyPane(BuildContext context, AppStore s, List<Post> all) {
    final c = context.c;
    final saved = savedSet();
    final counts = <String, int>{};
    for (final p in all) {
      counts[p.cat] = (counts[p.cat] ?? 0) + 1;
    }
    final nSaved = all.where((p) => saved.contains(p.id)).length;
    if (_cat == 'saved' ? nSaved == 0 : (_cat != 'all' && (counts[_cat] ?? 0) == 0)) _cat = 'all';
    final chips = <(String, String, int)>[
      ('all', '✨ All', all.length),
      if (nSaved > 0) ('saved', '❤️ Saved', nSaved),
      for (final mc in marketCats)
        if ((counts[mc.id] ?? 0) > 0) (mc.id, '${mc.emoji} ${mc.label}', counts[mc.id]!),
    ];
    // words are searched on the server (the box at the top); here only the category narrows the list
    final list = all.where((p) => _cat == 'all' || (_cat == 'saved' ? saved.contains(p.id) : p.cat == _cat)).toList();
    int byFresh(Post a, Post b) => freshAt(b).compareTo(freshAt(a));
    switch (_sort) {
      case 'near':
        list.sort((a, b) => s.distTo(a).compareTo(s.distTo(b)));
      case 'low':
        list.sort((a, b) => a.price != b.price ? a.price.compareTo(b.price) : byFresh(a, b));
      case 'high':
        list.sort((a, b) => a.price != b.price ? b.price.compareTo(a.price) : byFresh(a, b));
      default:
        list.sort(byFresh);
    }
    final me = s.me.id;
    final buying = s.posts.values
        .where((p) => p.kind == 'sell' && p.helper == me && p.by != me && (p.status == 'accepted' || s.recentDone(p)))
        .toList()
      ..sort((a, b) => b.dealAt.compareTo(a.dealAt));

    return [
      if (buying.isNotEmpty) ...[
        const _Heading('Your purchases'),
        SliverList.builder(
          itemCount: buying.length,
          itemBuilder: (ctx, i) => _Pad(child: DealCard(key: ValueKey('b${buying[i].id}'), post: buying[i], onOpenItem: () => showItemSheet(ctx, buying[i].id, fallback: buying[i]))),
        ),
      ],
      // the category chips scroll sideways next to the sort menu
      SliverToBoxAdapter(
        child: Padding(
          padding: const EdgeInsets.fromLTRB(16, 4, 16, 8),
          child: Row(children: [
            Expanded(
              child: SizedBox(
                height: 44,
                child: ListView.separated(
                  scrollDirection: Axis.horizontal,
                  padding: const EdgeInsets.symmetric(vertical: 2),
                  itemCount: chips.length,
                  separatorBuilder: (_, _) => gap8,
                  itemBuilder: (ctx, i) {
                    final (id, label, n) = chips[i];
                    return FilterChip(
                      showCheckmark: false,
                      selected: _cat == id,
                      selectedColor: c.sell.withValues(alpha: .18),
                      label: Text('$label  $n'),
                      onSelected: (_) => setState(() => _cat = id),
                    );
                  },
                ),
              ),
            ),
            gap8,
            PopupMenuButton<String>(
              tooltip: 'Sort',
              initialValue: _sort,
              onSelected: (v) => setState(() => _sort = v),
              itemBuilder: (ctx) => [for (final (v, l) in _sorts) CheckedPopupMenuItem(value: v, checked: v == _sort, child: Text(l))],
              child: Container(
                height: 40,
                padding: const EdgeInsets.symmetric(horizontal: 10),
                decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(14), border: Border.all(color: c.line)),
                child: Row(mainAxisSize: MainAxisSize.min, children: [
                  const Icon(Icons.sort_rounded, size: 20),
                  const SizedBox(width: 6),
                  Text(_sortShort[_sort] ?? 'Newest', style: const TextStyle(fontWeight: FontWeight.w700)),
                ]),
              ),
            ),
          ]),
        ),
      ),
      if (list.isEmpty)
        SliverToBoxAdapter(
          child: EmptyState(
            icon: kindIcon('sell'),
            title: !s.loaded ? 'Connecting…' : (all.isNotEmpty ? 'Nothing matches' : 'Nothing for sale nearby yet'),
            body: !s.loaded ? null : (all.isNotEmpty ? 'Try another category, or search above.' : "Be the first! Open Sell and list something you don't use any more."),
          ),
        )
      else
        SliverPadding(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
          sliver: SliverList.builder(
            itemCount: (list.length + 1) ~/ 2,
            itemBuilder: (ctx, row) {
              final a = list[row * 2];
              final b = row * 2 + 1 < list.length ? list[row * 2 + 1] : null;
              return Padding(
                padding: const EdgeInsets.only(bottom: 12),
                child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Expanded(child: MarketCard(key: ValueKey('g${a.id}'), post: a)),
                  gap12,
                  Expanded(child: b == null ? const SizedBox.shrink() : MarketCard(key: ValueKey('g${b.id}'), post: b)),
                ]),
              );
            },
          ),
        ),
    ];
  }

  // ---------------------------------------------------------------- Sell

  List<Widget> _sellPane(BuildContext context, AppStore s, List<({Post p, String h, Offer o})> reqs) {
    final c = context.c;
    final mine = s.posts.values.where((p) => p.kind == 'sell' && p.by == s.me.id).toList();
    final deals = mine.where((p) => p.status == 'accepted' || s.recentDone(p)).toList()..sort((a, b) => b.dealAt.compareTo(a.dealAt));
    final live = mine.where((p) => p.status == 'open').toList()..sort((a, b) => freshAt(b).compareTo(freshAt(a)));
    final loading = !s.loaded;
    return [
      SliverToBoxAdapter(
        child: Padding(
          padding: const EdgeInsets.fromLTRB(16, 0, 16, 4),
          child: Card(
            clipBehavior: Clip.antiAlias,
            child: InkWell(
              onTap: s.canWrite ? () => showSellForm(context) : () => showToast(context, 'You can only view this page right now.'),
              child: Padding(
                padding: const EdgeInsets.all(16),
                child: Row(children: [
                  Container(
                    width: 48,
                    height: 48,
                    decoration: BoxDecoration(color: c.sell.withValues(alpha: s.canWrite ? .16 : .06), borderRadius: BorderRadius.circular(14)),
                    child: Icon(Icons.add_rounded, color: s.canWrite ? c.sell : c.muted, size: 30),
                  ),
                  gap16,
                  Expanded(
                    child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                      Text('Sell something', style: context.tt.titleMedium?.copyWith(color: s.canWrite ? null : c.muted)),
                      Text('Add photos, price and the bill. Takes a minute.', style: TextStyle(color: c.muted)),
                    ]),
                  ),
                  Icon(Icons.chevron_right_rounded, color: c.muted),
                ]),
              ),
            ),
          ),
        ),
      ),
      const _Heading('Requests from buyers'),
      if (reqs.isEmpty)
        SliverToBoxAdapter(
          child: EmptyState(
            title: loading ? 'Connecting…' : 'No requests yet',
            body: loading ? null : 'When a neighbor wants to buy your item, their offer shows up here.',
          ),
        )
      else
        SliverList.builder(
          itemCount: reqs.length,
          itemBuilder: (ctx, i) => _Pad(child: BuyerRequestCard(key: ValueKey('r${reqs[i].p.id}|${reqs[i].h}'), post: reqs[i].p, helper: reqs[i].h, offer: reqs[i].o)),
        ),
      if (deals.isNotEmpty) ...[
        const _Heading('Deals in progress'),
        SliverList.builder(
          itemCount: deals.length,
          itemBuilder: (ctx, i) => _Pad(child: DealCard(key: ValueKey('d${deals[i].id}'), post: deals[i], onOpenItem: () => showItemSheet(ctx, deals[i].id, fallback: deals[i]))),
        ),
      ],
      const _Heading('Your items'),
      if (live.isEmpty)
        const SliverToBoxAdapter(child: EmptyState(title: 'Nothing for sale', body: 'Tap Sell something to list your first item.'))
      else
        SliverList.builder(
          itemCount: live.length,
          itemBuilder: (ctx, i) => _Pad(child: MyItemCard(key: ValueKey('i${live[i].id}'), post: live[i])),
        ),
    ];
  }
}

/// Search results in the server's order, two [MarketCard]s per row like the Buy grid.
class _ResultGrid extends StatelessWidget {
  const _ResultGrid({required this.posts});
  final List<Post> posts;
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          for (var i = 0; i < posts.length; i += 2)
            Padding(
              padding: const EdgeInsets.only(bottom: 12),
              child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Expanded(child: MarketCard(key: ValueKey('s${posts[i].id}'), post: posts[i])),
                gap12,
                Expanded(child: i + 1 < posts.length ? MarketCard(key: ValueKey('s${posts[i + 1].id}'), post: posts[i + 1]) : const SizedBox.shrink()),
              ]),
            ),
        ]),
      );
}

class _Heading extends StatelessWidget {
  const _Heading(this.text);
  final String text;
  @override
  Widget build(BuildContext context) => SliverToBoxAdapter(
        child: Padding(
          padding: const EdgeInsets.fromLTRB(16, 20, 16, 10),
          child: Text(text, style: context.tt.titleLarge),
        ),
      );
}

class _Pad extends StatelessWidget {
  const _Pad({required this.child});
  final Widget child;
  @override
  Widget build(BuildContext context) => Padding(padding: const EdgeInsets.fromLTRB(16, 0, 16, 12), child: child);
}
