import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/geo.dart';
import '../../core/json.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../maps/place_search.dart';

/// Name, area (GPS or search, rounded to ~100 m) and UPI ID. [first] = the welcome step after
/// the first login, which can't be skipped.
class ProfileScreen extends StatefulWidget {
  const ProfileScreen({super.key, this.first = false, this.upi = true});
  final bool first;

  /// The food app has nobody to pay by UPI, so it hides that field; a saved UPI ID stays as it is.
  final bool upi;
  @override
  State<ProfileScreen> createState() => _ProfileScreenState();
}

class _ProfileScreenState extends State<ProfileScreen> {
  AppStore get s => AppStore.instance;
  late final TextEditingController _nick = TextEditingController(
    text: s.me.nick,
  );
  late final TextEditingController _upi = TextEditingController(text: s.me.upi);
  ({double lat, double lng, String area, String extra})? _chosen;
  String _status = '';
  int _selectionRevision = 0;

  @override
  void initState() {
    super.initState();
    final me = s.me;
    if (me.hasSavedLocation && !_needsAreaName(me.savedArea)) {
      _chosen = (
        lat: me.savedLat!,
        lng: me.savedLng!,
        area: me.savedArea,
        extra: ' (saved)',
      );
    }
  }

  @override
  void dispose() {
    _nick.dispose();
    _upi.dispose();
    super.dispose();
  }

  static bool _needsAreaName(String a) => a.isEmpty || a.startsWith('Pin ');

  void _set(double lat, double lng, String label, [String extra = '']) {
    _selectionRevision++;
    setState(
      () => _chosen = (
        lat: (lat * 1000).round() / 1000,
        lng: (lng * 1000).round() / 1000,
        area: label.isEmpty ? 'My area' : label,
        extra: extra,
      ),
    );
  }

  Future<void> _gps() async {
    final revision = ++_selectionRevision;
    setState(() => _status = 'Finding you…');
    try {
      final g = await currentLocation();
      if (!mounted || revision != _selectionRevision) return;
      final place = await Geo.reverse(g.lat, g.lng);
      if (!mounted || revision != _selectionRevision) return;
      _set(
        g.lat,
        g.lng,
        place?.areaLabel ?? '',
        g.accuracyText.isEmpty ? '' : ' · ${g.accuracyText}',
      );
      if (place == null && mounted) {
        showToast(
          context,
          "Location found. We couldn't get the area name right now; it will be added automatically.",
        );
      }
    } on GpsException catch (e) {
      if (mounted) showToast(context, e.message);
    } finally {
      if (mounted) setState(() => _status = '');
    }
  }

  Future<void> _save() async {
    final nick = asStr(_nick.text, 30);
    if (nick.isEmpty) {
      showToast(context, 'Enter your name');
      return;
    }
    if (s.reservedName(nick)) {
      showToast(
        context,
        'That name is reserved for the admin. Please use your own name.',
      );
      return;
    }
    var chosen = _chosen;
    if (chosen == null && s.me.hasSavedLocation) {
      chosen = (
        lat: s.me.savedLat!,
        lng: s.me.savedLng!,
        area: s.me.savedArea,
        extra: '',
      );
    }
    if (chosen == null) {
      showToast(context, 'Tap "Use my current location" or search your area');
      return;
    }
    final upi = _upi.text.trim();
    if (upi.isNotEmpty && !okUpi(upi)) {
      showToast(
        context,
        "That UPI ID doesn't look right. It should look like name@bank.",
      );
      return;
    }
    try {
      final session = Api.instance.token;
      final result = await Api.instance.patch('/me', {
        'nick': nick,
        'area': asStr(chosen.area, 60),
        'lat': chosen.lat,
        'lng': chosen.lng,
        'upi': upi,
      });
      if (session != null) s.applyNearbyMe(session, Me.parse(result));
      await s.refresh();
      if (!mounted) return;
      if (!widget.first) {
        Navigator.of(context).pop();
        showToast(context, 'Profile saved');
      }
    } on ApiException catch (e) {
      if (mounted) showToast(context, e.message);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final me = s.me;
    return Scaffold(
      appBar: AppBar(
        automaticallyImplyLeading: !widget.first,
        title: Text(widget.first ? 'Hello, Neighbor!' : 'Your profile'),
        actions: [
          if (widget.first)
            TextButton(
              onPressed: () => s.logout(),
              child: const Text('Log out'),
            ),
        ],
      ),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.fromLTRB(20, 4, 20, 32),
          children: [
            Text(
              widget.first
                  ? "You'll only see people within ${AppConfig.radiusKm.round()} km"
                  : 'Logged in as ${me.login}',
              style: TextStyle(color: c.muted),
            ),
            gap24,
            TextField(
              controller: _nick,
              maxLength: 30,
              textCapitalization: TextCapitalization.words,
              autofillHints: const [AutofillHints.givenName],
              decoration: const InputDecoration(
                labelText: 'Your name (neighbors see this)',
                hintText: 'e.g. Aman',
                counterText: '',
              ),
            ),
            gap16,
            const FieldLabel('Your saved area'),
            gap8,
            AsyncButton(
              label: 'Use my current location',
              icon: Icons.my_location_rounded,
              onPressed: _gps,
            ),
            gap12,
            PlaceSearchField(
              label: 'Or search your area',
              hint: 'Type your area, sector or colony',
              showRecent: false,
              nearLat: _chosen?.lat ?? me.savedLat,
              nearLng: _chosen?.lng ?? me.savedLng,
              onPick: (p) => _set(p.lat, p.lng, p.areaLabel),
            ),
            gap12,
            if (_status.isNotEmpty)
              Text(_status, style: TextStyle(color: c.muted)),
            if (_chosen != null)
              Banner2(
                color: c.accent,
                icon: Icons.place_rounded,
                child: Text.rich(
                  TextSpan(
                    children: [
                      TextSpan(
                        text: _chosen!.area,
                        style: const TextStyle(fontWeight: FontWeight.w800),
                      ),
                      TextSpan(text: _chosen!.extra),
                    ],
                  ),
                ),
              ),
            gap8,
            const Hint(
              'Your location is rounded to about 100 m, so neighbors never see your exact home.',
              icon: Icons.shield_outlined,
            ),
            if (widget.upi) ...[
              gap24,
              TextField(
                controller: _upi,
                maxLength: 100,
                autocorrect: false,
                keyboardType: TextInputType.emailAddress,
                decoration: const InputDecoration(
                  labelText: 'UPI ID to receive payments (optional)',
                  hintText: 'yourname@okaxis',
                  counterText: '',
                ),
              ),
              gap8,
              const Hint(
                'Neighbors you deal with can see your UPI ID so they can pay you. Never share bank passwords, PINs or OTPs. No one from NeighborDoor will ask for them.',
              ),
            ],
            gap24,
            AsyncButton(
              label: widget.first ? 'Get started' : 'Save',
              onPressed: _save,
            ),
          ],
        ),
      ),
    );
  }
}
