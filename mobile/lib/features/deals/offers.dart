import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/format.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../chats/chat_api.dart';
import '../chats/chat_screen.dart';
import 'deal_bits.dart';

const _viewOnly = 'You can only view this page right now.';

bool _canWrite(BuildContext context) {
  if (AppStore.instance.canWrite) return true;
  showToast(context, _viewOnly);
  return false;
}

Future<Map<String, dynamic>?> _putOffer(Say say, Post p, int price, int eta, String note) =>
    dealAction(say, () => Api.instance.put('/posts/${p.id}/offer', {'price': price, 'eta': eta, 'note': note}));

/// I (a neighbor) accept someone's bike/food/rent request. Food asks for my price and ready time.
///
/// [quick] is the Home list's one-tap Accept: it offers at the asked price (food: ready in about
/// 1 hour) and sends a hello, without opening a sheet or the chat.
Future<void> acceptRequest(BuildContext context, Post post, {bool quick = false}) async {
  final s = AppStore.instance;
  if (!_canWrite(context)) return;
  if (post.kind == 'sell') return marketOfferSheet(context, post);
  if (!post.isRequest) return;
  if (post.by == s.me.id) {
    showToast(context, "You can't accept your own request.");
    return;
  }
  if (post.status != 'open' || s.expired(post)) {
    showToast(context, errorWords['taken']!);
    return;
  }
  final me = s.me.id!;
  final say = toaster(context);
  if (quick) {
    final r = await _putOffer(say, post, post.price, post.kind == 'food' ? 60 : 0, '');
    if (r == null) return;
    final hello = switch (post.kind) {
      'food' => 'Hi! I can cook "${post.title}" for ₹${post.price}, ready in about 1 hour. Please confirm and I\'ll start.',
      'bike' => 'Hi! I can give you the ride to ${post.toName} for ₹${post.price}. Please confirm.',
      _ => 'Hi! I can lend you ${post.title} for ₹${post.price}. Please confirm.',
    };
    await sendAutoMessage(say, post.id, me, hello);
    say('Accepted! ${s.nameOf(post.by)} will get a request to confirm.');
    return;
  }
  if (post.kind == 'food') return _offerSheet(context, post);
  final r = await _putOffer(say, post, post.price, 0, '');
  if (r == null) return;
  await sendAutoMessage(say, post.id, me, kindInfo[post.kind]!.autoMsg);
  say('Sent! ${s.nameOf(post.by)} will confirm. You can chat meanwhile.');
  final ctx = context.mounted ? context : navigatorKey.currentContext;
  if (ctx != null && ctx.mounted) await openChat(ctx, postId: post.id, helperId: me);
}

/// I take back my offer on someone's request.
Future<void> withdrawOffer(BuildContext context, Post post) async {
  if (!_canWrite(context)) return;
  final say = toaster(context);
  final r = await dealAction(say, () => Api.instance.delete('/posts/${post.id}/offer'));
  if (r != null) say(post.kind == 'food' ? 'Offer withdrawn' : 'Withdrawn');
}

/// I (the poster) confirm one neighbor's offer on my request.
Future<void> chooseHelper(BuildContext context, Post post, String helperId) async {
  final s = AppStore.instance;
  if (!_canWrite(context)) return;
  final p = s.post(post.id) ?? post;
  final o = p.offers[helperId];
  if (o == null) {
    showToast(context, 'This cook has withdrawn the offer.');
    return;
  }
  final say = toaster(context);
  final body = <String, dynamic>{'action': 'choose', 'helper': helperId};
  // food: the delivery details saved privately go to the chosen cook
  final drop = p.myDrop;
  if (p.kind == 'food' && drop != null) body['drop'] = drop.toJson();
  final r = await dealAction(say, () => Api.instance.post('/posts/${p.id}/actions', body));
  if (r == null) return;
  await sendAutoMessage(
      say,
      p.id,
      helperId,
      switch (p.kind) {
        'food' => "I've accepted your offer of ₹${o.price}. Thank you! Please share updates as you cook.",
        'bike' => "Let's go together! The route map is on the request card.",
        _ => "Great, I'll borrow it from you. Thank you!",
      });
  say(p.kind == 'food' ? "Accepted ${s.nameOf(helperId)}'s offer. You'll see each cooking step here." : 'Confirmed with ${s.nameOf(helperId)}');
}

