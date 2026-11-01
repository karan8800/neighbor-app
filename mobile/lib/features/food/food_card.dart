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
import 'food_common.dart';
import 'food_track.dart';

const _viewOnly = 'You can only view this page right now.';

/// The website's statusPill for a food request or order.
Widget foodStatusPill(BuildContext context, Post p) {
  final s = context.store;
  final c = context.c;
  if (p.status == 'accepted') return Pill(p.helper == s.me.id ? 'You said yes' : '${s.nameOf(p.helper)} said yes', color: c.ok);
  if (p.status == 'done') return Pill('Order completed', color: c.ok, icon: Icons.check_rounded);
  if (p.status == 'closed') return Pill('Closed', color: c.muted);
  if (s.expired(p)) return Pill(p.isRequest ? "Time's up" : 'Expired', color: c.muted);
  final left = p.isRequest ? s.timeLeft(p) : '';
  if (p.by == s.me.id) return Pill('Waiting for neighbors${left.isNotEmpty ? ' · $left' : ''}', color: c.warn);
  return left.isNotEmpty ? Pill(left, color: c.warn, icon: Icons.timer_outlined) : const SizedBox.shrink();
}

/// Cooking steps, delivery details and rating for a food deal I'm part of; my private drop and the
/// offers on my open request; or my own offer on a neighbor's request (the website's foodExtras).
class FoodExtras extends StatelessWidget {
  const FoodExtras({super.key, required this.post});
  final Post post;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post;
    final mine = p.by == s.me.id;
    if (p.status == 'accepted' || p.status == 'done') {
      if (!(mine || p.helper == s.me.id)) return const SizedBox.shrink();
      return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        FoodTracker(post: p),
        DeliveryBox(post: p),
        RatePanel(post: p),
      ]);
    }
    if (p.status != 'open') return const SizedBox.shrink();
    if (mine) {
      if (s.expired(p)) return const SizedBox.shrink();
      return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        MyDropBox(post: p),
        OffersList(post: p, showEmpty: true),
      ]);
    }
    final o = p.offers[s.me.id];
    if (o != null) {
      return Container(
        margin: const EdgeInsets.only(top: 10),
        padding: const EdgeInsets.all(12),
        decoration: BoxDecoration(color: c.food.withValues(alpha: .07), borderRadius: BorderRadius.circular(12)),
        child: Text.rich(TextSpan(children: [
          const TextSpan(text: 'Your offer: '),
          TextSpan(text: inr(o.price), style: const TextStyle(fontWeight: FontWeight.w800)),
          TextSpan(text: ', ready in ${etaLabel(o.eta)}. ${s.nameOf(p.by)} will pick one.'),
        ])),
      );
    }
    final n = p.offerCount;
    if (n > 0) {
      return Padding(
        padding: const EdgeInsets.only(top: 8),
        child: Align(alignment: Alignment.centerLeft, child: Pill('$n ${n == 1 ? 'cook has' : 'cooks have'} offered')),
      );
    }
    return const SizedBox.shrink();
  }
}

/// A food request or a home-food order, as a card with its actions (the website's postCard).
class FoodPostCard extends StatelessWidget {
  const FoodPostCard({super.key, required this.post});
  final Post post;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = s.post(post.id) ?? post;
    final me = s.me.id;
    final mine = p.by == me;
    final w = s.canWrite;
    final who = mine
        ? (p.isOrder && p.helper != null ? 'Your order from ${s.nameOf(p.helper)}' : 'Your request')
        : p.isOrder
            ? 'Order from ${s.nameOf(p.by)}'
            : s.nameOf(p.by);
    final sub = mine ? ago(p.at, s.nowMs) : '${fmtKm(s.distTo(p))} away · ${ago(p.at, s.nowMs)}';
    final n = p.threads.length;

    final acts = <Widget>[];
    if (mine) {
      if (n > 0) {
        acts.add(FilledButton.icon(
          style: FilledButton.styleFrom(backgroundColor: c.food, foregroundColor: c.onKind('food'), minimumSize: const Size(40, 38), padding: const EdgeInsets.symmetric(horizontal: 14)),
          onPressed: () => openChat(context, postId: p.id, helperId: ''),
          icon: const Icon(Icons.chat_bubble_outline_rounded, size: 18),
          label: Text('$n ${n == 1 ? 'neighbor' : 'neighbors'} messaged'),
        ));
      }
      if (p.status == 'accepted') {
        acts.add(_ActButton('Mark done', w ? () => _owner(context, p, 'done', 'Enjoy your meal! Rate your cook below.') : null));
        if (p.pay?.state != 'confirmed' && !p.isOrder && p.seg == null) {
          acts.add(_ActButton('Choose someone else', w ? () => _owner(context, p, 'reopen', 'Your request is visible to neighbors again') : null));
        }
      }
      if (p.status == 'open') acts.add(_ActButton('Remove', w ? () => _remove(context, p) : null));
      if (canSharePost(p, me, expired: s.expired(p))) acts.add(ShareButton(postId: p.id));
    } else {
      if (p.status == 'open' && !p.isOrder && !s.expired(p)) {
        final offered = p.offers[me] != null;
        acts.add(AsyncButton(
          small: true,
          expand: false,
          color: c.food,
          label: offered ? 'Edit offer' : 'Make an offer',
          onPressed: w ? () => acceptRequest(context, p) : null,
        ));
        if (offered) acts.add(_ActButton('Withdraw', w ? () => withdrawOffer(context, p) : null));
      }
      acts.add(smallButton('Chat', me == null ? null : () => openChat(context, postId: p.id, helperId: me)));
    }
    if (p.isOrder && p.status == 'accepted' && (p.pay == null || p.pay!.state == 'notreceived')) {
      acts.add(_ActButton('Cancel order', w ? () => _cancelOrder(context, p) : null));
    }

