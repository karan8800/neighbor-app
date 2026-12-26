import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../api.dart';
import '../cart.dart';
import '../models.dart';
import '../screens/cart_screen.dart';
import '../screens/restaurant_screen.dart';
import '../session.dart';
import '../theme.dart';
import '../widgets.dart';
import 'food_share.dart';
import 'make_reel_screen.dart';

/// Full-screen vertical swipe feed for live food reels (verified customer orders and kitchen promos).
class FoodReelsScreen extends StatefulWidget {
  const FoodReelsScreen({super.key, required this.onExplore, this.api, this.cart, this.enableNativeVideo = true});
  final VoidCallback onExplore;
  final FoodApi? api;
  final FoodCart? cart;

  /// Disabled only in widget tests where Android PlatformViews are unavailable.
  final bool enableNativeVideo;

  @override
  State<FoodReelsScreen> createState() => _FoodReelsScreenState();
}

class _FoodReelsScreenState extends State<FoodReelsScreen> with WidgetsBindingObserver, RouteAware {
  late final FoodApi _api = widget.api ?? FoodApi.instance;
  late final FoodCart _cart = widget.cart ?? FoodCart.instance;
  final _pages = PageController();
  final List<FoodReel> _items = [];
  String _next = '';
  bool _enabled = true;
  bool _loading = false;
  bool _first = true;
  bool _muted = false;
  bool _appActive = true;
  bool _covered = false;
  PageRoute<dynamic>? _route;
  int _index = 0;
  String? _error;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    foodTab.addListener(_onTabChanged);
    unawaited(_load(reset: true));
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final route = ModalRoute.of(context);
    if (route is PageRoute<dynamic> && route != _route) {
      if (_route != null) appRouteObserver.unsubscribe(this);
      _route = route;
      _covered = !route.isCurrent;
      appRouteObserver.subscribe(this, route);
    }
  }

  @override
  void didPushNext() {
    if (!_covered && mounted) setState(() => _covered = true);
  }

  @override
  void didPopNext() {
    if (_covered && mounted) setState(() => _covered = false);
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    final active = state == AppLifecycleState.resumed;
    if (active != _appActive && mounted) setState(() => _appActive = active);
  }

  void _onTabChanged() {
    if (!mounted) return;
    if (foodTab.value == FoodTab.reels && _items.isEmpty && !_loading) {
      unawaited(_load(reset: true));
    }
    setState(() {});
  }

  @override
  void dispose() {
    if (_route != null) appRouteObserver.unsubscribe(this);
    foodTab.removeListener(_onTabChanged);
    WidgetsBinding.instance.removeObserver(this);
    _pages.dispose();
    super.dispose();
  }

  Future<void> _load({bool reset = false}) async {
    if (_loading) return;
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final page = await _api.reels(after: reset ? '' : _next);
      if (!mounted) return;
      setState(() {
        _enabled = page.enabled;
        if (reset) {
          _items.clear();
          _index = 0;
        }
        _items.addAll(page.items);
        _next = page.next;
      });
      if (reset && _pages.hasClients) _pages.jumpToPage(0);
      if (widget.enableNativeVideo) {
        // Warm the first 2 reels (on open) or upcoming 3 around the current position (first 1.5 MB each).
        if (reset) {
          _ReelVideoHub.prefetchRange(_items, 0, 2);
        } else {
          _ReelVideoHub.prefetchRange(_items, _index + 1, 3);
        }
      }
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    } finally {
      if (mounted) {
        setState(() {
          _loading = false;
          _first = false;
        });
      }
    }
  }

  Future<void> _orderDish(FoodReel reel) async {
    final dish = reel.item;
    if (dish == null || !dish.orderable) return;
    if (_cart.needsReplace(dish)) {
      if (!await confirmReplaceCart(context, _cart, dish)) return;
      _cart.replaceWith(dish);
    } else if (!_cart.add(dish)) {
      if (mounted) showToast(context, 'Your cart is full. Remove a dish to add another.');
      return;
    }
    // Only verified customer reels earn creator commission; kitchen promos carry ₹0 creator share.
    if (!reel.isKitchenPromo && reel.verifiedOrder) {
      _cart.setAttribution(reelId: reel.id);
    } else {
      _cart.setAttribution();
    }
    if (mounted) openCart(context);
  }

  Widget _topChrome(BuildContext context, {bool onVideo = false}) {
    final fg = onVideo ? Colors.white : context.c.ink;
    return SafeArea(
      bottom: false,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x2, Sp.x2, Sp.x2),
        child: Row(
          children: [
            Text(
              'Reels',
              style: context.tt.headlineMedium?.copyWith(color: fg),
            ),
            const Spacer(),
            if (onVideo)
              IconButton(
                tooltip: _muted ? 'Unmute' : 'Mute',
                onPressed: () => setState(() => _muted = !_muted),
                icon: Icon(_muted ? Icons.volume_off_rounded : Icons.volume_up_rounded, color: fg),
              ),
            IconButton(
              tooltip: 'My reels',
              onPressed: () => openMyReels(context, api: _api),
              icon: Icon(Icons.video_library_outlined, color: fg),
            ),
            IconButton(
              tooltip: 'Refresh reels',
              onPressed: _loading ? null : () => _load(reset: true),
              icon: Icon(Icons.refresh_rounded, color: fg),
            ),
          ],
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    if (_first) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          _topChrome(context),
          const Expanded(child: LoadState()),
        ],
      );
    }
    if (!_enabled || _items.isEmpty) {
      final hasErr = _error != null;
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          _topChrome(context),
          Expanded(
            child: Center(
              child: hasErr
                  ? LoadState(error: _error, onRetry: () => _load(reset: true))
                  : FoodEmpty(
                      icon: Icons.play_circle_outline_rounded,
                      title: _enabled ? 'No food reels yet' : 'Food stories are coming soon',
                      body: _enabled
                          ? 'Kitchen promos and verified delivered-order reviews will appear here.'
                          : 'Real videos from kitchens and neighbors, and you can order the dish right from the video.',
                      action: 'Explore food',
                      onAction: widget.onExplore,
                    ),
            ),
          ),
        ],
      );
    }

    final onReelsTab = foodTab.value == FoodTab.reels && _appActive && !_covered;
    return ColoredBox(
      color: Colors.black,
      child: Stack(
        children: [
          PageView.builder(
            controller: _pages,
            scrollDirection: Axis.vertical,
            allowImplicitScrolling: true,
            itemCount: _items.length,
            onPageChanged: (i) {
              setState(() => _index = i);
              if (widget.enableNativeVideo) {
                _ReelVideoHub.prefetchRange(_items, i + 1, 3);
              }
              if (i >= _items.length - 2 && _next.isNotEmpty && !_loading) {
                unawaited(_load());
              }
            },
            itemBuilder: (context, i) {
              final reel = _items[i];
              return _ReelPage(
                reel: reel,
                playing: onReelsTab && i == _index,
                muted: _muted,
                enableNativeVideo: widget.enableNativeVideo,
                api: _api,
                onOrderDish: () => _orderDish(reel),
              );
            },
          ),
          Positioned(top: 0, left: 0, right: 0, child: _topChrome(context, onVideo: true)),
        ],
      ),
    );
  }
}

