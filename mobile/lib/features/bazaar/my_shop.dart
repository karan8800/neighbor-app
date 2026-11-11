import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/geo.dart';
import '../../core/media.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../maps/place_picker.dart';
import '../maps/place_search.dart';
import 'bazaar_api.dart';
import 'bazaar_models.dart';
import 'bazaar_widgets.dart';

const shopReachNote = 'Customers within 3 km can find your shop.';

/// The seller's own shop: summary, counts and the product list (or "open your shop" before that).
class MyShopScreen extends StatefulWidget {
  const MyShopScreen({super.key, this.client, this.inHub = false});
  final BazaarClient? client;

  /// Shown as the Seller Hub's Products tab: no app bar and no shop card (the hub has a Shop tab),
  /// and no "View shop" (that is the customer page).
  final bool inHub;
  @override
  State<MyShopScreen> createState() => _MyShopScreenState();
}

class _MyShopScreenState extends State<MyShopScreen> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  ShopInfo? _shop;
  List<SellerProduct> _items = [];
  bool _loading = true;
  String _error = '';
  final _q = TextEditingController();

  @override
  void initState() {
    super.initState();
    _q.addListener(_onQ);
    unawaited(_load());
  }

  @override
  void dispose() {
    _q.removeListener(_onQ);
    _q.dispose();
    super.dispose();
  }

  void _onQ() => setState(() {});

  Future<void> _load() async {
    try {
      final shop = await _client.myShop();
      final items = shop == null ? <SellerProduct>[] : await _client.myProducts();
      if (!mounted) return;
      hasShopFlag.value = shop != null;
      setState(() {
        _shop = shop;
        _items = items;
        _loading = false;
        _error = '';
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _error = e.message;
      });
    }
  }

  Future<void> _editShop() async {
    final saved = await Navigator.of(context).push<bool>(MaterialPageRoute(builder: (_) => ShopFormScreen(shop: _shop, client: widget.client)));
    if (saved == true && mounted) await _load();
  }

  Future<void> _editProduct([SellerProduct? p]) async {
    final saved = await Navigator.of(context).push<bool>(MaterialPageRoute(builder: (_) => ProductFormScreen(product: p, client: widget.client)));
    if (saved == true && mounted) await _load();
  }

  Future<void> _setStock(SellerProduct p, bool on) async {
    final r = await runAction(context, () => _client.setStock(p.id, on), refresh: false, success: on ? 'Marked in stock' : 'Marked out of stock');
    if (r == null || !mounted) return;
    setState(() => _items = [for (final x in _items) x.id == r.id ? r : x]);
  }

  Future<void> _remove(SellerProduct p) async {
    if (!await confirm(context, title: 'Remove this product from your shop?', ok: 'Remove', danger: true)) return;
    if (!mounted) return;
    final ok = await runAction(context, () async {
      await _client.removeProduct(p.id);
      return true;
    }, refresh: false, success: 'Product removed');
    if (ok == true && mounted) await _load();
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final shop = _shop;
    final body = _loading
          ? const Center(child: CircularProgressIndicator())
          : RefreshIndicator(
              onRefresh: _load,
              child: ListView(
                physics: const AlwaysScrollableScrollPhysics(),
                padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
                children: [
                  if (_error.isNotEmpty && shop == null)
                    EmptyState(icon: Icons.wifi_off_rounded, title: _error, actions: [OutlinedButton(onPressed: _load, child: const Text('Try again'))])
                  else if (shop == null)
                    EmptyState(
                      icon: Icons.storefront_outlined,
                      title: 'Open your shop on NeighborDoor',
                      body: 'List what you sell with photos and prices. $shopReachNote',
                      actions: [FilledButton(onPressed: _editShop, child: const Text('Open your shop'))],
                    )
                  else
                    ..._shopView(shop, c),
                ],
              ),
            );
    if (widget.inHub) return body;
    return Scaffold(
      appBar: AppBar(title: Text(shop == null ? 'Sell on NeighborDoor' : 'My shop')),
      body: body,
    );
  }

  List<Widget> _shopView(ShopInfo s, NColors c) {
    final q = _q.text.trim().toLowerCase();
    final list = q.isEmpty
        ? _items
        : _items.where((p) => '${p.card.name} ${p.card.brand} ${bazaarCat(p.card.category).label}'.toLowerCase().contains(q)).toList();
    return [
      if (!widget.inHub) ...[
      Card(
        margin: EdgeInsets.zero,
        child: Padding(
          padding: const EdgeInsets.all(14),
          child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
            Row(children: [
              ShopLogo(logo: s.logo, name: s.name, size: 52),
              gap12,
              Expanded(
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text(s.name, style: context.tt.titleMedium),
                  Text([bazaarCat(s.category).label, if (s.area.isNotEmpty) s.area].join(' · '), style: TextStyle(color: c.muted, fontSize: 13)),
                ]),
              ),
            ]),
            gap12,
            Wrap(spacing: 6, runSpacing: 6, children: [
              s.isOpen ? Pill('Open', color: c.ok) : Pill('Closed now', color: c.danger),
              Pill('${s.products} ${s.products == 1 ? 'product' : 'products'}'),
              Pill('${s.live} in stock', color: c.accent),
              if (s.hours.isNotEmpty) Pill(s.hours, icon: Icons.schedule_rounded),
            ]),
            gap12,
            Row(children: [
              Expanded(child: OutlinedButton.icon(onPressed: _editShop, icon: const Icon(Icons.edit_outlined, size: 18), label: const Text('Edit shop'))),
              gap8,
              Expanded(child: OutlinedButton.icon(onPressed: () => openShop(context, s.id, client: widget.client), icon: const Icon(Icons.visibility_outlined, size: 18), label: const Text('View shop'))),
            ]),
          ]),
        ),
      ),
      gap8,
      const Hint(shopReachNote, icon: Icons.place_outlined),
      gap16,
      ],
      FilledButton.icon(
        style: FilledButton.styleFrom(minimumSize: const Size(64, 48)),
        onPressed: () => _editProduct(),
        icon: const Icon(Icons.add_rounded),
        label: const Text('Add product'),
      ),
      gap12,
      if (_items.isNotEmpty) ...[
        TextField(
          controller: _q,
          decoration: const InputDecoration(prefixIcon: Icon(Icons.search_rounded), hintText: 'Search your products', isDense: true),
        ),
        gap12,
      ],
      if (_items.isEmpty)
        const EmptyState(icon: Icons.inventory_2_outlined, title: 'No products yet', body: 'Add your first product with a photo and price.')
      else if (list.isEmpty)
        EmptyState(icon: Icons.search_off_rounded, title: 'Nothing found for “${_q.text.trim()}”. Try another spelling.')
      else
        for (final p in list) ...[
          _SellerRow(product: p, onStock: (v) => _setStock(p, v), onEdit: () => _editProduct(p), onRemove: () => _remove(p)),
          gap8,
        ],
    ];
  }
}

