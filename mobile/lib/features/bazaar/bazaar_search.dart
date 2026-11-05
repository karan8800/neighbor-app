import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/prefs.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'bazaar_api.dart';
import 'bazaar_models.dart';
import 'bazaar_widgets.dart';
import 'cart.dart';
import 'cart_widgets.dart';

const searchHint = 'Search for atta, milk, earphones…';
const widerNote = 'No shops within 3 km — showing up to 5 km.';

/// Search products in shops nearby (GET /bazaar/search): typed words, a category and a sort.
class BazaarSearchScreen extends StatefulWidget {
  const BazaarSearchScreen({super.key, this.query = '', this.cat = '', this.client, this.prefs, this.cart, this.debounce = const Duration(milliseconds: 250)});
  final String query, cat;
  final BazaarClient? client;
  final Prefs? prefs;
  final Cart? cart;
  final Duration debounce;
  @override
  State<BazaarSearchScreen> createState() => _BazaarSearchScreenState();
}

class _BazaarSearchScreenState extends State<BazaarSearchScreen> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  late final TextEditingController _q = TextEditingController(text: widget.query);
  late String _cat = isBazaarCat(widget.cat) ? widget.cat : '';
  String _sort = 'relevance';
  Timer? _debounce;

  /// Bumped on every new search; an answer for an older number is ignored.
  int _seq = 0;
  bool _loading = false, _loadingMore = false;
  String _error = '';
  SearchPage? _result;
  final List<ProductCard> _items = [];
  late List<String> _recent = RecentSearches.read(widget.prefs);

  @override
  void initState() {
    super.initState();
    if (_active) unawaited(_run());
  }

  @override
  void dispose() {
    _debounce?.cancel();
    _q.dispose();
    super.dispose();
  }

  bool get _active => _q.text.trim().isNotEmpty || _cat.isNotEmpty;

  void _onChanged(String _) {
    _debounce?.cancel();
    _debounce = Timer(widget.debounce, () => unawaited(_run()));
    setState(() {});
  }

  Future<void> _run() async {
    _debounce?.cancel();
    final my = ++_seq;
    if (!_active) {
      setState(() {
        _result = null;
        _items.clear();
        _loading = false;
        _loadingMore = false;
        _error = '';
      });
      return;
    }
    setState(() {
      _loading = true;
      _loadingMore = false;
      _error = '';
    });
    try {
      final r = await _client.search(q: _q.text, cat: _cat, sort: _sort);
      if (!mounted || my != _seq) return;
      setState(() {
        _result = r;
        _items
          ..clear()
          ..addAll(r.items);
        _loading = false;
      });
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() {
        _loading = false;
        _error = e.message;
      });
    }
  }

  Future<void> _more() async {
    final r = _result;
    if (r == null || !r.more || _loadingMore || _loading) return;
    final my = _seq;
    setState(() => _loadingMore = true);
    try {
      final next = await _client.search(q: _q.text, cat: _cat, sort: _sort, page: r.page + 1, wide: r.wider);
      if (!mounted || my != _seq) return;
      setState(() {
        _result = SearchPage(items: next.items, shops: r.shops, more: next.more, page: next.page, wider: r.wider);
        final have = {for (final p in _items) p.id};
        _items.addAll(next.items.where((p) => !have.contains(p.id)));
        _loadingMore = false;
      });
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() => _loadingMore = false);
      showToast(context, e.message);
    }
  }

  void _remember() {
    final q = _q.text.trim();
    if (q.isEmpty) return;
    setState(() => _recent = RecentSearches.add(q, widget.prefs));
  }

  void _useRecent(String q) {
    _q.text = q;
    _q.selection = TextSelection.collapsed(offset: q.length);
    _remember();
    unawaited(_run());
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final r = _result;
    final q = _q.text.trim();
    return Scaffold(
      appBar: AppBar(
        titleSpacing: 0,
        title: TextField(
          controller: _q,
          autofocus: widget.query.isEmpty && widget.cat.isEmpty,
          maxLength: 80,
          textInputAction: TextInputAction.search,
          decoration: InputDecoration(
            hintText: searchHint,
            counterText: '',
            isDense: true,
            border: InputBorder.none,
            enabledBorder: InputBorder.none,
            focusedBorder: InputBorder.none,
            filled: false,
            suffixIcon: _q.text.isEmpty
                ? null
                : IconButton(
                    tooltip: 'Clear',
                    icon: const Icon(Icons.close_rounded),
                    onPressed: () {
                      _q.clear();
                      unawaited(_run());
                    },
                  ),
          ),
          onChanged: _onChanged,
          onSubmitted: (_) {
            _remember();
            unawaited(_run());
          },
        ),
      ),
      body: ListView(
        padding: const EdgeInsets.fromLTRB(16, 8, 16, 32),
        children: [
          CatChips(
            ids: [for (final k in bazaarCats) k.id],
            value: _cat,
            onChanged: (v) {
              setState(() => _cat = v);
              unawaited(_run());
            },
          ),
          gap8,
          if (_active)
            Row(children: [
              Expanded(
                child: Text(
                  _loading ? 'Searching…' : (r == null ? '' : (r.wider ? widerNote : '')),
                  style: TextStyle(color: c.muted, fontSize: 13),
                ),
              ),
              PopupMenuButton<String>(
                tooltip: 'Sort',
                initialValue: _sort,
                onSelected: (v) {
                  setState(() => _sort = v);
                  unawaited(_run());
                },
                itemBuilder: (ctx) => [for (final s in searchSorts) PopupMenuItem(value: s.$1, child: Text(s.$2))],
                child: Padding(
                  padding: const EdgeInsets.symmetric(vertical: 8),
                  child: Row(mainAxisSize: MainAxisSize.min, children: [
                    Icon(Icons.sort_rounded, size: 18, color: c.accent),
                    const SizedBox(width: 4),
                    Text(searchSorts.firstWhere((s) => s.$1 == _sort).$2, style: TextStyle(color: c.accent, fontWeight: FontWeight.w700)),
                  ]),
                ),
              ),
            ]),
          if (!_active) ..._recentList(c),
          if (_active && _error.isNotEmpty)
            EmptyState(icon: Icons.wifi_off_rounded, title: _error, actions: [OutlinedButton(onPressed: _run, child: const Text('Try again'))])
          else if (_active && r != null) ...[
            if (r.shops.isNotEmpty) ...[
              const FieldLabel('Shops'),
              gap8,
              ShopRow(shops: r.shops, client: widget.client, cart: widget.cart, onOpen: (_) => _remember()),
              gap16,
            ],
            if (_items.isEmpty && r.shops.isEmpty && !_loading)
              EmptyState(
                icon: Icons.search_off_rounded,
                title: q.isEmpty ? 'Nothing here yet.' : 'Nothing found for “$q”. Try another spelling.',
              )
            else if (_items.isNotEmpty) ...[
              ProductGrid(products: _items, client: widget.client, cart: widget.cart, onOpen: (_) => _remember()),
              if (r.more) ...[
                gap16,
                Center(
                  child: _loadingMore
                      ? const CircularProgressIndicator()
                      : OutlinedButton(onPressed: _more, child: const Text('Load more')),
                ),
              ],
            ],
          ] else if (_active && _loading)
            const Padding(padding: EdgeInsets.all(32), child: Center(child: CircularProgressIndicator())),
        ],
      ),
      bottomNavigationBar: CartBar(cart: widget.cart, client: widget.client),
    );
  }

  List<Widget> _recentList(NColors c) {
    if (_recent.isEmpty) {
      return [
        gap16,
        const Hint('Search products in shops within 3 km of you.', icon: Icons.storefront_outlined),
      ];
    }
    return [
      gap8,
      Row(children: [
        const Expanded(child: FieldLabel('Recent searches')),
        TextButton(
          onPressed: () {
            RecentSearches.clear(widget.prefs);
            setState(() => _recent = const []);
          },
          child: const Text('Clear'),
        ),
      ]),
      for (final s in _recent)
        ListTile(
          contentPadding: EdgeInsets.zero,
          leading: Icon(Icons.history_rounded, color: c.muted),
          title: Text(s, maxLines: 1, overflow: TextOverflow.ellipsis),
          onTap: () => _useRecent(s),
        ),
    ];
  }
}
