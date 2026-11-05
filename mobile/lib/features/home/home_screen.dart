import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/format.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/nav.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../account/account_bits.dart';
import '../bazaar/bazaar_api.dart';
import '../bazaar/bazaar_home.dart';
import '../chats/chat_screen.dart';
import '../deals/offers.dart';
import '../food/food_ready.dart';
import '../market/item_sheet.dart';

const _offerCats = [('all', 'All'), ('dish', '🍲 Home food'), ('sell', '🛍️ Marketplace')];
const _needCats = [('all', 'All'), ('bike', '🛵 Rides'), ('food', '🍳 Cooking'), ('rent', '🔑 Borrow')];

bool _hidden(Post p) => p.raw['hidden'] == true;

/// Home-food listings and items for sale near me, newest first.
List<Post> _homeOffers(AppStore s) {
  final dish = s.visibleOthers('dish').where((p) => p.status == 'open' && p.dishLeft > 0);
  final sell = s.visibleOthers('sell').where((p) => p.status == 'open');
  int fresh(Post p) => p.renewedAt > 0 ? p.renewedAt : (p.cookedAt > 0 ? p.cookedAt : p.at);
  return [...dish, ...sell].where((p) => !_hidden(p)).toList()..sort((a, b) => fresh(b).compareTo(fresh(a)));
}

/// Requests near me I can help with (and the ones where the asker chose me), mine-in-progress first.
List<Post> _homeNeeds(AppStore s) {
  final me = s.me.id;
  return s
      .visibleOthers()
      .where((p) => p.isRequest && !p.isOrder && !_hidden(p) && (p.status == 'open' || (p.status == 'accepted' && p.helper == me)))
      .toList()
    ..sort((a, b) {
      final r = (a.status == 'accepted' ? 0 : 1).compareTo(b.status == 'accepted' ? 0 : 1);
      return r != 0 ? r : b.at.compareTo(a.at);
    });
}

/// What I'd earn helping with a request (my own food price once I've offered).
int _earnAmt(AppStore s, Post p) {
  final o = p.offers[s.me.id];
  return p.kind == 'food' && o != null ? o.price : p.price;
}

String _km(double v) => v == v.roundToDouble() ? v.round().toString() : v.toString();

/// Opens a section the way the website's data-go/data-tab buttons do.
void _go(String kind, [String? sub]) => AppNav.instance.go(kind, sub: sub);

/// The Home tab. With the server's shopHome flag on it shows the bazaar (shops and products near
/// me) and keeps the neighbor feed one tap away ("See neighbor requests"); otherwise the feed only.
class HomeScreen extends StatefulWidget {
  const HomeScreen({super.key});
  @override
  State<HomeScreen> createState() => _HomeScreenState();
}

class _HomeScreenState extends State<HomeScreen> {
  final nav = AppNav.instance;
  bool _feed = false;

  @override
  void initState() {
    super.initState();
    shopHomeFlag.addListener(_onFlag);
    nav.addListener(_onFlag);
    unawaited(loadShopHome());
  }

  @override
  void dispose() {
    shopHomeFlag.removeListener(_onFlag);
    nav.removeListener(_onFlag);
    super.dispose();
  }

  void _onFlag() {
    if (mounted) setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    if (!shopHomeFlag.value) return const _NeighborFeed();
    // boxes that belong on Home whichever view it shows
    final top = <Widget>[
      if (s.config.notice.isNotEmpty) ...[gap12, _NoticeBox(admin: s.config.adminName, text: s.config.notice)],
      if (s.loaded && s.feeDue > 0) ...[gap12, const _DueBanner()],
      if (s.loaded) const _ConfirmBox(),
    ];
    return PopScope(
      // back from the neighbor feed returns to the shops, not out of the app
      canPop: !(_feed && nav.tab == 'home'),
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && _feed && nav.tab == 'home') setState(() => _feed = false);
      },
      child: _feed
          ? _NeighborFeed(onBack: () => setState(() => _feed = false))
          : BazaarHome(top: top, onNeighborRequests: () => setState(() => _feed = true)),
    );
  }
}

