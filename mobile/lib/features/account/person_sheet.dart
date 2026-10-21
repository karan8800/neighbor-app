import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/json.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'account_bits.dart';

const _helpedWords = {'bike': 'rides given', 'food': 'meals cooked', 'rent': 'things lent', 'sell': 'things bought'};
const _months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/// A neighbor's public profile: name, area, reputation, items for sale nearby.
Future<void> showPersonSheet(BuildContext context, String personId) async {
  if (!okId(personId)) return;
  await showAppSheet<void>(context, builder: (ctx) => _PersonSheet(personId: personId));
}

class _PersonSheet extends StatefulWidget {
  const _PersonSheet({required this.personId});
  final String personId;
  @override
  State<_PersonSheet> createState() => _PersonSheetState();
}

class _PersonSheetState extends State<_PersonSheet> {
  Map<String, dynamic>? _p;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    try {
      final p = await Api.instance.get('/people/${Uri.encodeComponent(widget.personId)}');
      if (mounted) setState(() => _p = p);
    } on ApiException catch (e) {
      if (!mounted) return;
      Navigator.pop(context);
      if (!e.isAuthLost) showToast(context, e.status == 404 ? "This profile isn't available." : e.message);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final p = _p;
    if (p == null) {
      return const SheetBody(title: 'Profile', subtitle: 'Loading…', children: [
        Padding(padding: EdgeInsets.all(24), child: Center(child: CircularProgressIndicator())),
      ]);
    }
    final name = asStr(p['name'], 30);
    final area = asStr(p['area'], 60);
    final isAdmin = asBool(p['isAdmin']);
    final helped = asMap(p['helped']);
    int n(Object? v) => asInt(v, 0, 0, 1000000);
    final stats = <(String, String)>[];
    for (final k in _helpedWords.keys) {
      final h = asMap(helped[k]);
      final count = n(h['n']);
      if (count == 0) continue;
      final avg = asDouble(h['avg']);
      stats.add(('$count${avg != null && avg > 0 ? ' · ★${avg.toStringAsFixed(1)}' : ''}', _helpedWords[k]!));
    }
    if (n(p['itemsSold']) > 0) stats.add(('${n(p['itemsSold'])}', 'things sold'));
    if (n(p['forSale']) > 0) stats.add(('${n(p['forSale'])}', 'for sale now'));
    stats.add(('${n(p['ordersDone'])}', 'orders completed'));
    final joinedMs = asInt(p['joinedAt']);
    final joined = DateTime.fromMillisecondsSinceEpoch(joinedMs > 0 ? joinedMs : DateTime.now().millisecondsSinceEpoch);
    stats.add(('${_months[joined.month - 1]} ${joined.year}', 'member since'));

    return SingleChildScrollView(
      padding: const EdgeInsets.fromLTRB(20, 0, 20, 24),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Row(children: [
          Avatar(widget.personId, size: 48),
          gap12,
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Wrap(spacing: 8, crossAxisAlignment: WrapCrossAlignment.center, children: [
                Text(name.isEmpty ? 'Neighbor' : name, style: context.tt.titleLarge),
                if (isAdmin) Pill('Admin', color: c.accent),
              ]),
              if (area.isNotEmpty) Text(area, style: TextStyle(color: c.muted)),
            ]),
          ),
        ]),
        gap16,
        LayoutBuilder(builder: (context, box) {
          final w = (box.maxWidth - 8) / 2;
          return Wrap(spacing: 8, runSpacing: 8, children: [
            for (final st in stats)
              Container(
                width: w,
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(borderRadius: BorderRadius.circular(12), border: Border.all(color: c.line)),
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text(st.$1, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 18, fontFeatures: [FontFeature.tabularFigures()])),
                  Text(st.$2, style: TextStyle(color: c.muted, fontSize: 13)),
                ]),
              ),
          ]);
        }),
        gap12,
        const Hint("You can see this profile because you've dealt with each other, or they're selling near you. Phone numbers stay private."),
        gap16,
        OutlinedButton(
          onPressed: () {
            final nav = Navigator.of(context);
            nav.pop();
            unawaited(openHistory(nav.context));
          },
          child: const Text('← Order history'),
        ),
      ]),
    );
  }
}