// ------------------------------------------------------------------ food: make or edit an offer

Future<void> _offerSheet(BuildContext context, Post p) async {
  final s = AppStore.instance;
  if (p.kind != 'food') return;
  final outer = context;
  await showAppSheet<void>(context, builder: (ctx) => _OfferSheet(post: p, outer: outer, me: s.me.id!));
}

class _OfferSheet extends StatefulWidget {
  const _OfferSheet({required this.post, required this.outer, required this.me});
  final Post post;
  final BuildContext outer;
  final String me;
  @override
  State<_OfferSheet> createState() => _OfferSheetState();
}

class _OfferSheetState extends State<_OfferSheet> {
  late final Offer? _o = widget.post.offers[widget.me];
  late final _price = TextEditingController(text: '${_o?.price ?? widget.post.price}');
  late final _note = TextEditingController(text: _o?.note ?? '');
  late int _eta = etaOptions.contains(_o?.eta) ? _o!.eta : 60;

  @override
  void dispose() {
    _price.dispose();
    _note.dispose();
    super.dispose();
  }

  Future<void> _send() async {
    final p = widget.post, s = AppStore.instance;
    final price = int.tryParse(_price.text.trim());
    if (price == null || price < 0 || price > 100000) {
      showToast(context, 'Price must be between 0 and 1,00,000');
      return;
    }
    if (!etaOptions.contains(_eta)) {
      showToast(context, "Pick when it'll be ready");
      return;
    }
    final note = _note.text.trim();
    final say = toaster(context);
    final r = await _putOffer(say, p, price, _eta, note.length > 140 ? note.substring(0, 140) : note);
    if (r == null) return;
    // the offer is in even if the sheet was swiped away meanwhile: still say hello, like the website
    if (_o == null) {
      await sendAutoMessage(say, p.id, widget.me, 'Hi! I can make this for ₹$price, ready in ${etaLabel(_eta)}.${note.isNotEmpty ? ' $note' : ''}');
    }
    final text = _o != null ? 'Offer updated' : 'Offer sent. ${s.nameOf(p.by)} can now compare and pick.';
    if (!mounted) return say(text);
    Navigator.pop(context);
    final outer = widget.outer;
    outer.mounted ? showToast(outer, text) : say(text);
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = widget.post;
    return SheetBody(
      kind: 'food',
      title: _o != null ? 'Edit your offer' : 'Make an offer',
      subtitle: '${p.title} · ${p.plates} ${plural(p.plates, 'plate', 'plates')} for ${s.nameOf(p.by)}',
      children: [
        if (p.details.isNotEmpty) ...[
          Banner2(color: c.food, child: Text('“${p.details}”')),
          gap16,
        ],
        TextField(
          controller: _price,
          keyboardType: TextInputType.number,
          inputFormatters: [FilteringTextInputFormatter.digitsOnly, LengthLimitingTextInputFormatter(6)],
          decoration: const InputDecoration(labelText: 'Your price (₹)', prefixText: '₹ '),
        ),
        gap16,
        ChoiceChips<int>(
          label: 'Ready in',
          options: etaOptions,
          value: _eta,
          labelOf: etaLabel,
          color: c.food,
          onChanged: (v) => setState(() => _eta = v),
        ),
        gap12,
        Hint('Their budget is ${inr(p.price)}. They need it ${p.until.toLowerCase()}.'),
        gap16,
        TextField(
          controller: _note,
          maxLength: 140,
          decoration: const InputDecoration(labelText: 'Note (optional)', hintText: 'Fresh rotis, made with less oil'),
        ),
        gap8,
        AsyncButton(label: _o != null ? 'Update offer' : 'Send offer', color: c.food, onPressed: s.canWrite ? _send : null),
        if (_o != null) ...[
          gap8,
          AsyncButton(
            label: 'Withdraw my offer',
            outlined: true,
            onPressed: s.canWrite
                ? () async {
                    final r = await runAction(context, () => Api.instance.delete('/posts/${p.id}/offer'));
                    if (r == null || !context.mounted) return;
                    Navigator.pop(context);
                    if (widget.outer.mounted) showToast(widget.outer, 'Offer withdrawn');
                  }
                : null,
          ),
        ],
      ],
    );
  }
}

// ------------------------------------------------------------------ offers on my request

