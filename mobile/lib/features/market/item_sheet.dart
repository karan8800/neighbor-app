import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/media.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/nav.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../account/person_sheet.dart';
import '../chats/chat_screen.dart';
import '../deals/offers.dart';
import '../rent/post_rules.dart';
import '../share/share_sheet.dart';
import 'saved.dart';

/// Ask the Market screen to show "Your purchases" (Buy tab, scrolled to the top).
final ValueNotifier<int> showPurchases = ValueNotifier<int>(0);

const _heart = Color(0xFFE0245E);

/// The heart on a listing: save it for later (kept on this phone).
class SaveHeart extends StatelessWidget {
  const SaveHeart({super.key, required this.postId, this.filled = false});
  final String postId;

  /// Draw on a round white background (over a photo).
  final bool filled;

  @override
  Widget build(BuildContext context) {
    return ValueListenableBuilder<int>(
      valueListenable: savedRev,
      builder: (context, _, _) {
        final on = savedSet().contains(postId);
        final icon = Icon(on ? Icons.favorite_rounded : Icons.favorite_border_rounded, color: on ? _heart : (filled ? Colors.black87 : context.c.muted), size: 22);
        return Semantics(
          toggled: on,
          child: IconButton(
            tooltip: on ? 'Remove from saved' : 'Save for later',
            style: filled ? IconButton.styleFrom(backgroundColor: Colors.white.withValues(alpha: .9), minimumSize: const Size(36, 36), padding: EdgeInsets.zero) : null,
            icon: icon,
            onPressed: () {
              final now = toggleSaved(postId);
              showToast(context, now ? 'Saved. Find it under ❤️ Saved.' : 'Removed from saved');
            },
          ),
        );
      },
    );
  }
}

/// The item's detail sheet (the website's `mkSheet`): photos, price, condition, details, bill, seller and actions.
/// [fallback] is the post as the caller holds it (for example a search result up to 5 km away that the
/// 3 km feed doesn't carry), used when the store has no copy.
Future<void> showItemSheet(BuildContext context, String postId, {Post? fallback}) async {
  final p = AppStore.instance.post(postId) ?? fallback;
  if (p == null || p.kind != 'sell') {
    showToast(context, errorWords['gone']!);
    return;
  }
  await showAppSheet<void>(context, builder: (ctx) => _ItemSheet(postId: postId, initial: p));
}

class _ItemSheet extends StatelessWidget {
  const _ItemSheet({required this.postId, required this.initial});
  final String postId;
  final Post initial;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = s.post(postId) ?? initial;
    final me = s.me.id;
    final mine = p.by == me;
    final my = p.offers[me];
    final live = p.status == 'open' && !s.expired(p);
    final cat = marketCat(p.cat);
    final dist = s.distTo(p);
    final w = s.canWrite;

