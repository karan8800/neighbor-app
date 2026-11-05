import 'package:flutter/material.dart';

import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/nav.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../search/search_api.dart';
import '../search/search_box.dart';
import 'food_ask.dart';
import 'food_card.dart';
import 'food_ready.dart';
import 'food_sell.dart';

export 'food_card.dart' show FoodExtras, FoodPostCard, foodStatusPill;
export 'food_ready.dart' show DishCard, showDishSheet;
export 'food_track.dart' show DeliveryBox, FoodTracker, showDeliverySheet, showDropEditSheet, showTrackSheet;

const foodTabs = ['ready', 'sell', 'ask'];

/// Until the person picks a tab, open where their live food work is: orders for their own food go
/// to Sell, their own orders to Ready, an active "cook for me" request to Ask (the website's autoFoodTab).
String autoFoodTab(AppStore s) {
  final me = s.me.id;
  if (me == null) return 'ready';
  final live = s.posts.values.where((p) => (p.status == 'open' || p.status == 'accepted') && p.raw['hidden'] != true);
  final ask = live.any((p) => p.kind == 'food' && !p.isOrder && (p.by == me || (p.status == 'accepted' && p.helper == me)));
  final sell = live.any((p) => p.isOrder && p.helper == me && p.status == 'accepted');
  final buy = live.any((p) => p.isOrder && p.by == me);
  return sell
      ? 'sell'
      : buy
          ? 'ready'
          : ask
              ? 'ask'
              : 'ready';
}

/// The Food tab: a search box, home food ready nearby, selling your own food, and asking a neighbor
/// to cook.
///
/// A search (GET /search?scope=food) finds neighbors' "cook for me" requests and ready home-food
/// listings; the results use the same cards as the panes ([FoodPostCard], [DishCard]) and replace
/// the panes until the × button. The panes stay alive meanwhile, so a half-written form is kept.
class FoodScreen extends StatefulWidget {
  const FoodScreen({super.key, this.searchClient});

  /// Tests pass a fake; the app uses the real server.
  final SearchClient? searchClient;
  @override
  State<FoodScreen> createState() => _FoodScreenState();
}

class _FoodScreenState extends State<FoodScreen> {
  final nav = AppNav.instance;
  String _lastTab = '';
  String? _auto; // chosen when the Food tab opens, kept while it stays open

  @override
  void initState() {
    super.initState();
    _lastTab = nav.tab;
    nav.addListener(_onNav);
  }

  @override
  void dispose() {
    nav.removeListener(_onNav);
    super.dispose();
  }

  void _onNav() {
    if (nav.tab == 'food' && _lastTab != 'food') _auto = null;
    _lastTab = nav.tab;
    if (mounted) setState(() {});
  }

  String _tab(AppStore s) {
    final picked = nav.sub('food');
    if (picked != null && foodTabs.contains(picked)) return picked;
    if (_auto == null && s.loaded && nav.tab == 'food') _auto = autoFoodTab(s);
    return _auto ?? autoFoodTab(s);
  }

  @override
  Widget build(BuildContext context) {
    return SectionSearch(scope: 'food', client: widget.searchClient, builder: _build);
  }

  Widget _build(BuildContext context, SectionSearchState search) {
    final s = context.store;
    final c = context.c;
    final tab = _tab(s);
    final avail = nearbyDishes(s).where((p) => p.dishLeft > 0).length;

    Widget pane(String t, Widget child) => Visibility(visible: tab == t, maintainState: true, child: child);
    Widget label(String text) => Text(text, textAlign: TextAlign.center, maxLines: 2, style: const TextStyle(fontSize: 13, height: 1.15));

    return RefreshIndicator(
      onRefresh: s.refresh,
      child: SingleChildScrollView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.only(bottom: 32),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          const SectionHeader(
            kind: 'food',
            title: 'Food Friend',
            subtitle: "Home food from neighbors: buy what's cooked nearby, sell yours, or ask someone to cook.",
          ),
          search.bar(context),
          if (search.active) ...search.results(context, (posts) => FoodSearchResults(posts: posts)),
          // the tabs stay alive (not rebuilt) while results show, so forms keep what was typed
          Visibility(
            visible: !search.active,
            maintainState: true,
            child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 16),
                child: SegmentedButton<String>(
                  showSelectedIcon: false,
                  style: ButtonStyle(
                    visualDensity: VisualDensity.standard,
                    padding: const WidgetStatePropertyAll(EdgeInsets.symmetric(horizontal: 6, vertical: 10)),
                    backgroundColor: WidgetStateProperty.resolveWith((st) => st.contains(WidgetState.selected) ? c.food.withValues(alpha: .16) : null),
                  ),
                  segments: [
                    ButtonSegment(value: 'ready', label: label(avail > 0 ? 'Ready nearby ($avail)' : 'Ready nearby')),
                    ButtonSegment(value: 'sell', label: label('Sell your food')),
                    ButtonSegment(value: 'ask', label: label('Ask someone to cook')),
                  ],
                  selected: {tab},
                  onSelectionChanged: (v) {
                    // a field focused in the pane being hidden would keep the keyboard open
                    FocusManager.instance.primaryFocus?.unfocus();
                    nav.setSub('food', v.first);
                  },
                ),
              ),
              pane('ready', const FoodReadyPane()),
              pane('sell', const FoodSellPane()),
              pane('ask', const FoodAskPane()),
            ]),
          ),
        ]),
      ),
    );
  }
}

/// Food search results in the server's order: a "cook for me" request is a full-width
/// [FoodPostCard]; ready home-food listings next to each other go in the two-column [DishCard]
/// grid the Ready tab uses.
class FoodSearchResults extends StatelessWidget {
  const FoodSearchResults({super.key, required this.posts});
  final List<Post> posts;

  @override
  Widget build(BuildContext context) {
    final rows = <Widget>[];
    var dishes = <Post>[];
    void flush() {
      if (dishes.isEmpty) return;
      final group = dishes;
      dishes = [];
      rows.add(Padding(
        padding: const EdgeInsets.fromLTRB(16, 0, 16, 12),
        child: LayoutBuilder(builder: (context, box) {
          final cols = box.maxWidth >= 560 ? 3 : 2;
          final w = (box.maxWidth - 12 * (cols - 1)) / cols;
          return Wrap(spacing: 12, runSpacing: 12, children: [
            for (final p in group) SizedBox(width: w, child: DishCard(key: ValueKey('s${p.id}'), post: p)),
          ]);
        }),
      ));
    }

    for (final p in posts) {
      if (p.kind == 'dish') {
        dishes.add(p);
      } else {
        flush();
        rows.add(FoodPostCard(key: ValueKey('s${p.id}'), post: p));
      }
    }
    flush();
    return Ticker(builder: (context) => Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: rows));
  }
}
