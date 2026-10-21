import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/geo.dart';
import '../../core/json.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../maps/place_picker.dart';
import '../maps/place_search.dart';
import 'bike_bits.dart';
import 'bike_card.dart';

/// The "Direct ride" tab: ask for a ride, my requests, and neighbors' ride requests.
class DirectRidePane extends StatelessWidget {
  const DirectRidePane({super.key});

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final mine = s.myPosts('bike').where((p) => !p.isOrder && p.seg == null).toList();
    final others = s.visibleOthers('bike').where((p) => !p.isOrder).toList();
    return Padding(
      padding: const EdgeInsets.symmetric(horizontal: 16),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        const _AskRideForm(),
        const SubHead('My requests', top: 24),
        if (mine.isEmpty)
          const EmptyState(title: 'You have no requests', icon: Icons.two_wheeler_rounded)
        else
          for (final p in mine) Padding(padding: const EdgeInsets.only(bottom: 12), child: BikeCard(key: ValueKey(p.id), post: p)),
        const SubHead('Requests from neighbors'),
        if (others.isEmpty)
          EmptyState(
            title: s.loaded ? 'No requests right now' : 'Connecting…',
            body: s.loaded ? "When a neighbor asks, it'll show up here." : null,
            icon: Icons.inbox_outlined,
          )
        else
          for (final p in others) Padding(padding: const EdgeInsets.only(bottom: 12), child: BikeCard(key: ValueKey(p.id), post: p)),
      ]),
    );
  }
}

/// The fare for the current pickup → destination (the website's bikePrice).
class _Price {
  _Price(this.key, this.value, this.road, this.rapido);
  final String key;
  int value;
  final double road;
  final int rapido;
}

/// The ride request form (bike parts of the website's askHTML and bindAskForm).
class _AskRideForm extends StatefulWidget {
  const _AskRideForm();
  @override
  State<_AskRideForm> createState() => _AskRideFormState();
}

class _AskRideFormState extends State<_AskRideForm> {
  final _fromCtl = TextEditingController();
  final _toCtl = TextEditingController();
  final _note = TextEditingController();
  RidePoint? _from; // null: my location
  RidePoint? _to;
  _Price? _price;
  String _when = whenOptions.first;
  bool _gpsBusy = false;
  bool _fromEmpty = true;

  AppStore get s => AppStore.instance;

  @override
  void initState() {
    super.initState();
    _fromCtl.addListener(_fromTyped);
    _toCtl.addListener(_toTyped);
  }

  @override
  void dispose() {
    _fromCtl.removeListener(_fromTyped);
    _toCtl.removeListener(_toTyped);
    _fromCtl.dispose();
    _toCtl.dispose();
    _note.dispose();
    super.dispose();
  }

  void _fromTyped() {
    if (!mounted || _gpsBusy) return;
    final t = _fromCtl.text;
    final f = _from;
    if (f != null && t != f.name) {
      setState(() {
        _from = null;
        _price = null;
      });
    }
    if (t.trim().isEmpty != _fromEmpty) setState(() => _fromEmpty = t.trim().isEmpty);
  }

  void _toTyped() {
    if (!mounted) return;
    final d = _to;
    if (d != null && _toCtl.text != d.name) {
      setState(() {
        _to = null;
        _price = null;
      });
    }
  }

  RidePoint? _pickup() {
    final f = _from;
    if (f != null) return f;
    final me = s.me;
    if (!me.hasLocation) return null;
    return RidePoint(name: me.area.isEmpty ? 'My location' : me.area, lat: me.lat!, lng: me.lng!);
  }

  /// Sets the pickup or the destination (the website's setPoint). Text first, then the value.
  bool _setPoint(String which, RidePoint pl) {
    final me = s.me;
    if (which == 'from' && me.hasLocation && kmBetween(me.lat!, me.lng!, pl.lat, pl.lng) > 10) {
      showToast(context, 'Pickup must be within 10 km of your area.');
      return false;
    }
    (which == 'to' ? _toCtl : _fromCtl).text = pl.name;
    setState(() {
      if (which == 'to') {
        _to = pl;
      } else {
        _from = pl;
      }
      _price = null;
    });
    return true;
  }

  void _clearFrom() {
    _fromCtl.text = '';
    setState(() {
      _from = null;
      _price = null;
    });
  }

