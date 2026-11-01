import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/geo.dart';
import '../../core/json.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/nav.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../chats/chat_screen.dart';
import '../maps/place_picker.dart';
import '../maps/place_search.dart';
import '../share/share_sheet.dart';
import 'bike_bits.dart';
import 'bike_card.dart';
import 'rides_api.dart';

const _viewOnly = 'You can only view this page right now.';

/// Segmented-ride invites waiting for my yes or no (the number on the tab).
List<Post> segInvites(AppStore s) => s.posts.values.where((p) => p.seg != null && p.status == 'open' && p.invite == s.me.id && !s.expired(p)).toList()
  ..sort((a, b) => a.seg!.pickAt.compareTo(b.seg!.pickAt));

/// The "Segmented ride" tab (the website's segHTML, bindSeg, refreshSeg and the drawing functions).
class SegRidePane extends StatefulWidget {
  const SegRidePane({super.key, required this.rides});
  final Rides rides;
  @override
  State<SegRidePane> createState() => _SegRidePaneState();
}

class _SegRidePaneState extends State<SegRidePane> {
  final _plansKey = GlobalKey();
  final _mineKey = GlobalKey();

  // "Where do you want to go?"
  final _fromCtl = TextEditingController();
  final _toCtl = TextEditingController();
  final _sgWhen = WhenChoice();
  RidePoint? _segFrom, _segTo;
  int _flex = 30;
  bool _save = true;

  // "Riding somewhere today?"
  final _tpCtl = TextEditingController();
  final _tpNote = TextEditingController();
  final _tpWhen = WhenChoice();
  RidePoint? _tpTo;
  String _veh = 'bike';
  int _seats = 2;
  int _detour = 3;

  final Set<TextEditingController> _busy = {};
  final Map<TextEditingController, bool> _empty = {};

  Rides get rides => widget.rides;
  AppStore get s => AppStore.instance;

  @override
  void initState() {
    super.initState();
    for (final ctl in [_fromCtl, _toCtl, _tpCtl]) {
      _empty[ctl] = true;
      ctl.addListener(() => _typed(ctl));
    }
  }

  @override
  void dispose() {
    for (final ctl in [_fromCtl, _toCtl, _tpCtl, _tpNote]) {
      ctl.dispose();
    }
    _sgWhen.dispose();
    _tpWhen.dispose();
    super.dispose();
  }

  RidePoint? _get(TextEditingController ctl) => ctl == _fromCtl ? _segFrom : (ctl == _toCtl ? _segTo : _tpTo);

  void _set(TextEditingController ctl, RidePoint? v) {
    setState(() {
      if (ctl == _fromCtl) {
        _segFrom = v;
      } else if (ctl == _toCtl) {
        _segTo = v;
      } else {
        _tpTo = v;
      }
    });
  }

  // typing in a place field forgets the place chosen before (the website's input → onSet(null))
  void _typed(TextEditingController ctl) {
    if (!mounted || _busy.contains(ctl)) return;
    final v = _get(ctl);
    if (v != null && ctl.text != v.name) _set(ctl, null);
    final e = ctl.text.trim().isEmpty;
    if (_empty[ctl] != e) setState(() => _empty[ctl] = e);
  }

  /// A place chosen in a field: text first, then the value (the website's bindPlace `set`).
  void _place(TextEditingController ctl, RidePoint pl) {
    ctl.text = pl.name;
    _set(ctl, pl);
  }

  Future<void> _pickMap(TextEditingController ctl, String title, double maxKm) async {
    if (!s.me.hasLocation) {
      askForArea(context);
      return;
    }
    final res = await pickPlace(context, title: title, needName: true, maxKm: maxKm, zoomIn: false);
    if (res == null || !mounted) return;
    _place(ctl, RidePoint(name: res.name, lat: res.lat, lng: res.lng, exact: true));
  }

  Future<void> _gps(TextEditingController ctl) async {
    _busy.add(ctl);
    ctl.text = findingText;
    try {
      final g = await currentLocation();
      final place = await Geo.reverse(g.lat, g.lng);
      if (!mounted) return;
      final name = clip(place != null && place.label.isNotEmpty ? place.label : 'My current location', 60);
      _busy.remove(ctl);
      _place(ctl, RidePoint(name: name, lat: round5(g.lat), lng: round5(g.lng), exact: true));
    } on GpsException catch (e) {
      if (!mounted) return;
      ctl.text = '';
      _busy.remove(ctl);
      _set(ctl, null);
      showToast(context, e.message);
    } on Object {
      // e.g. a location permission request already in progress
      if (!mounted) return;
      ctl.text = '';
      _busy.remove(ctl);
      _set(ctl, null);
      showToast(context, "Couldn't find your location. Try again.");
    } finally {
      _busy.remove(ctl);
    }
  }

