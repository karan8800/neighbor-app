import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../api.dart';
import '../banner_carousel.dart';
import '../models.dart';
import '../session.dart';
import '../theme.dart';
import '../widgets.dart';
import 'address.dart';
import 'dish_screen.dart';
import 'gallery_screen.dart';
import 'restaurant_screen.dart';

/// Home: where food goes, search, restaurants near the customer and the Food Gallery.
class FoodHomeScreen extends StatefulWidget {
  const FoodHomeScreen({super.key, required this.onProfile, this.api, this.session});
  final VoidCallback onProfile;
  final FoodApi? api;
  final FoodSession? session;

  @override
  State<FoodHomeScreen> createState() => _FoodHomeScreenState();
}

class _FoodHomeScreenState extends State<FoodHomeScreen> {
  /// The first letter of the customer's name, as in the design's round profile button.
  String get _initial {
    final n = AppStore.instance.me.nick.trim();
    return n.isEmpty ? '' : n.characters.first.toUpperCase();
  }

  static const _preview = 12; // gallery cards on Home; "See all" shows the rest

  late final FoodApi _api = widget.api ?? FoodApi.instance;
  late final FoodSession _session = widget.session ?? FoodSession.instance;
  FoodHome? _home;
  List<FoodDish> _dishes = const [];
  List<FoodBanner> _banners = const [];
  final Set<String> _seenBanners = {};
  bool _more = false;
  String? _error;
  String _loadedFor = '', _loadedTitle = '';
  bool _wasLocating = false;
  int _load = 0;

  @override
  void initState() {
    super.initState();
    _wasLocating = _session.locating;
    _loadedTitle = _session.point?.title ?? '';
    _session.addListener(_onSession);
    unawaited(_fetch());
  }

  @override
  void dispose() {
    _session.removeListener(_onSession);
    super.dispose();
  }

  String _keyOf(DeliveryPoint? p) => p == null ? '' : '${p.lat.toStringAsFixed(5)},${p.lng.toStringAsFixed(5)}';

  void _onSession() {
    final title = _session.point?.title ?? '';
    if (_keyOf(_session.point) != _loadedFor) {
      _wasLocating = _session.locating;
      _loadedTitle = title;
      unawaited(_fetch()); // the delivery point changed
    } else if (_session.locating != _wasLocating || title != _loadedTitle) {
      _wasLocating = _session.locating;
      _loadedTitle = title;
      if (mounted) setState(() {}); // spinner <-> empty state, or area name resolved
    }
  }

  Future<void> _fetch() async {
    final p = _session.point;
    final load = ++_load;
    _loadedFor = _keyOf(p);
    if (p == null) {
      setState(() {
        _home = null;
        _dishes = const [];
        _banners = const [];
        _error = null;
      });
      return;
    }
    try {
      final results = await Future.wait([
        _api.home(p.lat, p.lng),
        _api.gallery(p.lat, p.lng, limit: _preview),
        _fetchBanners(p.lat, p.lng),
      ]);
      if (!mounted || load != _load) return;
      final home = results[0] as FoodHome, page = results[1] as FoodGalleryPage, banners = results[2] as List<FoodBanner>;
      setState(() {
        _home = home;
        _dishes = page.dishes;
        _banners = banners;
        _more = page.next.isNotEmpty;
        _error = null;
      });
      if (home.served) _reportSeen(banners);
    } on ApiException catch (e) {
      if (!mounted || load != _load) return;
      setState(() => _error = e.message);
    }
  }

  Future<List<FoodBanner>> _fetchBanners(double lat, double lng) async {
    try {
      return await _api.banners(lat, lng);
    } on ApiException {
      return const []; // banners are optional: a hiccup here never breaks Food Home
    }
  }

  void _reportSeen(List<FoodBanner> banners) {
    final fresh = [
      for (final b in banners)
        if (_seenBanners.add(b.id)) b.id,
    ];
    if (fresh.isEmpty) return;
    unawaited(_api.bannerSeen(fresh).catchError((Object _) {}));
  }

