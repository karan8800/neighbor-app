import 'dart:async';

import 'package:flutter/material.dart';

import '../core/store.dart';
import '../features/account/account_sheet.dart';
import '../features/maps/nearby_sheet.dart';
import '../features/bike/bike_screen.dart';
import '../features/chats/chats_screen.dart';
import '../features/food/food_screen.dart';
import '../features/home/home_screen.dart';
import '../features/market/market_screen.dart';
import '../features/rent/rent_screen.dart';
import 'nav.dart';
import 'theme.dart';
import 'widgets.dart';

/// The main screen after login: top bar, the six sections and the bottom tab bar.
class Shell extends StatefulWidget {
  const Shell({super.key});
  @override
  State<Shell> createState() => _ShellState();
}

class _ShellState extends State<Shell> {
  StreamSubscription<Notice>? _sub;
  final nav = AppNav.instance;

  @override
  void initState() {
    super.initState();
    nav.addListener(_onNav);
    _sub = AppStore.instance.notices.listen((n) {
      if (!mounted) return;
      // go is a tab name, optionally with an inner tab: 'bike:seg', 'sell:buy'
      final go = n.go?.split(':');
      final tab = go?.first;
      final sub = go != null && go.length > 1 ? go[1] : null;
      final there = tab == nav.tab && (sub == null || nav.sub(tab!) == sub);
      showToast(
        context,
        n.text,
        actionLabel: tab != null && !there ? 'Open' : null,
        onAction: tab == null || !AppNav.tabs.contains(tab)
            ? null
            : () => nav.go(tab, sub: sub),
      );
    });
  }

  @override
  void dispose() {
    nav.removeListener(_onNav);
    unawaited(_sub?.cancel());
    super.dispose();
  }

  void _onNav() {
    if (mounted) setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final me = s.me;
    final unread = s.unreadCount;
    final pages = const [
      HomeScreen(),
      BikeScreen(),
      FoodScreen(),
      RentScreen(),
      MarketScreen(),
      ChatsScreen(),
    ];
    final kind = nav.tab == 'home' || nav.tab == 'chats' ? null : nav.tab;
    return PopScope(
      canPop: nav.tab == 'home',
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop) nav.go('home');
      },
      child: Scaffold(
        appBar: AppBar(
          titleSpacing: 16,
          title: Row(
            children: [
              Icon(
                Icons.radio_button_checked_rounded,
                color: kind == null ? c.accent : c.kind(kind),
                size: 26,
              ),
              const SizedBox(width: 6),
              // flexible: on a 360 dp phone the actions leave little room, so the name shrinks to fit (never cut)
              const Flexible(
                child: FittedBox(
                  fit: BoxFit.scaleDown,
                  alignment: Alignment.centerLeft,
                  child: Text(
                    'NeighborDoor',
                    maxLines: 1,
                    softWrap: false,
                    style: TextStyle(
                      fontWeight: FontWeight.w900,
                      letterSpacing: -.8,
                      fontSize: 24,
                    ),
                  ),
                ),
              ),
            ],
          ),
          actions: [
            ActionChip(
              avatar: Icon(Icons.place_outlined, size: 18, color: c.accent),
              label: ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 112),
                child: Text(
                  me.area.isEmpty ? 'Set your area' : me.area,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              onPressed: () => showNearbySheet(context),
            ),
            const SizedBox(width: 6),
            Padding(
              padding: const EdgeInsets.only(right: 12),
              child: Badge(
                isLabelVisible: s.feeDue > 0,
                smallSize: 10,
                backgroundColor: c.danger,
                child: InkWell(
                  customBorder: const CircleBorder(),
                  onTap: () => showAccountSheet(context),
                  child: Avatar(me.id, size: 36),
                ),
              ),
            ),
          ],
        ),
        body: Column(
          children: [
            if (!s.online)
              _Strip(
                color: c.warn,
                text:
                    "Connection lost. New requests and messages aren't arriving.",
                action: TextButton(
                  onPressed: s.refresh,
                  child: const Text('Retry'),
                ),
              )
            else if (me.paused && !me.isAdmin)
              _Strip(
                color: c.warn,
                text:
                    'Your account is paused. The admin has paused posting and messaging for your account. You can still browse.',
              ),
            Expanded(
              child: IndexedStack(index: nav.index, children: pages),
            ),
          ],
        ),
        bottomNavigationBar: NavigationBar(
          selectedIndex: nav.index,
          onDestinationSelected: (i) => nav.go(AppNav.tabs[i]),
          destinations: [
            const NavigationDestination(
              icon: Icon(Icons.home_outlined),
              selectedIcon: Icon(Icons.home_rounded),
              label: 'Home',
            ),
            NavigationDestination(
              icon: Icon(kindIcon('bike'), color: c.bike),
              label: 'Bike',
            ),
            NavigationDestination(
              icon: Icon(kindIcon('food'), color: c.food),
              label: 'Food',
            ),
            NavigationDestination(
              icon: Icon(kindIcon('rent'), color: c.rent),
              label: 'Rent',
            ),
            NavigationDestination(
              icon: Icon(kindIcon('sell'), color: c.sell),
              label: 'Market',
            ),
            NavigationDestination(
              icon: Badge(
                isLabelVisible: unread > 0,
                label: Text(unread > 9 ? '9+' : '$unread'),
                child: const Icon(Icons.chat_bubble_outline_rounded),
              ),
              selectedIcon: Badge(
                isLabelVisible: unread > 0,
                label: Text(unread > 9 ? '9+' : '$unread'),
                child: const Icon(Icons.chat_bubble_rounded),
              ),
              label: 'Chats',
            ),
          ],
        ),
      ),
    );
  }
}

class _Strip extends StatelessWidget {
  const _Strip({required this.color, required this.text, this.action});
  final Color color;
  final String text;
  final Widget? action;
  @override
  Widget build(BuildContext context) => Material(
    color: color.withValues(alpha: .12),
    child: Padding(
      padding: const EdgeInsets.fromLTRB(16, 8, 8, 8),
      child: Row(
        children: [
          Icon(Icons.info_outline_rounded, color: color, size: 20),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              text,
              style: const TextStyle(
                fontSize: 13.5,
                fontWeight: FontWeight.w600,
              ),
            ),
          ),
          ?action,
        ],
      ),
    ),
  );
}