/// What neighbors are offering today and what they need today, my confirmations, the app-fee
/// reminder, the admin's notice and my activity (the Home tab before the bazaar).
class _NeighborFeed extends StatefulWidget {
  const _NeighborFeed({this.onBack});

  /// Shown as "Back to shops" when the bazaar is the home.
  final VoidCallback? onBack;
  @override
  State<_NeighborFeed> createState() => _NeighborFeedState();
}

class _NeighborFeedState extends State<_NeighborFeed> {
  final nav = AppNav.instance;
  String _cat = 'all';
  String _lastTab = 'offer';

  @override
  void initState() {
    super.initState();
    nav.addListener(_onNav);
    _lastTab = _tab;
  }

  @override
  void dispose() {
    nav.removeListener(_onNav);
    super.dispose();
  }

  String get _tab => nav.sub('home') == 'need' ? 'need' : 'offer';

  void _onNav() {
    if (!mounted) return;
    setState(() {
      if (_tab != _lastTab) {
        _lastTab = _tab;
        _cat = 'all';
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final offer = _tab == 'offer';
    final cats = offer ? _offerCats : _needCats;
    final cat = cats.any((k) => k.$1 == _cat) ? _cat : 'all';
    final loading = !s.loaded;

    return RefreshIndicator(
      onRefresh: () async {
        unawaited(loadShopHome());
        await s.refresh();
      },
      child: Ticker(builder: (context) {
        // recomputed on every tick too, so requests whose time ran out leave the list right away
        final offers = _homeOffers(s), needs = _homeNeeds(s);
        final all = offer ? offers : needs;
        int count(String k) => k == 'all' ? all.length : all.where((p) => p.kind == k).length;
        final list = all.where((p) => cat == 'all' || p.kind == cat).take(40).toList();
        return ListView(
          physics: const AlwaysScrollableScrollPhysics(),
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
          children: [
            if (widget.onBack != null)
              Align(
                alignment: Alignment.centerLeft,
                child: TextButton.icon(
                  onPressed: widget.onBack,
                  icon: const Icon(Icons.arrow_back_rounded, size: 20),
                  label: const Text('Back to shops'),
                ),
              ),
            Text(offer ? 'What are your neighbors offering today?' : 'What do your neighbors need today?',
                style: context.tt.headlineSmall?.copyWith(fontSize: 27, height: 1.12)),
            gap12,
            SizedBox(
              width: double.infinity,
              child: SegmentedButton<String>(
                showSelectedIcon: false,
                segments: [
                  ButtonSegment(value: 'offer', label: Text('🎁 Offering${offers.isNotEmpty ? '  ${offers.length}' : ''}')),
                  ButtonSegment(value: 'need', label: Text('🙋 Needs${needs.isNotEmpty ? '  ${needs.length}' : ''}')),
                ],
                selected: {_tab},
                onSelectionChanged: (v) => nav.setSub('home', v.first),
              ),
            ),
            if (s.config.notice.isNotEmpty) ...[gap12, _NoticeBox(admin: s.config.adminName, text: s.config.notice)],
            if (!loading && s.feeDue > 0) ...[gap12, const _DueBanner()],
            if (!loading) const _ConfirmBox(),
            gap12,
            SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: Row(children: [
                for (final k in cats)
                  Padding(
                    padding: const EdgeInsets.only(right: 8),
                    child: ChoiceChip(
                      label: Text('${k.$2}  ${count(k.$1)}'),
                      selected: cat == k.$1,
                      selectedColor: c.accent.withValues(alpha: .18),
                      onSelected: (_) => setState(() => _cat = k.$1),
                    ),
                  ),
              ]),
            ),
            gap12,
            if (list.isNotEmpty)
              for (final p in list) ...[offer ? _OfferRow(post: p) : _NeedRow(post: p), gap8]
            else if (loading)
              const EmptyState(title: 'Connecting to your neighbors…')
            else if (offer)
              EmptyState(
                icon: Icons.storefront_outlined,
                title: 'Nothing offered nearby yet',
                body: 'Cooked something, or have something to sell? Be the first.',
                actions: [
                  FilledButton(style: FilledButton.styleFrom(backgroundColor: c.food, foregroundColor: c.onKind('food')), onPressed: () => _go('food', 'sell'), child: const Text('Sell home food')),
                  FilledButton(style: FilledButton.styleFrom(backgroundColor: c.sell, foregroundColor: c.onKind('sell')), onPressed: () => _go('sell', 'sell'), child: const Text('Sell something')),
                ],
              )
            else
              EmptyState(
                icon: Icons.volunteer_activism_outlined,
                title: 'No one needs anything right now',
                body: 'Need something yourself? Ask your neighbors.',
                actions: [
                  for (final k in const [('bike', 'Ask for a ride', null), ('food', 'Ask someone to cook', 'ask'), ('rent', 'Ask to borrow', null)])
                    FilledButton(
                      style: FilledButton.styleFrom(backgroundColor: c.kind(k.$1), foregroundColor: c.onKind(k.$1)),
                      onPressed: () => _go(k.$1, k.$3),
                      child: Text(k.$2),
                    ),
                ],
              ),
            if (!loading) const _Activity(),
          ],
        );
      }),
    );
  }
}

// ------------------------------------------------------------------ boxes at the top

class _NoticeBox extends StatelessWidget {
  const _NoticeBox({required this.admin, required this.text});
  final String admin, text;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Container(
      padding: const EdgeInsets.fromLTRB(14, 12, 14, 12),
      decoration: BoxDecoration(
        color: c.surface,
        borderRadius: BorderRadius.circular(16),
        border: Border(left: BorderSide(color: c.ink, width: 4), top: BorderSide(color: c.line), right: BorderSide(color: c.line), bottom: BorderSide(color: c.line)),
      ),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Icon(Icons.shield_outlined, color: c.ink, size: 22),
        gap12,
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text('From $admin (Admin)', style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 13.5)),
            const SizedBox(height: 2),
            Text(text),
          ]),
        ),
      ]),
    );
  }
}