    Widget note(IconData icon, String title, String sub, {Color? color}) => Banner2(
          color: color ?? c.sell,
          icon: icon,
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(title, style: const TextStyle(fontWeight: FontWeight.w800)),
            Text(sub, style: TextStyle(color: c.muted)),
          ]),
        );
    Widget chatBtn() => OutlinedButton.icon(
          onPressed: () => openChat(context, postId: p.id, helperId: me ?? ''),
          icon: const Icon(Icons.chat_bubble_outline_rounded, size: 18),
          label: const Text('Chat'),
        );

    final List<Widget> acts;
    if (mine) {
      acts = [
        FilledButton(
          style: FilledButton.styleFrom(backgroundColor: c.sell, foregroundColor: c.onKind('sell')),
          onPressed: () {
            Navigator.pop(context);
            AppNav.instance.go('sell', sub: 'sell'); // the sheet may be open from another tab
          },
          child: const Text('Manage it in Sell'),
        ),
      ];
    } else if ((p.status == 'accepted' || p.status == 'done') && p.helper == me) {
      acts = [
        note(Icons.celebration_outlined, "It's yours for ${priceText(p.price)}", 'Meet ${s.nameOf(p.by)}, check it, then pay from Your purchases.', color: c.ok),
        gap12,
        Row(children: [
          Expanded(child: chatBtn()),
          gap8,
          Expanded(
            child: FilledButton(
              style: FilledButton.styleFrom(backgroundColor: c.sell, foregroundColor: c.onKind('sell')),
              onPressed: () {
                Navigator.pop(context);
                AppNav.instance.go('sell', sub: 'buy'); // the sheet may be open from another tab
                showPurchases.value++;
              },
              child: const Text('Pay / details'),
            ),
          ),
        ]),
      ];
    } else if (!live) {
      acts = [
        EmptyState(title: p.status == 'open' ? 'Listing expired' : 'Sold', body: "This item isn't available any more."),
      ];
    } else if (my != null) {
      acts = [
        note(Icons.front_hand_outlined, 'Your offer: ${p.price == 0 ? 'asked for it' : inr(my.price)}',
            'Sent ${ago(my.at, s.nowMs)}. ${s.nameOf(p.by)} will accept or reply in chat.'),
        gap12,
        Row(children: [
          Expanded(child: chatBtn()),
          gap8,
          Expanded(child: OutlinedButton(onPressed: w ? () => marketOfferSheet(context, p) : null, child: const Text('Change offer'))),
        ]),
        gap8,
        AsyncButton(label: 'Withdraw my request', outlined: true, onPressed: w ? () => withdrawOffer(context, p) : null),
      ];
    } else {
      acts = [
        Row(children: [
          Expanded(child: chatBtn()),
          gap8,
          Expanded(
            child: FilledButton(
              style: FilledButton.styleFrom(backgroundColor: c.sell, foregroundColor: c.onKind('sell')),
              onPressed: w ? () => marketOfferSheet(context, p) : null,
              child: Text(p.price == 0 ? 'Ask for it' : 'Make an offer'),
            ),
          ),
        ]),
      ];
    }

    return SingleChildScrollView(
      padding: const EdgeInsets.fromLTRB(20, 0, 20, 24),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, mainAxisSize: MainAxisSize.min, children: [
        Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(p.title, style: context.tt.titleLarge),
              Text('${cat.emoji} ${cat.label} · ${mine ? 'Your listing' : '${fmtKm(dist)} away'}', style: TextStyle(color: c.muted)),
            ]),
          ),
          if (canSharePost(p, me, expired: s.expired(p))) ShareButton(postId: p.id, compact: true),
          if (!mine) SaveHeart(postId: p.id),
        ]),
        gap16,
        if (p.photos.isNotEmpty) ...[_Gallery(photos: p.photos, title: p.title), gap16],
        Wrap(spacing: 8, runSpacing: 6, crossAxisAlignment: WrapCrossAlignment.center, children: [
          Text(priceText(p.price), style: context.tt.headlineSmall?.copyWith(fontFeatures: const [FontFeature.tabularFigures()])),
          if (p.was > 0) ...[
            Text(inr(p.was), style: TextStyle(color: c.muted, decoration: TextDecoration.lineThrough, fontSize: 16)),
            Pill('${((1 - p.price / p.was) * 100).round()}% off', color: c.danger),
          ],
          if (p.price > 0) Pill(p.neg ? 'Negotiable' : 'Fixed price'),
        ]),
        gap12,
        Wrap(spacing: 6, runSpacing: 6, children: [
          Pill(p.cond),
          if (p.age.isNotEmpty) Pill('${p.age} old'),
          Pill('Posted ${ago(p.renewedAt > 0 ? p.renewedAt : p.at, s.nowMs)}'),
          if (p.hasBill) Pill('Bill', color: c.ok, icon: Icons.receipt_long_outlined),
        ]),
        if (condHint[p.cond] != null) ...[gap8, Hint('${p.cond}: ${condHint[p.cond]}')],
        if (p.details.isNotEmpty) ...[gap12, Text(p.details, style: const TextStyle(fontSize: 15.5, height: 1.35))],
        if (p.bill.isNotEmpty) ...[
          gap12,
          _BillTile(post: p),
        ] else if (p.hasBill) ...[
          gap12,
          note(Icons.receipt_long_outlined, 'Bill available', '${s.nameOf(p.by)} shares it with people who send a request.'),
        ],
        if (!mine) ...[
          gap16,
          InkWell(
            borderRadius: BorderRadius.circular(14),
            onTap: () => showPersonSheet(context, p.by),
            child: Container(
              padding: const EdgeInsets.all(12),
              decoration: BoxDecoration(borderRadius: BorderRadius.circular(14), border: Border.all(color: c.line)),
              child: Row(children: [
                Avatar(p.by),
                gap12,
                Expanded(
                  child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                    Wrap(spacing: 6, crossAxisAlignment: WrapCrossAlignment.center, children: [
                      Text(s.nameOf(p.by), style: const TextStyle(fontWeight: FontWeight.w800)),
                      if (s.isAdminId(p.by)) Pill('Admin', color: c.accent),
                    ]),
                    Text('${p.area.isEmpty ? 'Nearby' : p.area} · ${fmtKm(dist)} away · See profile', style: TextStyle(color: c.muted, fontSize: 13)),
                  ]),
                ),
                Icon(Icons.chevron_right_rounded, color: c.muted),
              ]),
            ),
          ),
          gap8,
          Theme(
            data: Theme.of(context).copyWith(dividerColor: Colors.transparent),
            child: ExpansionTile(
              tilePadding: EdgeInsets.zero,
              leading: Icon(Icons.shield_outlined, color: c.ok),
              title: const Text('Safe deal tips', style: TextStyle(fontWeight: FontWeight.w700)),
              expandedCrossAxisAlignment: CrossAxisAlignment.start,
              children: const [
                _Tip('Meet in a public place nearby, in daylight.'),
                _Tip('Check the item, and the bill, before you pay.'),
                _Tip('Pay only when you have the item. Never pay an advance to "book" it.'),
                _Tip('Never share an OTP or your UPI PIN. You never need a PIN to receive money.'),
                SizedBox(height: 8),
              ],
            ),
          ),
        ],
        gap16,
        ...acts,
      ]),
    );
  }
}

