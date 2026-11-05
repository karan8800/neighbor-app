import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/json.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/nav.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../chats/chat_api.dart';
import '../chats/chat_screen.dart';
import '../share/share_sheet.dart';
import 'food_card.dart';
import 'food_common.dart';
import 'food_order_attempt.dart';

/// Home food listed by neighbors, newest first, with what's still available first.
List<Post> nearbyDishes(AppStore s) {
  final list = s.visibleOthers('dish');
  list.sort((a, b) {
    final av = a.dishLeft > 0 ? 1 : 0, bv = b.dishLeft > 0 ? 1 : 0;
    return av != bv ? bv - av : b.cookedAt.compareTo(a.cookedAt);
  });
  return list;
}

bool _fresh(AppStore s, Post p) => p.status == 'accepted' || s.recentDone(p);

/// Orders I placed from neighbors' listings that are still current.
List<Post> myDishOrders(AppStore s) => s.posts.values.where((p) => p.isOrder && p.by == s.me.id && _fresh(s, p)).toList()..sort((a, b) => b.at.compareTo(a.at));

/// The "Ready nearby" tab: my orders, then the food cooked near me today.
class FoodReadyPane extends StatelessWidget {
  const FoodReadyPane({super.key});

  @override
  Widget build(BuildContext context) => Ticker(builder: _build);

  Widget _build(BuildContext context) {
    final s = context.store;
    final orders = myDishOrders(s);
    final dishes = nearbyDishes(s);
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      if (s.me.id != null) PendingFoodOrders(userId: s.me.id!),
      if (orders.isNotEmpty) ...[
        const FoodHeading('Your orders'),
        for (final p in orders) FoodPostCard(key: ValueKey(p.id), post: p),
      ],
      const FoodHeading('Cooked near you today'),
      if (dishes.isEmpty)
        !s.loaded
            ? const EmptyState(title: 'Connecting…')
            : const EmptyState(
                icon: Icons.ramen_dining_outlined,
                title: 'No home food listed near you yet',
                body: 'Cooked something tasty? Share it from "Sell your food". Neighbors within 3 km will see it.',
              )
      else
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16),
          child: LayoutBuilder(builder: (context, box) {
            final cols = box.maxWidth >= 560 ? 3 : 2;
            final w = (box.maxWidth - 12 * (cols - 1)) / cols;
            return Wrap(spacing: 12, runSpacing: 12, children: [
              for (final p in dishes) SizedBox(width: w, child: DishCard(key: ValueKey(p.id), post: p)),
            ]);
          }),
        ),
    ]);
  }
}

Future<Map<String, dynamic>> _sendFoodOrder(String userId, String dishId, FoodOrderAttempt attempt, FoodOrderJournal journal) async {
  if (AppStore.instance.me.id != userId) throw ApiException('unauthorized', 'Open this order from the account that placed it.');
  try {
    final result = await Api.instance.post('/posts/$dishId/order', attempt.body);
    if (!okId(result['id']) || result['total'] is! int || (result['total'] as int) <= 0) {
      throw ApiException('unavailable', "Couldn't confirm the order. Retry to check the same order.");
    }
    try {
      await journal.clear(userId, dishId, attempt);
    } on Object {
      // A failed cleanup keeps the exact request for a safe receipt replay.
    }
    return result;
  } on ApiException catch (e) {
    if (FoodOrderAttempt.isDefinitiveRejection(e.status, e.code)) {
      try {
        await journal.clear(userId, dishId, attempt);
      } on Object {
        // Preserve the request until its saved copy can be removed.
      }
    }
    rethrow;
  }
}

/// Saved purchases remain reachable without relying on the nearby-listings feed.
class PendingFoodOrders extends StatelessWidget {
  const PendingFoodOrders({super.key, required this.userId, this.journal});
  final String userId;
  final FoodOrderJournal? journal;

