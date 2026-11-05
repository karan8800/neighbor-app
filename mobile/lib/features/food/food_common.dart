import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/format.dart';
import '../../core/geo.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../auth/profile_screen.dart';
import '../maps/place_picker.dart';

/// Milliseconds between two new posts (the website's POST_GAP).
const _postGapMs = 8000;
int get _lastPostAt => AppStore.instance.lastPostAt;
set _lastPostAt(int v) => AppStore.instance.lastPostAt = v;

/// Remembers that a post was just made (for the gap between posts).
void markPosted() => _lastPostAt = DateTime.now().millisecondsSinceEpoch;

/// Opens the profile page so the person can set their area (the website's location sheet).
Future<void> openAreaSetup(BuildContext context) =>
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const ProfileScreen()));

/// Closes the bottom sheet that [sheetContext] belongs to. If something was opened on top of it while a
/// request was running (chat, the map or photo picker), only the sheet is removed, not that page.
void closeSheet(BuildContext sheetContext) {
  if (!sheetContext.mounted) return;
  final route = ModalRoute.of(sheetContext);
  if (route == null || !route.isActive) return;
  final nav = Navigator.of(sheetContext);
  if (route.isCurrent) {
    nav.pop();
  } else {
    nav.removeRoute(route);
  }
}

/// The website's checkPostAllowed: area set, not too fast, not too many open posts.
/// Shows the reason and returns false when posting isn't allowed right now.
bool checkPostAllowed(BuildContext context, String kind) {
  final s = AppStore.instance;
  if (!s.me.hasLocation) {
    unawaited(openAreaSetup(context));
    return false;
  }
  if (DateTime.now().millisecondsSinceEpoch - _lastPostAt < _postGapMs) {
    showToast(context, errorWords['rate_limited']!);
    return false;
  }
  final open = s.posts.values.where((p) => p.by == s.me.id && p.kind == kind && p.status == 'open' && !s.expired(p)).length;
  if (open >= AppConfig.maxOpen) {
    showToast(context, errorWords['limit']!);
    return false;
  }
  return true;
}

/// The website's intField: a whole number in [lo, hi], or null after telling the person.
int? readIntField(BuildContext context, String raw, int lo, int hi, String label) {
  final x = num.tryParse(raw.trim());
  if (raw.trim().isEmpty || x == null || !x.isFinite || x < lo || x > hi) {
    showToast(context, '$label must be between $lo and ${groupIndian(hi)}');
    return null;
  }
  return x.round();
}

/// Section title inside a tab ("Your orders", "Cooked near you today").
class FoodHeading extends StatelessWidget {
  const FoodHeading(this.text, {super.key, this.trailing});
  final String text;
  final Widget? trailing;
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.fromLTRB(16, 20, 16, 8),
        child: Row(children: [
          Expanded(child: Text(text, style: context.tt.titleMedium?.copyWith(fontWeight: FontWeight.w800))),
          ?trailing,
        ]),
      );
}

/// A rounded card used for posts and forms in the Food tab.
class FoodCard extends StatelessWidget {
  const FoodCard({super.key, required this.child, this.padding = const EdgeInsets.all(14), this.margin = const EdgeInsets.fromLTRB(16, 0, 16, 12), this.color});
  final Widget child;
  final EdgeInsets padding, margin;
  final Color? color;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    // a Material (not a decorated Container): the list tiles and buttons inside paint their ink on it
    return Padding(
      padding: margin,
      child: Material(
        color: color ?? c.surface,
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(18), side: BorderSide(color: c.line)),
        child: Padding(padding: padding, child: child),
      ),
    );
  }
}

// ------------------------------------------------------------------ delivery spot (gpsPinHTML / readDrop)

/// An exact delivery point picked with GPS or on the map, with the words shown under it.
class PinValue {
  const PinValue(this.lat, this.lng, {this.label = '', this.acc = 0});
  final double lat, lng;
  final String label;
  final int acc; // metres; 0 when chosen on the map
}

String _accText(int acc) => acc <= 0
    ? ''
    : acc < 1000
        ? 'accurate to about $acc m'
        : 'approximate, about ${(acc / 1000).toStringAsFixed(1)} km';

double _r5(double v) => (v * 1e5).round() / 1e5;

/// Reads the landmark and the optional exact pin. Returns ok=false (after a toast) when the pin is
/// too far from the person's area; drop is null when nothing was entered.
({bool ok, Drop? drop}) readDrop(BuildContext context, String landmarkText, PinValue? pin) {
  final s = AppStore.instance;
  var landmark = landmarkText.replaceAll(RegExp(r'[\u0000-\u001f\u007f]'), ' ').trim();
  if (landmark.length > 140) landmark = landmark.substring(0, 140);
  double? lat, lng;
  if (pin != null) {
    lat = _r5(pin.lat);
    lng = _r5(pin.lng);
    if (s.me.hasLocation && kmBetween(s.me.lat!, s.me.lng!, lat, lng) > 10) {
      showToast(context, 'That location is more than 10 km from your area. Please check it.');
      return (ok: false, drop: null);
    }
  }
  if (landmark.isEmpty && pin == null) return (ok: true, drop: null);
  return (ok: true, drop: Drop(landmark: landmark, lat: lat, lng: lng));
}