class _ReelPage extends StatefulWidget {
  const _ReelPage({
    required this.reel,
    required this.playing,
    required this.muted,
    required this.enableNativeVideo,
    required this.api,
    required this.onOrderDish,
  });

  final FoodReel reel;
  final bool playing;
  final bool muted;
  final bool enableNativeVideo;
  final FoodApi api;
  final Future<void> Function() onOrderDish;

  @override
  State<_ReelPage> createState() => _ReelPageState();
}

/// Clears temporary reel cache stored for the current app session (safe on non-Android/tests).
Future<void> clearReelCache() => _ReelVideoHub.clearCache();

class _ReelVideoHub {
  _ReelVideoHub._();

  static const MethodChannel channel = MethodChannel('neighbor/reel_video');
  static final Map<int, void Function(MethodCall call)> _listeners = {};
  static bool _installed = false;

  static bool get _isAndroid => defaultTargetPlatform == TargetPlatform.android && !kIsWeb;

  static void ensureInstalled() {
    if (_installed) return;
    _installed = true;
    channel.setMethodCallHandler((call) async {
      final args = call.arguments;
      final id = args is Map ? args['id'] : null;
      if (id is int) {
        _listeners[id]?.call(call);
      }
    });
  }

  static void attach(int id, void Function(MethodCall call) fn) {
    ensureInstalled();
    _listeners[id] = fn;
  }

  static void detach(int id) {
    _listeners.remove(id);
  }

  static void prefetchRange(List<FoodReel> items, int start, int count) {
    if (!_isAndroid || items.isEmpty || count <= 0) return;
    final end = (start + count).clamp(0, items.length);
    for (var i = start.clamp(0, items.length); i < end; i++) {
      final r = items[i];
      if (r.videoUrl.isEmpty) continue;
      unawaited(
        channel
            .invokeMethod<bool>('prefetch', {
              'url': r.videoUrl,
              'cacheKey': 'reel_${r.id}',
              'bytes': 1500000,
            })
            .catchError((_) => false),
      );
    }
  }

