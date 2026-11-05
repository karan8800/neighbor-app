import 'package:flutter/material.dart';

import 'core/store.dart';
import 'features/accounts/seller_hub.dart';
import 'features/auth/login_screen.dart';
import 'features/auth/profile_screen.dart';
import 'features/updates/app_update_host.dart';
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
      child: MaterialApp(
        title: 'NeighborDoor',
        debugShowCheckedModeBanner: false,
        navigatorKey: navigatorKey,
        scaffoldMessengerKey: messengerKey,
        theme: buildTheme(Brightness.light),
        darkTheme: buildTheme(Brightness.dark),
        themeMode: ThemeMode.system,
        builder: (context, child) =>
            AppUpdateHost(child: child ?? const SizedBox.shrink()),
        home: const _Root(),
      ),
    );
  }
}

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

/// One login, two halves: the customer app (the six tabs) or, on the shop side, only the Seller
/// Hub. Switching sides closes every page and sheet of the side that was open.
class AppSides extends StatefulWidget {
  const AppSides({super.key, this.customer, this.shop});

  /// Stand-ins for tests; the real app uses [Shell] and [SellerHub].
  final Widget? customer, shop;

  @override
  State<AppSides> createState() => _AppSidesState();
}

class _AppSidesState extends State<AppSides> {
  bool? _shop;

  @override
  Widget build(BuildContext context) {
    final shop = context.store.me.isShop;
    if (_shop != null && _shop != shop) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        navigatorKey.currentState?.popUntil((r) => r.isFirst);
      });
    }
    _shop = shop;
    return shop
        ? KeyedSubtree(
            key: const ValueKey('side-shop'),
            child: widget.shop ?? const SellerHub(),
          )
        : KeyedSubtree(
            key: const ValueKey('side-customer'),
            child: widget.customer ?? const Shell(),
          );
  }
}