  Future<void> _pickWith(String which, [RidePoint? place]) async {
    if (!s.me.hasLocation) {
      askForArea(context);
      return;
    }
    final start = place ?? (which == 'to' ? _to : _from);
    final res = await pickPlace(
      context,
      title: which == 'to' ? 'Set your destination' : 'Set your pickup point',
      startLat: start?.lat,
      startLng: start?.lng,
      name: start?.name ?? '',
      needName: true,
      maxKm: which == 'to' ? 60 : 10,
      zoomIn: start != null,
    );
    if (res == null || !mounted) return;
    _setPoint(which, RidePoint(name: res.name, sub: 'Pinned on map', lat: res.lat, lng: res.lng, exact: true));
  }

  Future<void> _gpsPickup() async {
    _gpsBusy = true;
    _fromCtl.text = findingText;
    try {
      final g = await currentLocation();
      final place = await Geo.reverse(g.lat, g.lng);
      if (!mounted) return;
      final String name;
      if (place != null && place.name.isNotEmpty && place.name != place.label) {
        name = clip('${place.name}, ${place.label}', 60);
      } else {
        name = place != null && place.label.isNotEmpty ? place.label : 'My current location';
      }
      _gpsBusy = false;
      // too far from my area: don't leave "Finding your location…" in the field
      if (!_setPoint('from', RidePoint(name: name, sub: g.accuracyText, lat: round5(g.lat), lng: round5(g.lng), exact: true))) _restoreFrom();
    } on GpsException catch (e) {
      if (!mounted) return;
      _restoreFrom();
      showToast(context, e.message);
    } on Object {
      // e.g. a location permission request already in progress
      if (!mounted) return;
      _restoreFrom();
      showToast(context, "Couldn't find your location. Try again.");
    } finally {
      _gpsBusy = false;
    }
  }

  /// Puts back the pickup's text after a failed GPS lookup.
  void _restoreFrom() {
    _gpsBusy = true;
    _fromCtl.text = _from?.name ?? '';
    _gpsBusy = false;
    final e = _fromCtl.text.trim().isEmpty;
    if (e != _fromEmpty) setState(() => _fromEmpty = e);
  }

  /// The fare for the chosen points; keeps the price I changed while the points stay the same.
  _Price? _fare(RidePoint? from, RidePoint? to) {
    if (from == null || to == null) {
      _price = null;
      return null;
    }
    final key = '${from.lat},${from.lng}>${to.lat},${to.lng}';
    final p = _price;
    if (p != null && p.key == key) return p;
    final road = roadKmFor(kmBetween(from.lat, from.lng, to.lat, to.lng));
    final fr = fareFor(road);
    return _price = _Price(key, fr.friend, road, fr.rapido);
  }

  void _step(int by) {
    final p = _price;
    if (p == null) return;
    setState(() => p.value = (p.value + by).clamp(10, 5000));
  }

  Future<void> _submit() async {
    if (!checkPostAllowed(context, 'bike')) return;
    final from = _pickup(), to = _to, price = _price;
    if (from == null) {
      askForArea(context);
      return;
    }
    if (to == null || price == null) {
      showToast(context, 'Choose where you want to go');
      return;
    }
    if (kmBetween(from.lat, from.lng, to.lat, to.lng) < 0.2) {
      showToast(context, 'Pickup and destination are the same place.');
      return;
    }
    final body = <String, dynamic>{
      'kind': 'bike',
      'title': '',
      'details': asStr(_note.text, 140),
      'price': price.value,
      'lat': from.lat,
      'lng': from.lng,
      'area': _from != null ? asStr(from.name, 60) : s.me.area,
      'toName': asStr(to.name, 60),
      'toLat': to.lat,
      'toLng': to.lng,
      'when': whenOptions.contains(_when) ? _when : 'Now',
    };
    final r = await runAction(context, () => Api.instance.post('/posts', body));
    if (r == null) return;
    lastPostAt = DateTime.now().millisecondsSinceEpoch;
    if (!mounted) return;
    _fromCtl.text = '';
    _toCtl.text = '';
    _note.clear();
    setState(() {
      _from = null;
      _to = null;
      _price = null;
      _when = whenOptions.first;
    });
    showToast(context, 'Request sent. Neighbors within ${AppConfig.radiusKm.round()} km can see it.');
  }

