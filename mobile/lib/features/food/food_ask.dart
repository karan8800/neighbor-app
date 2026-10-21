import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'food_card.dart';
import 'food_common.dart';

const _viewOnly = 'You can only view this page right now.';
const _quick = ['Dal rice', 'Rajma rice', 'Paratha', 'Khichdi', 'Poha', 'Sandwich'];

/// My own "cook for me" requests that are still current.
List<Post> myFoodRequests(AppStore s) => s.myPosts('food').where((p) => !p.isOrder && p.seg == null).toList();

/// Neighbors' "cook for me" requests near me (and the ones I'm cooking).
List<Post> neighborFoodRequests(AppStore s) => s.visibleOthers('food').where((p) => !p.isOrder).toList();

/// The "Ask someone to cook" tab: the request form, my requests and neighbors' requests.
class FoodAskPane extends StatelessWidget {
  const FoodAskPane({super.key});

  @override
  Widget build(BuildContext context) => Ticker(builder: _build);

  Widget _build(BuildContext context) {
    final s = context.store;
    final mine = myFoodRequests(s);
    final others = neighborFoodRequests(s);
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      gap8,
      const AskFoodForm(),
      const FoodHeading('My requests'),
      if (mine.isEmpty)
        const EmptyState(title: 'You have no requests')
      else
        for (final p in mine) FoodPostCard(key: ValueKey(p.id), post: p),
      const FoodHeading('Requests from neighbors'),
      if (others.isEmpty)
        !s.loaded ? const EmptyState(title: 'Connecting…') : const EmptyState(title: 'No requests right now', body: "When a neighbor asks, it'll show up here.")
      else
        for (final p in others) FoodPostCard(key: ValueKey(p.id), post: p),
    ]);
  }
}

/// Ask neighbors to cook something (the food part of the website's askHTML / bindAskForm).
class AskFoodForm extends StatefulWidget {
  const AskFoodForm({super.key});
  @override
  State<AskFoodForm> createState() => _AskFoodFormState();
}

class _AskFoodFormState extends State<AskFoodForm> {
  final _title = TextEditingController();
  final _note = TextEditingController();
  final _plates = TextEditingController(text: '1');
  final _price = TextEditingController(text: '150');
  final _landmark = TextEditingController();
  String _until = untilOptions.first;
  PinValue? _pin;
  int _formKey = 0;

  @override
  void dispose() {
    _title.dispose();
    _note.dispose();
    _plates.dispose();
    _price.dispose();
    _landmark.dispose();
    super.dispose();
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
    if (!checkPostAllowed(context, 'food')) return;
    final title = _clean(_title.text, 80);
    if (title.isEmpty) {
      showToast(context, 'Tell neighbors what you need');
      return;
    }
    final price = readIntField(context, _price.text, 0, 100000, 'Amount');
    if (price == null) return;
    final plates = readIntField(context, _plates.text, 1, 20, 'Plates');
    if (plates == null) return;
    final rd = readDrop(context, _landmark.text, _pin);
    if (!rd.ok) return;
    final body = <String, Object>{
      'kind': 'food',
      'title': title,
      'details': _clean(_note.text, 300),
      'price': price,
      'plates': plates,
      'until': untilOptions.contains(_until) ? _until : untilOptions.first,
      if (rd.drop != null) 'drop': rd.drop!.toJson(),
    };
    final r = await runAction(context, () => Api.instance.post('/posts', body));
    if (r == null || !mounted) return;
    markPosted();
    _title.clear();
    _note.clear();
    _plates.text = '1';
    _price.text = '150';
    _landmark.clear();
    setState(() {
      _until = untilOptions.first;
      _pin = null;
      _formKey++;
    });
    showToast(context, 'Request sent. Neighbors within ${AppConfig.radiusKm.toStringAsFixed(0)} km can see it.');
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final digits = [FilteringTextInputFormatter.digitsOnly, LengthLimitingTextInputFormatter(6)];
    return FoodCard(
      padding: const EdgeInsets.fromLTRB(14, 16, 14, 16),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        TextField(
          controller: _title,
          maxLength: 80,
          textCapitalization: TextCapitalization.sentences,
          decoration: const InputDecoration(labelText: 'What do you want to eat', hintText: 'Dal rice, home style'),
        ),
        Wrap(spacing: 8, runSpacing: 4, children: [
          for (final q in _quick)
            ActionChip(
              label: Text(q),
              onPressed: () => setState(() => _title.value = TextEditingValue(text: q, selection: TextSelection.collapsed(offset: q.length))),
            ),
        ]),
        gap16,
        TextField(
          controller: _note,
          maxLength: 300,
          minLines: 2,
          maxLines: 4,
          textCapitalization: TextCapitalization.sentences,
          decoration: const InputDecoration(labelText: 'How you like it', hintText: 'Veg, less spicy, 2 extra rotis…'),
        ),
        gap8,
        Row(children: [
          Expanded(
            child: TextField(
              controller: _plates,
              keyboardType: TextInputType.number,
              inputFormatters: digits,
              decoration: const InputDecoration(labelText: 'Plates'),
            ),
          ),
          gap12,
          Expanded(
            child: TextField(
              controller: _price,
              keyboardType: TextInputType.number,
              inputFormatters: digits,
              decoration: const InputDecoration(labelText: "You'll pay (₹)", prefixText: '₹ '),
            ),
          ),
        ]),
        gap16,
        DropdownButtonFormField<String>(
          key: ValueKey('until$_formKey'),
          initialValue: _until,
          decoration: const InputDecoration(labelText: 'Needed by'),
          items: [for (final o in untilOptions) DropdownMenuItem(value: o, child: Text(o))],
          onChanged: (v) => setState(() => _until = v ?? untilOptions.first),
        ),
        gap16,
        TextField(
          controller: _landmark,
          maxLength: 140,
          decoration: const InputDecoration(labelText: 'Delivery landmark', hintText: 'Near Shell petrol pump, Sunrise Apartments, Block B, flat 302'),
        ),
        gap8,
        const FieldLabel('Exact delivery location (optional)'),
        gap8,
        DropPinField(value: _pin, onChanged: (v) => setState(() => _pin = v)),
        gap8,
        const Hint(
          "Your landmark and exact location stay private. They're shared only with the cook you choose, when you accept their offer. Without an exact location, the cook sees your area.",
          icon: Icons.lock_outline_rounded,
        ),
        gap16,
        AsyncButton(label: 'Ask neighbors', color: c.food, onPressed: s.canWrite ? _submit : null),
        gap8,
        Text(
          "Neighbors within ${AppConfig.radiusKm.toStringAsFixed(0)} km will see your request. If nobody accepts in 30 minutes, it's removed and saved in your Order history, so you can post it again.",
          textAlign: TextAlign.center,
          style: TextStyle(color: c.muted, fontSize: 13),
        ),
      ]),
    );
  }
}
