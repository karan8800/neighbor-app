import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter_map/flutter_map.dart';
import 'package:latlong2/latlong.dart';

import '../../core/format.dart';
import '../../core/geo.dart';
import '../../core/json.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'map_bits.dart';
import 'map_selection.dart';
import 'place_search.dart';

/// The spot chosen on the map.
class PickedPlace {
  const PickedPlace({
    required this.lat,
    required this.lng,
    this.name = '',
    this.full = '',
  });
  final double lat, lng;
  final String name; // only when a name was asked for
  final String full; // address line, if known
}

/// Returns a user-facing error when a pinned spot violates [maxKm] relative to the saved profile point,
/// or null when allowed (including when [maxKm] is null for Food delivery addresses).
String? placeDistanceError({
  required double? homeLat,
  required double? homeLng,
  required double lat,
  required double lng,
  required double? maxKm,
  bool needName = false,
}) {
  if (homeLat == null || homeLng == null) return null;
  final d = kmBetween(homeLat, homeLng, lat, lng);
  if (maxKm != null && d > maxKm) {
    return 'That spot is ${fmtKm(d)} away. Pick a place within ${maxKm.round()} km.';
  }
  if (d < 0.05 && needName) {
    return "That's where you are. Move the map to your destination.";
  }
  return null;
}

/// Opens a full-screen map. Move the map so the pin sits on the exact spot.
///
/// [needName] asks for a short place name (destinations). [maxKm] limits how far from the
/// person's saved profile area the spot may be; pass `null` to allow any spot (e.g. Food delivery addresses).
Future<PickedPlace?> pickPlace(
  BuildContext context, {
  String title = 'Pick a location',
  double? startLat,
  double? startLng,
  bool needName = false,
  String name = '',
  double? maxKm = 60,
  bool zoomIn = true,
}) {
  return Navigator.of(context).push(
    MaterialPageRoute<PickedPlace>(
      fullscreenDialog: true,
      builder: (_) => _PlacePicker(
        title: title,
        startLat: startLat,
        startLng: startLng,
        needName: needName,
        name: name,
        maxKm: maxKm,
        zoomIn: zoomIn,
      ),
    ),
  );
}

class _PlacePicker extends StatefulWidget {
  const _PlacePicker({
    required this.title,
    this.startLat,
    this.startLng,
    required this.needName,
    required this.name,
    required this.maxKm,
    required this.zoomIn,
  });
  final String title, name;
  final double? startLat, startLng;
  final bool needName, zoomIn;
  final double? maxKm;

  @override
  State<_PlacePicker> createState() => _PlacePickerState();
}

class _PlacePickerState extends State<_PlacePicker> {
  final _map = MapController();
  late final TextEditingController _name = TextEditingController(
    text: widget.name,
  );
  final _paste = TextEditingController();
  late final MapSelection _selection;
  LatLng get _pin => LatLng(_selection.lat, _selection.lng);
  late double _zoom0;
  Place? get _place => _selection.place;
  bool get _looking => _selection.looking;
  bool _nameTouched = false, _gpsBusy = false, _searchFocused = false;

  AppStore get s => AppStore.instance;

