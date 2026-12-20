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

/// Food Gallery: every dish that can reach the customer, with search and a veg filter.
class FoodGalleryScreen extends StatefulWidget {
  const FoodGalleryScreen({super.key, this.focusSearch = false, this.api, this.session});
  final bool focusSearch;
  final FoodApi? api;
  final FoodSession? session;

  @override
  State<FoodGalleryScreen> createState() => _FoodGalleryScreenState();
}

class _FoodGalleryScreenState extends State<FoodGalleryScreen> {
  late final FoodApi _api = widget.api ?? FoodApi.instance;
  late final FoodSession _session = widget.session ?? FoodSession.instance;
  final _search = TextEditingController();
  final _scroll = ScrollController();
  Timer? _typing;
  final List<FoodDish> _dishes = [];
  String _next = '';
  bool _veg = false, _loading = false, _first = true;
  String? _error;
  int _query = 0; // a slow answer to an older search or filter is ignored

  @override
  void initState() {
    super.initState();
    _scroll.addListener(_onScroll);
    unawaited(_load(reset: true));
  }

  @override
  void dispose() {
    _typing?.cancel();
    _search.dispose();
    _scroll.dispose();
    super.dispose();
  }

  void _onScroll() {
    if (_next.isNotEmpty && !_loading && _scroll.position.extentAfter < 600) unawaited(_load());
  }

  void _onTyped(String _) {
    _typing?.cancel();
    _typing = Timer(const Duration(milliseconds: 350), () => unawaited(_load(reset: true)));
  }

  Future<void> _load({bool reset = false}) async {
    final p = _session.point;
    if (p == null) return;
    final query = reset ? ++_query : _query;
    setState(() {
      _loading = true;
      if (reset) _error = null;
    });
    try {
      final page = await _api.gallery(p.lat, p.lng, q: _search.text.trim(), veg: _veg, after: reset ? '' : _next);
      if (!mounted || query != _query) return;
      setState(() {
        if (reset) _dishes.clear();
        _dishes.addAll(page.dishes);
        _next = page.next;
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

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final searching = _search.text.trim().isNotEmpty;
    return Scaffold(
      appBar: AppBar(title: const Text('Food Gallery')),
      bottomNavigationBar: SafeArea(child: CartBar(onOpen: () => openCart(context))),
      body: Column(
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x2),
            child: TextField(
              controller: _search,
              autofocus: widget.focusSearch,
              onChanged: _onTyped,
              textInputAction: TextInputAction.search,
              maxLength: 60,
              decoration: InputDecoration(
                hintText: 'Search a dish or restaurant',
                counterText: '',
                prefixIcon: const Icon(Icons.search_rounded),
                suffixIcon: searching
                    ? IconButton(
                        tooltip: 'Clear search',
                        icon: const Icon(Icons.close_rounded),
                        onPressed: () {
                          _search.clear();
                          unawaited(_load(reset: true));
                        },
                      )
                    : null,
              ),
            ),
          ),
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: Sp.side),
            child: Align(
              alignment: Alignment.centerLeft,
              child: FilterChip(
                label: const Text('Veg only'),
                avatar: const VegMark(true, size: 14),
                selected: _veg,
                onSelected: (v) {
                  setState(() => _veg = v);
                  unawaited(_load(reset: true));
                },
              ),
            ),
          ),
          Expanded(
            child: _first
                ? const LoadState()
                : _error != null && _dishes.isEmpty
                ? LoadState(error: _error, onRetry: () => _load(reset: true))
                : _dishes.isEmpty
                ? FoodEmpty(
                    icon: Icons.search_off_rounded,
                    title: searching ? 'Nothing found for “${_search.text.trim()}”' : 'No dishes here yet',
                    body: searching || _veg ? 'Try another word, or clear the filter.' : 'Restaurants in your area are getting ready.',
                  )
                : RefreshIndicator(
                    onRefresh: () => _load(reset: true),
                    child: CustomScrollView(
                      controller: _scroll,
                      physics: const AlwaysScrollableScrollPhysics(),
                      slivers: [
                        SliverPadding(
                          padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x3, Sp.side, Sp.x4),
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