/// "App fee pending" reminder; opens Order history where each order can be paid.
class _DueBanner extends StatelessWidget {
  const _DueBanner();
  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final due = s.feeDue;
    if (due <= 0) return const SizedBox.shrink();
    final who = s.config.adminUpi.isNotEmpty ? '${pctText(s.config.feeNow)}%' : 'Your';
    return Material(
      color: Color.alphaBlend(c.food.withValues(alpha: .09), c.surface),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(16), side: BorderSide(color: c.food, width: 1.5)),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: () => openHistory(context),
        child: Padding(
          padding: const EdgeInsets.fromLTRB(14, 12, 14, 12),
          child: Row(children: [
            Icon(Icons.warning_amber_rounded, color: c.food, size: 28),
            gap12,
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text('App fee pending: ${inr(due)}', style: TextStyle(color: c.food, fontWeight: FontWeight.w800, fontSize: 16)),
                Text('$who commission on completed online orders. Tap to see the orders and pay now.', style: TextStyle(color: c.muted, fontSize: 13)),
              ]),
            ),
            gap8,
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
              decoration: BoxDecoration(color: c.danger, borderRadius: BorderRadius.circular(10)),
              child: Text('Pay now', style: TextStyle(color: c.onKind('food'), fontWeight: FontWeight.w700, fontSize: 13)),
            ),
          ]),
        ),
      ),
    );
  }
}

