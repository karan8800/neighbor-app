import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'core/api.dart';
import 'core/appearance.dart';
import 'core/store.dart';
import 'features/account/account_sheet.dart' show confirmLogout;
import 'features/auth/login_screen.dart';
import 'features/updates/app_update_host.dart';
import 'food/rider/rider_screen.dart';
import 'food/theme.dart';
import 'ui/brand.dart';
import 'ui/widgets.dart';

/// Standalone root widget for the NeighborDoor Rider APK (`com.aitainment.neighbor.rider`).
/// Shares login, API, theme and rider modules with the main repo while keeping the customer app
/// completely free of rider-only flows and background-location permissions.
class RiderApp extends StatelessWidget {
  const RiderApp({super.key, this.store, this.home});
  final AppStore? store;

  /// Optional test stand-in for the authenticated Rider screen.
  final Widget? home;

  @override
  Widget build(BuildContext context) {
    final s = store ?? AppStore.instance;
    return AppScope(
      store: s,
      child: ValueListenableBuilder<ThemeMode>(
        valueListenable: Appearance.instance.mode,
        builder: (context, mode, _) => MaterialApp(
          title: 'NeighborDoor Rider',
          debugShowCheckedModeBanner: false,
          navigatorKey: navigatorKey,
          scaffoldMessengerKey: messengerKey,
          theme: foodTheme(Brightness.light),
          darkTheme: foodTheme(Brightness.dark),
          themeMode: mode,
          builder: (context, child) => AppUpdateHost(
            metadataPath: '/v1/app-update/rider',
            packageName: 'com.aitainment.neighbor.rider',
            child: child ?? const SizedBox.shrink(),
          ),
          home: _RiderRoot(home: home),
        ),
      ),
    );
  }
}

class _RiderRoot extends StatefulWidget {
  const _RiderRoot({this.home});
  final Widget? home;

  @override
  State<_RiderRoot> createState() => _RiderRootState();
}

class _RiderRootState extends State<_RiderRoot> {
  Timer? _retry;
  AppPhase? _last;

  @override
  void dispose() {
    _retry?.cancel();
    super.dispose();
  }

  void _syncRetry(AppStore s, bool needRetry) {
    if (needRetry) {
      _retry ??= Timer.periodic(const Duration(seconds: 8), (_) {
        if (mounted && !s.loaded && Api.instance.token != null) unawaited(s.refresh(fromRetry: true));
      });
    } else {
      _retry?.cancel();
      _retry = null;
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    if (_last != null && _last != s.phase) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        navigatorKey.currentState?.popUntil((r) => r.isFirst);
      });
    }
    _last = s.phase;
    final waiting =
        (s.phase == AppPhase.starting || (s.phase == AppPhase.live && !s.loaded)) && Api.instance.token != null;
    _syncRetry(s, waiting && !s.online);
    switch (s.phase) {
      case AppPhase.starting:
        return _RiderSplash(
          offline: !s.online && Api.instance.token != null,
          message: s.startupError,
          onRetry: () => unawaited(s.refresh()),
          onLogout: () => unawaited(s.logout()),
        );
      case AppPhase.loggedOut:
        return const LoginScreen();
      case AppPhase.live:
        if (!s.loaded && Api.instance.token != null) {
          return _RiderSplash(
            offline: !s.online,
            message: s.startupError,
            onRetry: () => unawaited(s.refresh()),
            onLogout: () => unawaited(s.logout()),
          );
        }
        return widget.home ??
            Builder(
              builder: (ctx) => FoodRiderScreen(
                key: ValueKey(s.me.id ?? ''),
                onLogout: () => unawaited(confirmLogout(ctx)),
              ),
            );
    }
  }
}

class _RiderSplash extends StatelessWidget {
  const _RiderSplash({required this.offline, this.message, required this.onRetry, required this.onLogout});
  final bool offline;
  final String? message;
  final VoidCallback onRetry, onLogout;

  @override
  Widget build(BuildContext context) {
    return AnnotatedRegion<SystemUiOverlayStyle>(
      value: SystemUiOverlayStyle.dark.copyWith(
        statusBarColor: Colors.transparent,
        systemNavigationBarColor: kBrandMint,
        systemNavigationBarIconBrightness: Brightness.dark,
      ),
      child: Scaffold(
        backgroundColor: kBrandMint,
        body: Center(
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 24),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                const Text(
                  'NeighborDoor',
                  style: TextStyle(
                    fontFamily: 'DMSans',
                    fontSize: 34,
                    height: 1.1,
                    fontWeight: FontWeight.w900,
                    fontVariations: [FontVariation('wght', 900)],
                    letterSpacing: -1.2,
                    color: kBrandInk,
                  ),
                ),
                const SizedBox(height: 6),
                const Text(
                  'RIDER',
                  style: TextStyle(
                    fontFamily: 'DMSans',
                    fontSize: 13,
                    fontWeight: FontWeight.w800,
                    letterSpacing: 4,
                    color: kBrandInk,
                  ),
                ),
                const SizedBox(height: 28),
                const SizedBox(
                  width: 24,
                  height: 24,
                  child: CircularProgressIndicator(strokeWidth: 3, color: kBrandInk),
                ),
                if (offline) ...[
                  const SizedBox(height: 20),
                  Text(
                    message ?? "Couldn't reach the server.\nRetrying automatically…",
                    textAlign: TextAlign.center,
                    style: const TextStyle(fontFamily: 'DMSans', fontSize: 14, fontWeight: FontWeight.w600, color: kBrandInk),
                  ),
                  const SizedBox(height: 16),
                  FilledButton(
                    style: FilledButton.styleFrom(backgroundColor: kBrandInk, foregroundColor: kBrandMint),
                    onPressed: onRetry,
                    child: const Text('Retry'),
                  ),
                  const SizedBox(height: 8),
                  TextButton(
                    style: TextButton.styleFrom(foregroundColor: kBrandInk),
                    onPressed: onLogout,
                    child: const Text('Log out'),
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }
}
