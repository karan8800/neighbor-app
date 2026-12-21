import 'package:flutter/material.dart';

import 'core/appearance.dart';
import 'core/store.dart';
import 'features/accounts/seller_hub.dart';
import 'features/auth/login_screen.dart';
import 'features/auth/profile_screen.dart';
import 'features/captain/captain_screen.dart';
import 'features/updates/app_update_host.dart';
import 'food/shell.dart';
import 'food/theme.dart';
import 'ui/nav.dart';
import 'ui/shell.dart';
import 'ui/theme.dart';
import 'ui/widgets.dart';

class NeighborApp extends StatelessWidget {
  const NeighborApp({super.key});

  @override
  Widget build(BuildContext context) {
    return AppScope(
      store: AppStore.instance,
      child: Builder(
        builder: (context) {
          // Food v1 (server switch "food"): customers get the food app and its look. Pushed screens take
          // the app theme, so the theme changes here and not inside the food screens.
          final food = foodCustomer(context.store);
          return ValueListenableBuilder<ThemeMode>(
            valueListenable: Appearance.instance.mode,
            builder: (context, mode, _) => MaterialApp(
              title: 'NeighborDoor',
              debugShowCheckedModeBanner: false,
              navigatorKey: navigatorKey,
              scaffoldMessengerKey: messengerKey,
              theme: food
                  ? foodTheme(Brightness.light)
                  : buildTheme(Brightness.light),
              darkTheme: food
                  ? foodTheme(Brightness.dark)
                  : buildTheme(Brightness.dark),
              themeMode: mode,
              builder: (context, child) =>
                  AppUpdateHost(child: child ?? const SizedBox.shrink()),
              home: const _Root(),
            ),
          );
        },
      ),
    );
  }
}

/// True when this person should see the food app: signed in as a customer while the server's food
/// switch is on. Shops and captains keep their own sides.
bool foodCustomer(AppStore s) =>
    s.phase == AppPhase.live &&
    s.config.food &&
    !s.me.isShop &&
    !s.me.isCaptain;

/// Picks the first screen: loading, login, the welcome profile step, or the app.
class _Root extends StatefulWidget {
  const _Root();
  @override
  State<_Root> createState() => _RootState();
}

class _RootState extends State<_Root> {
  AppPhase? _last;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    if (_last != null && _last != s.phase) {
      // logged out (or in) while other screens were open: go back to the root, on the Home tab
      final out = s.phase == AppPhase.loggedOut;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        navigatorKey.currentState?.popUntil((r) => r.isFirst);
        if (out) AppNav.instance.go('home');
      });
    }
    _last = s.phase;
    switch (s.phase) {
      case AppPhase.starting:
        return const _Splash();
      case AppPhase.loggedOut:
        return const LoginScreen();
      case AppPhase.live:
        if (s.loaded && !s.me.hasLocation) {
          return const ProfileScreen(first: true);
        }
        return const AppSides();
    }
  }
}

class _Splash extends StatelessWidget {
  const _Splash();
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Scaffold(
      body: Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(Icons.radio_button_checked_rounded, color: c.accent, size: 56),
            const SizedBox(height: 12),
            Text(
              'NeighborDoor',
              style: Theme.of(context).textTheme.headlineMedium?.copyWith(
                fontWeight: FontWeight.w900,
                letterSpacing: -1,
              ),
            ),
            const SizedBox(height: 24),
            const SizedBox(
              width: 28,
              height: 28,
              child: CircularProgressIndicator(strokeWidth: 3),
            ),
          ],
        ),
      ),
    );
  }
}

/// One login, three sides: the customer app (the six tabs), on the shop side only the Seller Hub,
/// and on the captain side only the Captain screen. Switching sides closes every page and sheet
/// of the side that was open.
class AppSides extends StatefulWidget {
  const AppSides({super.key, this.customer, this.shop, this.captain});

  /// Stand-ins for tests; the real app uses [Shell], [SellerHub] and [CaptainScreen].
  final Widget? customer, shop, captain;

  @override
  State<AppSides> createState() => _AppSidesState();
}

class _AppSidesState extends State<AppSides> {
  String? _side;

  @override
  Widget build(BuildContext context) {
    final me = context.store.me;
    final side = me.isShop
        ? 'shop'
        : me.isCaptain
        ? 'captain'
        : 'customer';
    if (_side != null && _side != side) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        navigatorKey.currentState?.popUntil((r) => r.isFirst);
      });
    }
    _side = side;
    return switch (side) {
      'shop' => KeyedSubtree(
        key: const ValueKey('side-shop'),
        child: widget.shop ?? const SellerHub(),
      ),
      'captain' => KeyedSubtree(
        key: const ValueKey('side-captain'),
        child: widget.captain ?? const CaptainScreen(),
      ),
      _ => KeyedSubtree(
        key: const ValueKey('side-customer'),
        child:
            widget.customer ??
            (context.store.config.food ? const FoodShell() : const Shell()),
      ),
    };
  }
}
