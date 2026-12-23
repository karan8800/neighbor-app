import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../ui/theme.dart';
import '../api.dart';
import '../models.dart';
import '../session.dart';
import '../theme.dart';
import '../widgets.dart';
import 'cart_screen.dart';
import 'dish_screen.dart';
import 'restaurant_screen.dart';

/// Food Gallery: smart, spelling-forgiving dish & restaurant search with live suggestions,
/// "Did you mean?", recent/popular chips, and quick filters (Veg only, Open now, Under ₹199).
class FoodGalleryScreen extends StatefulWidget {
  const FoodGalleryScreen({super.key, this.focusSearch = false, this.api, this.session});
  final bool focusSearch;
  final FoodApi? api;
  final FoodSession? session;

  @override
  State<FoodGalleryScreen> createState() => _FoodGalleryScreenState();
}

class _FoodGalleryScreenState extends State<FoodGalleryScreen> {
  static const _underPricePaise = 19900;

  late final FoodApi _api = widget.api ?? FoodApi.instance;
  late final FoodSession _session = widget.session ?? FoodSession.instance;
  final TextEditingController _search = TextEditingController();
  final FocusNode _focus = FocusNode();
  final ScrollController _scroll = ScrollController();
  Timer? _typing;

  final List<FoodDish> _dishes = [];
  List<String> _recent = const [];
  List<String> _popular = const [];
  List<String> _chips = const [];
  List<FoodSuggestion> _suggestions = const [];

  String _next = '';
  String _didYouMean = '';
  bool _veg = false;
  bool _openNow = false;
  bool _underPrice = false;
  bool _loading = false;
  bool _first = true;
  bool _showSuggestions = false;
  String? _error;

  int _query = 0; // ignores slow answers to older searches or filters
  int _sugSeq = 0; // ignores slow answers to older suggestion calls

  @override
  void initState() {
    super.initState();
    _scroll.addListener(_onScroll);
    _focus.addListener(_onFocus);
    unawaited(_load(reset: true));
    unawaited(_loadSuggestions(''));
  }

  @override
  void dispose() {
    _typing?.cancel();
    _focus.removeListener(_onFocus);
    _focus.dispose();
    _search.dispose();
    _scroll.dispose();
    super.dispose();
  }

  void _onFocus() {
    if (!mounted) return;
    if (!_focus.hasFocus && _showSuggestions) {
      setState(() => _showSuggestions = false);
    } else if (_focus.hasFocus && _search.text.trim().isNotEmpty && _suggestions.isNotEmpty) {
      setState(() => _showSuggestions = true);
    }
  }

  void _onScroll() {
    if (_next.isNotEmpty && !_loading && _scroll.position.extentAfter < 600) unawaited(_load());
  }

  void _onTyped(String value) {
    final trimmed = value.trim();
    _typing?.cancel();
    setState(() {
      if (trimmed.isEmpty) {
        _suggestions = const [];
        _showSuggestions = false;
      }
    });
    _typing = Timer(const Duration(milliseconds: 200), () {
      unawaited(_load(reset: true));
      unawaited(_loadSuggestions(trimmed));
    });
  }

  void _applyQuery(String text) {
    _typing?.cancel();
    _search.text = text;
    _search.selection = TextSelection.collapsed(offset: text.length);
    setState(() => _showSuggestions = false);
    _focus.unfocus();
    unawaited(_load(reset: true));
  }

  void _clearSearch() {
    _typing?.cancel();
    _search.clear();
    setState(() {
      _suggestions = const [];
      _showSuggestions = false;
      _didYouMean = '';
    });
    unawaited(_load(reset: true));
    unawaited(_loadSuggestions(''));
  }

  void _clearFilters() {
    setState(() {
      _veg = false;
      _openNow = false;
      _underPrice = false;
    });
    unawaited(_load(reset: true));
  }

  bool get _hasFilters => _veg || _openNow || _underPrice;

  Future<void> _loadSuggestions(String q) async {
    final p = _session.point;
    if (p == null) return;
    final seq = ++_sugSeq;
    try {
      final res = await _api.suggest(p.lat, p.lng, q: q);
      if (!mounted || seq != _sugSeq) return;
      setState(() {
        if (q.isEmpty) {
          _recent = res.recent;
          _popular = res.popular;
          _chips = res.chips;
          _suggestions = const [];
          _showSuggestions = false;
        } else {
          _suggestions = res.items;
          _showSuggestions = _focus.hasFocus && res.items.isNotEmpty;
        }
      });
    } on ApiException {
      // suggestions are optional: never block search results
    }
  }