/// Neighbors who accepted MY open requests: I confirm one right here.
class _ConfirmBox extends StatelessWidget {
  const _ConfirmBox();
  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final rows = <({Post p, String h, Offer o})>[];
    for (final p in s.posts.values) {
      if (p.by != s.me.id || p.status != 'open' || p.kind == 'sell' || _hidden(p) || s.expired(p)) continue;
      for (final e in p.offers.entries) {
        rows.add((p: p, h: e.key, o: e.value));
      }
    }
    if (rows.isEmpty) return const SizedBox.shrink();
    rows.sort((a, b) => b.o.at.compareTo(a.o.at));
    return Padding(
      padding: const EdgeInsets.only(top: 12),
      child: Container(
        padding: const EdgeInsets.fromLTRB(14, 12, 14, 12),
        decoration: BoxDecoration(
          color: Color.alphaBlend(c.accent.withValues(alpha: .08), c.surface),
          borderRadius: BorderRadius.circular(16),
          border: Border.all(color: c.accent, width: 1.5),
        ),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          Row(children: [
            Icon(Icons.shield_outlined, color: c.accent, size: 20),
            gap8,
            Expanded(
              child: Text(rows.length == 1 ? 'A neighbor accepted your request' : '${rows.length} neighbors accepted your requests',
                  style: const TextStyle(fontWeight: FontWeight.w700)),
            ),
          ]),
          for (final r in rows.take(4)) ...[gap12, _ConfirmRow(post: r.p, helper: r.h, offer: r.o)],
          if (rows.length > 4) ...[gap8, Text('More in your sections below.', style: TextStyle(color: c.muted, fontSize: 13.5))],
        ]),
      ),
    );
  }
}

class _ConfirmRow extends StatelessWidget {
  const _ConfirmRow({required this.post, required this.helper, required this.offer});
  final Post post;
  final String helper;
  final Offer offer;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final p = post;
    final price = p.kind == 'food' ? offer.price : p.price;
    final what = p.kind == 'bike'
        ? 'give you the ride to ${p.toName}'
        : p.kind == 'food'
            ? 'cook ${p.title}${offer.eta > 0 ? ', ready in ${etaLabel(offer.eta)}' : ''}'
            : 'lend you ${p.title}';
    return Row(children: [
      Avatar(helper, size: 36),
      gap12,
      Expanded(
        child: Text.rich(TextSpan(children: [
          TextSpan(text: s.nameOf(helper), style: const TextStyle(fontWeight: FontWeight.w800)),
          TextSpan(text: ' will $what for '),
          TextSpan(text: inr(price), style: const TextStyle(fontWeight: FontWeight.w800)),
        ]), style: const TextStyle(fontSize: 14.5, height: 1.35)),
      ),
      gap8,
      IconButton.outlined(
        tooltip: 'Chat',
        onPressed: () => openChat(context, postId: p.id, helperId: helper),
        icon: const Icon(Icons.chat_bubble_outline_rounded, size: 18),
      ),
      const SizedBox(width: 6),
      AsyncButton(label: 'Confirm', small: true, expand: false, onPressed: s.canWrite ? () => chooseHelper(context, p, helper) : null),
    ]);
  }
}

// ------------------------------------------------------------------ list rows

/// Picture or icon · what it is · who and how far · price · one button.
class _RowShell extends StatelessWidget {
  const _RowShell({required this.pic, required this.lines, required this.end});
  final Widget pic;
  final List<Widget> lines;
  final Widget end;
  @override
  Widget build(BuildContext context) {
    return Card(
      child: Padding(
        padding: const EdgeInsets.fromLTRB(12, 10, 12, 10),
        child: Row(children: [
          SizedBox(width: 60, height: 60, child: pic),
          gap12,
          Expanded(child: Column(crossAxisAlignment: CrossAxisAlignment.start, spacing: 2, children: lines)),
          gap12,
          end,
        ]),
      ),
    );
  }
}

