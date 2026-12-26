import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

/// NeighborDoor's brand mint: the app icon and the opening screen.
/// The same value is in tool/android_res/values/ (the icon and Android's start screen).
const kBrandMint = Color(0xFF2AFAC0);

/// The colour of the name on brand mint.
const kBrandInk = Color(0xFF000000);

/// The opening screen while the app starts: the name on brand mint.
/// It looks the same in light and dark mode, like the app icon.
/// When [offline] is true (first load failed), it stays on the splash with a Retry action
/// instead of falling back into an empty home screen.
class BrandSplash extends StatelessWidget {
  const BrandSplash({super.key, this.offline = false, this.message, this.onRetry, this.onLogout});
  final bool offline;
  final String? message;
  final VoidCallback? onRetry, onLogout;

  @override
  Widget build(BuildContext context) {
    return AnnotatedRegion<SystemUiOverlayStyle>(
      // dark clock and battery icons, because mint is a light colour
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
                const SizedBox(height: 28),
                const SizedBox(
                  width: 24,
                  height: 24,
                  child: CircularProgressIndicator(
                    strokeWidth: 3,
                    color: kBrandInk,
                  ),
                ),
                if (offline) ...[
                  const SizedBox(height: 20),
                  Text(
                    message ?? "Couldn't reach the server.\nRetrying automatically…",
                    textAlign: TextAlign.center,
                    style: const TextStyle(
                      fontFamily: 'DMSans',
                      fontSize: 14,
                      fontWeight: FontWeight.w600,
                      color: kBrandInk,
                    ),
                  ),
                  if (onRetry != null) ...[
                    const SizedBox(height: 16),
                    FilledButton(
                      style: FilledButton.styleFrom(
                        backgroundColor: kBrandInk,
                        foregroundColor: kBrandMint,
                      ),
                      onPressed: onRetry,
                      child: const Text('Retry'),
                    ),
                  ],
                  if (onLogout != null) ...[
                    const SizedBox(height: 8),
                    TextButton(
                      style: TextButton.styleFrom(foregroundColor: kBrandInk),
                      onPressed: onLogout,
                      child: const Text('Log out'),
                    ),
                  ],
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// The name as on the login page: "NeighborDoor" with a small "Technologies" under its end.
class BrandWordmark extends StatelessWidget {
  const BrandWordmark({super.key});

  @override
  Widget build(BuildContext context) {
    final ink = Theme.of(context).colorScheme.onSurface;
    return Semantics(
      label: 'NeighborDoor Technologies',
      excludeSemantics: true,
      child: IntrinsicWidth(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.end,
          mainAxisSize: MainAxisSize.min,
          children: [
            FittedBox(
              fit: BoxFit.scaleDown,
              child: Text(
                'NeighborDoor',
                style: TextStyle(
                  fontFamily: 'DMSans',
                  fontSize: 36,
                  height: 1.05,
                  fontWeight: FontWeight.w900,
                  fontVariations: const [FontVariation('wght', 900)],
                  letterSpacing: -1.2,
                  color: ink,
                ),
              ),
            ),
            Text('Technologies', style: TextStyle(fontFamily: 'DMSans', fontSize: 13, fontWeight: FontWeight.w600, letterSpacing: .4, color: ink.withValues(alpha: .7))),
          ],
        ),
      ),
    );
  }
}

/// What NeighborDoor does, in five pictures: food, on its way, handed over, at your door, happy.
class BrandStory extends StatelessWidget {
  const BrandStory({super.key});

  static const _steps = [
    (Icons.lunch_dining_rounded, 'Food'),
    (Icons.delivery_dining_rounded, 'On the way'),
    (Icons.shopping_bag_rounded, 'Packed'),
    (Icons.door_front_door_rounded, 'At your door'),
    (Icons.sentiment_very_satisfied_rounded, 'Enjoy'),
  ];

  @override
  Widget build(BuildContext context) {
    return Semantics(
      label: 'Food, delivered to your door',
      excludeSemantics: true,
      child: Row(
        mainAxisAlignment: MainAxisAlignment.spaceBetween,
        children: [
          for (final (icon, _) in _steps)
            Container(
              width: 48,
              height: 48,
              decoration: BoxDecoration(color: kBrandMint, borderRadius: BorderRadius.circular(14)),
              child: Icon(icon, color: kBrandInk, size: 26),
            ),
        ],
      ),
    );
  }
}