  Future<void> _refresh() async {
    if (_session.point == null || _session.usingFallback) {
      final before = _loadedFor;
      await _session.locateCurrent();
      if (_keyOf(_session.point) == before && _session.point != null) {
        await _fetch();
      }
    } else {
      await _fetch();
    }
  }
  void _openGallery({bool search = false}) =>
      unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => FoodGalleryScreen(focusSearch: search))));

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final p = _session.point;
    final home = _home;
    return SafeArea(
      bottom: false,
      child: RefreshIndicator(
        onRefresh: _refresh,
        child: CustomScrollView(
          physics: const AlwaysScrollableScrollPhysics(),
          slivers: [
            SliverPadding(
              padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x3, Sp.side, 0),
              sliver: SliverList.list(
                children: [
                  Row(
                    children: [
                      Expanded(
                        child: InkWell(
                          borderRadius: BorderRadius.circular(Rd.s),
                          onTap: () => showAddressSheet(context),
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text('DELIVERING TO', style: tt.labelSmall?.copyWith(color: c.muted, letterSpacing: .4)),
                              Row(
                                children: [
                                  Flexible(
                                    child: Text(p?.title ?? 'Choose your location', maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.titleMedium),
                                  ),
                                  const Icon(Icons.arrow_drop_down_rounded),
                                ],
                              ),
                              if (p != null && p.line.isNotEmpty) Text(p.line, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.bodySmall?.copyWith(color: c.muted)),
                            ],
                          ),
                        ),
                      ),
                      const SizedBox(width: Sp.x3),
                      IconButton.filledTonal(
                        onPressed: widget.onProfile,
                        tooltip: 'Profile',
                        style: IconButton.styleFrom(backgroundColor: context.fc.tint, foregroundColor: context.fc.onTint),
                        icon: _initial.isEmpty ? const Icon(Icons.person_rounded) : Text(_initial, style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 18)),
                      ),
                    ],
                  ),
                  const SizedBox(height: Sp.x3),
                  Material(
                    color: c.sunk,
                    borderRadius: BorderRadius.circular(Rd.l),
                    child: InkWell(
                      borderRadius: BorderRadius.circular(Rd.l),
                      onTap: p == null ? null : () => _openGallery(search: true),
                      child: Padding(
                        padding: const EdgeInsets.symmetric(horizontal: Sp.x4, vertical: 14),
                        child: Row(
                          children: [
                            Icon(Icons.search_rounded, color: c.muted),
                            const SizedBox(width: Sp.x3),
                            Expanded(
                              child: Text('Search a dish or restaurant', style: tt.bodyLarge?.copyWith(color: c.muted)),
                            ),
                          ],
                        ),
                      ),
                    ),
                  ),
                  const SizedBox(height: Sp.x4),
                ],
              ),
            ),
            if (p == null && _session.locating)
              const SliverToBoxAdapter(child: LoadState())
            else if (p == null)
              SliverToBoxAdapter(
                child: FoodEmpty(
                  icon: Icons.location_on_outlined,
                  title: 'Where should we deliver?',
                  body: 'Choose your location to see restaurants that deliver to you.',
                  action: 'Choose location',
                  onAction: () => showAddressSheet(context),
                ),
              )
            else if (_error != null && home == null)
              SliverToBoxAdapter(child: LoadState(error: _error, onRetry: _fetch))
            else if (home == null)
              const SliverToBoxAdapter(child: LoadState())
            else if (!home.served)
              SliverToBoxAdapter(
                child: FoodEmpty(
                  icon: Icons.delivery_dining_outlined,
                  title: "We don't deliver here yet",
                  body: 'NeighborDoor is starting in a few areas. Try another address.',
                  action: 'Change location',
                  onAction: () => showAddressSheet(context),
                ),
              )
            else ...[
              if (_banners.isNotEmpty)
                SliverPadding(
                  padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x4),
                  sliver: SliverToBoxAdapter(
                    child: FoodBannerCarousel(banners: _banners, api: _api),
                  ),
                ),
              if (home.ordersPaused)
                SliverPadding(
                  padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x4),
                  sliver: SliverToBoxAdapter(
                    child: FoodCard(
                      child: Row(
                        children: [
                          Icon(Icons.pause_circle_outline_rounded, color: c.warn),
                          const SizedBox(width: Sp.x3),
                          const Expanded(child: Text('We are not taking new orders right now. Please check again in a little while.')),
                        ],
                      ),
                    ),
                  ),
                ),
              if (home.restaurants.isNotEmpty) ...[
                SliverPadding(
                  padding: const EdgeInsets.symmetric(horizontal: Sp.side),
                  sliver: SliverToBoxAdapter(child: Text('Restaurants near you', style: tt.titleLarge)),
                ),
                SliverToBoxAdapter(
                  child: SizedBox(
                    height: 118 * MediaQuery.textScalerOf(context).scale(1).clamp(1, 1.6),
                    child: ListView.separated(
                      scrollDirection: Axis.horizontal,
                      padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x3, Sp.side, Sp.x4),
                      itemCount: home.restaurants.length,
                      separatorBuilder: (_, _) => const SizedBox(width: Sp.x3),
                      itemBuilder: (context, i) => _RestaurantChip(home.restaurants[i]),
                    ),
                  ),
                ),
              ],
              SliverPadding(
                padding: const EdgeInsets.symmetric(horizontal: Sp.side),
                sliver: SliverToBoxAdapter(
                  child: Row(
                    children: [
                      Expanded(child: Text('Food Gallery', style: tt.titleLarge)),
                      if (_more) TextButton(onPressed: _openGallery, child: const Text('See all ›')),
                    ],
                  ),
                ),
              ),
              if (_dishes.isEmpty)
                const SliverToBoxAdapter(
                  child: FoodEmpty(icon: Icons.restaurant_menu_rounded, title: 'No dishes here yet', body: 'Restaurants in your area are getting ready. Please check again soon.'),
                )
              else
                SliverPadding(
                  padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x3, Sp.side, Sp.x6),
                  sliver: SliverGrid.builder(
                    gridDelegate: dishGrid(context),
                    itemCount: _dishes.length,
                    itemBuilder: (context, i) => DishCard(_dishes[i], onTap: () => openDish(context, _dishes[i])),
                  ),
                ),
            ],
          ],
        ),
      ),
    );
  }
}

class _RestaurantChip extends StatelessWidget {
  const _RestaurantChip(this.r);
  final FoodRestaurant r;

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    return Opacity(
      opacity: r.isOpen ? 1 : .6,
      child: Material(
        color: c.surface,
        borderRadius: BorderRadius.circular(Rd.l),
        child: InkWell(
          borderRadius: BorderRadius.circular(Rd.l),
          onTap: () => openRestaurant(context, r.id),
          child: Container(
            width: 220,
            padding: const EdgeInsets.all(Sp.x3),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisAlignment: MainAxisAlignment.center,
              children: [
                Text(r.name, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.titleSmall),
                const SizedBox(height: 4),
                Text(
                  r.isOpen ? '${metres(r.distanceM)} · about ${r.prepMinutes} min to cook' : 'Closed now · ${metres(r.distanceM)}',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: tt.bodySmall?.copyWith(color: c.muted),
                ),
                if (r.ratingCount > 0)
                  Text('★ ${r.rating.toStringAsFixed(1)} (${r.ratingCount})', style: tt.bodySmall?.copyWith(color: c.muted)),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
