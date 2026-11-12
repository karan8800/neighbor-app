import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/geo.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../account/account_sheet.dart';
import '../account/help_sheet.dart';
import '../accounts/account_switcher.dart';
import '../accounts/accounts.dart';
import 'captain_api.dart';
import 'captain_jobs.dart';
import 'captain_models.dart';

/// Shown instead of the switch when the owner paused this captain (the same words as the website).
const captainPausedText =
    "Your captain account is paused. Message Support from Chats if you think that's wrong.";

/// How often an online captain's location is refreshed while the screen is open and the app is
/// in front. The server allows 12 a minute; one is plenty for matching jobs near a shop.
const captainPingEvery = Duration(seconds: 60);

/// The captain (delivery partner) side of the app: an Online/Offline switch, today's numbers and,
/// from PR 2, the delivery jobs. It replaces the whole customer app while this session is on the
/// captain side (like the Seller Hub does for a shop).
class CaptainScreen extends StatefulWidget {
  const CaptainScreen({super.key, this.client, this.accounts, this.store});
  final CaptainClient? client;
  final AccountsClient? accounts;

  /// Order events (a job moved) come from here; the app's store by default.
  final AppStore? store;
  @override
  State<CaptainScreen> createState() => _CaptainScreenState();
}

class _CaptainScreenState extends State<CaptainScreen> with WidgetsBindingObserver {
  CaptainClient get _client => widget.client ?? CaptainClient.instance;
  CaptainProfile? _p;
  bool _loading = true, _busy = false, _suspended = false;
  String _error = '';
  int _seq = 0, _refreshes = 0;
  Timer? _timer;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    unawaited(_load());
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _stopPings();
    super.dispose();
  }

  /// Location pings run only while the app is in front; a background phone keeps its battery.
  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) {
      if (_online && _timer == null) {
        unawaited(_ping());
        _startPings();
      }
    } else {
      _stopPings();
    }
  }

  bool get _online => _p?.online == true && !_suspended;

  void _startPings() {
    _timer ??= Timer.periodic(captainPingEvery, (_) => unawaited(_ping()));
  }

  void _stopPings() {
    _timer?.cancel();
    _timer = null;
  }

  void _syncPings() {
    if (_online) {
      _startPings();
    } else {
      _stopPings();
    }
  }

  Future<void> _load() async {
    final my = ++_seq;
    try {
      final p = await _client.me();
      if (!mounted || my != _seq) return;
      setState(() {
        _p = p;
        _loading = false;
        _error = '';
        _suspended = p.suspended;
      });
      _syncPings();
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() {
        _loading = false;
        // the server answers 409 suspended instead of a profile while the captain is paused
        _suspended = e.code == 'suspended';
        _error = _suspended ? '' : e.message;
      });
      _syncPings();
    }
  }

  /// PUT /me/captain/loc with where the phone is now. A miss is fine: the next minute tries again.
  Future<void> _ping() async {
    if (!mounted || !_online) return;
    try {
      final g = await _client.locate();
      await _client.ping(g.lat, g.lng);
    } on GpsException {
      // no fix this minute
    } on ApiException catch (e) {
      if (e.code == 'suspended' && mounted) {
        _stopPings();
        await _load();
      }
    }
  }

  /// The Online switch. Going online needs a location first; any problem leaves the switch off
  /// and shows the reason.
  Future<void> _toggle(bool on) async {
    if (_busy) return;
    setState(() => _busy = true);
    try {
      GpsFix? g;
      if (on) {
        try {
          g = await _client.locate();
        } on GpsException catch (e) {
          if (mounted) showToast(context, e.message);
          return;
        }
      }
      if (!mounted) return;
      final r = await _client.setOnline(on, lat: g?.lat, lng: g?.lng);
      if (!mounted) return;
      setState(() {
        // the online answer has no today's numbers: keep the ones we have
        _p = (_p ?? r).copyWith(online: r.online, status: r.status, strikes: r.strikes);
        _suspended = r.suspended;
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      if (!e.isAuthLost) showToast(context, e.message);
      if (e.code == 'suspended') setState(() => _suspended = true);
    } finally {
      if (mounted) setState(() => _busy = false);
      _syncPings();
    }
  }

  Future<void> _menu(String v) async {
    switch (v) {
      case 'switch':
        await showSwitchAccount(context, client: widget.accounts);
      case 'help':
        await showHelpSheet(context);
      case 'logout':
        await confirmLogout(context);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final p = _p;
    final name = p?.nick.isNotEmpty == true ? p!.nick : context.store.me.nick;
    final initial = name.isEmpty ? 'C' : name.characters.first.toUpperCase();
    return Scaffold(
      appBar: AppBar(
        automaticallyImplyLeading: false,
        titleSpacing: 12,
        title: Row(
          children: [
            CircleAvatar(
              radius: 18,
              backgroundColor: avatarColor(name.isEmpty ? 'captain' : name),
              child: Text(
                initial,
                style: const TextStyle(color: Colors.white, fontWeight: FontWeight.w800, fontSize: 15),
              ),
            ),
            gap8,
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(
                    p?.title ?? 'Captain',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: const TextStyle(fontWeight: FontWeight.w900, fontSize: 17),
                  ),
                  const SizedBox(height: 2),
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 1),
                    decoration: BoxDecoration(
                      color: c.bike.withValues(alpha: .15),
                      borderRadius: BorderRadius.circular(99),
                    ),
                    child: Text(
                      'Captain',
                      style: TextStyle(color: c.bike, fontSize: 11, fontWeight: FontWeight.w800),
                    ),
                  ),
                ],
              ),
            ),
          ],
        ),
        actions: [
          PopupMenuButton<String>(
            tooltip: 'Menu',
            onSelected: (v) => unawaited(_menu(v)),
            itemBuilder: (_) => const [
              PopupMenuItem(
                value: 'switch',
                child: ListTile(
                  contentPadding: EdgeInsets.zero,
                  leading: Icon(Icons.swap_horiz_rounded),
                  title: Text('Switch account'),
                ),
              ),
              PopupMenuItem(
                value: 'help',
                child: ListTile(
                  contentPadding: EdgeInsets.zero,
                  leading: Icon(Icons.help_outline_rounded),
                  title: Text('Help & contact'),
                ),
              ),
              PopupMenuItem(
                value: 'logout',
                child: ListTile(
                  contentPadding: EdgeInsets.zero,
                  leading: Icon(Icons.logout_rounded),
                  title: Text('Log out'),
                ),
              ),
            ],
          ),
        ],
      ),
      body: _body(),
      // one tab for now; PR 2 (delivery jobs) adds more
      bottomNavigationBar: BottomAppBar(
        height: 60,
        child: Row(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Icon(Icons.delivery_dining_rounded, color: c.accent),
            gap8,
            Text('Jobs', style: TextStyle(color: c.accent, fontWeight: FontWeight.w800)),
          ],
        ),
      ),
    );
  }

  Widget _body() {
    final c = context.c;
    final p = _p;
    if (_loading) return const Center(child: CircularProgressIndicator());
    if (p == null && !_suspended) {
      return ListView(
        padding: const EdgeInsets.all(16),
        children: [
          EmptyState(
            icon: Icons.wifi_off_rounded,
            title: _error.isEmpty ? "Can't load your captain account" : _error,
            actions: [
              OutlinedButton(
                onPressed: () {
                  setState(() => _loading = true);
                  unawaited(_load());
                },
                child: const Text('Try again'),
              ),
            ],
          ),
        ],
      );
    }
    final online = _online;
    return RefreshIndicator(
      onRefresh: () {
        setState(() => _refreshes++);
        return _load();
      },
      child: ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 24),
        children: [
          if (_suspended) ...[
            Banner2(
              color: c.danger,
              icon: Icons.pause_circle_outline_rounded,
              child: const Text(captainPausedText),
            ),
            gap12,
          ],
          Card(
            margin: EdgeInsets.zero,
            child: Padding(
              padding: const EdgeInsets.all(14),
              child: Row(
                children: [
                  Container(
                    width: 44,
                    height: 44,
                    decoration: BoxDecoration(
                      color: (online ? c.ok : c.muted).withValues(alpha: .13),
                      borderRadius: BorderRadius.circular(12),
                    ),
                    child: Icon(
                      online ? Icons.two_wheeler_rounded : Icons.two_wheeler_outlined,
                      color: online ? c.ok : c.muted,
                    ),
                  ),
                  gap12,
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          online ? 'Online' : 'Offline',
                          style: TextStyle(
                            fontWeight: FontWeight.w900,
                            fontSize: 17,
                            color: online ? c.ok : c.ink,
                          ),
                        ),
                        const SizedBox(height: 2),
                        Text(
                          online
                              ? "You're online · getting deliveries near you"
                              : "You're offline",
                          maxLines: 2,
                          style: TextStyle(color: c.muted, fontSize: 13),
                        ),
                      ],
                    ),
                  ),
                  Switch(
                    value: online,
                    onChanged: _suspended || _busy ? null : (v) => unawaited(_toggle(v)),
                  ),
                ],
              ),
            ),
          ),
          gap12,
          Row(
            children: [
              Expanded(
                child: _Stat(
                  label: "Today's drops",
                  value: '${p?.todayDrops ?? 0}',
                  icon: Icons.inventory_2_outlined,
                ),
              ),
              gap12,
              Expanded(
                child: _Stat(
                  label: "Today's earnings",
                  value: inr(p?.todayEarned ?? 0),
                  icon: Icons.currency_rupee_rounded,
                ),
              ),
            ],
          ),
          if (p != null && p.vehicle.isNotEmpty) ...[
            gap12,
            Wrap(
              spacing: 6,
              runSpacing: 6,
              children: [
                Pill(vehicleLabel(p.vehicle), icon: Icons.two_wheeler_outlined),
                if (p.area.isNotEmpty) Pill(p.area, icon: Icons.place_outlined),
              ],
            ),
          ],
          if (p != null && p.approved && !_suspended) ...[
            gap16,
            CaptainJobs(
              online: online,
              refresh: _refreshes,
              client: widget.client,
              store: widget.store,
              onDelivered: () => unawaited(_load()),
            ),
          ],
        ],
      ),
    );
  }
}

class _Stat extends StatelessWidget {
  const _Stat({required this.label, required this.value, required this.icon});
  final String label, value;
  final IconData icon;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(icon, size: 16, color: c.muted),
                const SizedBox(width: 4),
                Expanded(
                  child: Text(
                    label,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(color: c.muted, fontSize: 12.5),
                  ),
                ),
              ],
            ),
            const SizedBox(height: 4),
            Text(
              value,
              style: const TextStyle(
                fontWeight: FontWeight.w900,
                fontSize: 22,
                fontFeatures: [FontFeature.tabularFigures()],
              ),
            ),
          ],
        ),
      ),
    );
  }
}