class _SellerRow extends StatelessWidget {
  const _SellerRow({required this.product, required this.onStock, required this.onEdit, required this.onRemove});
  final SellerProduct product;
  final ValueChanged<bool> onStock;
  final VoidCallback onEdit, onRemove;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final p = product.card;
    final stock = product.stock;
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
            p.photo.isNotEmpty
                ? AuthImage(p.photo, width: 64, height: 64)
                : Container(
                    width: 64,
                    height: 64,
                    alignment: Alignment.center,
                    decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(12)),
                    child: Text(bazaarCat(p.category).emoji, style: const TextStyle(fontSize: 28)),
                  ),
            gap12,
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text(p.name, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w800)),
                if (p.unit.isNotEmpty) Text(p.unit, style: TextStyle(color: c.muted, fontSize: 13)),
                PriceLine(price: p.price, mrp: p.mrp),
                const SizedBox(height: 4),
                if (product.catalog)
                  Padding(
                    padding: const EdgeInsets.only(bottom: 4),
                    child: Text(catalogNote(product), style: TextStyle(color: c.sell, fontSize: 12.5, fontWeight: FontWeight.w700)),
                  ),
                Wrap(spacing: 6, runSpacing: 6, children: [
                  if (product.status != 'active')
                    Pill('Hidden', color: c.danger)
                  else if (!p.inStock)
                    Pill('Out of stock', color: c.danger)
                  else if (stock != null)
                    Pill('$stock in stock', color: c.ok)
                  else
                    Pill('In stock', color: c.ok),
                ]),
              ]),
            ),
          ]),
          const Divider(height: 20),
          Row(children: [
            Expanded(
              child: Row(children: [
                Switch(value: product.switchOn, onChanged: onStock),
                const SizedBox(width: 4),
                const Flexible(child: Text('In stock', maxLines: 1, overflow: TextOverflow.ellipsis)),
              ]),
            ),
            // a catalogue product is NeighborDoor's: the seller only switches its stock
            if (!product.catalog) ...[
              TextButton(onPressed: onEdit, child: const Text('Edit')),
              TextButton(style: TextButton.styleFrom(foregroundColor: c.danger), onPressed: onRemove, child: const Text('Remove')),
            ],
          ]),
        ]),
      ),
    );
  }
}

