import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/geo.dart';
import '../../core/json.dart';
import '../../core/models.dart';
import '../../core/prefs.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';

/// Recently used places (last 5), kept on the phone.
List<Place> recentPlaces() => asList(Prefs.instance.get('recentPlaces'))
    .map(asMap)
    .where((m) => asLat(m['lat']) != null && asLng(m['lng']) != null && asStr(m['n']).isNotEmpty)
    .map((m) => Place(name: asStr(m['n'], 60), sub: asStr(m['t'], 30), label: asStr(m['label'], 60), lat: asLat(m['lat'])!, lng: asLng(m['lng'])!))
    .take(5)
    .toList();

void rememberPlace(Place p) {
  final list = recentPlaces().where((x) => x.name != p.name).toList()..insert(0, p);
  Prefs.instance.set('recentPlaces', [
    for (final x in list.take(5)) {'n': x.name, 't': x.sub.isEmpty ? 'Recent' : x.sub, 'label': x.label, 'lat': x.lat, 'lng': x.lng},
  ]);
}

/// An extra row under the search results, e.g. "Choose on map".
class PlaceAction {
  const PlaceAction(this.label, this.icon, this.onTap, {this.sub = ''});
  final String label, sub;
  final IconData icon;
  final VoidCallback onTap;
}

/// Type a place name and pick from suggestions (all of India, nearest first).
class PlaceSearchField extends StatefulWidget {
  const PlaceSearchField({
    super.key,
    required this.onPick,
    this.label = 'Search a place',
    this.hint = 'Type a place, sector or landmark',
    this.nearLat,
    this.nearLng,
    this.showRecent = true,
    this.actions = const [],
    this.controller,
    this.autofocus = false,
    this.maxListHeight = 300,
  });

  final ValueChanged<Place> onPick;
  final String label, hint;
  final double? nearLat, nearLng;
  final bool showRecent, autofocus;
  final List<PlaceAction> actions;
  final TextEditingController? controller;

  /// The tallest the suggestion list may get (less on a screen with little room, like the map
  /// picker with the keyboard open). Below 48 the list is hidden.
  final double maxListHeight;

  @override
  State<PlaceSearchField> createState() => _PlaceSearchFieldState();
}

class _PlaceSearchFieldState extends State<PlaceSearchField> {
  late final TextEditingController _ctl = widget.controller ?? TextEditingController();
  final _focus = FocusNode();
  Timer? _debounce;
  int _seq = 0;
  bool _searching = false, _open = false;
  String? _error;
  List<Place> _found = [];

  @override
  void initState() {
    super.initState();
    _focus.addListener(() {
      if (!mounted) return;
      if (_focus.hasFocus) {
        setState(() => _open = true);
      } else {
        // let a tap on a suggestion land first
        Future<void>.delayed(const Duration(milliseconds: 180), () {
          if (mounted && !_focus.hasFocus) setState(() => _open = false);
        });
      }
    });
  }

  @override
  void dispose() {
    _debounce?.cancel();
    _focus.dispose();
    if (widget.controller == null) _ctl.dispose();
    super.dispose();
  }

  void _changed(String q) {
    _debounce?.cancel();
    setState(() {
      _open = true;
      _error = null;
    });
    if (q.trim().length < 2) {
      setState(() {
        _found = [];
        _searching = false;
      });
      return;
    }
    setState(() => _searching = true);
    final my = ++_seq;
    _debounce = Timer(const Duration(milliseconds: 300), () async {
      try {
        final r = await Geo.search(q, nearLat: widget.nearLat, nearLng: widget.nearLng);
        if (!mounted || my != _seq) return;
        setState(() {
          _found = r;
          _searching = false;
        });
      } on ApiException catch (e) {
        if (!mounted || my != _seq) return;
        setState(() {
          _found = [];
          _searching = false;
          _error = e.message;
        });
      }
    });
  }

  void _pick(Place p) {
    rememberPlace(p);
    _focus.unfocus();
    setState(() => _open = false);
    widget.onPick(p);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final q = _ctl.text.trim();
    final recent = q.isEmpty && widget.showRecent ? recentPlaces() : const <Place>[];
    final near = widget.nearLat != null && widget.nearLng != null;
    double? dist(Place p) => near ? kmBetween(widget.nearLat!, widget.nearLng!, p.lat, p.lng) : null;

    Widget row(Place p) {
      final d = dist(p);
      return ListTile(
        dense: true,
        leading: Icon(Icons.place_outlined, color: c.muted),
        title: Text(p.name, style: const TextStyle(fontWeight: FontWeight.w700)),
        subtitle: p.sub.isEmpty ? null : Text(p.sub, maxLines: 1, overflow: TextOverflow.ellipsis),
        trailing: d == null ? null : Text(fmtKm(d), style: TextStyle(color: c.muted)),
        onTap: () => _pick(p),
      );
    }

    final rows = <Widget>[
      if (recent.isNotEmpty) const Padding(padding: EdgeInsets.fromLTRB(16, 8, 16, 0), child: FieldLabel('Recent')),
      ...recent.map(row),
      if (q.length >= 2 && _searching && _found.isEmpty) const ListTile(dense: true, title: Text('Searching places…')),
      if (q.length >= 2 && !_searching && _found.isEmpty)
        ListTile(dense: true, title: Text(_error ?? 'No place found. Try another spelling, or choose on the map.', style: TextStyle(color: c.muted))),
      ..._found.map(row),
      for (final a in widget.actions)
        ListTile(
          dense: true,
          leading: Icon(a.icon, color: c.accent),
          title: Text(a.label, style: TextStyle(fontWeight: FontWeight.w700, color: c.accent)),
          subtitle: a.sub.isEmpty ? null : Text(a.sub),
          onTap: () {
            _focus.unfocus();
            setState(() => _open = false);
            a.onTap();
          },
        ),
    ];

    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, mainAxisSize: MainAxisSize.min, children: [
      TextField(
        controller: _ctl,
        focusNode: _focus,
        autofocus: widget.autofocus,
        maxLength: 60,
        textInputAction: TextInputAction.search,
        decoration: InputDecoration(
          labelText: widget.label,
          hintText: widget.hint,
          counterText: '',
          prefixIcon: const Icon(Icons.search_rounded),
          suffixIcon: _ctl.text.isEmpty
              ? null
              : IconButton(
                  icon: const Icon(Icons.close_rounded),
                  onPressed: () {
                    _ctl.clear();
                    _changed('');
                  }),
        ),
        onChanged: _changed,
        onSubmitted: (_) {
          if (_found.isNotEmpty) _pick(_found.first);
        },
      ),
      if (_open && rows.isNotEmpty && widget.maxListHeight >= 48)
        Container(
          margin: const EdgeInsets.only(top: 6),
          constraints: BoxConstraints(maxHeight: widget.maxListHeight),
          decoration: BoxDecoration(color: c.surface, borderRadius: BorderRadius.circular(14), border: Border.all(color: c.line)),
          child: ListView(shrinkWrap: true, padding: const EdgeInsets.symmetric(vertical: 4), children: rows),
        ),
    ]);
  }
}

/// The person's own location as a Place, if their area is set.
Place? myPlace() {
  final me = AppStore.instance.me;
  if (!me.hasLocation) return null;
  return Place(name: me.area.isEmpty ? 'My location' : me.area, sub: 'Your area', label: me.area, lat: me.lat!, lng: me.lng!);
}
