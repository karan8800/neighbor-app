import 'package:flutter/foundation.dart';

import '../../core/json.dart';
import '../../core/prefs.dart';

/// Saved marketplace items (the heart). Kept on the phone under 'savedItems'; the store reads the
/// same key for price-drop notices.
const savedKey = 'savedItems';

/// Bumps whenever the saved set changes, so hearts and the "Saved" chip redraw.
final ValueNotifier<int> savedRev = ValueNotifier<int>(0);

Set<String> savedSet() => Prefs.instance.stringSet(savedKey).where(okId).take(200).toSet();

/// Saves or un-saves an item; returns true when it's saved now.
bool toggleSaved(String id) {
  final s = savedSet();
  if (!s.remove(id)) {
    s.add(id);
    // only 200 are kept: forget the oldest, not the one just saved
    while (s.length > 200) {
      s.remove(s.first);
    }
  }
  Prefs.instance.setStringSet(savedKey, s);
  savedRev.value++;
  return s.contains(id);
}