// ---------------------------------------------------------------- photos

class _Ph {
  _Ph({this.bytes, this.id});
  final Uint8List? bytes;
  String? id;
  bool get uploading => id == null;
}

class _PhotoTile extends StatelessWidget {
  const _PhotoTile({required this.photo, required this.label, required this.onRemove, this.cover = false, this.onTap, this.round = false});
  final _Ph photo;
  final String label;
  final bool cover, round;
  final VoidCallback onRemove;
  final VoidCallback? onTap;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final ph = photo;
    final radius = round ? 46.0 : 10.0;
    return Semantics(
      label: ph.uploading ? '$label, uploading' : label,
      child: GestureDetector(
        onTap: ph.uploading ? null : onTap,
        child: Container(
          width: 92,
          height: 92,
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(radius + 2),
            border: Border.all(color: cover ? c.accent : c.line, width: cover ? 2.5 : 1),
          ),
          child: ClipRRect(
            borderRadius: BorderRadius.circular(radius),
            child: Stack(fit: StackFit.expand, children: [
              if (ph.bytes != null)
                Image.memory(ph.bytes!, fit: BoxFit.cover, cacheWidth: 240, gaplessPlayback: true)
              else if (ph.id != null)
                AuthImage(ph.id!, width: 92, height: 92, radius: 0),
              if (ph.uploading)
                Container(
                  color: Colors.black45,
                  alignment: Alignment.center,
                  child: const SizedBox(width: 22, height: 22, child: CircularProgressIndicator(strokeWidth: 2.4, color: Colors.white)),
                ),
              if (cover)
                Positioned(
                  left: 4,
                  bottom: 4,
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                    decoration: BoxDecoration(color: c.accent, borderRadius: BorderRadius.circular(99)),
                    child: Text('Cover', style: TextStyle(color: c.onAccent, fontSize: 11, fontWeight: FontWeight.w800)),
                  ),
                ),
              Positioned(
                right: round ? 8 : 0,
                top: round ? 8 : 0,
                child: IconButton(
                  tooltip: 'Remove $label',
                  visualDensity: VisualDensity.compact,
                  style: IconButton.styleFrom(backgroundColor: Colors.black54, foregroundColor: Colors.white, minimumSize: const Size(28, 28), padding: EdgeInsets.zero),
                  icon: const Icon(Icons.close_rounded, size: 16),
                  onPressed: onRemove,
                ),
              ),
            ]),
          ),
        ),
      ),
    );
  }
}

