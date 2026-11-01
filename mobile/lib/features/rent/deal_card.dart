import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../chats/chat_screen.dart';
import '../deals/offers.dart';
import '../deals/pay_panel.dart';
import '../share/share_sheet.dart';

/// The website's `statusPill` for a rent request or a marketplace deal.
class WebStatusPill extends StatelessWidget {
  const WebStatusPill(this.post, {super.key});
  final Post post;

  @override
  Widget build(BuildContext context) {
    return Ticker(builder: (context) {
      final s = context.store;
      final c = context.c;
      final p = s.post(post.id) ?? post;
      if (p.status == 'accepted' && p.kind == 'sell') return Pill(p.helper == s.me.id ? "You're buying this" : 'Sold to ${s.nameOf(p.helper)}', color: c.ok);
      if (p.status == 'accepted') return Pill(p.helper == s.me.id ? 'You said yes' : '${s.nameOf(p.helper)} said yes', color: c.ok);
      if (p.status == 'done') return Pill('Order completed', color: c.ok, icon: Icons.check_rounded);
      if (p.status == 'open' && s.expired(p)) return Pill(p.isRequest ? "Time's up" : 'Expired');
      final left = p.status == 'open' && p.isRequest ? s.timeLeft(p) : '';
      if (p.by == s.me.id) return Pill('Waiting for neighbors${left.isNotEmpty ? ' · $left' : ''}', color: c.warn);
      return left.isNotEmpty ? Pill(left, icon: Icons.timer_outlined, color: c.warn) : const SizedBox.shrink();
    });
  }
}

/// A rent request or a marketplace deal as a card (the website's `postCard` for these kinds):
/// who, what, offers or "you offered", payment, rating, status and the actions.
class DealCard extends StatelessWidget {
  const DealCard({super.key, required this.post, this.onOpenItem});
  final Post post;

  /// Marketplace: opens the item's detail sheet (tap on the photo).
  final VoidCallback? onOpenItem;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = s.post(post.id) ?? post;
    final me = s.me.id;
    final mine = p.by == me;
    final sell = p.kind == 'sell';
    final kc = c.kind(p.kind);
    final w = s.canWrite;
    final nThreads = p.threads.length;
    final sub = mine ? ago(p.at, s.nowMs) : '${fmtKm(s.distTo(p))} away · ${ago(p.at, s.nowMs)}';
    final name = mine ? (sell ? 'Your item' : 'Your request') : s.nameOf(p.by);

    final acts = <Widget>[];
    Widget act(String label, Future<void> Function() fn, {bool primary = false, IconData? icon}) =>
        AsyncButton(label: label, icon: icon, small: true, expand: false, outlined: !primary, color: primary ? kc : null, onPressed: fn);
    Future<void> owner(String action, String done) async {
      await runAction(context, () => Api.instance.post('/posts/${p.id}/actions', {'action': action}), success: done);
    }