  @override
  Widget build(BuildContext context) {
    final st = context.store;
    final c = context.c;
    final me = st.me;
    final from = _pickup(), to = _to;
    final price = _fare(from, to);
    return BoxCard(
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        PlaceSearchField(
          controller: _fromCtl,
          label: 'Pickup',
          hint: 'Your location: ${me.area.isEmpty ? 'set your area' : me.area}',
          nearLat: me.lat,
          nearLng: me.lng,
          onPick: (p) => _setPoint('from', RidePoint(name: p.name, sub: p.sub, lat: p.lat, lng: p.lng)),
          actions: [
            if (_fromEmpty) ...[
              PlaceAction('Use my current location', Icons.my_location_rounded, _gpsPickup, sub: "Exact pickup from your phone's GPS"),
              PlaceAction('My area', Icons.home_outlined, _clearFrom, sub: me.area.isEmpty ? 'Your area' : me.area),
            ],
            PlaceAction('Choose on map', Icons.map_outlined, () => _pickWith('from'), sub: 'Drop a pin at the exact spot'),
          ],
        ),
        if (_from != null && _from!.sub.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 4, left: 4), child: Hint(_from!.sub)),
        gap12,
        PlaceSearchField(
          controller: _toCtl,
          label: 'Where to',
          hint: 'Search a place, metro, mall or area',
          nearLat: from?.lat,
          nearLng: from?.lng,
          onPick: (p) => _setPoint('to', RidePoint(name: p.name, sub: p.sub, lat: p.lat, lng: p.lng)),
          actions: [
            PlaceAction('Choose on map', Icons.map_outlined, () => _pickWith('to'), sub: 'Drop a pin at the exact spot'),
            PlaceAction('Paste coordinates', Icons.open_in_new_rounded, () => _pickWith('to'), sub: 'From Google Maps (long-press a spot)'),
          ],
        ),
        if (to != null) ...[
          gap8,
          Row(children: [
            Expanded(child: Text(to.exact ? 'Exact pin set' : 'Approximate spot for ${to.name}', style: TextStyle(color: c.muted, fontSize: 13.5))),
            TextButton.icon(
              onPressed: () => _pickWith('to', to),
              icon: const Icon(Icons.place_outlined, size: 18),
              label: Text(to.exact ? 'Move pin' : 'Adjust on map'),
            ),
          ]),
        ],
        if (price != null) ...[gap8, _FareBox(price: price, onStep: _step)],
        gap16,
        ChoiceChips<String>(label: 'When', options: whenOptions, value: _when, color: c.bike, onChanged: (v) => setState(() => _when = v)),
        gap16,
        TextField(
          controller: _note,
          maxLength: 140,
          decoration: const InputDecoration(labelText: 'Note for neighbors', hintText: 'I have my own helmet'),
        ),
        gap8,
        AsyncButton(label: 'Request a ride', color: c.bike, onPressed: st.canWrite ? _submit : null),
        gap8,
        Text(
          'Neighbors within ${AppConfig.radiusKm.round()} km will see your request. If nobody accepts in 30 minutes, '
          "it's removed and saved in your Order history, so you can post it again.",
          textAlign: TextAlign.center,
          style: TextStyle(color: c.muted, fontSize: 13),
        ),
      ]),
    );
  }
}

/// Approx. ride, the Rapido estimate, and the friend price with − / + (the website's fareBox).
class _FareBox extends StatelessWidget {
  const _FareBox({required this.price, required this.onStep});
  final _Price price;
  final ValueChanged<int> onStep;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final save = price.rapido - price.value;
    Widget line(String a, Widget b) => Padding(
          padding: const EdgeInsets.only(bottom: 4),
          child: Row(children: [Expanded(child: Text(a, style: TextStyle(color: c.muted))), b]),
        );
    const num = [FontFeature.tabularFigures()];
    return Container(
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(color: c.bike.withValues(alpha: .07), borderRadius: BorderRadius.circular(14), border: Border.all(color: c.bike.withValues(alpha: .35))),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        line('Approx. ride', Text('${price.road.toStringAsFixed(1)} km · ${rideMinutes(price.road)} min', style: const TextStyle(fontWeight: FontWeight.w600, fontFeatures: num))),
        line(
            'Rapido estimate',
            Text('₹${price.rapido}',
                style: TextStyle(color: c.muted, decoration: TextDecoration.lineThrough, fontWeight: FontWeight.w600, fontFeatures: num))),
        const SizedBox(height: 4),
        Row(children: [
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text('₹${price.value}', style: context.tt.headlineSmall?.copyWith(color: c.bike, fontFeatures: num)),
              Text(
                save > 0
                    ? 'You save ₹$save, your neighbor earns a little'
                    : save == 0
                        ? 'Same as Rapido'
                        : 'More than Rapido, your neighbor will be happy',
                style: TextStyle(color: c.muted, fontSize: 13),
              ),
            ]),
          ),
          IconButton.outlined(tooltip: '₹5 less', onPressed: price.value > 10 ? () => onStep(-5) : null, icon: const Icon(Icons.remove_rounded)),
          const SizedBox(width: 6),
          IconButton.outlined(tooltip: '₹5 more', onPressed: price.value < 5000 ? () => onStep(5) : null, icon: const Icon(Icons.add_rounded)),
        ]),
      ]),
    );
  }
}