/// Uploads a picked photo; returns false (and tells the person) when it failed.
Future<bool> _upload(State s, _Ph ph) async {
  try {
    final up = await Media.uploadPhoto(ph.bytes!);
    if (!s.mounted) return false;
    if (up.id.isEmpty) throw ApiException('upload', "A photo didn't upload. Try another.");
    ph.id = up.id;
    return true;
  } on ApiException catch (e) {
    if (s.mounted && !e.isAuthLost) showToast(s.context, e.message.isNotEmpty ? e.message : "A photo didn't upload. Try another.");
    return false;
  }
}

// ---------------------------------------------------------------- shop form

/// Open or edit the shop (PUT /me/shop). Pops with true after saving.
class ShopFormScreen extends StatefulWidget {
  const ShopFormScreen({super.key, this.shop, this.client});
  final ShopInfo? shop;
  final BazaarClient? client;
  @override
  State<ShopFormScreen> createState() => _ShopFormScreenState();
}

class _ShopFormScreenState extends State<ShopFormScreen> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  late final ShopInfo? _s = widget.shop;
  late final _name = TextEditingController(text: _s?.name ?? '');
  late final _about = TextEditingController(text: _s?.about ?? '');
  late final _address = TextEditingController(text: _s?.address ?? '');
  late final _hours = TextEditingController(text: _s?.hours ?? '');
  late String? _type = shopTypeOf(_s?.type)?.code;
  late double? _lat = _s?.lat, _lng = _s?.lng;
  late String _area = _s?.area ?? '';
  late bool _open = _s?.isOpen ?? true;
  late _Ph? _logo = (_s?.logo ?? '').isEmpty ? null : _Ph(id: _s!.logo);
  int _gpsSeq = 0;
  String _status = '';

  @override
  void dispose() {
    _name.dispose();
    _about.dispose();
    _address.dispose();
    _hours.dispose();
    super.dispose();
  }

  void _setPlace(double lat, double lng, String area, {String full = ''}) {
    _gpsSeq++;
    setState(() {
      _lat = lat;
      _lng = lng;
      _area = area.length > 80 ? area.substring(0, 80) : area;
      if (_address.text.trim().isEmpty && full.isNotEmpty) _address.text = full.length > 200 ? full.substring(0, 200) : full;
    });
  }

  Future<void> _gps() async {
    final my = ++_gpsSeq;
    setState(() => _status = 'Finding you…');
    try {
      final g = await currentLocation();
      if (!mounted || my != _gpsSeq) return;
      final place = await Geo.reverse(g.lat, g.lng);
      if (!mounted || my != _gpsSeq) return;
      _setPlace(g.lat, g.lng, place?.areaLabel ?? 'Current location', full: place?.full ?? '');
    } on GpsException catch (e) {
      if (mounted) showToast(context, e.message);
    } finally {
      if (mounted) setState(() => _status = '');
    }
  }

  Future<void> _map() async {
    final r = await pickPlace(context, title: "Pin your shop's location", startLat: _lat, startLng: _lng);
    if (r == null || !mounted) return;
    final label = r.name.isNotEmpty ? r.name : (r.full.isNotEmpty ? r.full.split(', ').take(2).join(', ') : 'Pinned on map');
    _setPlace(r.lat, r.lng, label, full: r.full);
  }

  Future<void> _pickLogo() async {
    final bytes = await Media.pickPhoto(context, title: 'Shop logo');
    if (bytes == null || !mounted) return;
    final ph = _Ph(bytes: bytes);
    setState(() => _logo = ph);
    final ok = await _upload(this, ph);
    if (!mounted) return;
    setState(() {
      if (!ok && _logo == ph) _logo = null;
    });
  }

  Future<void> _save() async {
    if (_logo?.uploading ?? false) {
      showToast(context, 'Wait a moment, still uploading.');
      return;
    }
    final d = ShopDraft(
      name: _name.text,
      type: _type,
      about: _about.text,
      address: _address.text,
      area: _area,
      hours: _hours.text,
      logo: _logo?.id ?? '',
      lat: _lat,
      lng: _lng,
      isOpen: _open,
    );
    final problem = d.check();
    if (problem != null) {
      showToast(context, problem);
      return;
    }
    final r = await runAction(context, () => _client.saveShop(d), refresh: false, success: widget.shop == null ? 'Your shop is open! Now add your products.' : 'Shop saved');
    if (r == null || !mounted) return;
    hasShopFlag.value = true;
    Navigator.of(context).pop(true);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final me = AppStore.instance.me;
    return Scaffold(
      appBar: AppBar(title: Text(widget.shop == null ? 'Open your shop' : 'Edit shop')),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 32),
          children: [
            TextField(
              controller: _name,
              maxLength: 60,
              textCapitalization: TextCapitalization.words,
              decoration: const InputDecoration(labelText: 'Shop name', hintText: 'Sharma Kirana Store', counterText: ''),
            ),
            gap16,
            const FieldLabel('Shop type'),
            gap8,
            Wrap(spacing: 8, runSpacing: 8, children: [
              for (final t in shopTypes)
                ChoiceChip(
                  label: Text('${t.emoji} ${t.code} · ${t.label}'),
                  selected: _type == t.code,
                  selectedColor: c.accent.withValues(alpha: .18),
                  onSelected: (_) => setState(() => _type = t.code),
                ),
            ]),
            gap8,
            Text(shopCodePreview(_type, _s?.number ?? 0), style: TextStyle(color: c.muted, fontSize: 13)),
            gap16,
            TextField(
              controller: _about,
              maxLength: 300,
              minLines: 2,
              maxLines: 4,
              textCapitalization: TextCapitalization.sentences,
              decoration: const InputDecoration(labelText: 'About (optional)', hintText: 'Fresh groceries and daily needs since 2005', alignLabelWithHint: true),
            ),
            gap16,
            TextField(
              controller: _address,
              maxLength: 200,
              minLines: 1,
              maxLines: 3,
              textCapitalization: TextCapitalization.sentences,
              decoration: const InputDecoration(labelText: 'Shop address', hintText: 'Shop 4, Main Market, Sector 15', counterText: ''),
            ),
            gap16,
            const FieldLabel('Shop location'),
            gap8,
            AsyncButton(label: 'Use my current location', icon: Icons.my_location_rounded, outlined: true, onPressed: _gps),
            gap8,
            PlaceSearchField(
              label: 'Or search the place',
              hint: 'Market, sector or landmark',
              showRecent: false,
              nearLat: _lat ?? me.lat,
              nearLng: _lng ?? me.lng,
              onPick: (p) => _setPlace(p.lat, p.lng, p.areaLabel, full: p.full),
              actions: [PlaceAction('Choose on map', Icons.map_outlined, () => unawaited(_map()), sub: 'Drop a pin at the exact spot')],
            ),
            if (_status.isNotEmpty) ...[gap8, Text(_status, style: TextStyle(color: c.muted))],
            if (_lat != null && _lng != null) ...[
              gap8,
              Banner2(
                color: c.accent,
                icon: Icons.place_rounded,
                child: Text(_area.isEmpty ? 'Location set' : _area, style: const TextStyle(fontWeight: FontWeight.w800)),
              ),
            ],
            gap8,
            const Hint(shopReachNote, icon: Icons.storefront_outlined),
            gap16,
            TextField(
              controller: _hours,
              maxLength: 60,
              decoration: const InputDecoration(labelText: 'Opening hours', hintText: '9 am – 9 pm, closed Tuesday', counterText: ''),
            ),
            gap16,
            const FieldLabel('Logo (optional)'),
            gap8,
            Row(children: [
              if (_logo != null)
                _PhotoTile(photo: _logo!, label: 'Logo', round: true, onRemove: () => setState(() => _logo = null))
              else
                OutlinedButton.icon(onPressed: _pickLogo, icon: const Icon(Icons.add_a_photo_outlined, size: 20), label: const Text('Add logo')),
            ]),
            gap8,
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              value: _open,
              onChanged: (v) => setState(() => _open = v),
              title: const Text('Open now'),
              subtitle: const Text('Turn off when the shop is closed'),
            ),
            gap16,
            AsyncButton(label: widget.shop == null ? 'Open my shop' : 'Save shop', onPressed: _save),
          ],
        ),
      ),
    );
  }
}

