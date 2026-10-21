import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/format.dart';
import '../../core/media.dart';
import '../../core/models.dart';
import '../../ui/nav.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../rent/post_rules.dart';

const _maxPhotos = 6;

/// The sell form (the website's `mkFormSheet`): photos (cover first), title, category, price,
/// condition, age, description and an optional bill. Posts a marketplace listing.
Future<void> showSellForm(BuildContext context) async {
  if (!checkPostAllowed(context, 'sell')) return;
  final outer = context;
  await showAppSheet<void>(context, builder: (ctx) => _SellForm(outer: outer));
}

class _Photo {
  _Photo(this.bytes);
  final Uint8List bytes;
  String? id;
}

class _Bill {
  _Bill({required this.pdf, required this.name, required this.size, this.bytes});
  final bool pdf;
  String name;
  int size;
  final Uint8List? bytes; // photo preview
  String? id;
  bool get busy => id == null;
}

class _SellForm extends StatefulWidget {
  const _SellForm({required this.outer});
  final BuildContext outer;
  @override
  State<_SellForm> createState() => _SellFormState();
}

class _SellFormState extends State<_SellForm> {
  final _title = TextEditingController();
  final _price = TextEditingController();
  final _desc = TextEditingController();
  final List<_Photo> _photos = [];
  _Bill? _bill;
  String? _cat;
  String? _age;
  String _cond = 'Good';
  bool _neg = true, _free = false;

  @override
  void initState() {
    super.initState();
    _desc.addListener(_onDesc);
  }

  void _onDesc() => setState(() {});

  @override
  void dispose() {
    _desc.removeListener(_onDesc);
    _title.dispose();
    _price.dispose();
    _desc.dispose();
    super.dispose();
  }

  // ---------------------------------------------------------------- photos

  Future<void> _addPhotos({required bool camera}) async {
    final room = _maxPhotos - _photos.length;
    if (room <= 0) return;
    final List<Uint8List> picked;
    if (camera) {
      final one = await Media.pickPhoto(context, title: 'Add a photo of the item');
      picked = one == null ? const [] : [one];
    } else {
      picked = await Media.pickPhotos(context, limit: room);
    }
    if (!mounted || picked.isEmpty) return;
    final fresh = picked.take(_maxPhotos - _photos.length).map(_Photo.new).toList();
    setState(() => _photos.addAll(fresh));
    await Future.wait(fresh.map(_upload));
  }