class _Tip extends StatelessWidget {
  const _Tip(this.text);
  final String text;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Padding(
      padding: const EdgeInsets.only(bottom: 4),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text('•  ', style: TextStyle(color: c.muted)),
        Expanded(child: Text(text, style: TextStyle(color: c.muted))),
      ]),
    );
  }
}

/// Swipeable photos with dots; tap one to see it full screen.
class _Gallery extends StatefulWidget {
  const _Gallery({required this.photos, required this.title});
  final List<String> photos;
  final String title;
  @override
  State<_Gallery> createState() => _GalleryState();
}

class _GalleryState extends State<_Gallery> {
  final _pc = PageController();
  int _i = 0;

  @override
  void dispose() {
    _pc.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final n = widget.photos.length;
    return Column(children: [
      AspectRatio(
        aspectRatio: 4 / 3,
        child: PageView.builder(
          controller: _pc,
          itemCount: n,
          onPageChanged: (i) => setState(() => _i = i),
          itemBuilder: (ctx, i) => Padding(
            padding: const EdgeInsets.symmetric(horizontal: 2),
            child: Semantics(
              label: '${widget.title}, photo ${i + 1} of $n',
              button: true,
              child: GestureDetector(
                onTap: () => openPhoto(context, widget.photos[i]),
                child: LayoutBuilder(builder: (ctx, box) => AuthImage(widget.photos[i], radius: 14, width: box.maxWidth, height: box.maxHeight)),
              ),
            ),
          ),
        ),
      ),
      if (n > 1) ...[
        gap8,
        Row(mainAxisAlignment: MainAxisAlignment.center, children: [
          for (var i = 0; i < n; i++)
            AnimatedContainer(
              duration: const Duration(milliseconds: 200),
              margin: const EdgeInsets.symmetric(horizontal: 3),
              width: i == _i ? 18 : 7,
              height: 7,
              decoration: BoxDecoration(color: i == _i ? c.sell : c.line, borderRadius: BorderRadius.circular(9)),
            ),
        ]),
      ],
    ]);
  }
}