// ---------------------------------------------------------------- product form

/// Add or edit a product (POST/PUT /me/shop/products). Pops with true after saving.
class ProductFormScreen extends StatefulWidget {
  const ProductFormScreen({super.key, this.product, this.client});
  final SellerProduct? product;
  final BazaarClient? client;
  @override
  State<ProductFormScreen> createState() => _ProductFormScreenState();
}

class _ProductFormScreenState extends State<ProductFormScreen> {
  BazaarClient get _client => widget.client ?? BazaarClient.instance;
  late final SellerProduct? _p = widget.product;
  late final _name = TextEditingController(text: _p?.card.name ?? '');
  late final _brand = TextEditingController(text: _p?.card.brand ?? '');
  late final _unit = TextEditingController(text: _p?.card.unit ?? '');
  late final _price = TextEditingController(text: _p == null ? '' : '${_p.card.price}');
  late final _mrp = TextEditingController(text: _p?.card.mrp == null ? '' : '${_p!.card.mrp}');
  late final _stock = TextEditingController(text: _p?.stock == null ? '' : '${_p!.stock}');
  late final _details = TextEditingController(text: _p?.details ?? '');
  late String? _cat = _p?.card.category;
  late bool _inStock = _p?.switchOn ?? true;
  late final List<_Ph> _photos = [for (final id in _p?.card.photos ?? const <String>[]) _Ph(id: id)];