  void _myArea(TextEditingController ctl) {
    ctl.text = '';
    _set(ctl, null);
  }

  /// The website's bindPlace: type-ahead, GPS and "my area" (for a start), and "choose on map".
  Widget _placeField(TextEditingController ctl, {required String label, required String hint, required String title, required double maxKm, bool allowGps = false, RidePoint? near}) {
    final me = s.me;
    final nLat = near?.lat ?? me.lat, nLng = near?.lng ?? me.lng;
    return PlaceSearchField(
      controller: ctl,
      label: label,
      hint: hint,
      nearLat: nLat,
      nearLng: nLng,
      onPick: (p) => _place(ctl, RidePoint(name: p.name, sub: p.sub, lat: p.lat, lng: p.lng)),
      actions: [
        if (allowGps && _empty[ctl] == true) ...[
          PlaceAction('Use my current location', Icons.my_location_rounded, () => _gps(ctl), sub: "From your phone's GPS"),
          PlaceAction('My area', Icons.home_outlined, () => _myArea(ctl), sub: me.area.isEmpty ? 'Your area' : me.area),
        ],
        PlaceAction('Choose on map', Icons.map_outlined, () => _pickMap(ctl, title, maxKm), sub: 'Drop a pin at the exact spot'),
      ],
    );
  }

  void _scrollTo(GlobalKey key, [Duration delay = const Duration(milliseconds: 50)]) {
    Future<void>.delayed(delay, () {
      final ctx = key.currentContext;
      if (ctx != null && ctx.mounted) Scrollable.ensureVisible(ctx, duration: const Duration(milliseconds: 350), alignment: 0.02);
    });
  }

  Map<String, dynamic> _pt(RidePoint p) => {'lat': p.lat, 'lng': p.lng, 'name': p.name};

  // ---------------------------------------------------------------- actions

  Future<void> _findRides() async {
    if (!s.me.hasLocation) {
      askForArea(context);
      return;
    }
    final to = _segTo;
    if (to == null) {
      showToast(context, 'Choose where you want to go');
      return;
    }
    final when = _sgWhen.read('at');
    if (when == null) {
      showToast(context, 'Pick a time');
      return;
    }
    final from = _segFrom;
    final q = <String, dynamic>{'from': from == null ? null : _pt(from), 'to': _pt(to), ...when, 'flex': _flex};
    final r = await runAction(context, () => Api.instance.post('/rides/plan', {...q, 'save': _save}), refresh: false);
    if (r == null || !mounted) return;
    rides.setPlans(PlanResult.parse(r), q);
    rides.load();
    _scrollTo(_plansKey);
  }

  Future<void> _book(RidePlan pl) async {
    if (!s.canWrite) {
      showToast(context, _viewOnly);
      return;
    }
    final q = rides.query;
    if (q == null) return;
    final r = await runAction(context, () => Api.instance.post('/rides/book', {...q, 'trips': [for (final l in pl.legs) l.trip]}));
    if (r == null || !mounted) return;
    rides.setPlans(null, null);
    rides.load();
    showToast(context, pl.legs.length == 1 ? 'Requested! The rider will accept or reply in chat.' : 'Requested all ${pl.legs.length} rides. Each rider will accept their part.');
    _scrollTo(_mineKey, const Duration(milliseconds: 400));
  }

  Future<void> _stopWant() async {
    final r = await runAction(context, () => Api.instance.delete('/rides/want'), refresh: false);
    if (r == null || !mounted) return;
    rides.clearWant();
    showToast(context, "Okay, we won't look for rides for that search.");
  }

