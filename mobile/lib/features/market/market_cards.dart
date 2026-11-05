import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/models.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../chats/chat_screen.dart';
import '../deals/deal_bits.dart';
import '../deals/offers.dart';
import '../share/share_sheet.dart';
import 'item_sheet.dart';

/// When the listing was posted or last renewed.
int freshAt(Post p) => p.renewedAt > 0 ? p.renewedAt : p.at;

/// A square photo of the item, or the category's emoji when there's none.
class ItemThumb extends StatelessWidget {
  const ItemThumb({super.key, required this.post, required this.size, this.radius = 12});
  final Post post;
  final double size, radius;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    if (post.thumbs.isNotEmpty) return AuthImage(post.thumbs.first, width: size, height: size, radius: radius);
    return Container(
      width: size,
      height: size,
      alignment: Alignment.center,
      decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(radius)),
      child: Text(marketCat(post.cat).emoji, style: TextStyle(fontSize: size * .42)),
    );
  }
}

class _Tag extends StatelessWidget {
  const _Tag(this.text, this.color, {this.icon});
  final String text;
  final Color color;
  final IconData? icon;
  @override
  Widget build(BuildContext context) => Container(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
        decoration: BoxDecoration(color: color, borderRadius: BorderRadius.circular(99)),
        child: Row(mainAxisSize: MainAxisSize.min, children: [
          if (icon != null) ...[Icon(icon, size: 13, color: Colors.white), const SizedBox(width: 3)],
          Text(text, style: const TextStyle(color: Colors.white, fontWeight: FontWeight.w800, fontSize: 11.5)),
        ]),
      );
}

/// One item in the Buy grid (the website's `mkCard`).
class MarketCard extends StatelessWidget {
  const MarketCard({super.key, required this.post});
  final Post post;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post;
    final my = p.offers[s.me.id];
    return Card(
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: () => showItemSheet(context, p.id, fallback: p),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          Stack(children: [
            AspectRatio(
              aspectRatio: 1,
              child: p.thumbs.isNotEmpty
                  // sized, so a full photo (listings without thumbnails) is decoded at grid size
                  ? LayoutBuilder(builder: (ctx, box) => AuthImage(p.thumbs.first, radius: 0, width: box.maxWidth, height: box.maxHeight))
                  : Container(color: c.sunk, alignment: Alignment.center, child: Text(marketCat(p.cat).emoji, style: const TextStyle(fontSize: 44))),
            ),
            if (p.was > 0)
              const Positioned(left: 8, top: 8, child: _Tag('Price drop', Color(0xFFB3261E)))
            else if (p.price == 0)
              const Positioned(left: 8, top: 8, child: _Tag('Free', Color(0xFF1D7A4B))),
            if (p.photos.length > 1)
              Positioned(left: 8, bottom: 8, child: _Tag('${p.photos.length}', Colors.black54, icon: Icons.photo_camera_outlined)),
            Positioned(right: 2, top: 2, child: SaveHeart(postId: p.id, filled: true)),
            if (canSharePost(p, s.me.id, expired: s.expired(p)))
              Positioned(right: 2, bottom: 2, child: ShareButton(postId: p.id, compact: true, onPhoto: true)),
          ]),
          Padding(
            padding: const EdgeInsets.fromLTRB(10, 8, 10, 10),
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Wrap(spacing: 6, crossAxisAlignment: WrapCrossAlignment.end, children: [
                Text(priceText(p.price), style: const TextStyle(fontWeight: FontWeight.w900, fontSize: 16.5, fontFeatures: [FontFeature.tabularFigures()])),
                if (p.was > 0) Text(inr(p.was), style: TextStyle(color: c.muted, decoration: TextDecoration.lineThrough, fontSize: 13)),
              ]),
              Text(p.title, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w600)),
              const SizedBox(height: 2),
              Text('${p.cond} · ${fmtKm(s.distTo(p))}', maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 12.5)),
              Text(ago(freshAt(p), s.nowMs), style: TextStyle(color: c.muted, fontSize: 12.5)),
              if (my != null) ...[const SizedBox(height: 4), Pill('You offered ${inr(my.price)}', color: c.ok)],
            ]),
          ),
        ]),
      ),
    );
  }
}

