import 'dart:async';

import 'package:flutter/material.dart';

import '../core/api.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'api.dart';
import 'models.dart';
import 'screens/dish_screen.dart';
import 'screens/restaurant_screen.dart';
import 'session.dart';
import 'theme.dart';

/// Auto-sliding banner carousel shown at the top of Food Home.
///
/// * Renders only the visible slide plus neighbors (`PageView.builder`, O(1) memory).
/// * Auto-advances every [autoSlide] (default 3 seconds) when there are 2+ banners.
/// * Pauses while the user holds or swipes and resets the timer after manual swipes.
/// * Hides completely when [banners] is empty so Food Home stays clean.
/// * External affiliate/sponsor links always open outside the app (never in a WebView).
class FoodBannerCarousel extends StatefulWidget {
  const FoodBannerCarousel({
    super.key,
    required this.banners,
    this.api,
    this.autoSlide = const Duration(seconds: 3),
    this.onAction,
  });

  final List<FoodBanner> banners;
  final FoodApi? api;
  final Duration autoSlide;

  /// Optional override used by tests to verify navigation without launching external apps.
  final Future<void> Function(FoodBanner banner, FoodBannerAction action)? onAction;

  @override
  State<FoodBannerCarousel> createState() => _FoodBannerCarouselState();
}

class _FoodBannerCarouselState extends State<FoodBannerCarousel> {
  late final FoodApi _api = widget.api ?? FoodApi.instance;
  final PageController _pages = PageController();
  Timer? _timer;
  int _index = 0;
  bool _dragging = false;
  bool _opening = false;

  @override
  void initState() {
    super.initState();
    _restartTimer();
  }

  @override
  void didUpdateWidget(covariant FoodBannerCarousel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.banners.length != oldWidget.banners.length || widget.autoSlide != oldWidget.autoSlide) {
      if (_index >= widget.banners.length) {
        _index = 0;
        if (_pages.hasClients) _pages.jumpToPage(0);
      }
      _restartTimer();
    }
  }

  @override
  void dispose() {
    _timer?.cancel();
    _pages.dispose();
    super.dispose();
  }

  void _restartTimer() {
    _timer?.cancel();
    _timer = null;
    if (widget.banners.length <= 1 || widget.autoSlide <= Duration.zero) return;
    _timer = Timer.periodic(widget.autoSlide, (_) {
      if (!mounted || _dragging || !_pages.hasClients || widget.banners.length <= 1) return;
      final next = (_index + 1) % widget.banners.length;
      unawaited(
        _pages.animateToPage(
          next,
          duration: const Duration(milliseconds: 350),
          curve: Curves.easeOutCubic,
        ),
      );
    });
  }

  bool _onScroll(ScrollNotification n) {
    if (n is ScrollStartNotification && n.dragDetails != null) {
      _dragging = true;
      _timer?.cancel();
      _timer = null;
    } else if (n is ScrollEndNotification && _dragging) {
      _dragging = false;
      _restartTimer();
    }
    return false;
  }

  Future<void> _tap(FoodBanner banner) async {
    if (!banner.isClickable || _opening) return;
    _opening = true;
    try {
      FoodBannerAction action;
      try {
        action = await _api.bannerClick(banner.id);
      } on ApiException catch (e) {
        if (!mounted) return;
        if (e.status == 404) {
          showToast(context, 'This offer has ended.');
          return;
        }
        // Brief network hiccup: still honor the already-loaded banner destination.
        action = FoodBannerAction(actionType: banner.actionType, actionTarget: banner.actionTarget);
      }
      if (!mounted) return;
      if (widget.onAction != null) {
        await widget.onAction!(banner, action);
        return;
      }
      await _openAction(action);
    } finally {
      _opening = false;
    }
  }

  Future<void> _openAction(FoodBannerAction action) async {
    final target = action.actionTarget.trim();
    switch (action.actionType) {
      case 'deals':
        foodTab.value = FoodTab.deals;
      case 'restaurant':
        if (target.isNotEmpty) openRestaurant(context, target);
      case 'dish':
        if (target.isEmpty) return;
        try {
          final dish = await _api.dish(target);
          if (!mounted) return;
          openDish(context, dish);
        } on ApiException catch (e) {
          if (mounted) showToast(context, e.status == 404 ? 'This dish is not available right now.' : e.message);
        }
      case 'url':
        if (!isSafeBannerUrl(target)) {
          showToast(context, "Couldn't open this offer right now.");
          return;
        }
        final uri = Uri.tryParse(target);
        if (uri != null) {
          await openLink(context, uri, failText: "Couldn't open this offer right now.");
        }
    }
  }

  @override
  Widget build(BuildContext context) {
    final items = widget.banners;
    if (items.isEmpty) return const SizedBox.shrink();
    final c = context.c;
    final textScale = MediaQuery.textScalerOf(context).scale(1).clamp(1.0, 1.35);

    return Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        LayoutBuilder(
          builder: (context, constraints) {
            final width = constraints.maxWidth.isFinite ? constraints.maxWidth : 320.0;
            final height = (width * 7 / 16).clamp(124.0, 220.0) * textScale;
            return SizedBox(
              height: height,
              child: NotificationListener<ScrollNotification>(
                onNotification: _onScroll,
                child: PageView.builder(
                  controller: _pages,
                  itemCount: items.length,
                  onPageChanged: (i) {
                    if (mounted && i != _index) setState(() => _index = i);
                  },
                  itemBuilder: (context, i) => _BannerSlide(
                    banner: items[i],
                    onTap: () => unawaited(_tap(items[i])),
                  ),
                ),
              ),
            );
          },
        ),
        if (items.length > 1) ...[
          const SizedBox(height: Sp.x2),
          Row(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              for (var i = 0; i < items.length; i++)
                AnimatedContainer(
                  duration: const Duration(milliseconds: 220),
                  curve: Curves.easeOut,
                  margin: const EdgeInsets.symmetric(horizontal: 3),
                  width: i == _index ? 18 : 6,
                  height: 6,
                  decoration: BoxDecoration(
                    color: i == _index ? c.accent : c.muted.withValues(alpha: .35),
                    borderRadius: BorderRadius.circular(Rd.pill),
                  ),
                ),
            ],
          ),
        ],
      ],
    );
  }
}