  Future<void> _upload(_Photo ph) async {
    try {
      final up = await Media.uploadPhoto(ph.bytes);
      if (!mounted) return;
      if (up.id.isEmpty) throw ApiException('upload', "A photo didn't upload. Try another.");
      setState(() => ph.id = up.id);
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() => _photos.remove(ph));
      if (!e.isAuthLost) showToast(context, e.message.isNotEmpty ? e.message : "A photo didn't upload. Try another.");
    }
  }

  void _makeCover(int i) {
    if (i <= 0 || _photos[i].id == null) return;
    setState(() => _photos.insert(0, _photos.removeAt(i)));
    showToast(context, 'Cover photo changed');
  }

  // ---------------------------------------------------------------- bill

  Future<void> _addBill() async {
    final pdf = await showModalBottomSheet<bool>(
      context: context,
      showDragHandle: true,
      builder: (ctx) => SafeArea(
        child: Column(mainAxisSize: MainAxisSize.min, children: [
          Padding(padding: const EdgeInsets.only(bottom: 8), child: Text('Add the bill', style: Theme.of(ctx).textTheme.titleMedium)),
          ListTile(leading: const Icon(Icons.photo_camera_outlined), title: const Text('Photo of the bill'), onTap: () => Navigator.pop(ctx, false)),
          ListTile(leading: const Icon(Icons.picture_as_pdf_outlined), title: const Text('PDF file'), onTap: () => Navigator.pop(ctx, true)),
          const SizedBox(height: 8),
        ]),
      ),
    );
    if (pdf == null || !mounted) return;
    _Bill b;
    Future<Uploaded> Function() send;
    if (pdf) {
      final f = await Media.pickPdf(context);
      if (f == null || !mounted) return;
      b = _Bill(pdf: true, name: cut(f.name, 60), size: f.bytes.length);
      send = () => Media.uploadPdf(f.bytes, f.name);
    } else {
      final bytes = await Media.pickPhoto(context, title: 'Photo of the bill');
      if (bytes == null || !mounted) return;
      b = _Bill(pdf: false, name: 'Bill photo', size: bytes.length, bytes: bytes);
      send = () => Media.uploadPhoto(bytes);
    }
    setState(() => _bill = b);
    try {
      final up = await send();
      if (!mounted || _bill != b) return;
      if (up.id.isEmpty) throw ApiException('upload', "The bill didn't upload. Try again.");
      setState(() {
        b.id = up.id;
        if (up.size > 0) b.size = up.size;
        if (pdf && up.name.isNotEmpty) b.name = cut(up.name, 60);
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      if (_bill == b) setState(() => _bill = null);
      if (!e.isAuthLost) showToast(context, e.message.isNotEmpty ? e.message : "The bill didn't upload. Try again.");
    }
  }

  // ---------------------------------------------------------------- submit

  Future<void> _submit() async {
    if (_photos.any((ph) => ph.id == null) || (_bill?.busy ?? false)) {
      showToast(context, 'Wait a moment, still uploading.');
      return;
    }
    if (_photos.isEmpty) {
      showToast(context, 'Add at least one photo of the item.');
      return;
    }
    final title = cut(_title.text, 80);
    if (title.length < 3) {
      showToast(context, "Write what you're selling.");
      return;
    }
    final cat = _cat;
    if (cat == null) {
      showToast(context, 'Pick a category.');
      return;
    }
    var price = 0;
    if (!_free) {
      final v = intField(context, _price.text, 1, 100000, 'Price');
      if (v == null) return;
      price = v;
    }
    final age = _age;
    if (age == null || !ageOptions.contains(age)) {
      showToast(context, 'Choose how old it is.');
      return;
    }
    final body = <String, dynamic>{
      'kind': 'sell',
      'title': title,
      'details': cut(_desc.text, 600),
      'price': price,
      'cat': cat,
      'cond': condOptions.contains(_cond) ? _cond : 'Good',
      'age': age,
      'neg': !_free && _neg,
      'photos': _photos.map((ph) => ph.id!).toList(),
      'thumbs': const <String>[], // the server uses the photos
      'bill': _bill?.id ?? '',
    };
    if (!checkPostAllowed(context, 'sell')) return;
    final r = await runAction(context, () => Api.instance.post('/posts', body));
    if (r == null || !mounted) return;
    lastPostAt = DateTime.now().millisecondsSinceEpoch;
    Navigator.pop(context);
    AppNav.instance.setSub('sell', 'sell');
    final outer = widget.outer;
    showToast(outer.mounted ? outer : context, 'Listed! Neighbors within ${AppConfig.radiusKm.toStringAsFixed(0)} km can see "$title" now.');
  }

  // ---------------------------------------------------------------- UI

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    return SheetBody(
      kind: 'sell',
      title: 'Sell something',
      subtitle: 'Neighbors within ${AppConfig.radiusKm.toStringAsFixed(0)} km will see it',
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
                  cover: i == 0 && ph.id != null,
                  onTap: () => _makeCover(_photos.indexOf(ph)),
                  // by identity: a failed upload may have removed another photo since this was drawn
                  onRemove: () => setState(() => _photos.remove(ph)),
                  label: 'Photo ${i + 1}',
                );
              },
            ),
          ),
          gap8,
        ],
        if (_photos.length < _maxPhotos)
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
        gap8,
        const Hint('Bright, clear photos sell faster. Show any scratches honestly.'),
        gap16,
        TextField(
          controller: _title,
          maxLength: 80,
          textCapitalization: TextCapitalization.sentences,
          decoration: const InputDecoration(labelText: 'What are you selling', hintText: 'iPhone 12, 128 GB, blue', counterText: ''),
        ),
        gap16,
        const FieldLabel('Category'),
        gap8,
        Wrap(spacing: 8, runSpacing: 8, children: [
          for (final cat in marketCats)
            ChoiceChip(
              label: Text('${cat.emoji} ${cat.label}'),
              selected: _cat == cat.id,
              selectedColor: c.sell.withValues(alpha: .18),
              onSelected: (_) => setState(() => _cat = cat.id),
            ),
        ]),
        gap16,
        TextField(
          controller: _price,
          enabled: !_free,
          keyboardType: TextInputType.number,
          inputFormatters: [FilteringTextInputFormatter.digitsOnly, LengthLimitingTextInputFormatter(6)],
          decoration: const InputDecoration(labelText: 'Price (₹)', hintText: '12000', prefixText: '₹ '),
        ),
        CheckboxListTile(
          contentPadding: EdgeInsets.zero,
          controlAffinity: ListTileControlAffinity.leading,
          value: !_free && _neg,
          onChanged: _free ? null : (v) => setState(() => _neg = v ?? false),
          title: const Text('Price is negotiable'),
        ),
        CheckboxListTile(
          contentPadding: EdgeInsets.zero,
          controlAffinity: ListTileControlAffinity.leading,
          value: _free,
          onChanged: (v) => setState(() {
            _free = v ?? false;
            if (_free) {
              _price.clear();
              _neg = false;
            }
          }),
          title: const Text('Give it away for free'),
        ),
        gap8,
        const FieldLabel('How old'),
        gap8,
        Wrap(spacing: 8, runSpacing: 8, children: [
          for (final a in ageOptions)
            ChoiceChip(
              label: Text(a),
              selected: _age == a,
              selectedColor: c.sell.withValues(alpha: .18),
              onSelected: (_) => setState(() => _age = a),
            ),
        ]),
        gap16,
        const FieldLabel('Condition'),
        gap8,
        IntrinsicHeight(
          child: Row(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
            for (var i = 0; i < condOptions.length; i++) ...[
              if (i > 0) gap8,
              Expanded(child: _CondButton(cond: condOptions[i], selected: _cond == condOptions[i], onTap: () => setState(() => _cond = condOptions[i]))),
            ],
          ]),
        ),
        gap16,
        TextField(
          controller: _desc,
          maxLength: 600,
          minLines: 3,
          maxLines: 6,
          textCapitalization: TextCapitalization.sentences,
          decoration: InputDecoration(
            labelText: 'Description',
            hintText: "Why you're selling, what's included (box, charger), any defects, when you can meet…",
            alignLabelWithHint: true,
            counterText: '${_desc.text.length} / 600',
          ),
        ),
        gap16,
        const FieldLabel('Bill / invoice (optional)'),
        gap8,
        if (_bill != null)
          _BillChip(bill: _bill!, onRemove: () => setState(() => _bill = null))
        else
          OutlinedButton.icon(onPressed: _addBill, icon: const Icon(Icons.receipt_long_outlined, size: 20), label: const Text('Add bill (photo or PDF)')),
        gap8,
        const Hint('Only neighbors who send you a request can open it. Hide your phone number or address on it if you like.', icon: Icons.lock_outline_rounded),
        gap24,
        AsyncButton(label: 'Post for sale', color: c.sell, onPressed: s.canWrite ? _submit : null),
      ],
    );
  }
}

