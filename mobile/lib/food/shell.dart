import 'dart:async';

import 'package:flutter/material.dart';

import '../core/store.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'cart.dart';
import 'models.dart';
import 'session.dart';
import 'screens/cart_screen.dart';
import 'screens/home_screen.dart';
import 'screens/profile_screen.dart';
import 'screens/waiting_screen.dart';
import 'theme.dart';
import 'widgets.dart';

/// The customer's food app: Home · Waiting · Profile, with the cart and the running order always one tap away.
class FoodShell extends StatefulWidget {
  const FoodShell({super.key, this.session, this.cart, this.pages});
  final FoodSession? session;
  final FoodCart? cart;

  /// Stand-ins for the three tabs in tests.
  final List<Widget>? pages;

  @override
  State<FoodShell> createState() => _FoodShellState();
}

class _FoodShellState extends State<FoodShell> {
  late final FoodSession _session = widget.session ?? FoodSession.instance;
  late final FoodCart _cart = widget.cart ?? FoodCart.instance;
  StreamSubscription<Notice>? _notices;

  @override
  void initState() {
    super.initState();
    foodTab.value = FoodTab.home;
    _cart.restore();
    _session.start();
    _notices = AppStore.instance.notices.listen((n) {
      if (!mounted) return;
      final toOrder = n.go != null && foodTab.value != FoodTab.waiting;
      showToast(context, n.text, actionLabel: toOrder ? 'Open' : null, onAction: toOrder ? () => foodTab.value = FoodTab.waiting : null);
    });
  }

  @override
  void dispose() {
    unawaited(_notices?.cancel());
    _session.stop();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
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
                    FoodHomeScreen(onProfile: () => foodTab.value = FoodTab.profile),
                    const FoodWaitingScreen(),
                    const FoodProfileScreen(),
                  ],
            ),
            bottomNavigationBar: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                if (tab != FoodTab.waiting) OrderStrip(session: _session),
                if (tab == FoodTab.home) CartBar(cart: _cart, onOpen: () => openCart(context)),
                NavigationBar(
                  selectedIndex: tab.index,
                  backgroundColor: c.surface,
                  onDestinationSelected: (i) => foodTab.value = FoodTab.values[i],
                  destinations: [
                    const NavigationDestination(icon: Icon(Icons.home_outlined), selectedIcon: Icon(Icons.home_rounded), label: 'Home'),
                    NavigationDestination(
                      icon: ListenableBuilder(
                        listenable: _session,
                        builder: (context, _) => Badge(isLabelVisible: _session.active != null, child: const Icon(Icons.schedule_rounded)),
                      ),
                      label: 'Waiting',
                    ),
                    const NavigationDestination(icon: Icon(Icons.person_outline_rounded), selectedIcon: Icon(Icons.person_rounded), label: 'Profile'),
                  ],
                ),
              ],
            ),
          ),
        );
      },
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