    if (mine) {
      if (nThreads > 0) {
        acts.add(act('$nThreads ${plural(nThreads, 'neighbor', 'neighbors')} messaged', () => openChat(context, postId: p.id, helperId: ''),
            primary: true, icon: Icons.chat_bubble_outline_rounded));
      }
      if (p.status == 'accepted') {
        acts.add(AsyncButton(
            label: 'Mark done',
            small: true,
            expand: false,
            outlined: true,
            onPressed: w ? () => owner('done', 'Nice! You made a new friend.') : null));
        if (p.pay?.state != 'confirmed') {
          acts.add(AsyncButton(
              label: sell ? 'Sale fell through' : 'Choose someone else',
              small: true,
              expand: false,
              outlined: true,
              onPressed: w ? () => owner('reopen', 'Your request is visible to neighbors again') : null));
        }
      }
      if (p.status == 'open') {
        acts.add(AsyncButton(
            label: sell ? 'Mark sold' : 'Remove',
            small: true,
            expand: false,
            outlined: true,
            onPressed: w ? () => owner('close', sell ? "Congrats, it's sold!" : 'Request removed') : null));
      }
      if (canSharePost(p, me, expired: s.expired(p))) acts.add(ShareButton(postId: p.id));
    } else {
      if (p.status == 'open' && !sell && !s.expired(p)) {
        acts.add(p.offers[me] != null
            ? AsyncButton(label: 'Withdraw', small: true, expand: false, outlined: true, onPressed: w ? () => withdrawOffer(context, p) : null)
            : AsyncButton(label: kindInfo[p.kind]!.verb, small: true, expand: false, color: kc, onPressed: w ? () => acceptRequest(context, p) : null));
      }
      acts.add(act(sell ? 'Message seller' : 'Chat', () => openChat(context, postId: p.id, helperId: me ?? ''), icon: Icons.chat_bubble_outline_rounded));
    }

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          Row(children: [
            Avatar(p.by, size: 36),
            const SizedBox(width: 10),
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Wrap(spacing: 6, crossAxisAlignment: WrapCrossAlignment.center, children: [
                  Text(name, style: const TextStyle(fontWeight: FontWeight.w800)),
                  if (!mine && s.isAdminId(p.by)) Pill('Admin', color: c.accent),
                ]),
                Text(sub, style: TextStyle(color: c.muted, fontSize: 13)),
              ]),
            ),
          ]),
          gap12,
          if (sell) _SellBody(post: p, onOpen: onOpenItem) else _RentBody(post: p),
          ..._extras(context, s, p),
          PayPanel(post: p),
          gap8,
          Wrap(spacing: 6, runSpacing: 6, children: [
            WebStatusPill(p),
            if (p.adminEdited) const Pill('Edited by admin'),
          ]),
          if (acts.isNotEmpty) ...[
            gap12,
            Wrap(spacing: 8, runSpacing: 8, children: acts),
          ],
        ]),
      ),
    );
  }

  // the website's foodExtras() for rent (marketplace has none)
  List<Widget> _extras(BuildContext context, AppStore s, Post p) {
    if (p.kind == 'sell') return const [];
    final mine = p.by == s.me.id;
    if (p.status == 'accepted' || p.status == 'done') {
      if (!(mine || p.helper == s.me.id)) return const [];
      return [RatePanel(post: p)];
    }
    if (p.status != 'open') return const [];
    if (mine) return s.expired(p) ? const [] : [OffersList(post: p, showEmpty: true)];
    if (p.offers[s.me.id] != null) {
      return [
        gap8,
        Banner2(
          color: context.c.kind(p.kind),
          child: Text('You offered to help. ${s.nameOf(p.by)} will confirm, then you can plan in chat.'),
        ),
      ];
    }
    return const [];
  }
}

class _RentBody extends StatelessWidget {
  const _RentBody({required this.post});
  final Post post;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final p = post;
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      Text('Needs: ${p.title}', style: context.tt.titleMedium),
      if (p.details.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 4), child: Text(p.details, style: TextStyle(color: c.muted))),
      gap8,
      Wrap(spacing: 6, runSpacing: 6, children: [
        Pill('${inr(p.price)} rent', color: c.rent),
        Pill('For ${p.dur}'),
      ]),
    ]);
  }
}

class _SellBody extends StatelessWidget {
  const _SellBody({required this.post, this.onOpen});
  final Post post;
  final VoidCallback? onOpen;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final p = post;
    return Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
      if (p.thumbs.isNotEmpty) ...[
        InkWell(
          borderRadius: BorderRadius.circular(12),
          onTap: onOpen,
          child: Semantics(label: 'Open item', button: true, child: AuthImage(p.thumbs.first, width: 64, height: 64)),
        ),
        gap12,
      ],
      Expanded(
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(p.title, style: context.tt.titleMedium),
          if (p.details.isNotEmpty)
            Padding(padding: const EdgeInsets.only(top: 4), child: Text(p.details, maxLines: 3, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted))),
          gap8,
          Wrap(spacing: 6, runSpacing: 6, children: [
            Pill(priceText(p.price), color: c.sell),
            Pill(p.cond),
            const Pill('Marketplace', icon: Icons.storefront_outlined),
          ]),
        ]),
      ),
    ]);
  }
}
