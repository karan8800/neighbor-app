import 'package:flutter/material.dart';

/// NeighborDoor's colours (same as the website), for light and dark mode.
@immutable
class NColors extends ThemeExtension<NColors> {
  const NColors({
    required this.bg,
    required this.surface,
    required this.sunk,
    required this.ink,
    required this.muted,
    required this.line,
    required this.accent,
    required this.onAccent,
    required this.warn,
    required this.bike,
    required this.food,
    required this.rent,
    required this.sell,
    required this.ok,
    required this.danger,
  });

  final Color bg, surface, sunk, ink, muted, line, accent, onAccent, warn, bike, food, rent, sell, ok, danger;

  static const light = NColors(
    bg: Color(0xFFF1F5F2),
    surface: Color(0xFFFFFFFF),
    sunk: Color(0xFFE6EDE8),
    ink: Color(0xFF13211B),
    muted: Color(0xFF5A6A61),
    line: Color(0xFFD6E0D9),
    accent: Color(0xFF1D7A4B),
    onAccent: Color(0xFFFFFFFF),
    warn: Color(0xFF9A5B00),
    bike: Color(0xFF0A7387),
    food: Color(0xFFC2452A),
    rent: Color(0xFF5650C4),
    sell: Color(0xFF946507),
    ok: Color(0xFF1D7A4B),
    danger: Color(0xFFB3261E),
  );

  static const dark = NColors(
    bg: Color(0xFF0E1613),
    surface: Color(0xFF17211D),
    sunk: Color(0xFF1F2B26),
    ink: Color(0xFFE5EEE9),
    muted: Color(0xFF97A69E),
    line: Color(0xFF2A3832),
    accent: Color(0xFF4DBA84),
    onAccent: Color(0xFF0B1A12),
    warn: Color(0xFFE3A44A),
    bike: Color(0xFF4BC0D4),
    food: Color(0xFFF07B5E),
    rent: Color(0xFF9C98F2),
    sell: Color(0xFFE0B04A),
    ok: Color(0xFF4DBA84),
    danger: Color(0xFFF2B8B5),
  );

  /// The colour of a section: bike, food (and dish), rent, sell.
  Color kind(String k) => switch (k) {
        'bike' => bike,
        'food' || 'dish' => food,
        'rent' => rent,
        'sell' => sell,
        _ => accent,
      };

  /// Text colour that reads well on top of [kind] colour.
  Color onKind(String k) => this == dark ? const Color(0xFF0B1A12) : Colors.white;

  @override
  NColors copyWith() => this;

  @override
  NColors lerp(ThemeExtension<NColors>? other, double t) => (other is NColors && t > .5) ? other : this;
}

extension NThemeX on BuildContext {
  NColors get c => Theme.of(this).extension<NColors>() ?? NColors.light;
  TextTheme get tt => Theme.of(this).textTheme;
}