  Future<void> _openSuggestion(FoodSuggestion s) async {
    if (s.kind == 'did_you_mean') {
      _applyQuery(s.text);
      return;
    }
    if (s.kind == 'restaurant' && s.id.isNotEmpty) {
      setState(() => _showSuggestions = false);
      _focus.unfocus();
      openRestaurant(context, s.id);
      return;
    }
    if (s.kind == 'dish' && s.id.isNotEmpty) {
      setState(() => _showSuggestions = false);
      _focus.unfocus();
      try {
        final dish = await _api.dish(s.id);
        if (!mounted) return;
        openDish(context, dish);
      } on ApiException {
        if (mounted) _applyQuery(s.text);
      }
      return;
    }
    _applyQuery(s.text);
  }

  Future<void> _load({bool reset = false}) async {
    final p = _session.point;
    if (p == null) return;
    final query = reset ? ++_query : _query;
    setState(() {
      _loading = true;
      if (reset) {
        _error = null;
        _didYouMean = '';
      }
    });
    try {
      final page = await _api.gallery(
        p.lat,
        p.lng,
        q: _search.text.trim(),
        veg: _veg,
        openNow: _openNow,
        maxPricePaise: _underPrice ? _underPricePaise : 0,
        after: reset ? '' : _next,
      );
      if (!mounted || query != _query) return;
      setState(() {
        if (reset) _dishes.clear();
        _dishes.addAll(page.dishes);
        _next = page.next;
        _didYouMean = reset ? page.didYouMean : _didYouMean;
        _loading = _first = false;
      });
    } on ApiException catch (e) {
      if (!mounted || query != _query) return;
      setState(() {
        _error = e.message;
        _loading = _first = false;
      });
    }
  }