  static Future<void> clearCache() async {
    if (!_isAndroid) return;
    try {
      await channel.invokeMethod<bool>('clearCache');
    } on MissingPluginException {
      // Tests or older APK without the native reel cache bridge.
    } on PlatformException {
      // Best-effort temp cleanup.
    }
  }
}

class _ReelPageState extends State<_ReelPage> {
  static const _loadTimeout = Duration(seconds: 15);

  int? _textureId;
  double _videoW = 9;
  double _videoH = 16;
  bool _ready = false;
  bool _firstFrame = false;
  bool _buffering = true;
  bool _pausedByTap = false;
  String? _error;
  Timer? _watchdog;
  int _epoch = 0;

  bool get _shouldPlay => widget.playing && !_pausedByTap;
  bool get _useNative => widget.enableNativeVideo && defaultTargetPlatform == TargetPlatform.android && !kIsWeb && widget.reel.videoUrl.isNotEmpty;

  @override
  void initState() {
    super.initState();
    if (_useNative) unawaited(_initPlayer(fromInit: true));
  }

  @override
  void didUpdateWidget(covariant _ReelPage oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.playing != widget.playing && !widget.playing) _pausedByTap = false;
    if (oldWidget.reel.videoUrl != widget.reel.videoUrl || oldWidget.enableNativeVideo != widget.enableNativeVideo) {
      unawaited(_disposePlayer());
      if (_useNative) unawaited(_initPlayer());
      return;
    }
    if (oldWidget.playing != widget.playing || oldWidget.muted != widget.muted) _syncNative();
  }

  @override
  void dispose() {
    _epoch++;
    _watchdog?.cancel();
    final id = _textureId;
    _textureId = null;
    if (id != null) {
      _ReelVideoHub.detach(id);
      unawaited(_ReelVideoHub.channel.invokeMethod<bool>('dispose', {'id': id}).catchError((_) => false));
    }
    super.dispose();
  }

  void _startWatchdog(int epoch) {
    _watchdog?.cancel();
    _watchdog = Timer(_loadTimeout, () {
      if (!mounted || epoch != _epoch || _ready || _error != null) return;
      setState(() {
        _buffering = false;
        _error = 'Video took too long to load. Tap Retry.';
      });
    });
  }

  Future<void> _initPlayer({bool fromInit = false}) async {
    final epoch = ++_epoch;
    _ReelVideoHub.ensureInstalled();
    if (!fromInit) {
      setState(() {
        _ready = false;
        _firstFrame = false;
        _buffering = true;
        _error = null;
      });
    }
    _startWatchdog(epoch);
    try {
      final res = await _ReelVideoHub.channel.invokeMapMethod<Object?, Object?>('create', {
        'url': widget.reel.videoUrl,
        'cacheKey': 'reel_${widget.reel.id}',
        'playing': _shouldPlay,
        'muted': widget.muted,
      });
      final rawId = res?['id'];
      final id = rawId is int ? rawId : (rawId is num ? rawId.toInt() : null);
      if (!mounted || epoch != _epoch) {
        if (id != null) {
          unawaited(_ReelVideoHub.channel.invokeMethod<bool>('dispose', {'id': id}).catchError((_) => false));
        }
        return;
      }
      if (id == null) {
        _watchdog?.cancel();
        setState(() {
          _buffering = false;
          _error = 'Could not start video player.';
        });
        return;
      }
      _ReelVideoHub.attach(id, (call) => _onPlayerEvent(epoch, call));
      setState(() => _textureId = id);
      _syncNative();
    } on PlatformException catch (e) {
      if (!mounted || epoch != _epoch) return;
      _watchdog?.cancel();
      setState(() {
        _buffering = false;
        _error = e.message ?? 'Could not play this video.';
      });
    } on MissingPluginException {
      if (!mounted || epoch != _epoch) return;
      _watchdog?.cancel();
      setState(() {
        _buffering = false;
        _error = 'Update the app to play reels.';
      });
    }
  }

  void _onPlayerEvent(int epoch, MethodCall call) {
    if (!mounted || epoch != _epoch) return;
    final args = call.arguments;
    final m = args is Map ? args : const <Object?, Object?>{};
    switch (call.method) {
      case 'ready':
        _watchdog?.cancel();
        final w = m['width'];
        final h = m['height'];
        final ff = m['firstFrame'] == true;
        setState(() {
          if (w is num && w > 0) _videoW = w.toDouble();
          if (h is num && h > 0) _videoH = h.toDouble();
          _ready = true;
          if (ff) _firstFrame = true;
          _buffering = false;
          _error = null;
        });
        _syncNative();
      case 'size':
        final w = m['width'];
        final h = m['height'];
        if (w is num && w > 0 && h is num && h > 0) {
          setState(() {
            _videoW = w.toDouble();
            _videoH = h.toDouble();
          });
        }
      case 'buffering':
        final b = m['buffering'] == true;
        if (!b) _watchdog?.cancel();
        setState(() => _buffering = b);
      case 'error':
        _watchdog?.cancel();
        final msg = m['message'] is String ? m['message'] as String : 'Could not play this video.';
        setState(() {
          _ready = false;
          _buffering = false;
          _error = msg;
        });
    }
  }

  Future<void> _disposePlayer() async {
    _watchdog?.cancel();
    final id = _textureId;
    _textureId = null;
    if (id != null) {
      _ReelVideoHub.detach(id);
      await _ReelVideoHub.channel.invokeMethod<bool>('dispose', {'id': id}).catchError((_) => false);
    }
  }

  void _syncNative() {
    final id = _textureId;
    if (id == null) return;
    unawaited(_ReelVideoHub.channel.invokeMethod<bool>('setPlaying', {'id': id, 'playing': _shouldPlay}).catchError((_) => false));
    unawaited(_ReelVideoHub.channel.invokeMethod<bool>('setMuted', {'id': id, 'muted': widget.muted}).catchError((_) => false));
  }

  void _retry() {
    unawaited(_disposePlayer().then((_) {
      if (mounted && _useNative) unawaited(_initPlayer());
    }));
  }

  void _togglePlay() {
    if (!_ready) return;
    setState(() => _pausedByTap = !_pausedByTap);
    _syncNative();
  }

  @override
  Widget build(BuildContext context) {
    final reel = widget.reel;
    final dish = reel.item;
    final hasVideo = reel.videoUrl.isNotEmpty;
    final badgeBg = reel.verifiedOrder ? context.c.ok : const Color(0xFF0A7387);
    final badgeLabel = reel.verifiedOrder ? 'Verified order' : 'Kitchen promo';
    final texId = _textureId;

    return Stack(
      fit: StackFit.expand,
      children: [
        if (_useNative && texId != null)
          ColoredBox(
            color: Colors.black,
            child: ClipRect(
              child: FittedBox(
                fit: BoxFit.cover,
                child: SizedBox(
                  width: _videoW,
                  height: _videoH,
                  child: Texture(textureId: texId),
                ),
              ),
            ),
          )
        else
          Container(
            color: const Color(0xFF141B18),
            alignment: Alignment.center,
            child: _useNative
                ? const SizedBox.shrink()
                : const Icon(Icons.play_circle_outline_rounded, color: Colors.white54, size: 72),
          ),
        // Show the dish photo instantaneously until frame 1 of the video renders (no black flash).
        if (!_firstFrame && dish != null && dish.photo.isNotEmpty)
          Positioned.fill(
            child: IgnorePointer(
              child: DishImage(dish.photo, radius: 0),
            ),
          ),
        // Tap anywhere on the video canvas to pause/resume.
        Positioned.fill(
          child: GestureDetector(
            behavior: HitTestBehavior.translucent,
            onTap: hasVideo ? _togglePlay : null,
            child: Center(
              child: _error != null
                  ? Container(
                      margin: const EdgeInsets.symmetric(horizontal: Sp.side),
                      padding: const EdgeInsets.all(Sp.x4),
                      decoration: BoxDecoration(color: Colors.black.withValues(alpha: 0.78), borderRadius: BorderRadius.circular(Rd.l)),
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Text(_error!, textAlign: TextAlign.center, style: const TextStyle(color: Colors.white, fontWeight: FontWeight.w600)),
                          const SizedBox(height: Sp.x2),
                          FilledButton(onPressed: _retry, child: const Text('Retry')),
                        ],
                      ),
                    )
                  : _pausedByTap
                  ? Container(
                      padding: const EdgeInsets.all(Sp.x3),
                      decoration: BoxDecoration(color: Colors.black.withValues(alpha: 0.45), shape: BoxShape.circle),
                      child: const Icon(Icons.play_arrow_rounded, color: Colors.white, size: 48),
                    )
                  : (_useNative && _buffering)
                  ? const CircularProgressIndicator(color: Colors.white)
                  : const SizedBox.shrink(),
            ),
          ),
        ),
        // Bottom gradient scrim keeps overlays readable on bright food clips.
        Positioned(
          left: 0,
          right: 0,
          bottom: 0,
          child: IgnorePointer(
            child: Container(
              height: 260,
              decoration: BoxDecoration(
                gradient: LinearGradient(
                  begin: Alignment.bottomCenter,
                  end: Alignment.topCenter,
                  colors: [Colors.black.withValues(alpha: 0.86), Colors.transparent],
                ),
              ),
            ),
          ),
        ),
        Positioned(
          left: Sp.side,
          right: Sp.side,
          bottom: Sp.x4,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              Row(
                children: [
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
                    decoration: BoxDecoration(color: badgeBg, borderRadius: BorderRadius.circular(Rd.pill)),
                    child: Text(badgeLabel, style: const TextStyle(color: Colors.white, fontWeight: FontWeight.w700, fontSize: 12)),
                  ),
                  const SizedBox(width: Sp.x2),
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                    decoration: BoxDecoration(color: Colors.black.withValues(alpha: 0.5), borderRadius: BorderRadius.circular(Rd.pill)),
                    child: Text(reel.durationLabel, style: const TextStyle(color: Colors.white, fontWeight: FontWeight.w600, fontSize: 12)),
                  ),
                ],
              ),
              const SizedBox(height: Sp.x2),
              Row(
                children: [
                  Expanded(
                    child: GestureDetector(
                      onTap: reel.restaurantId.isEmpty ? null : () => openRestaurant(context, reel.restaurantId),
                      child: Text(
                        [if (reel.authorNick.isNotEmpty) reel.authorNick, if (reel.restaurantName.isNotEmpty) reel.restaurantName].join(' · '),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: const TextStyle(color: Colors.white, fontWeight: FontWeight.w700, fontSize: 15),
                      ),
                    ),
                  ),
                ],
              ),
              if (reel.caption.isNotEmpty) ...[
                const SizedBox(height: 4),
                Text(
                  reel.caption,
                  maxLines: 3,
                  overflow: TextOverflow.ellipsis,
                  style: const TextStyle(color: Colors.white, fontSize: 14, height: 1.3),
                ),
              ],
              const SizedBox(height: Sp.x3),
              if (dish != null)
                Material(
                  color: context.c.surface,
                  borderRadius: BorderRadius.circular(Rd.l),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: Sp.x3, vertical: Sp.x2),
                    child: Row(
                      children: [
                        DishImage(dish.photo, width: 46, height: 46, radius: Rd.s),
                        const SizedBox(width: Sp.x3),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Row(
                                children: [
                                  VegMark(dish.isVeg, size: 13),
                                  const SizedBox(width: 5),
                                  Expanded(
                                    child: Text(
                                      dish.name,
                                      maxLines: 1,
                                      overflow: TextOverflow.ellipsis,
                                      style: context.tt.titleSmall,
                                    ),
                                  ),
                                ],
                              ),
                              Text(rupees(dish.pricePaise), style: context.tt.bodySmall?.copyWith(fontWeight: FontWeight.w700)),
                            ],
                          ),
                        ),
                        IconButton(
                          tooltip: 'Share dish',
                          visualDensity: VisualDensity.compact,
                          constraints: const BoxConstraints(minWidth: 36, minHeight: 36),
                          padding: EdgeInsets.zero,
                          onPressed: () => unawaited(FoodShare.shareDish(context, dish, api: widget.api)),
                          icon: const Icon(Icons.share_outlined, size: 20),
                        ),
                        const SizedBox(width: 4),
                        FilledButton(
                          onPressed: dish.orderable ? () => unawaited(widget.onOrderDish()) : null,
                          style: FilledButton.styleFrom(
                            padding: const EdgeInsets.symmetric(horizontal: Sp.x4, vertical: 8),
                            minimumSize: const Size(0, 36),
                          ),
                          child: Text(dish.orderable ? 'Order' : 'Unavailable'),
                        ),
                      ],
                    ),
                  ),
                )
              else if (reel.restaurantId.isNotEmpty)
                Row(
                  children: [
                    Expanded(
                      child: FilledButton.icon(
                        onPressed: () => openRestaurant(context, reel.restaurantId),
                        icon: const Icon(Icons.storefront_rounded, size: 18),
                        label: const Text('View restaurant'),
                      ),
                    ),
                    const SizedBox(width: Sp.x2),
                    IconButton.filledTonal(
                      tooltip: 'Share restaurant',
                      onPressed: () => unawaited(
                        FoodShare.shareRestaurant(context, id: reel.restaurantId, name: reel.restaurantName, api: widget.api),
                      ),
                      icon: const Icon(Icons.share_outlined),
                    ),
                  ],
                ),
            ],
          ),
        ),
      ],
    );
  }
}
