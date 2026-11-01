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
import 'bike_bits.dart';

/// A ride request or a confirmed ride (the website's postCard for bike posts, incl. segmented legs).
class BikeCard extends StatelessWidget {
  const BikeCard({super.key, required this.post});
  final Post post;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = s.post(post.id) ?? post;
    final me = s.me.id;
    final mine = p.by == me;
    final seg = p.seg;
    final w = s.canWrite;
    final party = isRideParty(p, s);
    final n = p.threads.length;

    final String who;
    if (mine) {
      final other = p.helper ?? (seg != null && seg.driver.isNotEmpty ? seg.driver : null);
      who = seg != null ? 'Your ride with ${s.nameOf(other)}' : 'Your request';
    } else {
      who = s.nameOf(p.by);
    }
    final sub = mine ? ago(p.at, s.nowMs) : '${fmtKm(s.distTo(p))} away · ${ago(p.at, s.nowMs)}';

    // what the website shows under the request (foodExtras for a ride)
    Widget? extra;
    if (p.status == 'accepted' || p.status == 'done') {
      if (mine || p.helper == me) extra = RatePanel(post: p);
    } else if (p.status == 'open') {
      if (mine) {
        if (!s.expired(p)) extra = OffersList(post: p, showEmpty: true);
      } else if (p.offers.containsKey(me)) {
        extra = Padding(
          padding: const EdgeInsets.only(top: 8),
          child: Banner2(color: c.bike, child: Text('You offered to help. ${s.nameOf(p.by)} will confirm, then you can plan in chat.')),
        );
      }
    }

    Widget btn(String label, Future<void> Function()? onTap, {IconData? icon, bool filled = false}) =>
        AsyncButton(label: label, icon: icon, small: true, expand: false, outlined: !filled, color: filled ? c.bike : null, onPressed: onTap);

    final acts = <Widget>[
      if (party) btn('Route map', () => showRideRoute(context, p), icon: Icons.route_rounded, filled: true),
      if (mine) ...[
        if (n > 0)
          btn('$n ${plural(n, 'neighbor', 'neighbors')} messaged', () => openChat(context, postId: p.id, helperId: ''),
              icon: Icons.chat_bubble_outline_rounded, filled: !party),
        if (p.status == 'accepted') ...[
          btn('Mark done', w ? () => postAction(context, p, 'done', 'Nice! You made a new friend.') : null),
          if (!(p.pay?.state == 'confirmed' || p.isOrder || seg != null))
            btn('Choose someone else', w ? () => postAction(context, p, 'reopen', 'Your request is visible to neighbors again') : null),
        ],
        if (p.status == 'open') btn('Remove', w ? () => postAction(context, p, 'close', 'Request removed') : null),
        if (canSharePost(p, me, expired: s.expired(p))) ShareButton(postId: p.id),
      ] else ...[
        if (p.status == 'open' && !s.expired(p))
          p.offers.containsKey(me)
              ? btn('Withdraw', w ? () => withdrawOffer(context, p) : null)
              : btn(kindInfo['bike']!.verb, w ? () => acceptRequest(context, p) : null, filled: true),
        btn('Chat', () => openChat(context, postId: p.id, helperId: me ?? ''), icon: Icons.chat_bubble_outline_rounded),
      ],
      if (seg != null && p.status == 'accepted' && (p.pay == null || p.pay!.state == 'notreceived'))
        btn('Cancel ride', w ? () => runAction(context, () => Api.instance.post('/posts/${p.id}/cancel-ride'), success: 'Ride cancelled.') : null),
    ];

    final pills = <Widget>[
      Pill(inr(p.price), color: c.bike),
      if (seg != null) ...[
        Pill('${kmNum(p.roadKm)} km'),
        Pill('Part ${seg.i + 1} of ${seg.n}', icon: Icons.extension_rounded),
        Pill('Pick-up ${clock(seg.pickAt)}'),
      ] else ...[
        Pill('${kmNum(p.roadKm)} km ride'),
        Pill(p.when),
      ],
    ];

    return BoxCard(
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Row(children: [
          Avatar(p.by),
          const SizedBox(width: 10),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Wrap(spacing: 6, crossAxisAlignment: WrapCrossAlignment.center, children: [
                Text(who, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 15.5)),
                if (!mine && s.isAdminId(p.by)) Pill('Admin', color: c.accent),
              ]),
              Text(sub, style: TextStyle(color: c.muted, fontSize: 13)),
            ]),
          ),
        ]),
        gap12,
        Text('${p.area.isEmpty ? (seg != null ? 'Pick-up' : 'Nearby') : p.area} → ${p.toName}', style: context.tt.titleMedium),
        if (seg == null && p.details.isNotEmpty) ...[const SizedBox(height: 4), Text(p.details, style: TextStyle(color: c.muted))],
        gap8,
        Wrap(spacing: 6, runSpacing: 6, children: pills),
        ?extra,
        PayPanel(post: p),
        Ticker(builder: (ctx) {
          final st = _statusPill(ctx, p);
          final tags = [?st, if (p.adminEdited) const Pill('Edited by admin')];
          return tags.isEmpty ? const SizedBox.shrink() : Padding(padding: const EdgeInsets.only(top: 8), child: Wrap(spacing: 6, runSpacing: 6, children: tags));
        }),
        if (acts.isNotEmpty) ...[gap12, Wrap(spacing: 8, runSpacing: 8, children: acts)],
      ]),
    );
  }
}

/// The website's statusPill, for rides.
Widget? _statusPill(BuildContext context, Post p) {
  final s = AppStore.instance;
  final c = context.c;
  if (p.status == 'accepted') return Pill(p.helper == s.me.id ? 'You said yes' : '${s.nameOf(p.helper)} said yes', color: c.ok);
  if (p.status == 'done') return Pill('Order completed', color: c.ok, icon: Icons.check_rounded);
  if (p.status == 'open' && s.expired(p)) return const Pill("Time's up");
  final left = p.status == 'open' ? s.timeLeft(p) : '';
  if (p.by == s.me.id) return Pill('Waiting for neighbors${left.isNotEmpty ? ' · $left' : ''}', color: c.warn);
  return left.isNotEmpty ? Pill(left, icon: Icons.timer_outlined) : null;
}