    final pills = <Widget>[
      foodStatusPill(context, p),
      if (p.adminEdited) const Pill('Edited by admin'),
    ];

    return FoodCard(
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Row(children: [
          Avatar(p.by, size: 38),
          const SizedBox(width: 10),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Wrap(spacing: 6, crossAxisAlignment: WrapCrossAlignment.center, children: [
                Text(who, style: const TextStyle(fontWeight: FontWeight.w800)),
                if (!mine && s.isAdminId(p.by)) Pill('Admin', color: c.accent),
              ]),
              Text(sub, style: TextStyle(color: c.muted, fontSize: 13)),
            ]),
          ),
        ]),
        gap12,
        _Body(post: p),
        FoodExtras(post: p),
        PayPanel(post: p),
        gap8,
        Wrap(spacing: 6, runSpacing: 6, children: pills),
        ActRow(children: acts),
      ]),
    );
  }

  static Future<void> _owner(BuildContext context, Post p, String action, String done) async {
    if (!AppStore.instance.canWrite) {
      showToast(context, _viewOnly);
      return;
    }
    await runAction(context, () => Api.instance.post('/posts/${p.id}/actions', {'action': action}), success: done);
  }

  static Future<void> _remove(BuildContext context, Post p) async {
    final ok = await confirm(context, title: 'Remove this request?', body: "Neighbors won't see it any more.", ok: 'Remove', danger: true);
    if (!ok || !context.mounted) return;
    await _owner(context, p, 'close', 'Request removed');
  }

  static Future<void> _cancelOrder(BuildContext context, Post p) async {
    if (!p.isOrder) return;
    if (!AppStore.instance.canWrite) {
      showToast(context, _viewOnly);
      return;
    }
    final ok = await confirm(context, title: 'Cancel this order?', body: '${p.title} · ${inr(p.price)}', ok: 'Cancel order', cancel: 'Keep it', danger: true);
    if (!ok || !context.mounted) return;
    await runAction(context, () => Api.instance.post('/posts/${p.id}/cancel-order'), success: 'Order cancelled. The plates are back on the listing.');
  }
}

class _ActButton extends StatelessWidget {
  const _ActButton(this.label, this.onPressed);
  final String label;
  final Future<void> Function()? onPressed;
  @override
  Widget build(BuildContext context) => AsyncButton(small: true, expand: false, outlined: true, label: label, onPressed: onPressed);
}

/// Title, details and the price line of a food request or order (the website's postBody).
class _Body extends StatelessWidget {
  const _Body({required this.post});
  final Post post;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final p = post;
    final title = Text(p.title, style: context.tt.titleMedium?.copyWith(fontWeight: FontWeight.w800));
    final details = p.details.isEmpty ? null : Padding(padding: const EdgeInsets.only(top: 2), child: Text(p.details, style: TextStyle(color: c.muted)));
    final price = Pill(inr(p.price), color: c.food);
    if (p.isOrder) {
      return Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        if (p.photos.isNotEmpty) ...[
          GestureDetector(onTap: () => openPhoto(context, p.photos.first), child: AuthImage(p.photos.first, width: 64, height: 64)),
          gap12,
        ],
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            title,
            ?details,
            const SizedBox(height: 8),
            Wrap(spacing: 6, runSpacing: 6, children: [
              price,
              Pill(p.mode == 'delivery' ? 'Delivery' : 'Pickup'),
              const Pill('Home food order', icon: Icons.ramen_dining_rounded),
            ]),
          ]),
        ),
      ]);
    }
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      title,
      ?details,
      const SizedBox(height: 8),
      Wrap(spacing: 6, runSpacing: 6, children: [
        price,
        Pill('${p.plates} ${plural(p.plates, 'plate', 'plates')}'),
        Pill(p.until),
      ]),
    ]);
  }
}