/// The seller's bill: a PDF opens in the phone's viewer, a photo full screen.
class _BillTile extends StatefulWidget {
  const _BillTile({required this.post});
  final Post post;
  @override
  State<_BillTile> createState() => _BillTileState();
}

class _BillTileState extends State<_BillTile> {
  bool _busy = false;

  Future<void> _open() async {
    final p = widget.post;
    if (!p.billPdf) {
      await openPhoto(context, p.bill);
      return;
    }
    if (_busy) return;
    setState(() => _busy = true);
    try {
      await Media.openPdf(context, p.bill);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final pdf = widget.post.billPdf;
    return Material(
      color: c.sunk,
      borderRadius: BorderRadius.circular(14),
      child: InkWell(
        borderRadius: BorderRadius.circular(14),
        onTap: _open,
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Row(children: [
            Icon(pdf ? Icons.picture_as_pdf_outlined : Icons.receipt_long_outlined, color: c.sell),
            gap12,
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                const Text('Bill / invoice', style: TextStyle(fontWeight: FontWeight.w800)),
                Text(pdf ? 'PDF · tap to open' : 'Photo · tap to view', style: TextStyle(color: c.muted, fontSize: 13)),
              ]),
            ),
            if (_busy) const SizedBox(width: 20, height: 20, child: CircularProgressIndicator(strokeWidth: 2.4)) else Icon(Icons.open_in_new_rounded, color: c.muted, size: 20),
          ]),
        ),
      ),
    );
  }
}

// ------------------------------------------------------------------ edit price (mkPriceSheet)

Future<void> showPriceSheet(BuildContext context, Post p) async {
  final s = AppStore.instance;
  if (p.kind != 'sell' || p.by != s.me.id) return;
  if (!s.canWrite) {
    showToast(context, 'You can only view this page right now.');
    return;
  }
  await showAppSheet<void>(context, builder: (ctx) => _PriceSheet(post: p, outer: context));
}

class _PriceSheet extends StatefulWidget {
  const _PriceSheet({required this.post, required this.outer});
  final Post post;
  final BuildContext outer;
  @override
  State<_PriceSheet> createState() => _PriceSheetState();
}

class _PriceSheetState extends State<_PriceSheet> {
  late final _price = TextEditingController(text: '${widget.post.price}');

  @override
  void dispose() {
    _price.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final p = widget.post;
    final price = intField(context, _price.text, 0, 100000, 'Price');
    if (price == null) return;
    if (price == p.price) {
      Navigator.pop(context);
      return;
    }
    final r = await runAction(context, () => Api.instance.post('/posts/${p.id}/actions', {'action': 'price', 'price': price}));
    if (r == null || !mounted) return;
    Navigator.pop(context);
    final outer = widget.outer;
    showToast(outer.mounted ? outer : context, price < p.price ? 'Price dropped to ${price > 0 ? inr(price) : 'free'}.' : 'Price updated.');
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = s.post(widget.post.id) ?? widget.post;
    final n = p.offers.length + p.threads.length;
    return SheetBody(kind: 'sell', title: 'Edit price', subtitle: p.title, children: [
      TextField(
        controller: _price,
        autofocus: true,
        keyboardType: TextInputType.number,
        inputFormatters: [FilteringTextInputFormatter.digitsOnly, LengthLimitingTextInputFormatter(6)],
        decoration: const InputDecoration(labelText: 'New price (₹, 0 = free)', prefixText: '₹ '),
      ),
      gap8,
      Hint('A lower price shows a "Price drop" tag${n > 0 ? ' and tells the people who asked about it' : ''}.'),
      gap16,
      AsyncButton(label: 'Save price', color: c.sell, onPressed: s.canWrite ? _save : null),
    ]);
  }
}