  @override
  Widget build(BuildContext context) {
    final storage = journal ?? FoodOrderJournal.instance;
    return ListenableBuilder(
      listenable: storage,
      builder: (context, _) => FutureBuilder<Map<String, FoodOrderAttempt>>(
        key: ValueKey(userId),
        future: storage.list(userId),
        builder: (context, snapshot) {
          if (snapshot.hasError) return const Padding(padding: EdgeInsets.all(16), child: Hint('Could not read saved orders. Please reopen Food Friend to try again.'));
          return Column(children: [
            for (final entry in (snapshot.data ?? <String, FoodOrderAttempt>{}).entries)
              Padding(
                padding: const EdgeInsets.fromLTRB(16, 0, 16, 12),
                child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
                  Text(context.store.post(entry.key)?.title ?? 'Pending food order', style: context.tt.titleMedium),
                  const Text('Your order is waiting for confirmation. Retry to check the same order before placing another.'),
                  AsyncButton(
                    label: 'Retry order confirmation',
                    onPressed: context.store.canWrite && context.store.me.id == userId ? () async {
                      final result = await runAction(context, () => _sendFoodOrder(userId, entry.key, entry.value, storage));
                      if (!context.mounted || AppStore.instance.me.id != userId || result == null) return;
                      showToast(context, 'Order confirmed: ${inr(asInt(result['total']))}. Chat and payment are on your order card.');
                    } : null,
                  ),
                ]),
              ),
          ]);
        },
      ),
    );
  }
}

/// A small veg / egg / non-veg mark (green, amber or red square with a dot).
class VegMark extends StatelessWidget {
  const VegMark(this.veg, {super.key, this.size = 16});
  final String veg;
  final double size;
  @override
  Widget build(BuildContext context) {
    final col = switch (veg) {
      'nonveg' => const Color(0xFFB3261E),
      'egg' => const Color(0xFFD08A00),
      _ => const Color(0xFF1D8A3A),
    };
    return Tooltip(
      message: vegLabels[veg] ?? 'Veg',
      child: Container(
        width: size,
        height: size,
        decoration: BoxDecoration(color: Colors.white, border: Border.all(color: col, width: 1.6), borderRadius: BorderRadius.circular(3)),
        child: Center(child: Container(width: size * .45, height: size * .45, decoration: BoxDecoration(color: col, shape: BoxShape.circle))),
      ),
    );
  }
}

/// One listing in the "Cooked near you today" grid (the website's dishCard).
class DishCard extends StatelessWidget {
  const DishCard({super.key, required this.post});
  final Post post;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post;
    final left = p.dishLeft, sold = left == 0;
    final small = TextStyle(color: c.muted, fontSize: 12.5);
    final items = '${p.items.take(3).map((i) => '${i.name} ${inr(i.price)}').join(' · ')}${p.items.length > 3 ? ' …' : ''}';
    return Semantics(
      button: true,
      label: '${p.title} by ${s.nameOf(p.by)}',
      child: Material(
        color: c.surface,
        borderRadius: BorderRadius.circular(16),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: () => showDishSheet(context, p),
          child: Opacity(
            opacity: sold ? .6 : 1,
            child: Container(
              decoration: BoxDecoration(borderRadius: BorderRadius.circular(16), border: Border.all(color: c.line)),
              child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
                AspectRatio(
                  aspectRatio: 4 / 3,
                  child: Stack(fit: StackFit.expand, children: [
                    if (p.photos.isNotEmpty)
                      AuthImage(p.photos.first, radius: 0, placeholderIcon: Icons.ramen_dining_outlined)
                    else
                      Container(color: c.food.withValues(alpha: .12), child: Icon(Icons.ramen_dining_rounded, color: c.food, size: 40)),
                    Positioned(left: 8, top: 8, child: VegMark(p.veg)),
                    if (p.photos.length > 1)
                      Positioned(
                        right: 8,
                        top: 8,
                        child: Container(
                          padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                          decoration: BoxDecoration(color: Colors.black54, borderRadius: BorderRadius.circular(99)),
                          child: Text('+${p.photos.length - 1}', style: const TextStyle(color: Colors.white, fontSize: 12, fontWeight: FontWeight.w700)),
                        ),
                      ),
                    if (sold)
                      Positioned(
                        left: 8,
                        bottom: 8,
                        child: Container(
                          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                          decoration: BoxDecoration(color: Colors.black87, borderRadius: BorderRadius.circular(6)),
                          child: const Text('Sold out', style: TextStyle(color: Colors.white, fontSize: 12, fontWeight: FontWeight.w800)),
                        ),
                      ),
                    if (canSharePost(p, s.me.id, expired: s.expired(p)))
                      Positioned(right: 2, bottom: 2, child: ShareButton(postId: p.id, compact: true, onPhoto: true)),
                  ]),
                ),
                Padding(
                  padding: const EdgeInsets.fromLTRB(10, 8, 10, 10),
                  child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                    Text(p.title, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 15)),
                    Text('${s.nameOf(p.by)} · ${fmtKm(s.distTo(p))} away', maxLines: 1, overflow: TextOverflow.ellipsis, style: small),
                    Text('Cooked ${ago(p.cookedAt, s.nowMs)}', style: small),
                    const SizedBox(height: 4),
                    Text(items, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontSize: 12.5)),
                    const SizedBox(height: 6),
                    Row(children: [
                      Expanded(child: Text('from ${inr(p.dishFrom)}', maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(fontWeight: FontWeight.w800, color: c.food))),
                      // flexible, so a narrow card (two columns on a 360 dp phone) never overflows
                      Flexible(child: Text(sold ? 'Sold out' : '$left ${plural(left, 'plate', 'plates')} left', maxLines: 1, overflow: TextOverflow.ellipsis, style: small)),
                    ]),
                    if (p.pickup || p.delivery) ...[
                      const SizedBox(height: 6),
                      Wrap(spacing: 4, runSpacing: 4, children: [
                        if (p.pickup) const Pill('Pickup'),
                        if (p.delivery) const Pill('Delivery'),
                      ]),
                    ],
                  ]),
                ),
              ]),
            ),
          ),
        ),
      ),
    );
  }
}

