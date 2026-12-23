import 'dart:async';
import 'dart:math' as math;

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
  bool _scrolledUnder = false;
  double _locationExtent = 0;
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
        _scrolledUnder = false;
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

  void _openSearch() => _openGallery(search: true);

  void _openAddress() => showAddressSheet(context);

  bool _onScrollNotification(ScrollNotification n) {
    if (n.depth != 0 || n.metrics.axis != Axis.vertical) return false;
    final under = n.metrics.pixels > _locationExtent + 0.5;
    if (under != _scrolledUnder && mounted) {
      setState(() => _scrolledUnder = under);
    }
    return false;
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c, fc = context.fc, tt = context.tt;
    final p = _session.point;
    final home = _home;
    final line = p?.line ?? '';
    final locationExtent = _LocationHeaderDelegate.extentFor(context, hasLine: line.isNotEmpty);
    _locationExtent = locationExtent;
    final (searchExtent, searchPillHeight) = _SearchHeaderDelegate.extentsFor(context);
    return SafeArea(
      bottom: false,
      child: RefreshIndicator(
        onRefresh: _refresh,
        child: NotificationListener<ScrollNotification>(
          onNotification: _onScrollNotification,
          child: CustomScrollView(
            physics: const AlwaysScrollableScrollPhysics(),
            slivers: [
              SliverPersistentHeader(
                floating: true,
                delegate: _LocationHeaderDelegate(
                  height: locationExtent,
                  title: p?.title ?? 'Choose your location',
                  line: line,
                  initial: _initial,
                  bg: c.bg,
                  ink: c.ink,
                  muted: c.muted,
                  tint: fc.tint,
                  onTint: fc.onTint,
                  onLocationTap: _openAddress,
                  onProfile: widget.onProfile,
                ),
              ),
              SliverPersistentHeader(
                pinned: true,
                delegate: _SearchHeaderDelegate(
                  height: searchExtent,
                  pillHeight: searchPillHeight,
                  showBorder: _scrolledUnder,
                  bg: c.bg,
                  sunk: c.sunk,
                  muted: c.muted,
                  line: c.line,
                  onTap: p == null ? null : _openSearch,
                ),
              ),
              const SliverToBoxAdapter(child: SizedBox(height: Sp.x2)),
              if (p == null && _session.locating)
                const SliverToBoxAdapter(child: LoadState())
              else if (p == null)
                SliverToBoxAdapter(
                  child: FoodEmpty(
                    icon: Icons.location_on_outlined,
                    title: 'Where should we deliver?',
                    body: 'Choose your location to see restaurants that deliver to you.',
                    action: 'Choose location',
                    onAction: _openAddress,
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
                    onAction: _openAddress,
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
                      height: 52 + 78 * MediaQuery.textScalerOf(context).scale(1).clamp(1.0, 2.0),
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
      ),
    );
  }
}

double _lineHeight(TextScaler scaler, TextStyle? style, double fallbackSize, double fallbackHeight) {
  final size = style?.fontSize ?? fallbackSize;
  final height = style?.height ?? fallbackHeight;
  return scaler.scale(size) * height;
}

class _LocationHeaderDelegate extends SliverPersistentHeaderDelegate {
  const _LocationHeaderDelegate({
    required this.height,
    required this.title,
    required this.line,
    required this.initial,
    required this.bg,
    required this.ink,
    required this.muted,
    required this.tint,
    required this.onTint,
    required this.onLocationTap,
    required this.onProfile,
  });

  final double height;
  final String title;
  final String line;
  final String initial;
  final Color bg;
  final Color ink;
  final Color muted;
  final Color tint;
  final Color onTint;
  final VoidCallback onLocationTap;
  final VoidCallback onProfile;

  static double extentFor(BuildContext context, {required bool hasLine}) {
    final scaler = MediaQuery.textScalerOf(context);
    final tt = context.tt;
    final labelH = _lineHeight(scaler, tt.labelSmall, 11, 1.45);
    final titleH = math.max(24.0, _lineHeight(scaler, tt.titleMedium, 16, 1.5));
    final lineH = hasLine ? _lineHeight(scaler, tt.bodySmall, 12, 1.33) : 0.0;
    // Extra cushion covers metric rounding across DM Sans, system fallback and test fonts.
    final textColH = labelH + titleH + lineH + 8.0;
    final profileH = math.max(48.0, _lineHeight(scaler, const TextStyle(fontSize: 18), 18, 1.45) + 16.0);
    return (Sp.x3 + math.max(textColH, profileH) + Sp.x1).ceilToDouble();
  }

  @override
  double get minExtent => 0;

  @override
  double get maxExtent => height;

  @override
  Widget build(BuildContext context, double shrinkOffset, bool overlapsContent) {
    final tt = context.tt;
    return Material(
      color: bg,
      child: ClipRect(
        child: OverflowBox(
          alignment: Alignment.bottomCenter,
          minHeight: height,
          maxHeight: height,
          child: SizedBox(
            height: height,
            child: Padding(
              padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x3, Sp.side, Sp.x1),
              child: Row(
                children: [
                  Expanded(
                    child: InkWell(
                      borderRadius: BorderRadius.circular(Rd.s),
                      onTap: onLocationTap,
                      child: Column(
                        mainAxisAlignment: MainAxisAlignment.center,
                        crossAxisAlignment: CrossAxisAlignment.start,
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Text('DELIVERING TO', maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.labelSmall?.copyWith(color: muted, letterSpacing: .4)),
                          Row(
                            children: [
                              Flexible(
                                child: Text(title, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.titleMedium?.copyWith(color: ink)),
                              ),
                              Icon(Icons.arrow_drop_down_rounded, color: ink),
                            ],
                          ),
                          if (line.isNotEmpty)
                            Text(line, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.bodySmall?.copyWith(color: muted)),
                        ],
                      ),
                    ),
                  ),
                  const SizedBox(width: Sp.x3),
                  IconButton.filledTonal(
                    onPressed: onProfile,
                    tooltip: 'Profile',
                    style: IconButton.styleFrom(backgroundColor: tint, foregroundColor: onTint),
                    icon: initial.isEmpty ? const Icon(Icons.person_rounded) : Text(initial, style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 18)),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }

  @override
  bool shouldRebuild(_LocationHeaderDelegate old) =>
      height != old.height ||
      title != old.title ||
      line != old.line ||
      initial != old.initial ||
      bg != old.bg ||
      ink != old.ink ||
      muted != old.muted ||
      tint != old.tint ||
      onTint != old.onTint ||
      onLocationTap != old.onLocationTap ||
      onProfile != old.onProfile;
}

class _SearchHeaderDelegate extends SliverPersistentHeaderDelegate {
  const _SearchHeaderDelegate({
    required this.height,
    required this.pillHeight,
    required this.showBorder,
    required this.bg,
    required this.sunk,
    required this.muted,
    required this.line,
    required this.onTap,
  });

  final double height;
  final double pillHeight;
  final bool showBorder;
  final Color bg;
  final Color sunk;
  final Color muted;
  final Color line;
  final VoidCallback? onTap;

  static (double, double) extentsFor(BuildContext context) {
    final scaler = MediaQuery.textScalerOf(context);
    final pillTextH = _lineHeight(scaler, context.tt.bodyLarge, 16, 1.5);
    final pillHeight = math.max(48.0, pillTextH + 20.0).ceilToDouble();
    return (Sp.x2 + pillHeight + Sp.x2, pillHeight);
  }

  @override
  double get minExtent => height;

  @override
  double get maxExtent => height;

  @override
  Widget build(BuildContext context, double shrinkOffset, bool overlapsContent) {
    final showLine = showBorder || overlapsContent;
    return DecoratedBox(
      decoration: BoxDecoration(
        color: bg,
        border: showLine ? Border(bottom: BorderSide(color: line)) : null,
      ),
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: Sp.side, vertical: Sp.x2),
        child: SizedBox(
          height: pillHeight,
          child: Material(
            color: sunk,
            borderRadius: BorderRadius.circular(Rd.l),
            child: InkWell(
              borderRadius: BorderRadius.circular(Rd.l),
              onTap: onTap,
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: Sp.x4),
                child: Row(
                  children: [
                    Icon(Icons.search_rounded, color: muted),
                    const SizedBox(width: Sp.x3),
                    Expanded(
                      child: Text(
                        'Search a dish or restaurant',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: context.tt.bodyLarge?.copyWith(color: muted),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }

  @override
  bool shouldRebuild(_SearchHeaderDelegate old) =>
      height != old.height ||
      pillHeight != old.pillHeight ||
      showBorder != old.showBorder ||
      bg != old.bg ||
      sunk != old.sunk ||
      muted != old.muted ||
      line != old.line ||
      onTap != old.onTap;
}

/// Formats the optional staff-curated specialty line without duplicating "Best for".
String bestForLabel(String raw) {
  final s = raw.trim();
  if (s.isEmpty) return '';
  return s.toLowerCase().startsWith('best for ') ? s : 'Best for $s';
}

class _RestaurantChip extends StatelessWidget {
  const _RestaurantChip(this.r);
  final FoodRestaurant r;

  @override
  Widget build(BuildContext context) {
    final c = context.c, fc = context.fc, tt = context.tt;
    final bestFor = bestForLabel(r.bestFor);
    final distanceLine = r.isOpen
        ? [
            metres(r.distanceM),
            if (r.ratingCount > 0) '★ ${r.rating.toStringAsFixed(1)}',
            if (r.ratingCount == 0 && r.prepMinutes > 0) '${r.prepMinutes} min',
          ].join(' · ')
        : 'Closed now · ${metres(r.distanceM)}';
    return Opacity(
      opacity: r.isOpen ? 1 : .6,
      child: Material(
        color: c.surface,
        borderRadius: BorderRadius.circular(Rd.l),
        child: InkWell(
          borderRadius: BorderRadius.circular(Rd.l),
          onTap: () => openRestaurant(context, r.id),
          child: Container(
            width: 248,
            padding: const EdgeInsets.all(Sp.x3),
            child: Row(
              children: [
                RestaurantLogo(logo: r.logo, name: r.name, size: 48),
                const SizedBox(width: Sp.x3),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    mainAxisAlignment: MainAxisAlignment.center,
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(r.name, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.titleSmall),
                      const SizedBox(height: 2),
                      Text(distanceLine, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.bodySmall?.copyWith(color: c.muted)),
                      if (bestFor.isNotEmpty) ...[
                        const SizedBox(height: 6),
                        Container(
                          padding: const EdgeInsets.symmetric(horizontal: Sp.x2, vertical: 3),
                          decoration: BoxDecoration(color: fc.tint, borderRadius: BorderRadius.circular(Rd.pill)),
                          child: Text(
                            bestFor,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: tt.labelSmall?.copyWith(color: fc.onTint, fontWeight: FontWeight.w600),
                          ),
                        ),
                      ],
                    ],
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
