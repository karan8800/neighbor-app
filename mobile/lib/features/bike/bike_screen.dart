import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/nav.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'direct_ride.dart';
import 'rides_api.dart';
import 'seg_ride.dart';

/// The Bike tab: "Direct ride" (ask for one ride) and "Segmented ride" (join neighbors' trips).
/// The inner tab follows AppNav.instance.sub('bike'): 'direct' | 'seg'.
class BikeScreen extends StatefulWidget {
  const BikeScreen({super.key});
  @override
  State<BikeScreen> createState() => _BikeScreenState();
}

class _BikeScreenState extends State<BikeScreen> {
  final _nav = AppNav.instance;
  final _rides = Rides();
  StreamSubscription<void>? _ridesSub;
  Map<String, Post>? _lastPosts;
  bool _segShown = false;
  String? _auto;

  AppStore get _s => AppStore.instance;

  @override
  void initState() {
    super.initState();
    _nav.addListener(_onNav);
    _s.addListener(_onStore);
    _lastPosts = _s.posts;
    // a neighbor shared a trip going my way
    _ridesSub = _s.ridesChanged.listen((_) {
      if (_nav.tab == 'bike') _rides.load();
    });
    _segShown = _segVisible;
    if (_segShown) _rides.load();
  }

  @override
  void dispose() {
    _nav.removeListener(_onNav);
    _s.removeListener(_onStore);
    unawaited(_ridesSub?.cancel());
    _rides.dispose();
    super.dispose();
  }

  /// Which inner tab: the one picked, else Segmented ride when I'm part of one (the website's bikeHTML).
  /// The automatic choice is made when the Bike tab opens and then kept, so it doesn't jump while I'm on it.
  String _tab(AppStore s) {
    final picked = _nav.sub('bike');
    if (picked == 'direct' || picked == 'seg') return picked!;
    if (_nav.tab != 'bike' || !s.loaded) _auto = null;
    final me = s.me.id;
    return _auto ??= s.posts.values.any((p) =>
            p.seg != null && (p.status == 'open' || p.status == 'accepted') && (p.by == me || p.helper == me || p.invite == me))
        ? 'seg'
        : 'direct';
  }

  bool get _segVisible => _nav.tab == 'bike' && _tab(_s) == 'seg';

  void _checkSeg() {
    final v = _segVisible;
    if (v && !_segShown) _rides.load();
    _segShown = v;
  }

  void _onNav() {
    if (!mounted) return;
    setState(() {});
    _checkSeg();
  }

  void _onStore() {
    if (!mounted) return;
    if (!identical(_s.posts, _lastPosts)) {
      _lastPosts = _s.posts;
      // the feed changed while Segmented ride is open: my trips' matches may have changed too
      if (_segVisible) _rides.load();
    }
    _checkSeg();
  }

  Future<void> _refresh() async {
    if (_segVisible) _rides.load();
    await _s.refresh();
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final tab = _tab(s);
    final invites = segInvites(s).length;
    return RefreshIndicator(
      onRefresh: _refresh,
      child: SingleChildScrollView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.only(bottom: 32),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          const SectionHeader(kind: 'bike', title: 'Bike Friend', subtitle: 'Ride with a neighbor. Book one ride, or join rides neighbors are already taking.'),
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 0, 16, 16),
            child: SegmentedButton<String>(
              showSelectedIcon: false,
              style: ButtonStyle(
                backgroundColor: WidgetStateProperty.resolveWith((st) => st.contains(WidgetState.selected) ? c.bike.withValues(alpha: .16) : null),
              ),
              segments: [
                const ButtonSegment(value: 'direct', icon: Icon(Icons.bolt_rounded), label: Text('Direct ride')),
                ButtonSegment(
                  value: 'seg',
                  icon: const Icon(Icons.extension_rounded),
                  label: Row(mainAxisSize: MainAxisSize.min, children: [
                    const Flexible(child: Text('Segmented ride', overflow: TextOverflow.ellipsis)),
                    if (invites > 0) ...[const SizedBox(width: 6), Badge(label: Text('$invites'), backgroundColor: c.bike)],
                  ]),
                ),
              ],
              selected: {tab},
              onSelectionChanged: (v) {
                // don't keep typing into a field of the tab that's now hidden
                FocusScope.of(context).unfocus();
                _nav.setSub('bike', v.first);
              },
            ),
          ),
          // both tabs stay alive so a half-filled form survives switching (like the website's hidden panes)
          Offstage(offstage: tab != 'direct', child: TickerMode(enabled: tab == 'direct', child: const DirectRidePane())),
          Offstage(offstage: tab != 'seg', child: TickerMode(enabled: tab == 'seg', child: SegRidePane(rides: _rides))),
        ]),
      ),
    );
  }
}
