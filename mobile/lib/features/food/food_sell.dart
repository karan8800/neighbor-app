import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/format.dart';
import '../../core/media.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../share/share_sheet.dart';
import 'food_card.dart';
import 'food_common.dart';

const _viewOnly = 'You can only view this page right now.';

/// Orders neighbors placed on my listings that are still current.
List<Post> sellerOrders(AppStore s) => s.posts.values
    .where((p) => p.isOrder && p.helper == s.me.id && (p.status == 'accepted' || s.recentDone(p)))
    .toList()
  ..sort((a, b) => b.at.compareTo(a.at));

/// My open home-food listings.
List<Post> myDishes(AppStore s) =>
    s.posts.values.where((p) => p.kind == 'dish' && p.by == s.me.id && p.status == 'open' && p.raw['hidden'] != true).toList()..sort((a, b) => b.at.compareTo(a.at));

/// Keeps the form's state when it moves below the orders and listings.
final _dishFormKey = GlobalKey();

/// The "Sell your food" tab: orders for my food, my listings and the form to list food.
class FoodSellPane extends StatelessWidget {
  const FoodSellPane({super.key});

  @override
  Widget build(BuildContext context) => Ticker(builder: _build);

  Widget _build(BuildContext context) {
    final s = context.store;
    final orders = sellerOrders(s);
    final dishes = myDishes(s);
    final formFirst = orders.isEmpty && dishes.isEmpty;
    final form = [
      if (!formFirst) const FoodHeading('List food you cooked'),
      DishForm(key: _dishFormKey),
    ];
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      if (formFirst) ...[gap8, ...form],
      const FoodHeading('Orders for your food'),
      if (orders.isEmpty)
        const EmptyState(title: 'No orders yet', body: 'When someone orders your food, it shows up here with their address and payment.')
      else
        for (final p in orders) FoodPostCard(key: ValueKey(p.id), post: p),
      const FoodHeading('Your food listings'),
      if (dishes.isEmpty)
        const EmptyState(title: 'Nothing listed', body: 'Add photos and prices to start selling.')
      else
        for (final p in dishes) _MyDishCard(key: ValueKey(p.id), post: p),
      if (!formFirst) ...form,
    ]);
  }
}

// ------------------------------------------------------------------ my listing (myDishCard)

class _MyDishCard extends StatelessWidget {
  const _MyDishCard({super.key, required this.post});
  final Post post;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post;
    final orders = s.posts.values.where((o) => o.fromDish == p.id && o.status != 'closed').length;
    final live = p.status == 'open' && !s.expired(p);
    final w = s.canWrite;
    return FoodCard(
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        if (p.photos.isNotEmpty)
          GestureDetector(onTap: () => openPhoto(context, p.photos.first), child: AuthImage(p.photos.first, width: 76, height: 76))
        else
          Container(width: 76, height: 76, decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(12))),
        gap12,
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(p.title, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 15.5)),
            const SizedBox(height: 2),
            for (final it in p.items)
              Text('${it.name} ${inr(it.price)} · ${it.left} left', style: TextStyle(color: c.muted, fontSize: 13, fontFeatures: const [FontFeature.tabularFigures()])),
            const SizedBox(height: 8),
            Wrap(spacing: 6, runSpacing: 6, children: [
              Pill(live ? (p.dishLeft > 0 ? 'Live' : 'Sold out') : 'Expired', color: live ? c.ok : c.muted),
              Pill('$orders ${plural(orders, 'order', 'orders')}'),
              Pill('Cooked ${ago(p.cookedAt, s.nowMs)}'),
            ]),
            if (live)
              ActRow(children: [
                AsyncButton(small: true, expand: false, outlined: true, label: 'Update plates', onPressed: w ? () => _stockSheet(context, p) : null),
                AsyncButton(small: true, expand: false, outlined: true, label: 'Remove', onPressed: w ? () => _remove(context, p) : null),
                if (canSharePost(p, s.me.id, expired: s.expired(p))) ShareButton(postId: p.id),
              ]),
          ]),
        ),
      ]),
    );
  }

  static Future<void> _remove(BuildContext context, Post p) async {
    final ok = await confirm(context, title: 'Remove this listing?', body: "Neighbors won't see ${p.title} any more.", ok: 'Remove', danger: true);
    if (!ok || !context.mounted) return;
    await runAction(context, () => Api.instance.post('/posts/${p.id}/actions', {'action': 'close'}), success: 'Listing removed');
  }
}

// ------------------------------------------------------------------ plates left (stockSheet)

Future<void> _stockSheet(BuildContext context, Post p) async {
  final s = AppStore.instance;
  if (p.kind != 'dish' || p.by != s.me.id) return;
  if (!s.canWrite) {
    showToast(context, _viewOnly);
    return;
  }
  final outer = context;
  await showAppSheet<void>(context, builder: (_) => _StockSheet(post: p, outer: outer));
}