class _PhotoTile extends StatelessWidget {
  const _PhotoTile({required this.photo, required this.cover, required this.onTap, required this.onRemove, required this.label});
  final _Photo photo;
  final bool cover;
  final VoidCallback onTap, onRemove;
  final String label;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final uploading = photo.id == null;
    return Semantics(
      label: uploading ? '$label, uploading' : (cover ? '$label, cover' : 'Make $label the cover'),
      button: !uploading,
      child: GestureDetector(
        onTap: uploading ? null : onTap,
        child: Container(
          width: 92,
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(12),
            border: Border.all(color: cover ? c.sell : c.line, width: cover ? 2.5 : 1),
          ),
          child: ClipRRect(
            borderRadius: BorderRadius.circular(10),
            child: Stack(fit: StackFit.expand, children: [
              Image.memory(photo.bytes, fit: BoxFit.cover, cacheWidth: 240, gaplessPlayback: true),
              if (uploading)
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
                    decoration: BoxDecoration(color: c.sell, borderRadius: BorderRadius.circular(99)),
                    child: Text('Cover', style: TextStyle(color: c.onKind('sell'), fontSize: 11, fontWeight: FontWeight.w800)),
                  ),
                ),
              Positioned(
                right: 0,
                top: 0,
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

class _CondButton extends StatelessWidget {
  const _CondButton({required this.cond, required this.selected, required this.onTap});
  final String cond;
  final bool selected;
  final VoidCallback onTap;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Semantics(
      selected: selected,
      button: true,
      child: Material(
        color: selected ? c.sell.withValues(alpha: .14) : c.surface,
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12), side: BorderSide(color: selected ? c.sell : c.line, width: selected ? 2 : 1)),
        child: InkWell(
          borderRadius: BorderRadius.circular(12),
          onTap: onTap,
          child: Padding(
            padding: const EdgeInsets.all(10),
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(cond, style: const TextStyle(fontWeight: FontWeight.w800)),
              const SizedBox(height: 2),
              Text(condHint[cond] ?? '', style: TextStyle(color: c.muted, fontSize: 12)),
            ]),
          ),
        ),
      ),
    );
  }
}

class _BillChip extends StatelessWidget {
  const _BillChip({required this.bill, required this.onRemove});
  final _Bill bill;
  final VoidCallback onRemove;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final b = bill;
    return Container(
      padding: const EdgeInsets.fromLTRB(10, 8, 4, 8),
      decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(12)),
      child: Row(children: [
        if (b.bytes != null)
          ClipRRect(borderRadius: BorderRadius.circular(8), child: Image.memory(b.bytes!, width: 44, height: 44, fit: BoxFit.cover, cacheWidth: 120))
        else
          Icon(Icons.picture_as_pdf_outlined, color: c.sell, size: 32),
        gap12,
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(b.name, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700)),
            Text(b.busy ? 'Uploading…' : '${b.pdf ? 'PDF' : 'Photo'} · ${fmtSize(b.size)}', style: TextStyle(color: c.muted, fontSize: 13)),
          ]),
        ),
        if (b.busy) const Padding(padding: EdgeInsets.all(8), child: SizedBox(width: 18, height: 18, child: CircularProgressIndicator(strokeWidth: 2.2))),
        IconButton(tooltip: 'Remove bill', icon: const Icon(Icons.close_rounded), onPressed: onRemove),
      ]),
    );
  }
}