  Widget _chipRow(String title, List<String> items, IconData icon) {
    final c = context.c;
    final tt = context.tt;
    return Padding(
      padding: const EdgeInsets.only(bottom: Sp.x2),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: Sp.side),
            child: Text(title, style: tt.labelSmall?.copyWith(color: c.muted, letterSpacing: .4)),
          ),
          const SizedBox(height: 6),
          SizedBox(
            height: 44,
            child: ListView.separated(
              scrollDirection: Axis.horizontal,
              padding: const EdgeInsets.symmetric(horizontal: Sp.side),
              itemCount: items.length,
              separatorBuilder: (_, _) => const SizedBox(width: Sp.x2),
              itemBuilder: (context, i) => ActionChip(
                avatar: Icon(icon, size: 15, color: c.muted),
                label: Text(items[i], style: const TextStyle(fontSize: 13)),
                visualDensity: VisualDensity.compact,
                onPressed: () => _applyQuery(items[i]),
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _suggestionCard() {
    final c = context.c;
    final tt = context.tt;
    return Padding(
      padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x2),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxHeight: 240),
        child: Material(
          color: c.surface,
          elevation: 2,
          borderRadius: BorderRadius.circular(Rd.l),
          clipBehavior: Clip.antiAlias,
          child: ListView.separated(
            shrinkWrap: true,
            itemCount: _suggestions.length,
            separatorBuilder: (_, _) => const Divider(height: 1),
            itemBuilder: (context, i) {
              final s = _suggestions[i];
              final icon = switch (s.kind) {
                'restaurant' => Icons.storefront_rounded,
                'did_you_mean' => Icons.auto_fix_high_rounded,
                _ => Icons.restaurant_rounded,
              };
              return ListTile(
                dense: true,
                leading: Icon(icon, size: 20, color: s.kind == 'did_you_mean' ? c.accent : c.muted),
                title: Text(s.text, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.bodyMedium?.copyWith(fontWeight: FontWeight.w600)),
                subtitle: s.sub.isNotEmpty ? Text(s.sub, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.bodySmall?.copyWith(color: c.muted)) : null,
                onTap: () => unawaited(_openSuggestion(s)),
              );
            },
          ),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final searching = _search.text.trim().isNotEmpty;
    final quickChips = _popular.isNotEmpty ? _popular : _chips;
    return Scaffold(
      appBar: AppBar(title: const Text('Food Gallery')),
      bottomNavigationBar: SafeArea(top: false, child: CartBar(onOpen: () => openCart(context))),
      body: Column(
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x2),
            child: TextField(
              controller: _search,
              focusNode: _focus,
              autofocus: widget.focusSearch,
              onChanged: _onTyped,
              onSubmitted: (_) {
                _typing?.cancel();
                setState(() => _showSuggestions = false);
                unawaited(_load(reset: true));
              },
              textInputAction: TextInputAction.search,
              maxLength: 60,
              decoration: InputDecoration(
                hintText: 'Try paneer, biryani, cheese burger…',
                counterText: '',
                prefixIcon: const Icon(Icons.search_rounded),
                suffixIcon: searching
                    ? IconButton(
                        tooltip: 'Clear search',
                        icon: const Icon(Icons.close_rounded),
                        onPressed: _clearSearch,
                      )
                    : null,
              ),
            ),
          ),
          if (_showSuggestions && _suggestions.isNotEmpty) _suggestionCard(),
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: Sp.side),
            child: Align(
              alignment: Alignment.centerLeft,
              child: Wrap(
                spacing: Sp.x2,
                runSpacing: Sp.x1,
                children: [
                  FilterChip(
                    label: const Text('Veg only'),
                    avatar: const VegMark(true, size: 14),
                    materialTapTargetSize: MaterialTapTargetSize.shrinkWrap,
                    visualDensity: VisualDensity.compact,
                    labelPadding: const EdgeInsets.symmetric(horizontal: 4),
                    selected: _veg,
                    onSelected: (v) {
                      setState(() => _veg = v);
                      unawaited(_load(reset: true));
                    },
                  ),
                  FilterChip(
                    label: const Text('Open now'),
                    materialTapTargetSize: MaterialTapTargetSize.shrinkWrap,
                    visualDensity: VisualDensity.compact,
                    labelPadding: const EdgeInsets.symmetric(horizontal: 6),
                    selected: _openNow,
                    onSelected: (v) {
                      setState(() => _openNow = v);
                      unawaited(_load(reset: true));
                    },
                  ),
                  FilterChip(
                    label: const Text('Under ₹199'),
                    materialTapTargetSize: MaterialTapTargetSize.shrinkWrap,
                    visualDensity: VisualDensity.compact,
                    labelPadding: const EdgeInsets.symmetric(horizontal: 6),
                    selected: _underPrice,
                    onSelected: (v) {
                      setState(() => _underPrice = v);
                      unawaited(_load(reset: true));
                    },
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(height: Sp.x2),
          if (!searching && _recent.isNotEmpty) _chipRow('RECENT SEARCHES', _recent, Icons.history_rounded),
          if (!searching && quickChips.isNotEmpty)
            _chipRow(_popular.isNotEmpty ? 'POPULAR NEAR YOU' : 'QUICK SEARCH', quickChips, Icons.trending_up_rounded),
          Expanded(
            child: _first
                ? const LoadState()
                : _error != null && _dishes.isEmpty
                ? LoadState(error: _error, onRetry: () => _load(reset: true))
                : _dishes.isEmpty
                ? Center(
                    child: SingleChildScrollView(
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          FoodEmpty(
                            icon: Icons.search_off_rounded,
                            title: searching ? 'Nothing found for “${_search.text.trim()}”' : 'No dishes here yet',
                            body: searching || _hasFilters
                                ? 'Try a simpler spelling, or clear the filters.'
                                : 'Restaurants in your area are getting ready.',
                          ),
                          if (_didYouMean.isNotEmpty) ...[
                            ActionChip(
                              avatar: Icon(Icons.auto_fix_high_rounded, size: 18, color: c.accent),
                              label: Text('Did you mean “$_didYouMean”?'),
                              onPressed: () => _applyQuery(_didYouMean),
                            ),
                            const SizedBox(height: Sp.x2),
                          ],
                          if (_hasFilters)
                            OutlinedButton(
                              onPressed: _clearFilters,
                              child: const Text('Clear filters'),
                            ),
                        ],
                      ),
                    ),
                  )
                : RefreshIndicator(
                    onRefresh: () => _load(reset: true),
                    child: CustomScrollView(
                      controller: _scroll,
                      physics: const AlwaysScrollableScrollPhysics(),
                      slivers: [
                        SliverPadding(
                          padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x1, Sp.side, Sp.x4),
                          sliver: SliverGrid.builder(
                            gridDelegate: dishGrid(context),
                            itemCount: _dishes.length,
                            itemBuilder: (context, i) => DishCard(_dishes[i], onTap: () => openDish(context, _dishes[i])),
                          ),
                        ),
                        if (_next.isNotEmpty)
                          SliverToBoxAdapter(
                            child: Padding(
                              padding: const EdgeInsets.only(bottom: Sp.x6),
                              child: Center(
                                child: _error != null
                                    ? TextButton(onPressed: _load, child: const Text('Show more'))
                                    : SizedBox(width: 24, height: 24, child: CircularProgressIndicator(strokeWidth: 2.5, color: c.muted)),
                              ),
                            ),
                          ),
                      ],
                    ),
                  ),
          ),
        ],
      ),
    );
  }
}
