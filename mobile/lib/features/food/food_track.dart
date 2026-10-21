import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/geo.dart';
import '../../core/media.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../chats/chat_api.dart';
import '../maps/map_bits.dart';
import 'food_common.dart';

const _viewOnly = 'You can only view this page right now.';

/// "Ready in about 25 min" or "Running about 10 min late" while the food is being made.
({bool late, String text})? etaState(Post p, int nowMs) {
  final ci = stageIds.indexOf(p.currentStage);
  if (p.status != 'accepted' || ci >= stageIds.indexOf('ready')) return null;
  TrackStep? e;
  for (final t in p.track.reversed) {
    if (t.eta > 0) {
      e = t;
      break;
    }
  }
  if (e == null) return null;
  final left = ((e.at + e.eta * 60000 - nowMs) / 60000).round();
  if (left > 0) return (late: false, text: 'Ready in about ${etaLabel(left)}');
  return (late: true, text: left == 0 ? 'Should be ready any minute' : 'Running about ${etaLabel(-left)} late');
}

// ------------------------------------------------------------------ cooking progress (trackerHTML)

/// The cooking steps of a food deal, for the person who ordered and the cook.
class FoodTracker extends StatelessWidget {
  const FoodTracker({super.key, required this.post});
  final Post post;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post;
    final ci = stageIds.indexOf(p.currentStage).clamp(0, stages.length - 1);
    final isCook = p.helper == s.me.id && p.status == 'accepted';
    return Container(
      margin: const EdgeInsets.only(top: 10),
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(color: c.food.withValues(alpha: .06), borderRadius: BorderRadius.circular(14), border: Border.all(color: c.food.withValues(alpha: .25))),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Expanded(
            child: Ticker(builder: (context) {
              final eta = etaState(p, s.nowMs);
              return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                FieldLabel(p.status == 'done' ? 'Order complete' : 'Right now'),
                const SizedBox(height: 2),
                Text(stages[ci].label, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 16.5)),
                if (eta != null) Text(eta.text, style: TextStyle(color: eta.late ? c.danger : c.muted, fontWeight: FontWeight.w600, fontSize: 13.5)),
              ]);
            }),
          ),
          if (isCook)
            AsyncButton(
              small: true,
              expand: false,
              color: c.food,
              label: 'Update progress',
              onPressed: s.canWrite ? () => showTrackSheet(context, p) : null,
            ),
        ]),
        gap12,
        Row(children: [
          for (var i = 0; i < stages.length; i++) ...[
            if (i > 0) const SizedBox(width: 3),
            Expanded(
              child: Container(height: 6, decoration: BoxDecoration(color: i <= ci ? c.food : c.line, borderRadius: BorderRadius.circular(3))),
            ),
          ],
        ]),
        const SizedBox(height: 4),
        Row(children: [
          for (var i = 0; i < stages.length; i++)
            // seven names share ~280 dp on a phone: shrink a long word instead of breaking it mid-word
            Expanded(
              child: SizedBox(
                height: 14,
                child: FittedBox(
                  fit: BoxFit.scaleDown,
                  child: Text(stages[i].short,
                      textAlign: TextAlign.center,
                      maxLines: 1,
                      style: TextStyle(fontSize: 10, height: 1.15, color: i == ci ? c.food : c.muted, fontWeight: i == ci ? FontWeight.w800 : FontWeight.w500)),
                ),
              ),
            ),
        ]),
        if (p.track.isNotEmpty) ...[
          gap8,
          for (final t in p.track.reversed) _TrackRow(step: t),
        ],
      ]),
    );
  }
}

class _TrackRow extends StatelessWidget {
  const _TrackRow({required this.step});
  final TrackStep step;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final t = step;
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        SizedBox(
          width: 64,
          child: Text(clock(t.at), style: TextStyle(color: c.muted, fontSize: 12.5, fontFeatures: const [FontFeature.tabularFigures()])),
        ),
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(stageOf(t.stage).label, style: const TextStyle(fontWeight: FontWeight.w700)),
            if (t.note.isNotEmpty) Text(t.note, style: TextStyle(color: c.muted, fontSize: 13.5)),
            if (t.img.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: 6),
                child: Semantics(
                  button: true,
                  label: 'Photo from the cook: ${stageOf(t.stage).label}',
                  child: GestureDetector(
                    onTap: () => openPhoto(context, t.img),
                    child: AuthImage(t.img, width: 120, height: 90, placeholderIcon: Icons.photo_outlined),
                  ),
                ),
              ),
          ]),
        ),
      ]),
    );
  }
}

