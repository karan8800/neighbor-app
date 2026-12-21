import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

/// NeighborDoor's brand mint: the app icon and the opening screen.
/// The same value is in tool/android_res/values/ (the icon and Android's start screen).
const kBrandMint = Color(0xFF2AFAC0);

/// The colour of the name on brand mint.
const kBrandInk = Color(0xFF000000);

/// The opening screen while the app starts: the name on brand mint.
/// It looks the same in light and dark mode, like the app icon.
class BrandSplash extends StatelessWidget {
  const BrandSplash({super.key});

  @override
  Widget build(BuildContext context) {
    return AnnotatedRegion<SystemUiOverlayStyle>(
      // dark clock and battery icons, because mint is a light colour
      value: SystemUiOverlayStyle.dark.copyWith(
        statusBarColor: Colors.transparent,
        systemNavigationBarColor: kBrandMint,
        systemNavigationBarIconBrightness: Brightness.dark,
      ),
      child: const Scaffold(
        backgroundColor: kBrandMint,
        body: Center(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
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
              SizedBox(height: 28),
              SizedBox(
                width: 24,
                height: 24,
                child: CircularProgressIndicator(
                  strokeWidth: 3,
                  color: kBrandInk,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