/// "Use my current location" plus "Choose on map" for an exact delivery spot (the website's gpsPinHTML).
class DropPinField extends StatefulWidget {
  const DropPinField({super.key, required this.value, required this.onChanged, this.color});
  final PinValue? value;
  final ValueChanged<PinValue?> onChanged;
  final Color? color;
  @override
  State<DropPinField> createState() => _DropPinFieldState();
}

class _DropPinFieldState extends State<DropPinField> {
  int _seq = 0;

  Future<void> _gps() async {
    final s = AppStore.instance;
    final my = ++_seq;
    try {
      final g = await currentLocation();
      if (!mounted) return;
      if (s.me.hasLocation && kmBetween(s.me.lat!, s.me.lng!, g.lat, g.lng) > 10) {
        showToast(context, 'Your current location is more than 10 km from your area. Update your area first (top right).');
        return;
      }
      final v = PinValue(_r5(g.lat), _r5(g.lng), label: 'Current location added', acc: g.accuracy);
      widget.onChanged(v);
      final place = await Geo.reverse(g.lat, g.lng);
      if (!mounted || my != _seq || place == null) return;
      final cur = widget.value;
      if (cur == null || cur.lat != v.lat || cur.lng != v.lng) return;
      final label = place.full.isNotEmpty ? place.full : place.label;
      if (label.isNotEmpty) widget.onChanged(PinValue(v.lat, v.lng, label: label, acc: v.acc));
    } on GpsException catch (e) {
      if (mounted) showToast(context, e.message);
    }
  }

  Future<void> _map() async {
    final s = AppStore.instance;
    if (!s.me.hasLocation) {
      await openAreaSetup(context);
      return;
    }
    final cur = widget.value;
    final r = await pickPlace(context, title: 'Pick the delivery spot', startLat: cur?.lat, startLng: cur?.lng, maxKm: 10);
    if (r == null || !mounted) return;
    _seq++;
    widget.onChanged(PinValue(r.lat, r.lng, label: r.full.isNotEmpty ? r.full : (r.name.isNotEmpty ? r.name : 'Spot chosen on map')));
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final v = widget.value;
    final col = widget.color ?? c.food;
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      AsyncButton(label: 'Use my current location', icon: Icons.my_location_rounded, outlined: true, color: col, onPressed: _gps),
      const SizedBox(height: 6),
      if (v == null)
        const Hint('Not added. The cook will see your area only.', icon: Icons.info_outline_rounded)
      else
        Container(
          padding: const EdgeInsets.fromLTRB(12, 8, 4, 8),
          decoration: BoxDecoration(color: c.ok.withValues(alpha: .08), borderRadius: BorderRadius.circular(12)),
          child: Row(children: [
            Icon(Icons.check_circle_rounded, color: c.ok, size: 20),
            const SizedBox(width: 8),
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text.rich(TextSpan(children: [
                  TextSpan(text: v.label.isEmpty ? 'Location added' : v.label, style: const TextStyle(fontWeight: FontWeight.w700)),
                  if (v.acc > 0) TextSpan(text: ' · ${_accText(v.acc)}', style: TextStyle(color: c.muted)),
                ])),
                if (v.acc > 300) Text('Not exact. If needed, choose on the map.', style: TextStyle(color: c.warn, fontSize: 13)),
              ]),
            ),
            TextButton(
                onPressed: () {
                  _seq++;
                  widget.onChanged(null);
                },
                child: const Text('Remove')),
          ]),
        ),
      Align(
        alignment: Alignment.centerLeft,
        child: TextButton.icon(onPressed: _map, icon: const Icon(Icons.map_outlined, size: 18), label: const Text('Delivering somewhere else? Choose on map')),
      ),
    ]);
  }
}

/// A row of small buttons under a card.
class ActRow extends StatelessWidget {
  const ActRow({super.key, required this.children});
  final List<Widget> children;
  @override
  Widget build(BuildContext context) => children.isEmpty
      ? const SizedBox.shrink()
      : Padding(padding: const EdgeInsets.only(top: 10), child: Wrap(spacing: 8, runSpacing: 8, children: children));
}

/// A small outlined button with an icon (Chat, Copy...), for rows of actions.
Widget smallButton(String label, VoidCallback? onPressed, {IconData? icon}) => OutlinedButton.icon(
      style: OutlinedButton.styleFrom(minimumSize: const Size(40, 38), padding: const EdgeInsets.symmetric(horizontal: 14)),
      onPressed: onPressed,
      icon: Icon(icon ?? Icons.chat_bubble_outline_rounded, size: 18),
      label: Text(label),
    );