class _OfferRow extends StatelessWidget {
  const _OfferRow({required this.post});
  final Post post;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post;
    final dish = p.kind == 'dish';
    final kc = c.kind(p.kind);
    final photo = dish ? (p.photos.isNotEmpty ? p.photos.first : null) : (p.thumbs.isNotEmpty ? p.thumbs.first : null);
    final mc = marketCat(p.cat);
    final left = p.dishLeft;
    final sub = dish ? 'Home food · $left ${plural(left, 'plate', 'plates')} left · cooked ${ago(p.cookedAt, s.nowMs)}' : '${mc.label} · ${p.cond}';
    // like the website: the row opens the listing itself (order sheet / item sheet)
    void open() => dish ? showDishSheet(context, p) : showItemSheet(context, p.id, fallback: p);
    final small = TextStyle(color: c.muted, fontSize: 13);
    return _RowShell(
      pic: Material(
        color: c.sunk,
        borderRadius: BorderRadius.circular(12),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: open,
          child: photo != null
              ? AuthImage(photo, width: 60, height: 60, radius: 12)
              : Center(child: Text(dish ? '🍲' : mc.emoji, style: const TextStyle(fontSize: 26))),
        ),
      ),
      lines: [
        Text(p.title, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700, height: 1.25)),
        Text(sub, maxLines: 1, overflow: TextOverflow.ellipsis, style: small),
        Text('${s.nameOf(p.by)} · ${fmtKm(s.distTo(p))} away', maxLines: 1, overflow: TextOverflow.ellipsis, style: small),
      ],
      end: Column(crossAxisAlignment: CrossAxisAlignment.end, spacing: 6, children: [
        Text(dish ? 'from ${inr(p.dishFrom)}' : priceText(p.price), style: TextStyle(color: kc, fontWeight: FontWeight.w800, fontSize: 16.5)),
        FilledButton(
          style: FilledButton.styleFrom(backgroundColor: kc, foregroundColor: c.onKind(p.kind), minimumSize: const Size(40, 36), padding: const EdgeInsets.symmetric(horizontal: 14)),
          onPressed: open,
          child: Text(dish ? 'Order' : 'View'),
        ),
      ]),
    );
  }
}

class _NeedRow extends StatelessWidget {
  const _NeedRow({required this.post});
  final Post post;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post;
    final kc = c.kind(p.kind);
    final offered = p.offers.containsKey(s.me.id);
    final who = s.nameOf(p.by);
    final what = p.kind == 'bike' ? 'Ride to ${p.toName}' : p.kind == 'food' ? 'Cook: ${p.title}' : 'Borrow: ${p.title}';
    final extra = p.kind == 'bike'
        ? '${_km(p.roadKm)} km · ${p.when}'
        : p.kind == 'food'
            ? '${p.plates} ${plural(p.plates, 'plate', 'plates')} · ${p.until}'
            : 'For ${p.dur}';
    final left = p.status == 'open' ? s.timeLeft(p) : '';
    final accepted = p.status == 'accepted';
    final small = TextStyle(color: c.muted, fontSize: 13);
    final btnStyle = FilledButton.styleFrom(backgroundColor: kc, foregroundColor: c.onKind(p.kind), minimumSize: const Size(40, 36), padding: const EdgeInsets.symmetric(horizontal: 14));

    final Widget act;
    if (accepted) {
      act = FilledButton(style: btnStyle, onPressed: () => _go(p.kind, p.kind == 'food' ? 'ask' : null), child: const Text('Open'));
    } else if (offered) {
      act = const Pill('Waiting');
    } else {
      act = AsyncButton(label: 'Accept', small: true, expand: false, color: kc, onPressed: s.canWrite ? () => acceptRequest(context, p, quick: true) : null);
    }