// ------------------------------------------------------------------ the cook posts a step (trackSheet)

Future<void> showTrackSheet(BuildContext context, Post p) async {
  final s = AppStore.instance;
  if (p.kind != 'food') {
    showToast(context, errorWords['gone']!);
    return;
  }
  if (p.helper != s.me.id || p.status != 'accepted') {
    showToast(context, 'Only the cook for this order can update it.');
    return;
  }
  if (!s.canWrite) {
    showToast(context, _viewOnly);
    return;
  }
  final outer = context;
  await showAppSheet<void>(context, builder: (_) => _TrackSheet(post: p, outer: outer));
}

const _trackEtas = [10, 15, 20, 30, 45, 60, 90];

class _TrackSheet extends StatefulWidget {
  const _TrackSheet({required this.post, required this.outer});
  final Post post;
  final BuildContext outer;
  @override
  State<_TrackSheet> createState() => _TrackSheetState();
}

class _TrackSheetState extends State<_TrackSheet> {
  late final int _ci = stageIds.indexOf(widget.post.currentStage).clamp(0, stages.length - 1);
  late String _stage = stages[(_ci + 1).clamp(0, stages.length - 1)].id;
  int _eta = 0;
  final _note = TextEditingController();
  Uint8List? _photo;
  String? _photoId; // the upload of [_photo], kept so a retry after a failed send doesn't upload it again
  bool _uploading = false;

  @override
  void dispose() {
    _note.dispose();
    super.dispose();
  }

  Future<void> _pick() async {
    final b = await Media.pickPhoto(context, title: 'Add a photo of the food');
    if (b == null || !mounted) return;
    setState(() {
      _photo = b;
      _photoId = null;
    });
  }

  Future<void> _send() async {
    final p = widget.post;
    final say = toaster(widget.outer);
    if (!stageIds.contains(_stage)) {
      showToast(context, 'Pick a step');
      return;
    }
    var img = _photo == null ? '' : (_photoId ?? '');
    final photo = _photo;
    if (photo != null && img.isEmpty) {
      setState(() => _uploading = true);
      try {
        img = (await Media.uploadPhoto(photo)).id;
        if (identical(_photo, photo)) _photoId = img;
      } on ApiException catch (e) {
        if (mounted && !e.isAuthLost) showToast(context, e.code == 'toolarge' ? e.message : "The photo didn't upload. Try again, or send the update without it.");
        return;
      } finally {
        if (mounted) setState(() => _uploading = false);
      }
      if (!mounted) return;
    }
    var note = _note.text.replaceAll(RegExp(r'[\u0000-\u001f\u007f]'), ' ').trim();
    if (note.length > 140) note = note.substring(0, 140);
    final r = await runAction(context, () => Api.instance.post('/posts/${p.id}/track', {'stage': _stage, 'note': note, 'eta': _eta, 'photo': img}));
    if (r == null || !mounted) return;
    closeSheet(context);
    say('${AppStore.instance.nameOf(p.by)} can see: ${stageOf(_stage).label}');
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = widget.post;
    return SheetBody(
      kind: 'food',
      title: 'Update progress',
      subtitle: '${p.title} for ${s.nameOf(p.by)}',
      children: [
        DropdownButtonFormField<String>(
          initialValue: _stage,
          decoration: const InputDecoration(labelText: "What's happening now"),
          items: [
            for (var i = _ci; i < stages.length; i++)
              DropdownMenuItem(value: stages[i].id, child: Text('${stages[i].label}${i == _ci ? ' (current)' : ''}')),
          ],
          onChanged: (v) => setState(() => _stage = v ?? _stage),
        ),
        gap16,
        DropdownButtonFormField<int>(
          initialValue: _eta,
          decoration: const InputDecoration(labelText: 'Ready in'),
          items: [
            const DropdownMenuItem(value: 0, child: Text('Keep current estimate')),
            for (final m in _trackEtas) DropdownMenuItem(value: m, child: Text('${etaLabel(m)} from now')),
          ],
          onChanged: (v) => setState(() => _eta = v ?? 0),
        ),
        gap16,
        TextField(
          controller: _note,
          maxLength: 140,
          decoration: const InputDecoration(labelText: 'Note (optional)', hintText: 'Dal is on the stove, rotis next'),
        ),
        gap8,
        const FieldLabel('Photo (optional)'),
        gap8,
        if (_photo == null)
          OutlinedButton.icon(onPressed: _pick, icon: const Icon(Icons.photo_camera_outlined), label: const Text('Add a photo'))
        else
          Row(children: [
            ClipRRect(borderRadius: BorderRadius.circular(12), child: Image.memory(_photo!, width: 96, height: 96, fit: BoxFit.cover)),
            gap12,
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                TextButton(onPressed: _pick, child: const Text('Change photo')),
                TextButton(
                    onPressed: () => setState(() {
                          _photo = null;
                          _photoId = null;
                        }),
                    child: Text('Remove', style: TextStyle(color: c.danger))),
              ]),
            ),
          ]),
        gap16,
        if (_uploading) ...[const Hint('Uploading photo…'), gap8],
        AsyncButton(label: 'Send update', color: c.food, onPressed: s.canWrite ? _send : null),
      ],
    );
  }
}

