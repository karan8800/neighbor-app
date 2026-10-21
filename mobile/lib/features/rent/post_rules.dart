import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/format.dart';
import '../../core/store.dart';
import '../../ui/widgets.dart';
import '../auth/profile_screen.dart';

/// Milliseconds between two new posts (the website's POST_GAP).
const postGapMs = 8000;

/// Live marketplace listings one person may have.
const marketMaxOpen = 20;

/// When I last created a post from this phone (rent requests and marketplace listings).
int get lastPostAt => AppStore.instance.lastPostAt;
set lastPostAt(int v) => AppStore.instance.lastPostAt = v;

/// The website's `checkPostAllowed`: an area is set, not posting too fast, and under the open limit.
/// Shows the reason (or opens the profile to set the area) and returns false when not allowed.
bool checkPostAllowed(BuildContext context, String kind) {
  final s = AppStore.instance;
  if (!s.canWrite) {
    showToast(context, 'You can only view this page right now.');
    return false;
  }
  if (!s.me.hasLocation) {
    showToast(context, 'Set your area first.');
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const ProfileScreen()));
    return false;
  }
  if (DateTime.now().millisecondsSinceEpoch - lastPostAt < postGapMs) {
    showToast(context, errorWords['rate_limited']!);
    return false;
  }
  final open = s.posts.values.where((p) => p.by == s.me.id && p.kind == kind && p.status == 'open' && !s.expired(p)).length;
  if (open >= (kind == 'sell' ? marketMaxOpen : AppConfig.maxOpen)) {
    showToast(context, kind == 'sell' ? 'You already have $marketMaxOpen items for sale. Mark one sold or remove it first.' : errorWords['limit']!);
    return false;
  }
  return true;
}

/// Reads a whole-number field like the website's `intField`; shows the range and returns null when it's off.
int? intField(BuildContext context, String raw, int lo, int hi, String label) {
  final x = num.tryParse(raw.trim());
  if (raw.trim().isEmpty || x == null || !x.isFinite || x < lo || x > hi) {
    showToast(context, '$label must be between $lo and ${groupIndian(hi)}');
    return null;
  }
  return x.round();
}

/// Trims and cuts a text field to [max] characters (the website's `str`).
String cut(String v, int max) {
  final t = v.replaceAll(RegExp(r'[\u0000-\u001f\u007f]'), ' ').trim();
  // count characters like the server does (an emoji is one), and never split one in half
  final r = t.runes;
  return r.length > max ? String.fromCharCodes(r.take(max)).trim() : t;
}