/// A buyer's request on one of my items (the website's `reqRow`).
class BuyerRequestCard extends StatelessWidget {
  const BuyerRequestCard({super.key, required this.post, required this.helper, required this.offer});
  final Post post;
  final String helper;
  final Offer offer;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post, h = helper, o = offer;
    final w = s.canWrite;
    final d = distBetween(s, h, p);
    final sub = [
      'Offer ${p.price == 0 ? 'Free' : inr(o.price)}${p.price > 0 && o.price != p.price ? ' · you asked ${inr(p.price)}' : ''}',
      if (d != null) '${fmtKm(d)} away',
      ago(o.at, s.nowMs),
    ].join(' · ');
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          InkWell(borderRadius: BorderRadius.circular(12), onTap: () => showItemSheet(context, p.id, fallback: p), child: ItemThumb(post: p, size: 56)),
          gap12,
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
              Text.rich(TextSpan(children: [
                TextSpan(text: s.nameOf(h), style: const TextStyle(fontWeight: FontWeight.w800)),
                if (s.isAdminId(h)) TextSpan(text: ' (Admin)', style: TextStyle(color: c.accent, fontWeight: FontWeight.w700)),
                const TextSpan(text: ' wants '),
                TextSpan(text: p.title, style: const TextStyle(fontWeight: FontWeight.w800)),
              ])),
              const SizedBox(height: 2),
              Text(sub, style: TextStyle(color: c.muted, fontSize: 13, fontFeatures: const [FontFeature.tabularFigures()])),
              if (o.note.isNotEmpty) Text('“${o.note}”', style: TextStyle(color: c.muted, fontSize: 13, fontStyle: FontStyle.italic)),
              gap8,
              Wrap(spacing: 8, runSpacing: 8, children: [
                FilledButton(
                  style: FilledButton.styleFrom(backgroundColor: c.sell, foregroundColor: c.onKind('sell'), minimumSize: const Size(40, 38), padding: const EdgeInsets.symmetric(horizontal: 14)),
                  onPressed: w ? () => marketAcceptSheet(context, p, h) : null,
                  child: Text(p.price == 0 ? 'Give it to them' : 'Accept ${inr(o.price)}'),
                ),
                OutlinedButton.icon(
                  style: OutlinedButton.styleFrom(minimumSize: const Size(40, 38), padding: const EdgeInsets.symmetric(horizontal: 14)),
                  onPressed: () => openChat(context, postId: p.id, helperId: h),
                  icon: const Icon(Icons.chat_bubble_outline_rounded, size: 18),
                  label: const Text('Chat'),
                ),
                AsyncButton(
                  label: 'Decline',
                  small: true,
                  expand: false,
                  outlined: true,
                  onPressed: w
                      ? () async {
                          final name = s.nameOf(h);
                          await runAction(context, () => Api.instance.post('/posts/${p.id}/actions', {'action': 'decline', 'helper': h}),
                              success: 'Declined. $name was told politely.');
                        }
                      : null,
                ),
              ]),
            ]),
          ),
        ]),
      ),
    );
  }
}

/// One of my live listings (the website's `myItemCard`): requests, chats, days left and the seller's actions.
class MyItemCard extends StatelessWidget {
  const MyItemCard({super.key, required this.post});
  final Post post;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post;
    final w = s.canWrite;
    final reqN = p.offers.length, chats = p.threads.length;
    final ex = s.expired(p);
    final end = p.expiresAt > 0 ? p.expiresAt : p.at + 30 * 86400000;
    final days = ((end - s.nowMs) / 86400000).ceil().clamp(0, 1 << 20);
    Future<void> act(Map<String, dynamic> body, String done) async {
      await runAction(context, () => Api.instance.post('/posts/${p.id}/actions', body), success: done);
    }

    final smallStyle = OutlinedButton.styleFrom(minimumSize: const Size(40, 38), padding: const EdgeInsets.symmetric(horizontal: 14));
    Widget small(String label, VoidCallback? onTap, {IconData? icon}) => icon == null
        ? OutlinedButton(style: smallStyle, onPressed: onTap, child: Text(label))
        : OutlinedButton.icon(style: smallStyle, onPressed: onTap, icon: Icon(icon, size: 18), label: Text(label));

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          InkWell(borderRadius: BorderRadius.circular(12), onTap: () => showItemSheet(context, p.id, fallback: p), child: ItemThumb(post: p, size: 72)),
          gap12,
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
              Text(p.title, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 15.5)),
              Text.rich(
                TextSpan(children: [
                  TextSpan(text: priceText(p.price), style: const TextStyle(fontWeight: FontWeight.w700)),
                  if (p.was > 0) ...[const TextSpan(text: ' '), TextSpan(text: inr(p.was), style: const TextStyle(decoration: TextDecoration.lineThrough))],
                  TextSpan(text: ' · ${p.cond}${p.hasBill ? ' · Bill' : ''}'),
                ]),
                style: TextStyle(color: c.muted, fontFeatures: const [FontFeature.tabularFigures()]),
              ),
              gap8,
              Wrap(spacing: 6, runSpacing: 6, children: [
                Pill(ex ? 'Expired' : 'Live', color: ex ? c.danger : c.ok),
                Pill('$reqN ${plural(reqN, 'request', 'requests')}'),
                Pill('$chats ${plural(chats, 'chat', 'chats')}'),
                if (!ex) Pill(days <= 1 ? 'Ends today' : '$days days left'),
              ]),
              gap8,
              Wrap(spacing: 8, runSpacing: 8, children: [
                small('View', () => showItemSheet(context, p.id, fallback: p)),
                small('Edit price', w ? () => showPriceSheet(context, p) : null),
                if (ex || days <= 7)
                  AsyncButton(
                    label: 'Renew 30 days',
                    small: true,
                    expand: false,
                    color: c.sell,
                    onPressed: w ? () => act({'action': 'renew'}, 'Renewed. It stays live for 30 more days.') : null,
                  ),
                if (canSharePost(p, s.me.id, expired: ex)) ShareButton(postId: p.id),
                if (chats > 0) small('Chats', () => openChat(context, postId: p.id, helperId: ''), icon: Icons.chat_bubble_outline_rounded),
                AsyncButton(label: 'Sold', small: true, expand: false, outlined: true, onPressed: w ? () => act({'action': 'close'}, "Congrats, it's sold! 🎉") : null),
                AsyncButton(label: 'Remove', small: true, expand: false, outlined: true, onPressed: w ? () => act({'action': 'close'}, 'Listing removed') : null),
              ]),
            ]),
          ),
        ]),
      ),
    );
  }
}