// ------------------------------------------------------------------ delivery details

/// Where the food goes: the exact pin when shared, otherwise the poster's area.
({double lat, double lng, bool exact}) dropPoint(Post p) {
  final d = p.drop;
  return d != null && d.exact ? (lat: d.lat!, lng: d.lng!, exact: true) : (lat: p.lat, lng: p.lng, exact: false);
}

Widget _dropBox(BuildContext context, {required String head, required List<Widget> children}) {
  final c = context.c;
  return Container(
    margin: const EdgeInsets.only(top: 10),
    padding: const EdgeInsets.all(12),
    decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(14)),
    child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      Row(children: [Icon(Icons.place_outlined, size: 18, color: c.food), const SizedBox(width: 6), Expanded(child: FieldLabel(head))]),
      const SizedBox(height: 6),
      ...children,
    ]),
  );
}

Future<void> _copy(BuildContext context, String text) async {
  await Clipboard.setData(ClipboardData(text: text));
  if (context.mounted) showToast(context, 'Landmark copied');
}

/// Before a cook is chosen: the poster sees the delivery details they saved privately (myDropHTML).
class MyDropBox extends StatelessWidget {
  const MyDropBox({super.key, required this.post});
  final Post post;
  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post, d = p.myDrop;
    return _dropBox(context, head: 'Delivery details (private)', children: [
      if (d != null && d.landmark.isNotEmpty) Text(d.landmark, style: const TextStyle(fontWeight: FontWeight.w700)),
      Text(
        d == null
            ? 'No landmark yet. Add one so your cook can find you easily.'
            : '${d.exact ? 'Exact location saved' : 'Your area: ${p.area.isEmpty ? 'set in profile' : p.area}'}. Shared only with the cook you choose.',
        style: TextStyle(color: c.muted, fontSize: 13.5),
      ),
      ActRow(children: [
        smallButton(d != null ? 'Edit' : 'Add landmark', s.canWrite ? () => showDropEditSheet(context, p) : null, icon: Icons.edit_location_alt_outlined),
      ]),
    ]);
  }
}