// ------------------------------------------------------------------ ordering (dishSheet)

/// Opens a neighbor's home-food listing to pick plates and order (the website's dishSheet).
Future<void> showDishSheet(BuildContext context, Post post) async {
  final s = AppStore.instance;
  final p = s.post(post.id) ?? post;
  if (p.kind != 'dish') {
    showToast(context, errorWords['gone']!);
    return;
  }
  if (p.by == s.me.id) {
    AppNav.instance.go('food', sub: 'sell');
    showToast(context, 'This is your listing. Manage it under Sell your food.');
    return;
  }
  final outer = context;
  await showAppSheet<void>(context, builder: (_) => _DishSheet(initial: p, outer: outer));
}

class _DishSheet extends StatefulWidget {
  const _DishSheet({required this.initial, required this.outer});
  final Post initial;
  final BuildContext outer;
  @override
  State<_DishSheet> createState() => _DishSheetState();
}

class _DishSheetState extends State<_DishSheet> {
  late final List<int> _qty = List.filled(widget.initial.items.length, 0);
  String? _mode;
  final _lm = TextEditingController();
  final _note = TextEditingController();
  PinValue? _pin;
  late final String? _userId = AppStore.instance.me.id;
  FoodOrderAttempt? _pending;
  bool _loadingPending = true, _storageError = false, _submitting = false;

  @override
  void initState() {
    super.initState();
    unawaited(_loadPending());
  }

  Future<void> _loadPending() async {
    FoodOrderAttempt? pending;
    var failed = false;
    try {
      if (_userId != null) pending = await FoodOrderJournal.instance.load(_userId, widget.initial.id);
    } on Object {
      failed = true;
    }
    if (!mounted || AppStore.instance.me.id != _userId) return;
    setState(() {
      _pending = pending;
      _loadingPending = false;
      _storageError = failed;
      if (pending != null) {
        final body = pending.body;
        for (final item in asList(body['items'])) {
          final values = asMap(item);
          final index = asInt(values['i'], -1);
          if (index >= 0 && index < _qty.length) _qty[index] = asInt(values['qty'], 0, 0, 20);
        }
        _mode = asStr(body['mode']);
        _note.text = asStr(body['note'], 200);
        final drop = Drop.parse(body['drop']);
        _lm.text = drop?.landmark ?? '';
        if (drop != null && drop.exact) _pin = PinValue(drop.lat!, drop.lng!);
      }
    });
  }

  @override
  void dispose() {
    _lm.dispose();
    _note.dispose();
    super.dispose();
  }

  Post get _p => AppStore.instance.post(widget.initial.id) ?? widget.initial;

  List<String> _modes(Post p) => [if (p.pickup) 'pickup', if (p.delivery) 'delivery'];

  int _cap(DishItem it) => it.left < 20 ? it.left : 20;

  Future<void> _order() async {
    if (_submitting) return;
    setState(() => _submitting = true);
    try {
      await _placeOrder();
    } finally {
      if (mounted) setState(() => _submitting = false);
    }
  }