class _StockSheet extends StatefulWidget {
  const _StockSheet({required this.post, required this.outer});
  final Post post;
  final BuildContext outer;
  @override
  State<_StockSheet> createState() => _StockSheetState();
}

class _StockSheetState extends State<_StockSheet> {
  late final List<TextEditingController> _ctl = [for (final it in widget.post.items) TextEditingController(text: '${it.left}')];

  @override
  void dispose() {
    for (final c in _ctl) {
      c.dispose();
    }
    super.dispose();
  }

  Future<void> _save() async {
    final p = widget.post;
    final left = <int>[];
    for (final c in _ctl) {
      final n = int.tryParse(c.text.trim());
      if (n == null || n < 0 || n > 50) {
        showToast(context, 'Plates must be 0 to 50');
        return;
      }
      left.add(n);
    }
    final r = await runAction(context, () => Api.instance.post('/posts/${p.id}/actions', {'action': 'stock', 'left': left}));
    if (r == null || !mounted) return;
    closeSheet(context);
    if (widget.outer.mounted) showToast(widget.outer, 'Updated');
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = widget.post;
    return SheetBody(
      kind: 'food',
      title: 'Plates left',
      subtitle: p.title,
      children: [
        for (var i = 0; i < p.items.length; i++) ...[
          TextField(
            controller: _ctl[i],
            keyboardType: TextInputType.number,
            inputFormatters: [FilteringTextInputFormatter.digitsOnly, LengthLimitingTextInputFormatter(2)],
            decoration: InputDecoration(labelText: '${p.items[i].name} (${inr(p.items[i].price)})'),
          ),
          gap12,
        ],
        const Hint('Set 0 when a dish runs out. Neighbors see the change right away.'),
        gap16,
        AsyncButton(label: 'Save', color: c.food, onPressed: s.canWrite ? _save : null),
      ],
    );
  }
}

// ------------------------------------------------------------------ list my food (bindDishForm)

class _Photo {
  _Photo(this.bytes);
  final Uint8List bytes;
  String? id;
}

class _ItemRow {
  _ItemRow() : name = TextEditingController(), price = TextEditingController(), qty = TextEditingController(text: '5');
  final TextEditingController name, price, qty;
  void dispose() {
    name.dispose();
    price.dispose();
    qty.dispose();
  }
}

const _cookedOptions = [(0, 'Just now'), (30, '30 min ago'), (60, '1 hour ago'), (120, '2 hours ago'), (180, '3 hours ago')];
const _availOptions = ['1 hour', '2 hours', '4 hours', 'Until tonight'];

/// The form to sell home food: photos, dishes with price and plates, type, timing and how to get it.
class DishForm extends StatefulWidget {
  const DishForm({super.key});
  @override
  State<DishForm> createState() => _DishFormState();
}

class _DishFormState extends State<DishForm> {
  final List<_Photo> _photos = [];
  final _title = TextEditingController();
  final _desc = TextEditingController();
  final List<_ItemRow> _items = [_ItemRow()];
  String _veg = 'veg';
  int _cooked = 0;
  String _avail = '2 hours';
  bool _pickup = true, _delivery = false;
  int _formKey = 0; // bumps on reset so the dropdowns show their defaults again

  @override
  void dispose() {
    _title.dispose();
    _desc.dispose();
    for (final r in _items) {
      r.dispose();
    }
    super.dispose();
  }

  Future<void> _addPhotos({required bool several}) async {
    final room = 4 - _photos.length;
    if (room <= 0) return;
    final List<Uint8List> picked;
    if (several) {
      picked = await Media.pickPhotos(context, limit: room);
    } else {
      final one = await Media.pickPhoto(context, title: 'Add a photo of the food');
      picked = one == null ? const [] : [one];
    }
    if (!mounted) return;
    for (final b in picked) {
      // another pick may have filled the slots while this one was open or uploading
      if (_photos.length >= 4) break;
      final ph = _Photo(b);
      setState(() => _photos.add(ph));
      try {
        final up = await Media.uploadPhoto(b);
        if (!mounted) return;
        setState(() => ph.id = up.id);
      } on ApiException catch (e) {
        if (!mounted) return;
        setState(() => _photos.remove(ph));
        if (!e.isAuthLost) showToast(context, e.message.isNotEmpty ? e.message : "That photo didn't upload. Try another.");
      }
    }
  }

  void _addItem() {
    if (_items.length >= 8) {
      showToast(context, 'Up to 8 dishes');
      return;
    }
    setState(() => _items.add(_ItemRow()));
  }

  void _removeItem(_ItemRow r) {
    if (_items.length <= 1) {
      showToast(context, 'Keep at least one dish');
      return;
    }
    setState(() => _items.remove(r));
    WidgetsBinding.instance.addPostFrameCallback((_) => r.dispose());
  }