ThemeData buildTheme(Brightness b) {
  final n = b == Brightness.dark ? NColors.dark : NColors.light;
  final scheme = ColorScheme.fromSeed(seedColor: n.accent, brightness: b).copyWith(
    primary: n.accent,
    onPrimary: n.onAccent,
    surface: n.surface,
    onSurface: n.ink,
    onSurfaceVariant: n.muted,
    outline: n.line,
    outlineVariant: n.line,
    error: n.danger,
  );
  final base = ThemeData(useMaterial3: true, colorScheme: scheme, brightness: b);
  final text = base.textTheme.apply(bodyColor: n.ink, displayColor: n.ink);
  const radius = BorderRadius.all(Radius.circular(14));
  return base.copyWith(
    scaffoldBackgroundColor: n.bg,
    extensions: [n],
    textTheme: text.copyWith(
      headlineSmall: text.headlineSmall?.copyWith(fontWeight: FontWeight.w800, letterSpacing: -0.3),
      titleLarge: text.titleLarge?.copyWith(fontWeight: FontWeight.w800, letterSpacing: -0.2),
      titleMedium: text.titleMedium?.copyWith(fontWeight: FontWeight.w700),
    ),
    appBarTheme: AppBarTheme(
      backgroundColor: n.bg,
      foregroundColor: n.ink,
      elevation: 0,
      scrolledUnderElevation: 0.5,
      centerTitle: false,
      titleTextStyle: text.titleLarge?.copyWith(fontWeight: FontWeight.w800, color: n.ink),
    ),
    cardTheme: CardThemeData(
      color: n.surface,
      elevation: 0,
      margin: EdgeInsets.zero,
      shape: RoundedRectangleBorder(borderRadius: const BorderRadius.all(Radius.circular(16)), side: BorderSide(color: n.line)),
    ),
    dividerTheme: DividerThemeData(color: n.line, space: 1, thickness: 1),
    inputDecorationTheme: InputDecorationTheme(
      filled: true,
      fillColor: n.sunk,
      contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 14),
      border: const OutlineInputBorder(borderRadius: radius, borderSide: BorderSide.none),
      enabledBorder: OutlineInputBorder(borderRadius: radius, borderSide: BorderSide(color: n.line)),
      focusedBorder: OutlineInputBorder(borderRadius: radius, borderSide: BorderSide(color: n.accent, width: 2)),
      labelStyle: TextStyle(color: n.muted),
      hintStyle: TextStyle(color: n.muted.withValues(alpha: .8)),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        minimumSize: const Size(64, 48),
        shape: const RoundedRectangleBorder(borderRadius: radius),
        textStyle: const TextStyle(fontWeight: FontWeight.w700, fontSize: 16),
      ),
    ),
    outlinedButtonTheme: OutlinedButtonThemeData(
      style: OutlinedButton.styleFrom(
        minimumSize: const Size(64, 48),
        foregroundColor: n.ink,
        side: BorderSide(color: n.line),
        shape: const RoundedRectangleBorder(borderRadius: radius),
        textStyle: const TextStyle(fontWeight: FontWeight.w700, fontSize: 15),
      ),
    ),
    textButtonTheme: TextButtonThemeData(style: TextButton.styleFrom(foregroundColor: n.accent, textStyle: const TextStyle(fontWeight: FontWeight.w700))),
    chipTheme: base.chipTheme.copyWith(
      backgroundColor: n.surface,
      selectedColor: n.accent.withValues(alpha: .16),
      side: BorderSide(color: n.line),
      shape: const StadiumBorder(),
      labelStyle: TextStyle(color: n.ink, fontWeight: FontWeight.w600),
    ),
    navigationBarTheme: NavigationBarThemeData(
      backgroundColor: n.surface,
      indicatorColor: n.accent.withValues(alpha: .16),
      height: 66,
      labelTextStyle: WidgetStatePropertyAll(TextStyle(fontSize: 12, fontWeight: FontWeight.w700, color: n.ink)),
    ),
    bottomSheetTheme: BottomSheetThemeData(
      backgroundColor: n.surface,
      showDragHandle: true,
      shape: const RoundedRectangleBorder(borderRadius: BorderRadius.vertical(top: Radius.circular(24))),
    ),
    snackBarTheme: SnackBarThemeData(
      behavior: SnackBarBehavior.floating,
      backgroundColor: b == Brightness.dark ? const Color(0xFFE5EEE9) : const Color(0xFF13211B),
      contentTextStyle: TextStyle(color: b == Brightness.dark ? const Color(0xFF13211B) : Colors.white, fontSize: 15),
      shape: const RoundedRectangleBorder(borderRadius: radius),
    ),
    segmentedButtonTheme: SegmentedButtonThemeData(
      style: ButtonStyle(
        shape: const WidgetStatePropertyAll(RoundedRectangleBorder(borderRadius: radius)),
        textStyle: const WidgetStatePropertyAll(TextStyle(fontWeight: FontWeight.w700)),
        side: WidgetStatePropertyAll(BorderSide(color: n.line)),
      ),
    ),
  );
}