/// The neighbors who accepted my open request, each with Chat and Confirm. Empty when none,
/// unless [showEmpty] asks for the website's "No one yet" line.
class OffersList extends StatelessWidget {
  const OffersList({super.key, required this.post, this.showEmpty = false});
  final Post post;
  final bool showEmpty;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = s.post(post.id) ?? post;
    if (!p.isRequest || p.by != s.me.id || p.status != 'open' || s.expired(p)) return const SizedBox.shrink();
    final kc = c.kind(p.kind);
    final w = s.canWrite;
    final radius = AppConfig.radiusKm.toStringAsFixed(0);
    final food = p.kind == 'food';

    final list = p.offers.entries.map((e) => (h: e.key, o: e.value, dist: distBetween(s, e.key, p))).toList();
    if (food) {
      list.sort((a, b) => a.o.price != b.o.price ? a.o.price.compareTo(b.o.price) : a.o.eta != b.o.eta ? a.o.eta.compareTo(b.o.eta) : a.o.at.compareTo(b.o.at));
    } else {
      list.sort((a, b) {
        final d = (a.dist ?? 99).compareTo(b.dist ?? 99);
        return d != 0 ? d : a.o.at.compareTo(b.o.at);
      });
    }
    final word = p.kind == 'bike' ? 'give you a ride' : 'lend it to you';
    if (list.isEmpty) {
      if (!showEmpty) return const SizedBox.shrink();
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 8),
        child: Hint(food
            ? 'No offers yet. Cooks within $radius km will send their price here, and you pick the one you like.'
            : 'No one yet. Neighbors within $radius km who can $word will show up here, and you pick one.'),
      );
    }
    final best = list.first.h;
    String? fastest;
    if (food && list.length > 1) {
      final byEta = [...list]..sort((a, b) => a.o.eta != b.o.eta ? a.o.eta.compareTo(b.o.eta) : a.o.price.compareTo(b.o.price));
      fastest = byEta.first.h;
    }
    final header = food
        ? '${list.length} ${plural(list.length, 'offer', 'offers')} · lowest price first'
        : '${list.length} ${plural(list.length, 'neighbor', 'neighbors')} can $word · closest first';

    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 8),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        FieldLabel(header),
        gap8,
        for (var i = 0; i < list.length; i++) ...[
          if (i > 0) gap8,
          _OfferRow(
            post: p,
            helper: list[i].h,
            offer: list[i].o,
            dist: list[i].dist,
            best: food ? list[i].h == best : i == 0,
            tag: food ? (list[i].h == best ? 'Best price' : null) : (i == 0 && list.length > 1 ? 'Closest' : null),
            fastest: list[i].h == fastest,
            color: kc,
            canWrite: w,
          ),
        ],
      ]),
    );
  }
}

class _OfferRow extends StatelessWidget {
  const _OfferRow({
    required this.post,
    required this.helper,
    required this.offer,
    required this.dist,
    required this.best,
    required this.tag,
    required this.fastest,
    required this.color,
    required this.canWrite,
  });
  final Post post;
  final String helper;
  final Offer offer;
  final double? dist;
  final bool best, fastest, canWrite;
  final String? tag;
  final Color color;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post;
    final food = p.kind == 'food';
    final price = food ? offer.price : p.price;
    final diff = p.price - offer.price;
    final sub = [repText(s, helper, p.kind), if (dist != null) '${fmtKm(dist!)} away', ago(offer.at, s.nowMs)].join(' · ');
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: best ? color.withValues(alpha: .07) : c.surface,
        borderRadius: BorderRadius.circular(14),
        border: Border.all(color: best ? color.withValues(alpha: .5) : c.line),
      ),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Avatar(helper),
          const SizedBox(width: 10),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Wrap(spacing: 6, runSpacing: 4, crossAxisAlignment: WrapCrossAlignment.center, children: [
                Text(s.nameOf(helper), style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 15.5)),
                if (s.isAdminId(helper)) Pill('Admin', color: c.accent),
                if (tag != null) Pill(tag!, color: c.ok),
                if (fastest) const Pill('Fastest'),
              ]),
              const SizedBox(height: 2),
              Text(sub, style: TextStyle(color: c.muted, fontSize: 13)),
              if (offer.note.isNotEmpty) Text('“${offer.note}”', style: TextStyle(color: c.muted, fontSize: 13, fontStyle: FontStyle.italic)),
            ]),
          ),
          const SizedBox(width: 8),
          Column(crossAxisAlignment: CrossAxisAlignment.end, children: [
            Text(inr(price), style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 17, fontFeatures: [FontFeature.tabularFigures()])),
            if (food) ...[
              Text(diff > 0 ? '${inr(diff)} under budget' : diff < 0 ? '${inr(-diff)} over budget' : 'Matches budget', style: TextStyle(color: c.muted, fontSize: 12)),
              Text('Ready in ${etaLabel(offer.eta)}', style: TextStyle(color: c.muted, fontSize: 12)),
            ],
          ]),
        ]),
        gap8,
        Row(children: [
          Expanded(
            child: OutlinedButton.icon(
              style: OutlinedButton.styleFrom(minimumSize: const Size(40, 40)),
              onPressed: () => openChat(context, postId: p.id, helperId: helper),
              icon: const Icon(Icons.chat_bubble_outline_rounded, size: 18),
              label: const Text('Chat'),
            ),
          ),
          gap8,
          Expanded(
            flex: 2,
            child: AsyncButton(
              small: true,
              color: color,
              label: food ? 'Accept ${inr(offer.price)}' : 'Go with ${s.nameOf(helper)}',
              onPressed: canWrite ? () => chooseHelper(context, p, helper) : null,
            ),
          ),
        ]),
      ]),
    );
  }
}

