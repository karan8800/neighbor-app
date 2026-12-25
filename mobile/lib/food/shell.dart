import 'dart:async';

import 'package:flutter/material.dart';

import '../core/store.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'cart.dart';
import 'models.dart';
import 'reels/deep_links.dart';
import 'reels/reels_screen.dart';
import 'session.dart';
import 'screens/about_screen.dart';
import 'screens/cart_screen.dart';
import 'screens/deals_screen.dart';
import 'screens/home_screen.dart';
import 'screens/profile_screen.dart';
import 'screens/waiting_screen.dart';
import 'theme.dart';
import 'widgets.dart';

/// The customer's food app: Home · Reels · Deals · Waiting, with the cart and the running order always one tap away.
class FoodShell extends StatefulWidget {
  const FoodShell({super.key, this.session, this.cart, this.pages});
  final FoodSession? session;
  final FoodCart? cart;

  /// Stand-ins for the four tabs in tests.
  final List<Widget>? pages;

  @override
  State<FoodShell> createState() => _FoodShellState();
}

class _FoodShellState extends State<FoodShell> with WidgetsBindingObserver {
  late final FoodSession _session = widget.session ?? FoodSession.instance;
  late final FoodCart _cart = widget.cart ?? FoodCart.instance;
  StreamSubscription<Notice>? _notices;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    foodTab.value = FoodTab.home;
    _cart.restore();
    _session.start();
    _notices = AppStore.instance.notices.listen((n) {
      if (!mounted) return;
      final toOrder = n.go != null && foodTab.value != FoodTab.waiting;
      showToast(context, n.text, actionLabel: toOrder ? 'Open' : null, onAction: toOrder ? () => foodTab.value = FoodTab.waiting : null);
    });
    if (widget.pages == null) {
      FoodDeepLinks.start((link) {
        if (!mounted) return;
        unawaited(FoodDeepLinks.open(context, link, cart: _cart));
      });
    }
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed &&
        !_session.locating &&
        (_session.point == null || _session.usingFallback)) {
      unawaited(_session.locateCurrent());
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    FoodDeepLinks.stop();
    unawaited(_notices?.cancel());
    unawaited(clearReelCache());
    _session.stop();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return ValueListenableBuilder<FoodTab>(
      valueListenable: foodTab,
      builder: (context, tab, _) {
        return PopScope(
          canPop: tab == FoodTab.home,
          onPopInvokedWithResult: (didPop, _) {
            if (!didPop) foodTab.value = FoodTab.home;
          },
          child: Scaffold(
            body: IndexedStack(
              index: tab.index,
              children:
                  widget.pages ??
                  [
                    FoodHomeScreen(onProfile: () => openFoodProfile(context)),
                    FoodReelsScreen(onExplore: () => foodTab.value = FoodTab.home),
                    FoodDealsScreen(onExplore: () => foodTab.value = FoodTab.home),
                    const FoodWaitingScreen(),
                  ],
            ),
            bottomNavigationBar: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                if (tab != FoodTab.waiting) OrderStrip(session: _session),
                if (tab == FoodTab.home) CartBar(cart: _cart, onOpen: () => openCart(context)),
                ListenableBuilder(
                  listenable: _session,
                  builder: (context, _) => FoodTabBar(tab: tab, orderRunning: _session.active != null, onTap: (t) => foodTab.value = t),
                ),
              ],
            ),
          ),
        );
      },
    );
  }
}

/// The floating bottom bar of the design: a white rounded card with Home · Reels · Deals · Waiting.
class FoodTabBar extends StatelessWidget {
  const FoodTabBar({super.key, required this.tab, required this.onTap, this.orderRunning = false});
  final FoodTab tab;
  final ValueChanged<FoodTab> onTap;
  final bool orderRunning;

  static const _items = [
    (FoodTab.home, 'Home', Icons.home_outlined, Icons.home_rounded),
    (FoodTab.reels, 'Reels', Icons.play_circle_outline_rounded, Icons.play_circle_rounded),
    (FoodTab.deals, 'Deals', Icons.local_offer_outlined, Icons.local_offer_rounded),
    (FoodTab.waiting, 'Waiting', Icons.watch_later_outlined, Icons.watch_later_rounded),
  ];

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return SafeArea(
      top: false,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x2),
        child: Material(
          color: c.surface,
          borderRadius: BorderRadius.circular(Rd.l),
          clipBehavior: Clip.antiAlias,
          child: Row(
            children: [
              for (final (t, label, icon, selectedIcon) in _items)
                Expanded(
                  child: Semantics(
                    selected: t == tab,
                    button: true,
                    child: InkWell(
                      onTap: () => onTap(t),
                      child: Padding(
                        padding: const EdgeInsets.symmetric(vertical: Sp.x2),
                        child: Column(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Badge(
                              isLabelVisible: t == FoodTab.waiting && orderRunning,
                              child: Icon(t == tab ? selectedIcon : icon, color: t == tab ? c.accent : c.ink, size: 26),
                            ),
                            const SizedBox(height: 2),
                            Text(
                              label,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: TextStyle(fontSize: 12, fontWeight: t == tab ? FontWeight.w700 : FontWeight.w500, color: t == tab ? c.accent : c.muted),
                            ),
                          ],
                        ),
                      ),
                    ),
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

/// "Cooking · Arriving by 7:45 pm · Track" above the tab bar while an order is running.
class OrderStrip extends StatelessWidget {
  const OrderStrip({super.key, required this.session});
  final FoodSession session;

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: session,
      builder: (context, _) {
        final o = session.active;
        if (o == null) return const SizedBox.shrink();
        final f = context.fc;
        final FoodStep step = foodStep(o);
        final by = o.promisedAt == null || o.awaitingPayment ? '' : ' · by ${foodClock(context, o.promisedAt!)}';
        return Padding(
          padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x2),
          child: Material(
            color: f.tint,
            borderRadius: BorderRadius.circular(Rd.l),
            child: InkWell(
              borderRadius: BorderRadius.circular(Rd.l),
              onTap: () => foodTab.value = FoodTab.waiting,
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: Sp.x4, vertical: Sp.x3),
                child: Row(
                  children: [
                    Icon(Icons.schedule_rounded, color: f.onTint, size: 20),
                    const SizedBox(width: Sp.x2),
                    Expanded(
                      child: Text(
                        '${step.title}$by',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(color: f.onTint, fontWeight: FontWeight.w700),
                      ),
                    ),
                    Text(o.awaitingPayment ? 'Pay' : o.awaitingChoice ? 'Choose' : 'Track', style: TextStyle(color: f.onTint, fontWeight: FontWeight.w700)),
                    Icon(Icons.chevron_right_rounded, color: f.onTint),
                  ],
                ),
              ),
            ),
          ),
        );
      },
    );
  }
}
