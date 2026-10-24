import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/geo.dart';
import '../../core/models.dart';
import '../../ui/widgets.dart';
import 'nearby_controller.dart';
import 'place_search.dart';

Future<void> showNearbySheet(BuildContext context) =>
    showAppSheet<void>(context, builder: (_) => const _NearbySheet());

class _NearbySheet extends StatefulWidget {
  const _NearbySheet();
  @override
  State<_NearbySheet> createState() => _NearbySheetState();
}

class _NearbySheetState extends State<_NearbySheet> {
  final _controller = NearbyService.instance.controller;
  Place? _selected;
  bool _busy = false;

  Future<void> _run(Future<void> Function() action) async {
    if (_busy) return;
    setState(() => _busy = true);
    try {
      await action();
    } on ApiException catch (e) {
      if (mounted) showToast(context, e.message);
    } on GpsException catch (e) {
      if (mounted) showToast(context, e.message);
    } on Object {
      if (mounted) {
        showToast(context, 'Could not update your area. Please try again.');
      }
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final me = context.store.me;
    return SheetBody(
      title: 'Nearby area',
      subtitle: me.area.isEmpty ? 'Choose where to browse' : me.area,
      children: [
        Text(
          'Automatic nearby area: ${me.nearby.mode == 'auto' ? 'On' : 'Off'}',
        ),
        gap8,
        ValueListenableBuilder<String>(
          valueListenable: _controller.status,
          builder: (_, value, _) => Text(value),
        ),
        gap8,
        const Hint(
          'Nearby results update while you use NeighborDoor. Location tracking stops when you leave the app. Your saved area and existing orders stay unchanged.',
        ),
        gap16,
        AsyncButton(
          label: 'Use my current location',
          icon: Icons.my_location_rounded,
          onPressed: _busy ? null : () => _run(_controller.useCurrentLocation),
        ),
        gap12,
        AsyncButton(
          label: 'Use saved area',
          outlined: true,
          icon: Icons.home_outlined,
          onPressed: _busy || !me.hasSavedLocation
              ? null
              : () => _run(() => _controller.choose()),
        ),
        gap16,
        IgnorePointer(
          ignoring: _busy,
          child: PlaceSearchField(
            label: 'Or search another area',
            hint: 'Type your area, sector or colony',
            nearLat: me.lat,
            nearLng: me.lng,
            showRecent: false,
            rememberSelection: false,
            onPick: (place) => setState(() => _selected = place),
          ),
        ),
        if (_selected != null) ...[
          gap12,
          Text(_selected!.areaLabel),
          gap8,
          AsyncButton(
            label: 'Use selected area',
            onPressed: _busy
                ? null
                : () => _run(
                    () => _controller.choose(
                      lat: _selected!.lat,
                      lng: _selected!.lng,
                      area: _selected!.areaLabel,
                    ),
                  ),
          ),
        ],
      ],
    );
  }
}