/// After a cook is chosen: both see the delivery point; the cook gets directions (deliveryHTML).
class DeliveryBox extends StatelessWidget {
  const DeliveryBox({super.key, required this.post});
  final Post post;
  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post;
    if (p.status != 'accepted' && p.status != 'done') return const SizedBox.shrink();
    final isCook = p.helper == s.me.id, mine = p.by == s.me.id;
    if (!isCook && !mine) return const SizedBox.shrink();
    final muted = TextStyle(color: c.muted, fontSize: 13.5);
    if (p.isOrder && p.mode == 'pickup') {
      return _dropBox(context, head: 'Pickup order', children: [
        Text(
          isCook
              ? '${s.nameOf(p.by)} will pick it up from you. Share your exact address in chat.'
              : '${s.nameOf(p.helper)} will share the exact pickup address in chat.',
          style: muted,
        ),
      ]);
    }
    final d = p.drop, pt = dropPoint(p);
    final dist = isCook ? s.distToPoint(pt.lat, pt.lng) : null;
    final lm = d?.landmark ?? '';
    return _dropBox(context, head: isCook ? 'Deliver to ${s.nameOf(p.by)}' : 'Delivery details shared with ${s.nameOf(p.helper)}', children: [
      if (lm.isNotEmpty)
        Text(lm, style: const TextStyle(fontWeight: FontWeight.w700))
      else
        Text(isCook ? 'No landmark added yet. Ask in chat.' : 'No landmark added.', style: muted),
      Text('${pt.exact ? 'Exact delivery location' : 'Area: ${p.area.isEmpty ? 'nearby' : p.area}'}${dist != null ? ' · ${fmtKm(dist)} from you' : ''}', style: muted),
      ActRow(children: [
        FilledButton.icon(
          style: FilledButton.styleFrom(backgroundColor: c.food, foregroundColor: c.onKind('food'), minimumSize: const Size(40, 38), padding: const EdgeInsets.symmetric(horizontal: 14)),
          onPressed: () => showDeliverySheet(context, p),
          icon: const Icon(Icons.route_rounded, size: 18),
          label: Text(isCook ? 'Directions' : 'View map'),
        ),
        if (lm.isNotEmpty) smallButton('Copy', () => _copy(context, lm), icon: Icons.copy_rounded),
        if (mine && p.status == 'accepted') smallButton('Edit', s.canWrite ? () => showDropEditSheet(context, p) : null, icon: Icons.edit_location_alt_outlined),
      ]),
    ]);
  }
}

/// The delivery map: where the food goes, from the cook's kitchen, with Google Maps directions (deliverySheet).
Future<void> showDeliverySheet(BuildContext context, Post p) async {
  final s = AppStore.instance;
  if (p.kind != 'food' || (p.status != 'accepted' && p.status != 'done')) {
    showToast(context, errorWords['gone']!);
    return;
  }
  final isCook = p.helper == s.me.id;
  if (!isCook && p.by != s.me.id) return;
  final pt = dropPoint(p);
  final hp = isCook ? null : s.people[p.helper];
  final double? sLat = isCook ? s.me.lat : hp?.lat;
  final double? sLng = isCook ? s.me.lng : hp?.lng;
  final start = sLat != null && sLng != null ? (lat: sLat, lng: sLng) : null;
  final dist = start != null ? kmBetween(start.lat, start.lng, pt.lat, pt.lng) * 1.3 : null;
  final showStart = start != null && kmBetween(start.lat, start.lng, pt.lat, pt.lng) > 0.05;
  final kitchen = isCook ? 'You (kitchen)' : "${s.nameOf(p.helper)}'s kitchen";
  final lm = p.drop?.landmark ?? '';
  await showAppSheet<void>(context, builder: (ctx) {
    final c = ctx.c;
    return SheetBody(
      kind: 'food',
      title: isCook ? 'Delivery directions' : 'Delivery map',
      subtitle: '${p.title} for ${s.nameOf(p.by)}',
      children: [
        RouteMap(stops: [
          if (showStart) MapStop(start.lat, start.lng, color: const Color(0xFF1D7A4B), label: kitchen, icon: Icons.soup_kitchen_rounded),
          MapStop(pt.lat, pt.lng, color: c.food, label: 'Deliver to ${s.nameOf(p.by)}'),
        ]),
        gap12,
        Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Padding(
            padding: const EdgeInsets.only(top: 3),
            child: Container(width: 14, height: 14, decoration: BoxDecoration(color: c.food, shape: BoxShape.circle)),
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(lm.isNotEmpty ? lm : (pt.exact ? 'Exact delivery location' : (p.area.isEmpty ? 'Delivery area' : p.area)), style: const TextStyle(fontWeight: FontWeight.w700)),
              Text(
                '${pt.exact ? 'Exact location shared by ${s.nameOf(p.by)}' : 'Area only. Ask for the exact spot in chat.'}'
                '${dist != null ? ' · about ${fmtKm(dist)}, ${rideMinutes(dist)} min by bike' : ''}',
                style: TextStyle(color: c.muted, fontSize: 13.5),
              ),
            ]),
          ),
        ]),
        if (lm.isNotEmpty) ...[gap12, CopyRow(lm, label: 'Landmark')],
        gap16,
        FilledButton.icon(
          style: FilledButton.styleFrom(backgroundColor: c.food, foregroundColor: c.onKind('food')),
          onPressed: () => openLink(ctx, googleMapsDirections(pt.lat, pt.lng)),
          icon: const Icon(Icons.open_in_new_rounded),
          label: const Text('Open directions in Google Maps'),
        ),
        gap8,
        const Hint("Google Maps starts from your phone's current location and shows the road route."),
      ],
    );
  });
}

