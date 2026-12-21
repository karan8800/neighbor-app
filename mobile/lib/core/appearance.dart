import 'package:flutter/material.dart';

import 'prefs.dart';

/// What was saved as the look of the app; anything unknown follows the phone.
ThemeMode themeModeFrom(Object? saved) => switch (saved) {
  'light' => ThemeMode.light,
  'dark' => ThemeMode.dark,
  _ => ThemeMode.system,
};

/// Light, dark or the phone's own setting. Kept on this phone only (Prefs), not on the server.
class Appearance {
  Appearance._();
  static final Appearance instance = Appearance._();
  static const _key = 'appearance';

  final ValueNotifier<ThemeMode> mode = ValueNotifier(ThemeMode.system);

  /// Call once Prefs are loaded.
  void restore() => mode.value = themeModeFrom(Prefs.instance.get(_key));

  void choose(ThemeMode m) {
    if (m == mode.value) return;
    mode.value = m;
    Prefs.instance.set(_key, m == ThemeMode.system ? null : m.name);
  }
}
