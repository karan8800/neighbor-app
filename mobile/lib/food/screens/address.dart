import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/geo.dart';
import '../../features/maps/place_picker.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../api.dart';
import '../models.dart';
import '../session.dart';
import '../theme.dart';
import '../widgets.dart';

/// "Select delivery address": current location, saved addresses, add a new one.
Future<void> showAddressSheet(BuildContext context, {FoodSession? session}) =>
    showAppSheet<void>(context, builder: (_) => _AddressSheet(session ?? FoodSession.instance));

class _AddressSheet extends StatefulWidget {
  const _AddressSheet(this.session);
  final FoodSession session;

  @override
  State<_AddressSheet> createState() => _AddressSheetState();
}

class _AddressSheetState extends State<_AddressSheet> {
  bool _locating = false;

  @override
  void initState() {
    super.initState();
    if (!widget.session.addressesLoaded) unawaited(widget.session.loadAddresses());
  }

  Future<void> _useCurrent() async {
    if (_locating) return;
    setState(() => _locating = true);
    try {
      final fix = await currentLocation();
      String title = 'Current location';
      try {
        final place = await Geo.reverse(fix.lat, fix.lng);
        if (place != null && place.name.isNotEmpty) title = place.name;
      } on Object {
        // Keep the fresh GPS coordinates even when reverse geocoding is slow or unavailable.
      }
      if (!mounted) return;
      widget.session.usePoint(fix.lat, fix.lng, title);
      Navigator.pop(context);
    } on GpsException catch (e) {
      if (mounted) showToast(context, e.message);
    } finally {
      if (mounted) setState(() => _locating = false);
    }
  }

  Future<void> _addNew() async {
    final added = await Navigator.of(context).push(MaterialPageRoute<bool>(builder: (_) => AddAddressScreen(session: widget.session)));
    if (added == true && mounted) Navigator.pop(context);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return ListenableBuilder(
      listenable: widget.session,
      builder: (context, _) {
        final s = widget.session;
        return SheetBody(
          title: 'Select delivery address',
          children: [
            ListTile(
              contentPadding: EdgeInsets.zero,
              leading: _locating ? const SizedBox(width: 24, height: 24, child: CircularProgressIndicator(strokeWidth: 2.5)) : Icon(Icons.my_location_rounded, color: c.accent),
              title: const Text('Use my current location'),
              subtitle: const Text('To see what delivers here. Add the flat number before you order.'),
              onTap: _useCurrent,
            ),
            const Divider(),
            if (!s.addressesLoaded)
              const Padding(padding: EdgeInsets.all(Sp.x4), child: Center(child: CircularProgressIndicator()))
            else
              for (final a in s.addresses)
                ListTile(
                  contentPadding: EdgeInsets.zero,
                  leading: Icon(
                    a.label == 'home'
                        ? Icons.home_rounded
                        : a.label == 'work'
                        ? Icons.work_rounded
                        : Icons.place_rounded,
                    color: c.muted,
                  ),
                  title: Text(a.title),
                  subtitle: Text(a.line, maxLines: 2, overflow: TextOverflow.ellipsis),
                  trailing: s.point?.addressId == a.id ? Icon(Icons.check_circle_rounded, color: c.accent) : null,
                  onTap: () {
                    s.useAddress(a);
                    Navigator.pop(context);
                  },
                ),
            const SizedBox(height: Sp.x2),
            OutlinedButton.icon(onPressed: _addNew, icon: const Icon(Icons.add_rounded), label: const Text('Add new address')),
          ],
        );
      },
    );
  }
}

/// "Add new address": the pin on the map, the flat (needed), a landmark and a label.
class AddAddressScreen extends StatefulWidget {
  const AddAddressScreen({super.key, this.api, this.session});
  final FoodApi? api;
  final FoodSession? session;

  @override
  State<AddAddressScreen> createState() => _AddAddressScreenState();
}

class _AddAddressScreenState extends State<AddAddressScreen> {
  late final FoodApi _api = widget.api ?? FoodApi.instance;
  late final FoodSession _session = widget.session ?? FoodSession.instance;
  final _flat = TextEditingController(), _landmark = TextEditingController(), _area = TextEditingController();
  double? _lat, _lng;
  String _label = 'home';

  @override
  void initState() {
    super.initState();
    _flat.addListener(_refresh);
    _area.addListener(_refresh);
  }

  @override
  void dispose() {
    _flat.dispose();
    _landmark.dispose();
    _area.dispose();
    super.dispose();
  }

  void _refresh() => setState(() {});

  String? get _missingHint {
    if (_lat == null || _lng == null) return 'Tap Open map to pin your building.';
    if (_flat.text.trim().isEmpty) return 'Enter your house / flat number.';
    if (_area.text.trim().length < 3) return 'Enter your building, street and area.';
    return null;
  }

  bool get _ready => _missingHint == null;

  Future<void> _pick() async {
    final p = _session.point;
    // Food delivery addresses are checked by the server's served areas, never against an old saved profile city.
    final picked = await pickPlace(context, title: 'Where should we deliver?', startLat: _lat ?? p?.lat, startLng: _lng ?? p?.lng, maxKm: null);
    if (picked == null || !mounted) return;
    setState(() {
      _lat = picked.lat;
      _lng = picked.lng;
      if (picked.full.isNotEmpty && _area.text.trim().isEmpty) _area.text = picked.full.length > 120 ? picked.full.substring(0, 120) : picked.full;
    });
  }