  Future<void> _placeOrder() async {
    final p = _p, s = AppStore.instance;
    if (_userId == null || !s.canWrite || s.me.id != _userId || _loadingPending || _storageError) return;
    if (_pending != null) {
      await _submitOrder(p, _pending!);
      return;
    }
    final modes = _modes(p);
    if (modes.isEmpty) return;
    final mode = modes.contains(_mode) ? _mode! : modes.first;
    final items = <Map<String, int>>[
      for (var i = 0; i < _qty.length && i < p.items.length; i++)
        if (_qty[i] > 0) {'i': i, 'qty': _qty[i]},
    ];
    if (items.isEmpty) {
      showToast(context, 'Pick at least one plate');
      return;
    }
    Drop? drop;
    if (mode == 'delivery') {
      final rd = readDrop(context, _lm.text, _pin);
      if (!rd.ok) return;
      if (rd.drop == null) {
        showToast(context, 'Add a landmark or your location for delivery');
        return;
      }
      drop = rd.drop;
    }
    var note = _note.text.replaceAll(RegExp(r'[\u0000-\u001f\u007f]'), ' ').trim();
    if (note.length > 200) note = note.substring(0, 200);
    var attempt = FoodOrderAttempt.create({'items': items, 'mode': mode, 'drop': drop?.toJson(), 'note': note});
    try {
      attempt = await FoodOrderJournal.instance.save(_userId, p.id, attempt);
    } on Object {
      if (mounted) showToast(context, 'Could not save this order on your device. Please try again.');
      return;
    }
    if (!mounted || s.me.id != _userId) return;
    setState(() => _pending = attempt);
    await _submitOrder(p, attempt);
  }

