import 'package:flutter/material.dart';
import 'package:flutter_map/flutter_map.dart';
import 'package:latlong2/latlong.dart';

import '../../ui/widgets.dart';

/// OpenStreetMap tiles (free; light, fair use as per the OSM tile policy).
TileLayer osmTiles() => TileLayer(
      urlTemplate: 'https://tile.openstreetmap.org/{z}/{x}/{y}.png',
      userAgentPackageName: 'in.neighbor.app',
      maxZoom: 19,
    );

Widget osmAttribution() => RichAttributionWidget(
      showFlutterMapAttribution: false,
      attributions: [
        TextSourceAttribution('OpenStreetMap contributors',
            onTap: () => AppLinks.open(Uri.parse('https://www.openstreetmap.org/copyright'))),
      ],
    );

/// A stop on a small route map.
class MapStop {
  const MapStop(this.lat, this.lng, {required this.color, this.label = '', this.icon = Icons.place_rounded});
  final double lat, lng;
  final Color color;
  final String label;
  final IconData icon;
  LatLng get point => LatLng(lat, lng);
}

/// A read-only map with a few stops joined by a straight dashed line, zoomed to fit them.
class RouteMap extends StatelessWidget {
  const RouteMap({super.key, required this.stops, this.height = 240, this.line = true});
  final List<MapStop> stops;
  final double height;
  final bool line;

  @override
  Widget build(BuildContext context) {
    if (stops.isEmpty) return const SizedBox.shrink();
    final pts = stops.map((s) => s.point).toList();
    final fit = pts.length == 1
        ? null
        : CameraFit.bounds(bounds: LatLngBounds.fromPoints(pts), padding: const EdgeInsets.all(44), maxZoom: 17);
    return ClipRRect(
      borderRadius: BorderRadius.circular(16),
      child: SizedBox(
        height: height,
        child: FlutterMap(
          options: MapOptions(
            initialCenter: pts.first,
            initialZoom: 15,
            initialCameraFit: fit,
            interactionOptions: const InteractionOptions(flags: InteractiveFlag.pinchZoom | InteractiveFlag.drag | InteractiveFlag.doubleTapZoom),
          ),
          children: [
            osmTiles(),
            if (line && pts.length > 1)
              PolylineLayer(polylines: [
                Polyline(points: pts, color: stops.last.color.withValues(alpha: .85), strokeWidth: 4, pattern: StrokePattern.dashed(segments: const [10, 8])),
              ]),
            MarkerLayer(markers: [
              for (final s in stops)
                Marker(
                  point: s.point,
                  width: 40,
                  height: 40,
                  alignment: Alignment.topCenter,
                  child: Tooltip(message: s.label, child: Icon(s.icon, color: s.color, size: 40, shadows: const [Shadow(color: Colors.black38, blurRadius: 4)])),
                ),
            ]),
            osmAttribution(),
          ],
        ),
      ),
    );
  }
}

/// Opening links from places that have no BuildContext (map attribution).
class AppLinks {
  static Future<void> open(Uri uri) async {
    final ctx = navigatorKey.currentContext;
    if (ctx != null) await openLink(ctx, uri);
  }
}