  Future<void> _shareTrip() async {
    if (!s.me.hasLocation) {
      askForArea(context);
      return;
    }
    final to = _tpTo;
    if (to == null) {
      showToast(context, "Choose where you're going");
      return;
    }
    final when = _tpWhen.read('departAt');
    if (when == null) {
      showToast(context, "Pick when you're leaving");
      return;
    }
    final car = _veh == 'car';
    final body = <String, dynamic>{
      'to': _pt(to),
      ...when,
      'vehicle': car ? 'car' : 'bike',
      'seats': car ? _seats : 1,
      'detourKm': _detour,
      'note': asStr(_tpNote.text, 140),
    };
    final r = await runAction(context, () => Api.instance.post('/trips', body));
    if (r == null || !mounted) return;
    _tpCtl.text = '';
    _tpNote.clear();
    _tpWhen.reset();
    setState(() {
      _tpTo = null;
      _veh = 'bike';
      _seats = 2;
      _detour = 3;
    });
    final m = asInt(r['matches'], 0, 0);
    showToast(
        context,
        m > 0
            ? 'Shared! $m ${m == 1 ? 'neighbor is' : 'neighbors are'} going your way. Offer them a ride below.'
            : 'Shared! Neighbors on your way can now ask to ride along.');
    rides.load();
  }

  Future<void> _deleteTrip(RideTrip t) async {
    final r = await runAction(context, () => Api.instance.delete('/trips/${Uri.encodeComponent(t.id)}'), success: 'Trip removed');
    if (r != null) rides.load();
  }

  Future<void> _offerTrip(RideTrip t, RideMatch m) async {
    if (!s.canWrite) {
      showToast(context, _viewOnly);
      return;
    }
    final r = await runAction(context, () => Api.instance.post('/trips/${Uri.encodeComponent(t.id)}/offer', {'want': m.want}),
        success: "Offer sent. They'll get it in chat and can accept.");
    if (r != null) rides.load();
  }

  Future<void> _respond(Post p, bool accept) => runAction(context, () => Api.instance.post('/posts/${p.id}/respond', {'accept': accept}),
      success: accept ? 'Confirmed! The chat and route map are on the ride card.' : "Declined. They'll look for another ride.");

  // ---------------------------------------------------------------- build