  Future<void> _save() async {
    try {
      final (address, served) = await _api.addAddress(
        label: _label,
        flat: _flat.text.trim(),
        landmark: _landmark.text.trim(),
        area: _area.text.trim(),
        lat: _lat!,
        lng: _lng!,
      );
      if (!mounted) return;
      _session.addressAdded(address);
      showToast(context, served ? 'Address saved.' : "Address saved. We don't deliver there yet.");
      Navigator.pop(context, true);
    } on ApiException catch (e) {
      if (mounted && !e.isAuthLost) showToast(context, e.message);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final picked = _lat != null;
    return Scaffold(
      appBar: AppBar(title: const Text('Add new address')),
      bottomNavigationBar: SafeArea(
        child: Padding(
          padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x2, Sp.side, Sp.x3),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (_missingHint != null)
                Padding(
                  padding: const EdgeInsets.only(bottom: Sp.x2),
                  child: Text(_missingHint!, textAlign: TextAlign.center, style: tt.bodySmall?.copyWith(color: c.muted)),
                ),
              CtaButton(label: 'Save address', onPressed: _ready ? _save : null),
            ],
          ),
        ),
      ),
      body: ListView(
        padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x6),
        children: [
          FoodCard(
            child: Row(
              children: [
                Icon(picked ? Icons.location_on_rounded : Icons.add_location_alt_outlined, color: picked ? c.ok : c.accent),
                const SizedBox(width: Sp.x3),
                Expanded(
                  child: Text(picked ? 'Pin set on the map' : 'Put the pin on your building', style: tt.titleSmall),
                ),
                TextButton(onPressed: _pick, child: Text(picked ? 'Change' : 'Open map')),
              ],
            ),
          ),
          const SizedBox(height: Sp.x4),
          TextField(
            controller: _flat,
            maxLength: 80,
            textCapitalization: TextCapitalization.words,
            decoration: const InputDecoration(labelText: 'House / flat number and floor', counterText: ''),
          ),
          const SizedBox(height: Sp.x3),
          TextField(
            controller: _area,
            maxLength: 120,
            textCapitalization: TextCapitalization.words,
            decoration: const InputDecoration(labelText: 'Building, street and area', counterText: ''),
          ),
          const SizedBox(height: Sp.x3),
          TextField(
            controller: _landmark,
            maxLength: 80,
            textCapitalization: TextCapitalization.sentences,
            decoration: const InputDecoration(labelText: 'Landmark (optional)', counterText: ''),
          ),
          const SizedBox(height: Sp.x4),
          Text('Save as', style: tt.titleSmall),
          const SizedBox(height: Sp.x2),
          Wrap(
            spacing: Sp.x2,
            children: [
              for (final (value, text) in const [('home', 'Home'), ('work', 'Work'), ('other', 'Other')])
                ChoiceChip(label: Text(text), selected: _label == value, onSelected: (_) => setState(() => _label = value)),
            ],
          ),
          const SizedBox(height: Sp.x4),
          Text("The address can't be changed after you order, so please check it now.", style: tt.bodySmall?.copyWith(color: c.muted)),
        ],
      ),
    );
  }
}

/// The customer's saved addresses, with remove.
class FoodAddressesScreen extends StatelessWidget {
  const FoodAddressesScreen({super.key, this.session});
  final FoodSession? session;

  @override
  Widget build(BuildContext context) {
    final s = session ?? FoodSession.instance;
    return Scaffold(
      appBar: AppBar(title: const Text('Your addresses')),
      floatingActionButton: FloatingActionButton.extended(
        heroTag: 'food-add-address',
        onPressed: () => Navigator.of(context).push(MaterialPageRoute<bool>(builder: (_) => AddAddressScreen(session: s))),
        icon: const Icon(Icons.add_rounded),
        label: const Text('Add address'),
      ),
      body: ListenableBuilder(
        listenable: s,
        builder: (context, _) {
          if (!s.addressesLoaded) return const LoadState();
          if (s.addresses.isEmpty) return const Center(child: FoodEmpty(icon: Icons.home_outlined, title: 'No saved addresses', body: 'Add one so ordering takes a single tap.'));
          return ListView.separated(
            padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, 96),
            itemCount: s.addresses.length,
            separatorBuilder: (_, _) => const SizedBox(height: Sp.x3),
            itemBuilder: (context, i) => _AddressTile(s.addresses[i], s),
          );
        },
      ),
    );
  }
}

class _AddressTile extends StatelessWidget {
  const _AddressTile(this.a, this.session);
  final FoodAddress a;
  final FoodSession session;

  @override
  Widget build(BuildContext context) => FoodCard(
    padding: const EdgeInsets.fromLTRB(Sp.x4, Sp.x2, Sp.x1, Sp.x2),
    child: Row(
      children: [
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(a.title, style: context.tt.titleSmall),
              Text(a.line, style: context.tt.bodySmall?.copyWith(color: context.c.muted)),
            ],
          ),
        ),
        IconButton(
          tooltip: 'Remove address',
          icon: const Icon(Icons.delete_outline_rounded),
          onPressed: () async {
            if (!await confirm(context, title: 'Remove this address?', body: a.line, ok: 'Remove', cancel: 'Keep', danger: true)) return;
            if (!context.mounted) return;
            await runAction(context, () => session.removeAddress(a.id), success: 'Address removed.', refresh: false);
          },
        ),
      ],
    ),
  );
}