// ------------------------------------------------------------------ marketplace (from the chat header)

int _r50(double x) {
  final v = (x / 50).round() * 50;
  return v < 50 ? 50 : v;
}

/// A buyer makes (or changes) an offer on an item for sale. The server tells the seller in chat.
Future<void> marketOfferSheet(BuildContext context, Post p) async {
  final s = AppStore.instance;
  if (p.kind != 'sell') {
    showToast(context, errorWords['gone']!);
    return;
  }
  if (p.by == s.me.id) {
    showToast(context, "You can't accept your own request.");
    return;
  }
  if (p.status != 'open' || s.expired(p)) {
    showToast(context, "This item isn't for sale any more.");
    return;
  }
  if (!_canWrite(context)) return;
  final outer = context;
  await showAppSheet<void>(context, builder: (ctx) => _MarketOfferSheet(post: p, outer: outer));
}

class _MarketOfferSheet extends StatefulWidget {
  const _MarketOfferSheet({required this.post, required this.outer});
  final Post post;
  final BuildContext outer;
  @override
  State<_MarketOfferSheet> createState() => _MarketOfferSheetState();
}

class _MarketOfferSheetState extends State<_MarketOfferSheet> {
  late final Offer? _my = widget.post.offers[AppStore.instance.me.id];
  late final _price = TextEditingController(text: '${_my?.price ?? widget.post.price}');
  late final _note = TextEditingController(text: _my?.note ?? '');

  @override
  void dispose() {
    _price.dispose();
    _note.dispose();
    super.dispose();
  }