  @override
  void dispose() {
    for (final t in [_name, _brand, _unit, _price, _mrp, _stock, _details]) {
      t.dispose();
    }
    super.dispose();
  }

  Future<void> _addPhotos({required bool camera}) async {
    final room = shopMaxPhotos - _photos.length;
    if (room <= 0) return;
    final List<Uint8List> picked;
    if (camera) {
      final one = await Media.pickPhoto(context, title: 'Add a photo of the product');
      picked = one == null ? const [] : [one];
    } else {
      picked = await Media.pickPhotos(context, limit: room);
    }
    if (!mounted || picked.isEmpty) return;
    final fresh = picked.take(shopMaxPhotos - _photos.length).map((b) => _Ph(bytes: b)).toList();
    setState(() => _photos.addAll(fresh));
    await Future.wait(fresh.map((ph) async {
      final ok = await _upload(this, ph);
      if (!mounted) return;
      setState(() {
        if (!ok) _photos.remove(ph);
      });
    }));
  }

  void _makeCover(_Ph ph) {
    final i = _photos.indexOf(ph);
    if (i <= 0 || ph.uploading) return;
    setState(() => _photos.insert(0, _photos.removeAt(i)));
  }

  Future<void> _save() async {
    if (_photos.any((p) => p.uploading)) {
      showToast(context, 'Wait a moment, still uploading.');
      return;
    }
    final d = ProductDraft(
      name: _name.text,
      brand: _brand.text,
      category: _cat,
      unit: _unit.text,
      price: _price.text,
      mrp: _mrp.text,
      stock: _stock.text,
      details: _details.text,
      inStock: _inStock,
      photos: [for (final p in _photos) p.id!],
    );
    final problem = d.check();
    if (problem != null) {
      showToast(context, problem);
      return;
    }
    final p = _p;
    final r = await runAction(
      context,
      () => p == null ? _client.addProduct(d) : _client.editProduct(p.id, d),
      refresh: false,
      success: p == null ? 'Added to your shop' : 'Product saved',
    );
    if (r == null || !mounted) return;
    Navigator.of(context).pop(true);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final digits = [FilteringTextInputFormatter.digitsOnly, LengthLimitingTextInputFormatter(6)];
    return Scaffold(
      appBar: AppBar(title: Text(_p == null ? 'Add product' : 'Edit product')),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 32),
          children: [
            const FieldLabel('Photos (1 to 6) · tap one to make it the cover'),
            gap8,
            if (_photos.isNotEmpty) ...[
              SizedBox(
                height: 92,
                child: ListView.separated(
                  scrollDirection: Axis.horizontal,
                  itemCount: _photos.length,
                  separatorBuilder: (_, _) => gap8,
                  itemBuilder: (ctx, i) {
                    final ph = _photos[i];
                    return _PhotoTile(
                      photo: ph,
                      label: 'Photo ${i + 1}',
                      cover: i == 0 && !ph.uploading,
                      onTap: () => _makeCover(ph),
                      onRemove: () => setState(() => _photos.remove(ph)),
                    );
                  },
                ),
              ),
              gap8,
            ],
            if (_photos.length < shopMaxPhotos)
              Row(children: [
                Expanded(
                  child: OutlinedButton.icon(
                    onPressed: () => _addPhotos(camera: false),
                    icon: const Icon(Icons.photo_library_outlined, size: 20),
                    label: const Text('Add photos'),
                  ),
                ),
                gap8,
                Expanded(
                  child: OutlinedButton.icon(
                    onPressed: () => _addPhotos(camera: true),
                    icon: const Icon(Icons.photo_camera_outlined, size: 20),
                    label: const Text('Take a photo'),
                  ),
                ),
              ]),
            gap16,
            TextField(
              controller: _name,
              maxLength: 80,
              textCapitalization: TextCapitalization.sentences,
              decoration: const InputDecoration(labelText: 'Name', hintText: 'Aashirvaad Atta', counterText: ''),
            ),
            gap16,
            TextField(
              controller: _brand,
              maxLength: 40,
              textCapitalization: TextCapitalization.words,
              decoration: const InputDecoration(labelText: 'Brand (optional)', hintText: 'Aashirvaad', counterText: ''),
            ),
            gap16,
            const FieldLabel('Category'),
            gap8,
            Wrap(spacing: 8, runSpacing: 8, children: [
              for (final k in bazaarCats)
                ChoiceChip(
                  label: Text('${k.emoji} ${k.label}'),
                  selected: _cat == k.id,
                  selectedColor: c.accent.withValues(alpha: .18),
                  onSelected: (_) => setState(() => _cat = k.id),
                ),
            ]),
            gap16,
            TextField(
              controller: _unit,
              maxLength: 24,
              decoration: const InputDecoration(labelText: 'Unit / size', hintText: '5 kg, 500 ml, 1 piece', counterText: ''),
            ),
            gap16,
            Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Expanded(
                child: TextField(
                  controller: _price,
                  keyboardType: TextInputType.number,
                  inputFormatters: digits,
                  decoration: const InputDecoration(labelText: 'Price ₹', prefixText: '₹ '),
                ),
              ),
              gap12,
              Expanded(
                child: TextField(
                  controller: _mrp,
                  keyboardType: TextInputType.number,
                  inputFormatters: digits,
                  decoration: const InputDecoration(labelText: 'MRP ₹ (optional)', prefixText: '₹ '),
                ),
              ),
            ]),
            gap16,
            TextField(
              controller: _stock,
              keyboardType: TextInputType.number,
              inputFormatters: digits,
              decoration: const InputDecoration(labelText: 'Stock (optional)', hintText: 'Leave empty if you don\'t count'),
            ),
            gap16,
            TextField(
              controller: _details,
              maxLength: 600,
              minLines: 2,
              maxLines: 6,
              textCapitalization: TextCapitalization.sentences,
              decoration: const InputDecoration(labelText: 'Details (optional)', alignLabelWithHint: true),
            ),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              value: _inStock,
              onChanged: (v) => setState(() => _inStock = v),
              title: const Text('In stock'),
            ),
            gap16,
            AsyncButton(label: _p == null ? 'Add product' : 'Save product', onPressed: _save),
          ],
        ),
      ),
    );
  }
}

const shopMaxPhotos = 6;