  @override
  Widget build(BuildContext context) {
    final st = context.store;
    final c = context.c;
    final me = st.me;
    final w = st.canWrite;
    final area = me.area.isEmpty ? 'set your area' : me.area;
    return ListenableBuilder(
      listenable: rides,
      builder: (ctx, _) => Padding(
        padding: const EdgeInsets.symmetric(horizontal: 16),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          const _Hero(),
          ..._invites(st),
          KeyedSubtree(key: _mineKey, child: _mine(st)),
          gap16,
          BoxCard(
            child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
              Text('Where do you want to go?', style: context.tt.titleMedium?.copyWith(fontWeight: FontWeight.w800)),
              gap12,
              _placeField(_fromCtl, label: 'From', hint: 'Your location: $area', title: 'Where are you starting from?', maxKm: 15, allowGps: true),
              gap12,
              _placeField(_toCtl, label: 'Where to', hint: 'Search a place, metro, station or area', title: 'Where do you want to go?', maxKm: 200, near: _segFrom),
              gap16,
              WhenField(choice: _sgWhen),
              gap16,
              ChoiceChips<int>(
                label: 'I can wait up to',
                options: const [15, 30, 60, 120],
                value: _flex,
                labelOf: (v) => const {15: '15 min', 30: '30 min', 60: '1 hour', 120: '2 hours'}[v]!,
                color: c.bike,
                onChanged: (v) => setState(() => _flex = v),
              ),
              CheckboxListTile(
                contentPadding: EdgeInsets.zero,
                controlAffinity: ListTileControlAffinity.leading,
                value: _save,
                onChanged: (v) => setState(() => _save = v ?? false),
                title: const Text('Tell me when a ride going my way appears'),
              ),
              AsyncButton(label: 'Find rides', color: c.bike, onPressed: w ? _findRides : null),
            ]),
          ),
          KeyedSubtree(key: _plansKey, child: _plans(rides.plans)),
          if (rides.want != null) _want(rides.want!),
          gap16,
          _drive(st),
        ]),
      ),
    );
  }

  // ---------------------------------------------------------------- invites (refreshSeg)

  List<Widget> _invites(AppStore st) {
    final c = context.c;
    final inv = segInvites(st);
    if (inv.isEmpty) return const [];
    final w = st.canWrite;
    return [
      const SubHead('Waiting for your answer'),
      for (final p in inv)
        Padding(
          padding: const EdgeInsets.only(bottom: 12),
          child: Builder(builder: (ctx) {
            final g = p.seg!;
            final driverOffer = g.offeredBy.isNotEmpty;
            final other = driverOffer ? g.driver : p.by;
            return BoxCard(
              border: c.bike.withValues(alpha: .5),
              child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
                Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Avatar(other),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                      Text.rich(TextSpan(children: [
                        TextSpan(text: st.nameOf(other), style: const TextStyle(fontWeight: FontWeight.w800)),
                        TextSpan(text: driverOffer ? ' can take you on their ${vehWord(g.vehicle)}' : ' wants to ride with you'),
                      ])),
                      Text('${p.area} → ${p.toName}', style: TextStyle(color: c.muted, fontSize: 13.5)),
                      Text(
                        'Pick-up ${clock(g.pickAt)} · ${kmNum(p.roadKm)} km · ${driverOffer ? 'pay' : 'earn'} ${inr(p.price)}'
                        '${driverOffer ? '' : ' · on your way to ${g.tripTo}'}',
                        style: TextStyle(color: c.muted, fontSize: 13.5),
                      ),
                    ]),
                  ),
                ]),
                gap12,
                Wrap(spacing: 8, runSpacing: 8, children: [
                  AsyncButton(label: 'Accept', small: true, expand: false, color: c.bike, onPressed: w ? () => _respond(p, true) : null),
                  AsyncButton(label: 'Decline', small: true, expand: false, outlined: true, onPressed: w ? () => _respond(p, false) : null),
                  AsyncButton(
                    label: 'Chat',
                    icon: Icons.chat_bubble_outline_rounded,
                    small: true,
                    expand: false,
                    outlined: true,
                    onPressed: () => openChat(ctx, postId: p.id, helperId: driverOffer ? g.driver : (st.me.id ?? '')),
                  ),
                ]),
              ]),
            );
          }),
        ),
    ];
  }

  // ---------------------------------------------------------------- my journeys and rides I'm giving

  Widget _mine(AppStore st) {
    final c = context.c;
    final me = st.me.id;
    final legs = st.posts.values.where((p) => p.seg != null).toList();
    bool live(Post p) => p.status == 'accepted' || st.recentDone(p);
    final mine = legs.where((p) => p.by == me && ((p.status == 'open' && !st.expired(p) && p.invite != me) || live(p))).toList()
      ..sort((a, b) => a.seg!.pickAt.compareTo(b.seg!.pickAt));
    final plans = <String, List<Post>>{};
    for (final p in mine) {
      plans.putIfAbsent(p.seg!.plan, () => []).add(p);
    }
    final giving = legs.where((p) => p.helper == me && p.by != me && live(p)).toList()..sort((a, b) => a.seg!.pickAt.compareTo(b.seg!.pickAt));
    if (plans.isEmpty && giving.isEmpty) return const SizedBox.shrink();
    final w = st.canWrite;

    Widget openRow(Post p) {
      final g = p.seg!;
      return BoxCard(
        padding: const EdgeInsets.all(12),
        child: Row(children: [
          Pill('Part ${g.i + 1}/${g.n}', color: c.bike),
          const SizedBox(width: 10),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text('${p.area} → ${p.toName}', style: const TextStyle(fontWeight: FontWeight.w700)),
              Text('${clock(g.pickAt)} · ${inr(p.price)} · waiting for ${st.nameOf(g.driver)} to accept', style: TextStyle(color: c.muted, fontSize: 13)),
            ]),
          ),
          IconButton(
            tooltip: 'Chat',
            icon: const Icon(Icons.chat_bubble_outline_rounded),
            onPressed: g.driver.isEmpty ? null : () => openChat(context, postId: p.id, helperId: g.driver),
          ),
          AsyncButton(label: 'Cancel', small: true, expand: false, outlined: true, onPressed: w ? () => postAction(context, p, 'close', 'Request removed') : null),
        ]),
      );
    }

    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      if (plans.isNotEmpty) ...[
        const SubHead('Your journeys'),
        for (final ps in plans.values)
          Container(
            margin: const EdgeInsets.only(bottom: 12),
            padding: const EdgeInsets.only(left: 10),
            decoration: BoxDecoration(border: Border(left: BorderSide(color: c.bike.withValues(alpha: .5), width: 3))),
            child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
              for (var i = 0; i < ps.length; i++) ...[
                if (i > 0) gap8,
                ps[i].status == 'open' ? openRow(ps[i]) : BikeCard(key: ValueKey(ps[i].id), post: ps[i]),
              ],
            ]),
          ),
      ],
      if (giving.isNotEmpty) ...[
        const SubHead("Rides you're giving"),
        for (final p in giving) Padding(padding: const EdgeInsets.only(bottom: 12), child: BikeCard(key: ValueKey(p.id), post: p)),
      ],
    ]);
  }

  // ---------------------------------------------------------------- plans (drawPlans)

  Widget _plans(PlanResult? r) {
    if (r == null) return const SizedBox.shrink();
    final c = context.c;
    final st = context.store;
    final head = Padding(
      padding: const EdgeInsets.only(top: 16, bottom: 10),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text('${r.fromName} → ${r.toName}', style: context.tt.titleMedium?.copyWith(fontWeight: FontWeight.w800)),
        Text('${kmNum(r.directKm)} km · a bike taxi would cost about ${inr(r.cabFare)}', style: TextStyle(color: c.muted)),
      ]),
    );
    if (r.plans.isEmpty) {
      return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        head,
        BoxCard(
          child: EmptyState(
            title: 'No neighbor is going that way yet',
            body: r.saved
                ? "Your search is saved. We'll tell you as soon as someone shares a trip on your way."
                : 'Try a later time, a longer wait, or book a direct ride.',
            actions: [
              FilledButton(
                style: FilledButton.styleFrom(backgroundColor: c.bike, foregroundColor: c.onKind('bike')),
                onPressed: () => AppNav.instance.setSub('bike', 'direct'),
                child: const Text('Book a direct ride'),
              ),
            ],
          ),
        ),
      ]);
    }
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      head,
      for (final pl in r.plans) Padding(padding: const EdgeInsets.only(bottom: 12), child: _planCard(r, pl, st.canWrite)),
    ]);
  }

  Widget _planCard(PlanResult r, RidePlan pl, bool w) {
    final c = context.c;
    final legs = pl.legs, n = legs.length;
    final left = pl.leftKm * 1.3;
    Color col(int k) => k.isOdd ? c.accent : c.bike;
    final small = TextStyle(color: c.muted, fontSize: 13);
    Widget dot(Color color) => Container(width: 12, height: 12, margin: const EdgeInsets.only(top: 4, right: 10), decoration: BoxDecoration(color: color, shape: BoxShape.circle));

    final rows = <Widget>[];
    for (var k = 0; k < n; k++) {
      final l = legs[k];
      if (k > 0) {
        final wait = ((l.pickAt - legs[k - 1].dropAt) / 60000).round();
        rows.add(Padding(
          padding: const EdgeInsets.symmetric(vertical: 6),
          child: Row(children: [
            Icon(Icons.sync_alt_rounded, size: 16, color: c.muted),
            const SizedBox(width: 6),
            Flexible(child: Text('Change rides${wait > 0 ? ' · wait about $wait min' : ''}', style: small.copyWith(fontWeight: FontWeight.w600))),
          ]),
        ));
      }
      final drop = l.drop;
      rows.add(Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        dot(col(k)),
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text("${clock(l.pickAt)} · ${l.name.isEmpty ? 'Neighbor' : l.name}'s ${vehWord(l.vehicle)}", style: const TextStyle(fontWeight: FontWeight.w700)),
            Wrap(children: [
              Text('${k > 0 ? 'From the change point' : 'Pick-up at your start'} → ', style: small),
              if (l.door || drop == null)
                Text(l.door ? r.toName : 'a point on the way', style: small)
              else
                GeoName(lat: drop.lat, lng: drop.lng, fallback: 'a point on the way', style: small),
            ]),
            Text("${kmNum(l.km)} km · ${inr(l.fare)} · they're going to ${l.tripTo}", style: small),
          ]),
        ),
      ]));
      rows.add(gap8);
    }
    rows.add(pl.complete
        ? Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
            dot(c.ok),
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text(r.toName, style: const TextStyle(fontWeight: FontWeight.w700)),
                Text('around ${clock(pl.arriveAt)}', style: small),
              ]),
            ),
          ])
        : Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
            dot(c.line),
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text('${kmNum(pl.leftKm)} km still to go', style: const TextStyle(fontWeight: FontWeight.w700)),
                Text('Book a direct ride from there, or wait: more neighbors may share trips.', style: small),
              ]),
            ),
          ]));

    return BoxCard(
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Row(children: [
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text('${n == 1 ? '1 ride' : '$n rides'} · ${inr(pl.fare)}', style: context.tt.titleMedium?.copyWith(fontWeight: FontWeight.w800)),
              Text('${pl.complete ? 'Reach' : 'Get closer'} by ${clock(pl.arriveAt)}', style: TextStyle(color: c.muted)),
            ]),
          ),
          if (pl.save > 0) Pill('Save ${inr(pl.save)}', color: c.ok),
        ]),
        gap12,
        ClipRRect(
          borderRadius: BorderRadius.circular(99),
          child: SizedBox(
            height: 8,
            child: Row(children: [
              for (var k = 0; k < n; k++)
                Expanded(
                  flex: (legs[k].km.clamp(0.1, 999) * 10).round(),
                  child: Container(margin: EdgeInsets.only(right: k < n - 1 || left > 0.1 ? 2 : 0), color: col(k)),
                ),
              if (left > 0.1) Expanded(flex: (left * 10).round().clamp(1, 99990), child: Container(color: c.line)),
            ]),
          ),
        ),
        gap12,
        ...rows,
        gap12,
        AsyncButton(label: n == 1 ? 'Request this ride' : 'Request these $n rides', color: c.bike, onPressed: w ? () => _book(pl) : null),
      ]),
    );
  }

  // ---------------------------------------------------------------- saved search (drawWant)

  Widget _want(RideWant wt) {
    final c = context.c;
    return Padding(
      padding: const EdgeInsets.only(top: 12),
      child: BoxCard(
        color: c.bike.withValues(alpha: .07),
        border: c.bike.withValues(alpha: .35),
        padding: const EdgeInsets.all(12),
        child: Row(children: [
          Icon(Icons.notifications_active_outlined, color: c.bike),
          const SizedBox(width: 10),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text('${wt.fromName} → ${wt.toName}', style: const TextStyle(fontWeight: FontWeight.w700)),
              Text("Around ${clock(wt.at)}, waiting up to ${wt.flex} min. We'll tell you when a ride going your way appears.",
                  style: TextStyle(color: c.muted, fontSize: 13)),
            ]),
          ),
          const SizedBox(width: 8),
          AsyncButton(label: 'Stop', small: true, expand: false, outlined: true, onPressed: _stopWant),
        ]),
      ),
    );
  }

  // ---------------------------------------------------------------- share my trip + my trips (drawTrips)

  Widget _drive(AppStore st) {
    final c = context.c;
    final w = st.canWrite;
    return BoxCard(
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Text('Riding somewhere today?', style: context.tt.titleMedium?.copyWith(fontWeight: FontWeight.w800)),
        const SizedBox(height: 4),
        Text("Share where you're going. Neighbors on your way can ride along part of it: you earn for petrol, they save.", style: TextStyle(color: c.muted)),
        gap16,
        _placeField(_tpCtl, label: "I'm going to", hint: 'Office, station, mall, another city…', title: 'Where are you going?', maxKm: 200),
        gap16,
        WhenField(choice: _tpWhen),
        gap16,
        ChoiceChips<String>(
          label: 'On my',
          options: const ['bike', 'car'],
          value: _veh,
          labelOf: (v) => v == 'car' ? 'Car' : 'Bike',
          color: c.bike,
          onChanged: (v) => setState(() => _veh = v),
        ),
        if (_veh == 'car') ...[
          gap16,
          ChoiceChips<int>(label: 'Free seats', options: const [1, 2, 3, 4], value: _seats, color: c.bike, onChanged: (v) => setState(() => _seats = v)),
        ],
        gap16,
        ChoiceChips<int>(
          label: 'I can go out of my way',
          options: const [1, 2, 3, 5],
          value: _detour,
          labelOf: (v) => 'Up to $v km',
          color: c.bike,
          onChanged: (v) => setState(() => _detour = v),
        ),
        gap16,
        TextField(
          controller: _tpNote,
          maxLength: 140,
          decoration: const InputDecoration(labelText: 'Note (optional)', hintText: 'Leaving from the main gate'),
        ),
        gap8,
        AsyncButton(label: 'Share my trip', color: c.bike, onPressed: w ? _shareTrip : null),
        if (rides.trips.isNotEmpty) ...[
          const SubHead('Your trips'),
          for (final t in rides.trips) Padding(padding: const EdgeInsets.only(bottom: 10), child: _trip(t, w)),
        ],
      ]),
    );
  }

  Widget _trip(RideTrip t, bool w) {
    final c = context.c;
    final ms = t.matches;
    final small = TextStyle(color: c.muted, fontSize: 13);
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(14)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Row(children: [
          Icon(t.vehicle == 'car' ? Icons.directions_car_rounded : Icons.two_wheeler_rounded, color: c.bike),
          const SizedBox(width: 10),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text('To ${t.toName}', style: const TextStyle(fontWeight: FontWeight.w800)),
              Text(
                'Leaving ${clock(t.departAt)} · ${t.seatsLeft}/${t.seats} ${t.seats == 1 ? 'seat' : 'seats'} free · up to ${kmNum(t.detourKm)} km out of your way',
                style: small,
              ),
            ]),
          ),
          const SizedBox(width: 4),
          if (canShareTrip(t.departAt, context.store.nowMs)) ShareButton(tripId: t.id, compact: true),
          AsyncButton(label: 'Remove', small: true, expand: false, outlined: true, onPressed: () => _deleteTrip(t)),
        ]),
        gap8,
        if (ms.isEmpty)
          Text("No one has asked for your way yet. We'll match neighbors as they search.", style: small)
        else ...[
          Text('${ms.length} ${ms.length == 1 ? 'neighbor needs' : 'neighbors need'} a ride your way', style: const TextStyle(fontWeight: FontWeight.w700)),
          for (final m in ms)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Row(children: [
                Expanded(
                  child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                    Text(m.name.isEmpty ? 'Neighbor' : m.name, style: const TextStyle(fontWeight: FontWeight.w700)),
                    Text('${m.fromName} → ${m.toName}', style: small),
                    Text(
                      'Pick-up ${clock(m.pickAt)} · drop ${m.door ? 'at their door' : 'on your way (${kmNum(m.leftKm)} km before theirs)'} · '
                      '${kmNum(m.km)} km · earn ${inr(m.fare)}',
                      style: small,
                    ),
                  ]),
                ),
                const SizedBox(width: 8),
                m.offered
                    ? Pill('Offered', color: c.ok)
                    : AsyncButton(label: 'Offer ride', small: true, expand: false, color: c.bike, onPressed: w ? () => _offerTrip(t, m) : null),
              ]),
            ),
        ],
      ]),
    );
  }
}