class _BannerSlide extends StatelessWidget {
  const _BannerSlide({required this.banner, required this.onTap});

  final FoodBanner banner;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final badge = banner.badgeLabel;
    final semanticParts = <String>[
      if (badge.isNotEmpty) badge,
      banner.title,
      if (banner.subtitle.isNotEmpty) banner.subtitle,
      if (banner.isExternal) 'opens outside the app',
    ];
    final badgeBg = banner.hasDisclosure ? const Color(0xD9000000) : const Color(0xE61147C5);

    return Semantics(
      button: banner.isClickable,
      label: semanticParts.join(', '),
      child: Material(
        color: context.c.sunk,
        borderRadius: BorderRadius.circular(Rd.l),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: banner.isClickable ? onTap : null,
          child: Stack(
            fit: StackFit.expand,
            children: [
              AuthImage(
                banner.imageId,
                radius: 0,
                width: double.infinity,
                height: double.infinity,
                placeholderIcon: Icons.local_offer_rounded,
              ),
              const DecoratedBox(
                decoration: BoxDecoration(
                  gradient: LinearGradient(
                    begin: Alignment.topCenter,
                    end: Alignment.bottomCenter,
                    stops: [0.0, 0.38, 1.0],
                    colors: [Color(0x22000000), Color(0x22000000), Color(0xBF000000)],
                  ),
                ),
              ),
              Padding(
                padding: const EdgeInsets.all(Sp.x3),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        if (badge.isNotEmpty)
                          Container(
                            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                            decoration: BoxDecoration(
                              color: badgeBg,
                              borderRadius: BorderRadius.circular(Rd.pill),
                            ),
                            child: Text(
                              badge,
                              style: const TextStyle(
                                color: Colors.white,
                                fontSize: 10,
                                fontWeight: FontWeight.w700,
                                letterSpacing: 0.6,
                              ),
                            ),
                          ),
                        const Spacer(),
                        if (banner.isExternal)
                          Container(
                            padding: const EdgeInsets.all(4),
                            decoration: const BoxDecoration(
                              color: Color(0xB3000000),
                              shape: BoxShape.circle,
                            ),
                            child: const Icon(Icons.open_in_new_rounded, size: 14, color: Colors.white),
                          ),
                      ],
                    ),
                    const Spacer(),
                    Text(
                      banner.title,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(
                        color: Colors.white,
                        fontSize: 16,
                        fontWeight: FontWeight.w700,
                        height: 1.15,
                      ),
                    ),
                    if (banner.subtitle.isNotEmpty) ...[
                      const SizedBox(height: 2),
                      Text(
                        banner.subtitle,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: const TextStyle(
                          color: Color(0xE6FFFFFF),
                          fontSize: 12.5,
                          fontWeight: FontWeight.w500,
                          height: 1.15,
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
    );
  }
}
