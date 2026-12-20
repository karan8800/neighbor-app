import 'package:flutter/material.dart';

import '../ui/theme.dart';

/// The NeighborDoor Food design system (design handoff 2026-12-18): DM Sans; primary blue, yellow call to
/// action, warm paper background; radius 8/12/16/pill; spacing 4·8·12·16·20·24·32; 20 px side margin.
/// The dark palette is derived from the same hues. The three food apps (customer, partner, rider) share it.

/// Spacing steps.
abstract final class Sp {
  static const double x1 = 4, x2 = 8, x3 = 12, x4 = 16, x5 = 20, x6 = 24, x8 = 32;

  /// Side margin of every screen.
  static const double side = 20;
}

/// Corner radii.
abstract final class Rd {
  static const double s = 8, m = 12, l = 16, pill = 999;
}

/// Colours the shared palette ([NColors]) has no slot for.
@immutable
class FoodColors extends ThemeExtension<FoodColors> {
  const FoodColors({required this.cta, required this.onCta, required this.tint, required this.onTint, required this.veg, required this.nonVeg});

  /// The one main action of a screen ("Add to cart", "Proceed to pay").
  final Color cta, onCta;

  /// Soft blue fill for chips, steppers and secondary buttons.
  final Color tint, onTint;
  final Color veg, nonVeg;

  static const light = FoodColors(
    cta: Color(0xFFFFD53B),
    onCta: Color(0xFF1A1500),
    tint: Color(0xFFE8EEFC),
    onTint: Color(0xFF1147C5),
    veg: Color(0xFF39824A),
    nonVeg: Color(0xFFB83B3B),
  );
  static const dark = FoodColors(
    cta: Color(0xFFFFD53B),
    onCta: Color(0xFF1A1500),
    tint: Color(0xFF1C2740),
    onTint: Color(0xFFA9C0FF),
    veg: Color(0xFF6FBF82),
    nonVeg: Color(0xFFF08A8A),
  );

  @override
  FoodColors copyWith() => this;

  @override
  FoodColors lerp(ThemeExtension<FoodColors>? other, double t) => (other is FoodColors && t > .5) ? other : this;
}

extension FoodThemeX on BuildContext {
  FoodColors get fc => Theme.of(this).extension<FoodColors>() ?? FoodColors.light;
}

const _light = NColors(
  bg: Color(0xFFF7F6F2),
  surface: Color(0xFFFFFFFF),
  sunk: Color(0xFFEFEDE6),
  ink: Color(0xFF161616),
  muted: Color(0xFF6B6B6B),
  line: Color(0xFFE6E3DA),
  accent: Color(0xFF1147C5),
  onAccent: Color(0xFFFFFFFF),
  warn: Color(0xFF8A5A00),
  bike: Color(0xFF1147C5),
  food: Color(0xFF1147C5),
  rent: Color(0xFF1147C5),
  sell: Color(0xFF1147C5),
  ok: Color(0xFF39824A),
  danger: Color(0xFFB83B3B),
);

const _dark = NColors(
  bg: Color(0xFF101216),
  surface: Color(0xFF1A1D23),
  sunk: Color(0xFF23272F),
  ink: Color(0xFFF1F1EE),
  muted: Color(0xFFA3A6AD),
  line: Color(0xFF2E333C),
  accent: Color(0xFF7FA2FF),
  onAccent: Color(0xFF0B1020),
  warn: Color(0xFFE3B35A),
  bike: Color(0xFF7FA2FF),
  food: Color(0xFF7FA2FF),
  rent: Color(0xFF7FA2FF),
  sell: Color(0xFF7FA2FF),
  ok: Color(0xFF6FBF82),
  danger: Color(0xFFF08A8A),
);

final ThemeData _lightTheme = _build(Brightness.light), _darkTheme = _build(Brightness.dark);

/// The food theme. Built once per brightness, so asking again never restarts a theme animation.
ThemeData foodTheme(Brightness b) => b == Brightness.dark ? _darkTheme : _lightTheme;