/// The picture and words at the top of Segmented ride: your journey made of neighbors' trips.
class _Hero extends StatelessWidget {
  const _Hero();
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    Widget stop(IconData i, String label, Color col) => Column(mainAxisSize: MainAxisSize.min, children: [
          Icon(i, color: col, size: 26),
          Text(label, style: TextStyle(color: c.muted, fontSize: 12, fontWeight: FontWeight.w700)),
        ]);
    Widget ride(String label, Color col) => Expanded(
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            Row(children: [
              Expanded(child: Container(height: 3, decoration: BoxDecoration(color: col, borderRadius: BorderRadius.circular(2)))),
              const SizedBox(width: 4),
              Icon(Icons.two_wheeler_rounded, color: col, size: 20),
              const SizedBox(width: 4),
              Expanded(child: Container(height: 3, decoration: BoxDecoration(color: col, borderRadius: BorderRadius.circular(2)))),
            ]),
            Text(label, style: TextStyle(color: col, fontSize: 11.5, fontWeight: FontWeight.w700)),
          ]),
        );
    return BoxCard(
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Semantics(
          label: 'Your journey split into two rides with neighbors already going that way',
          child: ExcludeSemantics(
            child: Row(children: [
              stop(Icons.person_pin_circle_rounded, 'You', c.accent),
              ride('Neighbor 1', c.bike),
              stop(Icons.sync_alt_rounded, 'Change', c.muted),
              ride('Neighbor 2', c.accent),
              stop(Icons.flag_rounded, 'There', c.food),
            ]),
          ),
        ),
        gap12,
        Text.rich(TextSpan(children: [
          const TextSpan(text: 'Ride with neighbors who are already going your way. ', style: TextStyle(fontWeight: FontWeight.w800)),
          TextSpan(
            text: 'We join their trips into your journey, one part at a time. It costs less, you find a ride sooner, and nobody burns petrol on an empty trip.',
            style: TextStyle(color: c.ink),
          ),
        ])),
      ]),
    );
  }
}