  Future<void> _send() async {
    final p = widget.post, free = p.price == 0;
    var price = 0;
    if (!free) {
      final v = int.tryParse(_price.text.trim());
      if (v == null || v < 1 || v > 100000) {
        showToast(context, 'Your price must be between 1 and 1,00,000');
        return;
      }
      price = v;
    }
    final note = _note.text.trim();
    final r = await _putOffer(toaster(context), p, price, 0, note.length > 140 ? note.substring(0, 140) : note);
    if (r == null || !mounted) return;
    Navigator.pop(context);
    if (widget.outer.mounted) showToast(widget.outer, '${_my != null ? 'Offer updated' : 'Sent'}! ${AppStore.instance.nameOf(p.by)} can accept it or reply in chat.');
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = widget.post, free = p.price == 0;
    final sug = free
        ? const <int>[]
        : {p.price, _r50(p.price * .95), _r50(p.price * .9), _r50(p.price * .85)}.where((v) => v > 0 && v <= p.price).toList();
    return SheetBody(
      kind: 'sell',
      title: free ? 'Ask for it' : _my != null ? 'Change your offer' : 'Make an offer',
      subtitle: '${s.nameOf(p.by)} gets it in chat. Nothing is paid now.',
      children: [
        Row(children: [
          if (p.thumbs.isNotEmpty) ...[AuthImage(p.thumbs.first, width: 56, height: 56), gap12],
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(p.title, style: const TextStyle(fontWeight: FontWeight.w800)),
              Text(free ? 'Free' : 'Asking ${inr(p.price)} · ${p.neg ? 'negotiable' : 'fixed price'}', style: TextStyle(color: c.muted)),
            ]),
          ),
        ]),
        gap16,
        if (!free) ...[
          TextField(
            controller: _price,
            keyboardType: TextInputType.number,
            inputFormatters: [FilteringTextInputFormatter.digitsOnly, LengthLimitingTextInputFormatter(6)],
            decoration: const InputDecoration(labelText: 'Your price (₹)', prefixText: '₹ '),
          ),
          gap8,
          Wrap(spacing: 8, runSpacing: 8, children: [
            for (final v in sug)
              ActionChip(label: Text('${v == p.price ? 'Full price ' : ''}${inr(v)}'), onPressed: () => setState(() => _price.text = '$v')),
          ]),
          if (!p.neg) ...[gap8, const Hint('The seller marked this as a fixed price, so a lower offer may be declined.')],
          gap16,
        ],
        TextField(
          controller: _note,
          maxLength: 140,
          decoration: InputDecoration(labelText: 'Message (optional)', hintText: free ? 'I can pick it up today at 6 pm' : 'I can pick it up this evening'),
        ),
        gap8,
        AsyncButton(label: free ? 'Send request' : _my != null ? 'Update offer' : 'Send offer', color: c.sell, onPressed: s.canWrite ? _send : null),
      ],
    );
  }
}

/// The seller agrees to sell an item to one neighbor (at their offered price).
Future<void> marketAcceptSheet(BuildContext context, Post p, String helperId) async {
  final s = AppStore.instance;
  if (p.kind != 'sell' || p.by != s.me.id) return;
  if (p.status != 'open') {
    showToast(context, 'This item is already sold or removed.');
    return;
  }
  if (!_canWrite(context)) return;
  final o = p.offers[helperId];
  final price = o?.price ?? p.price;
  final others = p.offers.keys.where((h) => h != helperId).length;
  final name = s.nameOf(helperId);
  final outer = context;
  await showAppSheet<void>(context, builder: (ctx) {
    final c = ctx.c;
    Widget li(String t) => Padding(
          padding: const EdgeInsets.only(bottom: 4),
          child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text('•  ', style: TextStyle(color: c.muted)),
            Expanded(child: Text(t, style: TextStyle(color: c.muted))),
          ]),
        );
    return SheetBody(
      kind: 'sell',
      title: '${p.price == 0 ? 'Give it' : 'Sell it'} to $name?',
      subtitle: p.title,
      children: [
        Row(children: [
          Text(p.price == 0 ? 'Free' : inr(price), style: ctx.tt.headlineSmall),
          if (o != null && p.price > 0 && price != p.price) ...[gap8, Pill('You asked ${inr(p.price)}')],
        ]),
        gap12,
        li('$name gets a message that it\'s theirs.'),
        li('The item stops showing to others${others > 0 ? ', and the other $others ${others == 1 ? 'request is' : 'requests are'} closed' : ''}.'),
        li('Meet, hand it over, and confirm the payment when you get it.'),
        gap16,
        AsyncButton(
          label: 'Yes, ${p.price == 0 ? 'give it' : 'sell for ${inr(price)}'}',
          color: c.sell,
          onPressed: AppStore.instance.canWrite
              ? () async {
                  final say = toaster(outer);
                  final r = await runAction(ctx, () => Api.instance.post('/posts/${p.id}/actions', {'action': 'choose', 'helper': helperId}));
                  if (r == null) return;
                  await sendAutoMessage(
                      say,
                      p.id,
                      helperId,
                      p.price == 0
                          ? "🎉 It's yours, free! Let's fix a time and place to hand it over."
                          : "🎉 Deal! It's yours for ${inr(price)}. Let's fix a time and place to meet. You can pay by UPI or cash from Marketplace → Buy → Your purchases.");
                  if (ctx.mounted) Navigator.pop(ctx);
                  say('Sold to $name. Confirm the payment when you get it.');
                }
              : null,
        ),
        gap8,
        OutlinedButton(onPressed: () => Navigator.pop(ctx), child: const Text('Not now')),
      ],
    );
  });
}