/// The poster adds or changes the delivery landmark and exact spot (dropEditSheet).
Future<void> showDropEditSheet(BuildContext context, Post p) async {
  final s = AppStore.instance;
  if (p.kind != 'food' || p.by != s.me.id) {
    showToast(context, errorWords['forbidden']!);
    return;
  }
  if (p.status != 'open' && p.status != 'accepted') {
    showToast(context, 'This order is already complete.');
    return;
  }
  if (!s.canWrite) {
    showToast(context, _viewOnly);
    return;
  }
  final outer = context;
  await showAppSheet<void>(context, builder: (_) => _DropEditSheet(post: p, outer: outer));
}

class _DropEditSheet extends StatefulWidget {
  const _DropEditSheet({required this.post, required this.outer});
  final Post post;
  final BuildContext outer;
  @override
  State<_DropEditSheet> createState() => _DropEditSheetState();
}

class _DropEditSheetState extends State<_DropEditSheet> {
  late final Drop? _cur = widget.post.status == 'accepted' ? widget.post.drop : widget.post.myDrop;
  late final _lm = TextEditingController(text: _cur?.landmark ?? '');
  late PinValue? _pin = _initialPin();

  PinValue? _initialPin() {
    final d = _cur;
    return d != null && d.exact ? PinValue(d.lat!, d.lng!) : null;
  }

  @override
  void dispose() {
    _lm.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final p = widget.post, s = AppStore.instance;
    final rd = readDrop(context, _lm.text, _pin);
    if (!rd.ok) return;
    final drop = rd.drop?.toJson() ?? const {'landmark': ''};
    final say = toaster(widget.outer);
    final r = await runAction(context, () => Api.instance.post('/posts/${p.id}/actions', {'action': 'drop', 'drop': drop}));
    if (r == null || !mounted) return;
    closeSheet(context);
    say(p.status == 'accepted' ? 'Updated for ${s.nameOf(p.helper)}' : 'Saved privately');
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = widget.post;
    return SheetBody(
      kind: 'food',
      title: 'Delivery details',
      subtitle: p.title,
      children: [
        TextField(
          controller: _lm,
          maxLength: 140,
          decoration: const InputDecoration(labelText: 'Landmark', hintText: 'Near Shell petrol pump, Block B, flat 302'),
        ),
        gap8,
        const FieldLabel('Exact location (optional)'),
        gap8,
        DropPinField(value: _pin, onChanged: (v) => setState(() => _pin = v)),
        gap8,
        Hint(p.status == 'accepted' ? 'This updates what ${s.nameOf(p.helper)} sees right away.' : 'Kept private. Shared only with the cook you choose.',
            icon: Icons.lock_outline_rounded),
        gap16,
        AsyncButton(label: 'Save', color: c.food, onPressed: s.canWrite ? _save : null),
      ],
    );
  }
}