ThemeData _build(Brightness b) {
  final dark = b == Brightness.dark;
  final n = dark ? _dark : _light;
  final f = dark ? FoodColors.dark : FoodColors.light;
  final scheme = ColorScheme.fromSeed(seedColor: n.accent, brightness: b).copyWith(
    primary: n.accent,
    onPrimary: n.onAccent,
    secondary: f.cta,
    onSecondary: f.onCta,
    surface: n.surface,
    onSurface: n.ink,
    onSurfaceVariant: n.muted,
    outline: n.line,
    outlineVariant: n.line,
    error: n.danger,
  );
  final base = ThemeData(useMaterial3: true, colorScheme: scheme, brightness: b, fontFamily: 'DMSans');
  final text = base.textTheme.apply(bodyColor: n.ink, displayColor: n.ink);
  const field = BorderRadius.all(Radius.circular(Rd.l));
  const button = RoundedRectangleBorder(borderRadius: BorderRadius.all(Radius.circular(Rd.l)));
  return base.copyWith(
    scaffoldBackgroundColor: n.bg,
    extensions: [n, f],
    textTheme: text.copyWith(
      headlineMedium: text.headlineMedium?.copyWith(fontWeight: FontWeight.w700, letterSpacing: -0.4),
      headlineSmall: text.headlineSmall?.copyWith(fontWeight: FontWeight.w700, letterSpacing: -0.3),
      titleLarge: text.titleLarge?.copyWith(fontWeight: FontWeight.w700, letterSpacing: -0.2),
      titleMedium: text.titleMedium?.copyWith(fontWeight: FontWeight.w700),
      titleSmall: text.titleSmall?.copyWith(fontWeight: FontWeight.w700),
      labelLarge: text.labelLarge?.copyWith(fontWeight: FontWeight.w700),
    ),
    appBarTheme: AppBarTheme(
      backgroundColor: n.bg,
      foregroundColor: n.ink,
      elevation: 0,
      scrolledUnderElevation: 0,
      centerTitle: false,
      titleTextStyle: text.titleLarge?.copyWith(fontWeight: FontWeight.w700, color: n.ink),
    ),
    cardTheme: CardThemeData(
      color: n.surface,
      elevation: 0,
      margin: EdgeInsets.zero,
      shape: const RoundedRectangleBorder(borderRadius: BorderRadius.all(Radius.circular(Rd.l))),
    ),
    dividerTheme: DividerThemeData(color: n.line, space: 1, thickness: 1),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: n.surface,
      contentPadding: const EdgeInsets.symmetric(horizontal: Sp.x4, vertical: 14),
      border: const OutlineInputBorder(borderRadius: field, borderSide: BorderSide.none),
      enabledBorder: OutlineInputBorder(borderRadius: field, borderSide: BorderSide(color: n.line)),
      focusedBorder: OutlineInputBorder(borderRadius: field, borderSide: BorderSide(color: n.accent, width: 2)),
      labelStyle: TextStyle(color: n.muted),
      hintStyle: TextStyle(color: n.muted),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        minimumSize: const Size(64, 52),
        shape: button,
        textStyle: const TextStyle(fontFamily: 'DMSans', fontWeight: FontWeight.w700, fontSize: 16),
      ),
    ),
    outlinedButtonTheme: OutlinedButtonThemeData(
      style: OutlinedButton.styleFrom(
        minimumSize: const Size(64, 52),
        shape: button,
        side: BorderSide(color: n.line),
        foregroundColor: n.ink,
        textStyle: const TextStyle(fontFamily: 'DMSans', fontWeight: FontWeight.w700, fontSize: 16),
      ),
    ),
    textButtonTheme: TextButtonThemeData(
      style: TextButton.styleFrom(foregroundColor: n.accent, textStyle: const TextStyle(fontFamily: 'DMSans', fontWeight: FontWeight.w700, fontSize: 15)),
    ),
    chipTheme: base.chipTheme.copyWith(
      backgroundColor: n.surface,
      selectedColor: f.tint,
      side: BorderSide(color: n.line),
      shape: const StadiumBorder(),
      labelStyle: TextStyle(fontFamily: 'DMSans', color: n.ink, fontWeight: FontWeight.w600),
      showCheckmark: false,
    ),
    bottomSheetTheme: BottomSheetThemeData(backgroundColor: n.bg, surfaceTintColor: Colors.transparent),
    dialogTheme: DialogThemeData(backgroundColor: n.surface, surfaceTintColor: Colors.transparent),
    snackBarTheme: const SnackBarThemeData(behavior: SnackBarBehavior.floating),
    progressIndicatorTheme: ProgressIndicatorThemeData(color: n.accent),
  );
}