  void _reset() {
    _title.clear();
    _desc.clear();
    final old = List<_ItemRow>.of(_items);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      for (final r in old) {
        r.dispose();
      }
    });
    setState(() {
      _photos.clear();
      _items
        ..clear()
        ..add(_ItemRow());
      _veg = 'veg';
      _cooked = 0;
      _avail = '2 hours';
      _pickup = true;
      _delivery = false;
      _formKey++;
    });
  }

  String _clean(String v, int max) {
    final t = v.replaceAll(RegExp(r'[\u0000-\u001f\u007f]'), ' ').trim();
    return t.length > max ? t.substring(0, max) : t;
  }

  Future<void> _submit() async {
    final s = AppStore.instance;
    if (!s.canWrite) {
      showToast(context, _viewOnly);
      return;
    }
    if (!s.me.hasLocation) {
      await openAreaSetup(context);
      return;
    }
    if (_photos.any((ph) => ph.id == null)) {
      showToast(context, 'Wait for the photos to finish uploading');
      return;
    }
    if (_photos.isEmpty) {
      showToast(context, 'Add at least one photo of the food');
      return;
    }
    final title = _clean(_title.text, 80);
    if (title.length < 3) {
      showToast(context, 'Write what you cooked');
      return;
    }
    final items = <Map<String, Object>>[];
    for (final r in _items) {
      final name = _clean(r.name.text, 40), priceRaw = r.price.text.trim();
      if (name.isEmpty && priceRaw.isEmpty) continue;
      if (name.isEmpty) {
        showToast(context, 'Name every dish');
        return;
      }
      final price = int.tryParse(priceRaw), q = int.tryParse(r.qty.text.trim());
      if (price == null || price < 1 || price > 5000) {
        showToast(context, 'Price per plate must be ₹1 to ₹5,000');
        return;
      }
      if (q == null || q < 1 || q > 50) {
        showToast(context, 'Plates ready must be 1 to 50');
        return;
      }
      items.add({'name': name, 'price': price, 'qty': q});
    }
    if (items.isEmpty) {
      showToast(context, 'Add at least one dish with a price');
      return;
    }
    if (!_pickup && !_delivery) {
      showToast(context, 'Choose pickup, delivery or both');
      return;
    }
    if (!checkPostAllowed(context, 'dish')) return;
    final body = {
      'kind': 'dish',
      'title': title,
      'details': _clean(_desc.text, 300),
      'price': 0,
      'items': items,
      'photos': [for (final ph in _photos) ph.id!],
      'cookedAgo': _cooked,
      'avail': _avail,
      'veg': _veg,
      'pickup': _pickup,
      'delivery': _delivery,
    };
    final r = await runAction(context, () => Api.instance.post('/posts', body));
    if (r == null || !mounted) return;
    markPosted();
    _reset();
    showToast(context, 'Listed! Neighbors within ${AppConfig.radiusKm.toStringAsFixed(0)} km can see your food now.');
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    return FoodCard(
      padding: const EdgeInsets.fromLTRB(14, 16, 14, 16),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        const FieldLabel('Photos of the food (1 to 4)'),
        gap8,
        if (_photos.isNotEmpty) ...[
          Wrap(spacing: 8, runSpacing: 8, children: [
            for (var i = 0; i < _photos.length; i++) _thumb(c, i),
          ]),
          gap8,
        ],
        if (_photos.length < 4)
          Row(children: [
            Expanded(
              child: OutlinedButton.icon(
                onPressed: s.canWrite ? () => _addPhotos(several: false) : null,
                icon: const Icon(Icons.photo_camera_outlined),
                label: const Text('Add photo'),
              ),
            ),
            gap8,
            TextButton(onPressed: s.canWrite ? () => _addPhotos(several: true) : null, child: const Text('Choose several')),
          ]),
        gap16,
        TextField(
          controller: _title,
          maxLength: 80,
          textCapitalization: TextCapitalization.sentences,
          decoration: const InputDecoration(labelText: 'What did you cook', hintText: 'Rajma chawal, aloo paratha'),
        ),
        gap8,
        TextField(
          controller: _desc,
          maxLength: 300,
          minLines: 2,
          maxLines: 4,
          textCapitalization: TextCapitalization.sentences,
          decoration: const InputDecoration(labelText: 'Description', hintText: 'Home style, less oil. Rotis made fresh when you order.'),
        ),
        gap8,
        const FieldLabel('Dishes · price per plate (₹) · plates ready'),
        gap8,
        for (final r in _items) _itemRow(c, r),
        Align(
          alignment: Alignment.centerLeft,
          child: TextButton.icon(onPressed: _addItem, icon: const Icon(Icons.add_rounded), label: const Text('Add another dish')),
        ),
        gap8,
        ChoiceChips<String>(
          label: 'Type',
          options: vegLabels.keys.toList(),
          value: _veg,
          labelOf: (k) => vegLabels[k]!,
          color: c.food,
          onChanged: (v) => setState(() => _veg = v),
        ),
        gap16,
        Row(children: [
          Expanded(
            child: DropdownButtonFormField<int>(
              key: ValueKey('cooked$_formKey'),
              initialValue: _cooked,
              isExpanded: true,
              decoration: const InputDecoration(labelText: 'Cooked'),
              items: [for (final o in _cookedOptions) DropdownMenuItem(value: o.$1, child: Text(o.$2))],
              onChanged: (v) => setState(() => _cooked = v ?? 0),
            ),
          ),
          gap12,
          Expanded(
            child: DropdownButtonFormField<String>(
              key: ValueKey('avail$_formKey'),
              initialValue: _avail,
              isExpanded: true,
              decoration: const InputDecoration(labelText: 'Available for'),
              items: [for (final o in _availOptions) DropdownMenuItem(value: o, child: Text(o))],
              onChanged: (v) => setState(() => _avail = v ?? '2 hours'),
            ),
          ),
        ]),
        gap16,
        const FieldLabel('How can neighbors get it'),
        CheckboxListTile(
          contentPadding: EdgeInsets.zero,
          controlAffinity: ListTileControlAffinity.leading,
          value: _pickup,
          onChanged: (v) => setState(() => _pickup = v ?? false),
          title: const Text('Pickup from my home'),
        ),
        CheckboxListTile(
          contentPadding: EdgeInsets.zero,
          controlAffinity: ListTileControlAffinity.leading,
          value: _delivery,
          onChanged: (v) => setState(() => _delivery = v ?? false),
          title: const Text('I can deliver nearby'),
        ),
        gap8,
        AsyncButton(label: 'List my food', color: c.food, onPressed: s.canWrite ? _submit : null),
        gap8,
        Text(
          'Neighbors within ${AppConfig.radiusKm.toStringAsFixed(0)} km will see it. Your exact address goes only to people who order, in chat.',
          textAlign: TextAlign.center,
          style: TextStyle(color: c.muted, fontSize: 13),
        ),
      ]),
    );
  }

  Widget _thumb(NColors c, int i) {
    final ph = _photos[i];
    return SizedBox(
      width: 84,
      height: 84,
      child: Stack(fit: StackFit.expand, children: [
        ClipRRect(borderRadius: BorderRadius.circular(12), child: Image.memory(ph.bytes, fit: BoxFit.cover, cacheWidth: 200)),
        if (ph.id == null)
          Container(
            decoration: BoxDecoration(color: Colors.black45, borderRadius: BorderRadius.circular(12)),
            child: const Center(child: SizedBox(width: 22, height: 22, child: CircularProgressIndicator(strokeWidth: 2.4, color: Colors.white))),
          ),
        Positioned(
          right: 2,
          top: 2,
          child: Material(
            color: Colors.black54,
            shape: const CircleBorder(),
            child: InkWell(
              customBorder: const CircleBorder(),
              onTap: () => setState(() => _photos.removeAt(i)),
              child: const Padding(padding: EdgeInsets.all(4), child: Icon(Icons.close_rounded, size: 16, color: Colors.white, semanticLabel: 'Remove photo')),
            ),
          ),
        ),
      ]),
    );
  }

  Widget _itemRow(NColors c, _ItemRow r) {
    return Padding(
      key: ObjectKey(r),
      padding: const EdgeInsets.only(bottom: 8),
      child: Row(children: [
        Expanded(
          flex: 5,
          child: TextField(
            controller: r.name,
            maxLength: 40,
            textCapitalization: TextCapitalization.sentences,
            decoration: const InputDecoration(hintText: 'Dish, e.g. Rajma chawal', counterText: '', isDense: true),
          ),
        ),
        const SizedBox(width: 6),
        Expanded(
          flex: 2,
          child: TextField(
            controller: r.price,
            keyboardType: TextInputType.number,
            inputFormatters: [FilteringTextInputFormatter.digitsOnly, LengthLimitingTextInputFormatter(4)],
            decoration: const InputDecoration(hintText: '₹', isDense: true),
          ),
        ),
        const SizedBox(width: 6),
        Expanded(
          flex: 2,
          child: TextField(
            controller: r.qty,
            keyboardType: TextInputType.number,
            inputFormatters: [FilteringTextInputFormatter.digitsOnly, LengthLimitingTextInputFormatter(2)],
            decoration: const InputDecoration(hintText: 'Plates', isDense: true),
          ),
        ),
        IconButton(tooltip: 'Remove dish', visualDensity: VisualDensity.compact, onPressed: () => _removeItem(r), icon: Icon(Icons.close_rounded, color: c.muted)),
      ]),
    );
  }
}