  Future<void> _submitOrder(Post p, FoodOrderAttempt attempt) async {
    final say = toaster(widget.outer);
    final cook = AppStore.instance.nameOf(p.by);
    final r = await runAction(context, () => _sendFoodOrder(_userId!, p.id, attempt, FoodOrderJournal.instance));
    if (!mounted || AppStore.instance.me.id != _userId) return;
    if (r == null) {
      await _loadPending();
      return;
    }
    closeSheet(context);
    AppNav.instance.setSub('food', 'ready');
    say('Order placed: ${inr(asInt(r['total']))}. $cook can see it now. Chat and payment are on your order card.');
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    if (s.me.id != _userId) {
      return const Padding(padding: EdgeInsets.all(20), child: Hint('Please reopen this listing after signing in.'));
    }
    final p = _p;
    final pending = _pending != null;
    final editable = !pending && !_loadingPending && !_storageError && !_submitting;
    final open = p.status == 'open' && !s.expired(p);
    final live = open && p.dishLeft > 0 && p.items.length == _qty.length;
    final modes = _modes(p);
    final mode = modes.contains(_mode) ? _mode! : (modes.isEmpty ? 'pickup' : modes.first);
    // stock may have changed while the sheet is open
    for (var i = 0; i < _qty.length && i < p.items.length; i++) {
      if (editable && _qty[i] > _cap(p.items[i])) _qty[i] = _cap(p.items[i]);
    }
    var n = 0, total = 0;
    for (var i = 0; i < _qty.length && i < p.items.length; i++) {
      n += _qty[i];
      total += _qty[i] * p.items[i].price;
    }
    final cook = s.nameOf(p.by);

    return SingleChildScrollView(
      padding: const EdgeInsets.fromLTRB(20, 0, 20, 24),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Row(children: [
          Avatar(p.by, size: 44),
          gap12,
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(p.title, style: context.tt.titleLarge),
              Row(children: [
                Flexible(child: Text('$cook · ${fmtKm(s.distTo(p))} away · ${vegLabels[p.veg] ?? 'Veg'}', style: TextStyle(color: c.muted))),
                const SizedBox(width: 6),
                VegMark(p.veg, size: 14),
              ]),
            ]),
          ),
          if (canSharePost(p, s.me.id, expired: s.expired(p))) ShareButton(postId: p.id, compact: true),
        ]),
        gap16,
        if (p.photos.isNotEmpty) ...[
          SizedBox(
            height: 170,
            child: ListView.separated(
              scrollDirection: Axis.horizontal,
              itemCount: p.photos.length,
              separatorBuilder: (_, _) => gap8,
              itemBuilder: (context, i) => Semantics(
                button: true,
                label: 'Photo of ${p.title}',
                child: GestureDetector(
                  onTap: () => openPhoto(context, p.photos[i]),
                  child: AuthImage(p.photos[i], width: p.photos.length == 1 ? MediaQuery.sizeOf(context).width - 40 : 220, height: 170),
                ),
              ),
            ),
          ),
          gap12,
        ],
        Wrap(spacing: 6, runSpacing: 6, children: [
          Pill('Cooked ${ago(p.cookedAt, s.nowMs)} (${clock(p.cookedAt)})', icon: Icons.schedule_rounded),
          if (p.expiresAt > 0) Pill('Available till ${clock(p.expiresAt)}'),
        ]),
        if (p.details.isNotEmpty) ...[gap12, Text(p.details)],
        gap16,
        for (var i = 0; i < p.items.length; i++)
          Container(
            margin: const EdgeInsets.only(bottom: 8),
            padding: const EdgeInsets.fromLTRB(12, 8, 6, 8),
            decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(14)),
            child: Row(children: [
              Expanded(
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text(p.items[i].name, style: const TextStyle(fontWeight: FontWeight.w700)),
                  Text('${inr(p.items[i].price)} per plate · ${p.items[i].left > 0 ? '${p.items[i].left} left' : 'sold out'}',
                      style: TextStyle(color: c.muted, fontSize: 13, fontFeatures: const [FontFeature.tabularFigures()])),
                ]),
              ),
              IconButton(
                tooltip: 'Fewer ${p.items[i].name}',
                onPressed: editable && live && i < _qty.length && _qty[i] > 0 ? () => setState(() => _qty[i]--) : null,
                icon: const Icon(Icons.remove_circle_outline_rounded),
              ),
              SizedBox(
                width: 24,
                child: Text('${i < _qty.length ? _qty[i] : 0}',
                    textAlign: TextAlign.center, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 16, fontFeatures: [FontFeature.tabularFigures()])),
              ),
              IconButton(
                tooltip: 'More ${p.items[i].name}',
                color: c.food,
                onPressed: editable && live && i < _qty.length && _qty[i] < _cap(p.items[i]) ? () => setState(() => _qty[i]++) : null,
                icon: const Icon(Icons.add_circle_rounded),
              ),
            ]),
          ),
        if (_loadingPending)
          const Center(child: CircularProgressIndicator())
        else if (_storageError) ...[
          const Hint('Could not read your saved order. Please try again before placing another.'),
          gap12,
          AsyncButton(label: 'Retry order confirmation', onPressed: _loadPending),
        ] else if (pending) ...[
          const Hint('Your order is waiting for confirmation. Retry to check the same order before placing another.'),
          gap12,
          if (_submitting) ...[const LinearProgressIndicator(), gap12],
          AsyncButton(
            color: c.food,
            label: _submitting ? 'Confirming order…' : 'Retry order confirmation',
            onPressed: !_submitting && s.canWrite && s.me.id == _userId ? _order : null,
          ),
        ] else if (live) ...[
          gap8,
          const FieldLabel('How do you want it'),
          gap8,
          Wrap(spacing: 8, children: [
            for (final m in modes)
              ChoiceChip(
                avatar: Icon(m == 'pickup' ? Icons.home_outlined : Icons.delivery_dining_outlined, size: 18),
                label: Text(m == 'pickup' ? 'Pickup' : 'Delivery'),
                selected: m == mode,
                selectedColor: c.food.withValues(alpha: .18),
                onSelected: (_) => setState(() => _mode = m),
              ),
          ]),
          gap12,
          if (mode == 'delivery') ...[
            TextField(
              controller: _lm,
              maxLength: 140,
              decoration: const InputDecoration(labelText: 'Delivery landmark', hintText: 'Tower B, flat 1203, near the temple'),
            ),
            gap8,
            const FieldLabel('Exact delivery location (optional)'),
            gap8,
            DropPinField(value: _pin, onChanged: (v) => setState(() => _pin = v)),
          ] else
            Hint('$cook will share the exact pickup address in chat after you order.', icon: Icons.info_outline_rounded),
          gap12,
          TextField(
            controller: _note,
            maxLength: 200,
            decoration: const InputDecoration(labelText: 'Note for the cook (optional)', hintText: 'Less spicy please'),
          ),
          gap8,
          AsyncButton(
            color: c.food,
            label: n > 0 ? 'Place order · $n ${plural(n, 'plate', 'plates')} · ${inr(total)}' : 'Pick plates to order',
            onPressed: n > 0 && s.canWrite ? _order : null,
          ),
        ] else
          Container(
            padding: const EdgeInsets.all(16),
            decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(14)),
            child: Column(children: [
              Text(open ? 'Sold out' : 'No longer available', style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 16)),
              const SizedBox(height: 4),
              Text('Check again later or ask $cook in chat.', textAlign: TextAlign.center, style: TextStyle(color: c.muted)),
            ]),
          ),
        gap8,
        OutlinedButton.icon(
          onPressed: s.me.id == null ? null : () => openChat(context, postId: p.id, helperId: s.me.id!),
          icon: const Icon(Icons.chat_bubble_outline_rounded),
          label: Text('Chat with $cook'),
        ),
      ]),
    );
  }
}