    return _RowShell(
      pic: Container(
        decoration: BoxDecoration(color: kc, borderRadius: BorderRadius.circular(12)),
        child: Icon(kindIcon(p.kind), color: c.surface, size: 30),
      ),
      lines: [
        Text(what, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700, height: 1.25)),
        Text(extra, maxLines: 1, overflow: TextOverflow.ellipsis, style: small),
        Text('$who · ${fmtKm(s.distTo(p))} away', maxLines: 1, overflow: TextOverflow.ellipsis, style: small),
        if (left.isNotEmpty) Text('⏱ $left', style: TextStyle(color: c.warn, fontSize: 13, fontWeight: FontWeight.w600)),
        if (accepted) Text('$who chose you', style: TextStyle(color: c.accent, fontSize: 13, fontWeight: FontWeight.w700)),
      ],
      end: Column(crossAxisAlignment: CrossAxisAlignment.end, spacing: 6, children: [
        Column(crossAxisAlignment: CrossAxisAlignment.end, children: [
          Text('EARN', style: TextStyle(color: c.muted, fontSize: 10.5, fontWeight: FontWeight.w700, letterSpacing: .8)),
          Text(inr(_earnAmt(s, p)), style: TextStyle(color: kc, fontWeight: FontWeight.w800, fontSize: 16.5, height: 1.1)),
        ]),
        act,
      ]),
    );
  }
}

// ------------------------------------------------------------------ my activity

/// My open requests and my deals in progress (finished ones go to Order history).
class _Activity extends StatelessWidget {
  const _Activity();

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final me = s.me.id;
    final rows = s.posts.values
        .where((p) =>
            !_hidden(p) &&
            (p.by == me || p.helper == me) &&
            p.kind != 'dish' &&
            ((p.status == 'open' && p.by == me && !s.expired(p) && p.kind != 'sell') || p.status == 'accepted'))
        .toList()
      ..sort((a, b) => (b.dealAt > 0 ? b.dealAt : b.at).compareTo(a.dealAt > 0 ? a.dealAt : a.at));
    if (rows.isEmpty) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.only(top: 16),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Text('Your activity', style: context.tt.titleLarge),
        gap8,
        for (final p in rows.take(5)) ...[_ActivityRow(post: p), gap8],
      ]),
    );
  }
}

class _ActivityRow extends StatelessWidget {
  const _ActivityRow({required this.post});
  final Post post;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final p = post;
    final mine = p.by == s.me.id;
    final other = mine ? p.helper : p.by;
    final left = s.timeLeft(p);
    final st = p.status == 'open'
        ? 'Waiting for neighbors${left.isNotEmpty ? ' · $left' : ''}'
        : p.kind == 'sell'
            ? (mine ? 'Selling to ${s.nameOf(other)}' : 'Buying from ${s.nameOf(other)}')
            : p.isOrder
                ? (mine ? 'Your order from ${s.nameOf(other)}' : 'Order for ${s.nameOf(other)}')
                : mine
                    ? '${s.nameOf(other)} is helping you'
                    : "You're helping ${s.nameOf(other)}";
    final tab = p.kind == 'food' ? (p.isOrder ? (mine ? 'ready' : 'sell') : 'ask') : null;
    final kc = c.kind(p.kind);
    return Material(
      color: c.surface,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14), side: BorderSide(color: c.line)),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: () => _go(p.kind, tab),
        child: Container(
          decoration: BoxDecoration(border: Border(left: BorderSide(color: kc, width: 4))),
          padding: const EdgeInsets.fromLTRB(12, 10, 12, 10),
          child: Row(children: [
            Container(
              width: 34,
              height: 34,
              decoration: BoxDecoration(color: kc, borderRadius: BorderRadius.circular(10)),
              child: Icon(kindIcon(p.kind), color: c.surface, size: 19),
            ),
            gap12,
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text(p.headline, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w700)),
                Text(st, style: TextStyle(color: c.muted, fontSize: 13.5)),
              ]),
            ),
            gap8,
            Icon(Icons.arrow_forward_rounded, color: kc, size: 20),
          ]),
        ),
      ),
    );
  }
}