  @override
  void initState() {
    super.initState();
    final me = s.me;
    late LatLng start;
    if (widget.startLat != null &&
        widget.startLng != null &&
        validGeoPoint(widget.startLat!, widget.startLng!) &&
        widget.startLat!.abs() <= 85.05112878) {
      start = LatLng(widget.startLat!, widget.startLng!);
      _zoom0 = widget.zoomIn ? 17 : 15;
    } else if (widget.maxKm != null &&
        me.hasLocation &&
        me.lat!.abs() <= 85.05112878) {
      start = LatLng(me.lat!, me.lng!);
      _zoom0 = 16;
    } else {
      start = const LatLng(22.6, 79.0); // overview, not a selected destination
      _zoom0 = 5;
    }
    _nameTouched = widget.name.trim().isNotEmpty;
    _selection = MapSelection(
      lat: start.latitude,
      lng: start.longitude,
      hasSelection: _zoom0 != 5,
    );
    _selection.addListener(_selectionChanged);
    if (_selection.hasSelection) {
      _selection.lookup();
    } else if (widget.maxKm == null) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && !_selection.hasSelection) unawaited(_gps(silent: true));
      });
    }
  }

  @override
  void dispose() {
    _selection.removeListener(_selectionChanged);
    _selection.dispose();
    _map.dispose();
    _name.dispose();
    _paste.dispose();
    super.dispose();
  }

  void _selectionChanged() {
    if (!mounted) return;
    if (widget.needName && !_nameTouched) {
      final r = _place;
      final n = r == null ? '' : (r.name.isNotEmpty ? r.name : r.label);
      _name.text = asStr(n, 60);
      _nameTouched = false;
    }
    setState(() {});
  }

  void _moveTo(double lat, double lng, [double? zoom]) {
    if (!validGeoPoint(lat, lng) || lat.abs() > 85.05112878) {
      showToast(
        context,
        'That point cannot be shown on this map. Choose a nearby place.',
      );
      return;
    }
    _selection.select(lat, lng);
    _map.move(_pin, zoom ?? (_map.camera.zoom < 17 ? 17 : _map.camera.zoom));
  }

  Future<void> _gps({bool silent = false}) async {
    setState(() => _gpsBusy = true);
    try {
      final moved = await _selection.locate(currentLocation);
      if (!mounted || !moved) return;
      _map.move(_pin, 18);
    } on GpsException catch (e) {
      if (mounted && !silent) showToast(context, e.message);
    } finally {
      if (mounted) setState(() => _gpsBusy = false);
    }
  }

  void _usePaste() {
    final parts = _paste.text
        .split(',')
        .map((x) => double.tryParse(x.trim()))
        .toList();
    if (parts.length != 2 ||
        parts[0] == null ||
        parts[1] == null ||
        asLat(parts[0]) == null ||
        asLng(parts[1]) == null) {
      showToast(context, 'Use this format: 28.42312, 77.33811');
      return;
    }
    FocusScope.of(context).unfocus();
    _moveTo(parts[0]!, parts[1]!, 18);
  }

  void _done() {
    if (!_selection.hasSelection) {
      showToast(
        context,
        'Search for a place, use GPS, or move the map to choose a spot.',
      );
      return;
    }
    final me = s.me;
    final err = placeDistanceError(
      homeLat: me.hasLocation ? me.lat : null,
      homeLng: me.hasLocation ? me.lng : null,
      lat: _pin.latitude,
      lng: _pin.longitude,
      maxKm: widget.maxKm,
      needName: widget.needName,
    );
    if (err != null) {
      showToast(context, err);
      return;
    }
    var name = '';
    if (widget.needName) {
      name = asStr(_name.text, 60);
      if (name.isEmpty) name = asStr(_place?.label, 60);
      if (name.isEmpty) {
        showToast(context, 'Give this place a short name');
        return;
      }
    }
    Navigator.of(context).pop(
      PickedPlace(
        lat: _pin.latitude,
        lng: _pin.longitude,
        name: name,
        full: _place?.full.isNotEmpty == true
            ? _place!.full
            : (_place?.label ?? ''),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final me = s.me;
    final d = widget.maxKm == null ? null : s.distToPoint(_pin.latitude, _pin.longitude);
    final distText = d == null ? '' : ' · ${fmtKm(d)} from you';
    final kb = MediaQuery.viewInsetsOf(context).bottom > 0;
    // While the keyboard is open there is little height left: typing in the search box shows only
    // the search and its suggestions over a thin map; typing in the panel below scrolls the panel.
    final searching = kb && _searchFocused;
    return Scaffold(
      appBar: AppBar(title: Text(widget.title)),
      body: SafeArea(
        top: false,
        child: LayoutBuilder(
          builder: (context, box) {
            final h = box.maxHeight;
            final listMax = searching ? h - 140 : (kb ? 0.0 : h * .25);
            final panelMax = kb ? math.max(0.0, h - 110) : h * .5;
            return Column(
              children: [
                Padding(
                  padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
                  child: Focus(
                    canRequestFocus: false,
                    skipTraversal: true,
                    onFocusChange: (f) {
                      if (f != _searchFocused) {
                        setState(() => _searchFocused = f);
                      }
                    },
                    child: PlaceSearchField(
                      label: 'Search a place, street or landmark',
                      nearLat: _pin.latitude,
                      nearLng: _pin.longitude,
                      maxListHeight: listMax,
                      onPick: (p) {
                        _moveTo(p.lat, p.lng, 17);
                        if (widget.needName) {
                          _name.text = p.name;
                          _nameTouched =
                              false; // a later moved pin must not retain this automatic place name
                        }
                        showToast(
                          context,
                          'Move the map to put the pin on the exact gate or building',
                        );
                      },
                    ),
                  ),
                ),
                Expanded(
                  child: Stack(
                    children: [
                      FlutterMap(
                        mapController: _map,
                        options: MapOptions(
                          initialCenter: _pin,
                          initialZoom: _zoom0,
                          maxZoom: 19,
                          onPositionChanged: (camera, _) {
                            final ctr = camera.center;
                            final lng = ((ctr.longitude + 180) % 360) - 180;
                            if ((ctr.latitude * 1e5).round() / 1e5 ==
                                    _selection.lat &&
                                (lng * 1e5).round() / 1e5 == _selection.lng) {
                              return;
                            }
                            _selection.select(ctr.latitude, lng);
                          },
                        ),
                        children: [
                          osmTiles(),
                          if (widget.maxKm != null && me.hasLocation)
                            CircleLayer(
                              circles: [
                                CircleMarker(
                                  point: LatLng(me.lat!, me.lng!),
                                  radius: 3000,
                                  useRadiusInMeter: true,
                                  color: Colors.transparent,
                                  borderColor: c.accent,
                                  borderStrokeWidth: 1.5,
                                ),
                                CircleMarker(
                                  point: LatLng(me.lat!, me.lng!),
                                  radius: 7,
                                  color: c.accent,
                                  borderColor: Colors.white,
                                  borderStrokeWidth: 2,
                                ),
                              ],
                            ),
                          osmAttribution(),
                        ],
                      ),
                      // the pin always sits in the middle; the map moves under it
                      IgnorePointer(
                        child: Center(
                          child: Padding(
                            padding: const EdgeInsets.only(bottom: 44),
                            child: Icon(
                              Icons.location_on_rounded,
                              size: 48,
                              color: c.food,
                              shadows: const [
                                Shadow(color: Colors.black45, blurRadius: 6),
                              ],
                            ),
                          ),
                        ),
                      ),
                      Positioned(
                        right: 12,
                        bottom: 12,
                        child: FloatingActionButton.small(
                          heroTag: 'pp-gps',
                          tooltip: 'Go to my current location',
                          onPressed: _gpsBusy ? null : () => unawaited(_gps()),
                          child: _gpsBusy
                              ? const SizedBox(
                                  width: 18,
                                  height: 18,
                                  child: CircularProgressIndicator(
                                    strokeWidth: 2,
                                  ),
                                )
                              : const Icon(Icons.my_location_rounded),
                        ),
                      ),
                    ],
                  ),
                ),
                if (!searching)
                  Container(
                    color: c.surface,
                    constraints: BoxConstraints(maxHeight: panelMax),
                    child: SingleChildScrollView(
                      padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Text(
                            _looking
                                ? 'Finding the address…'
                                : (_place == null
                                      ? 'Pinned spot'
                                      : (_place!.name.isNotEmpty
                                            ? _place!.name
                                            : _place!.label)),
                            style: const TextStyle(
                              fontWeight: FontWeight.w800,
                              fontSize: 16,
                            ),
                          ),
                          Text(
                            _place == null
                                ? '${_pin.latitude.toStringAsFixed(5)}, ${_pin.longitude.toStringAsFixed(5)}$distText'
                                : '${_place!.full.isNotEmpty ? _place!.full : _place!.sub}$distText',
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(color: c.muted),
                          ),
                          if (widget.needName) ...[
                            gap12,
                            TextField(
                              controller: _name,
                              maxLength: 60,
                              onChanged: (_) =>
                                  setState(() => _nameTouched = true),
                              decoration: const InputDecoration(
                                labelText: 'Place name',
                                hintText: 'e.g. Crown Mall main gate',
                                counterText: '',
                              ),
                            ),
                          ],
                          ExpansionTile(
                            tilePadding: EdgeInsets.zero,
                            title: Text(
                              'Paste coordinates instead',
                              style: TextStyle(color: c.muted, fontSize: 14),
                            ),
                            children: [
                              TextField(
                                controller: _paste,
                                keyboardType:
                                    const TextInputType.numberWithOptions(
                                      decimal: true,
                                      signed: true,
                                    ),
                                decoration: InputDecoration(
                                  labelText: 'Lat, Lng',
                                  hintText: '28.42312, 77.33811',
                                  suffixIcon: IconButton(
                                    icon: const Icon(Icons.check_rounded),
                                    onPressed: _usePaste,
                                  ),
                                ),
                                onSubmitted: (_) => _usePaste(),
                              ),
                              const Padding(
                                padding: EdgeInsets.only(top: 6),
                                child: Hint(
                                  'Long-press a spot in Google Maps to copy its coordinates.',
                                ),
                              ),
                              gap8,
                            ],
                          ),
                          if (!_looking &&
                              _place == null &&
                              _selection.hasSelection)
                            TextButton(
                              onPressed: _selection.lookup,
                              child: const Text('Retry finding the address'),
                            ),
                          FilledButton(
                            onPressed:
                                _looking &&
                                    widget.needName &&
                                    _name.text.trim().isEmpty
                                ? null
                                : _done,
                            child: const Text('Use this location'),
                          ),
                        ],
                      ),
                    ),
                  ),
              ],
            );
          },
        ),
      ),
    );
  }
}
