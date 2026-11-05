import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/models.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../search/search_api.dart';
import '../search/search_box.dart';
import 'deal_card.dart';
import 'post_rules.dart';

const _rentChips = ['Helmet', 'Phone charger', 'Umbrella', 'Drill machine', 'Extension board', 'Ladder', 'Power bank'];

/// Rent tab: a search box, ask to borrow something, my rent requests, and neighbors' requests near me.
///
/// A search (GET /search?scope=rent) shows its results with the same [DealCard]s in place of the
/// lists; the × button brings the lists back. The ask form keeps what was typed meanwhile.
class RentScreen extends StatelessWidget {
  const RentScreen({super.key, this.searchClient});

  /// Tests pass a fake; the app uses the real server.
  final SearchClient? searchClient;

  @override
  Widget build(BuildContext context) {
    return SectionSearch(scope: 'rent', client: searchClient, builder: _build);
  }

  Widget _build(BuildContext context, SectionSearchState search) {
    final s = context.store;
    final info = kindInfo['rent']!;
    final mine = s.myPosts('rent').where((p) => !p.isOrder && p.seg == null).toList();
    final others = s.visibleOthers('rent').where((p) => !p.isOrder).toList();
    final loading = !s.loaded;
    return RefreshIndicator(
      onRefresh: s.refresh,
      child: ListView(
        // pull-to-refresh must work even when the lists are short or empty
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.only(bottom: 32),
        children: [
          SectionHeader(kind: 'rent', title: info.label, subtitle: info.blurb),
          search.bar(context),
          if (search.active)
            ...search.results(context, (posts) => Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
                  for (final p in posts) _CardPad(child: DealCard(key: ValueKey('s${p.id}'), post: p)),
                ])),
          // kept alive (not rebuilt) while results show, so the form keeps what was typed
          Visibility(
            visible: !search.active,
            maintainState: true,
            child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
              const Padding(padding: EdgeInsets.symmetric(horizontal: 16), child: _AskForm()),
              const _Heading('My requests'),
              if (mine.isEmpty)
                const EmptyState(title: 'You have no requests')
              else
                for (final p in mine) _CardPad(child: DealCard(key: ValueKey('m${p.id}'), post: p)),
              const _Heading('Requests from neighbors'),
              if (others.isEmpty)
                EmptyState(
                  icon: kindIcon('rent'),
                  title: loading ? 'Connecting…' : 'No requests right now',
                  body: loading ? null : "When a neighbor asks, it'll show up here.",
                )
              else
                for (final p in others) _CardPad(child: DealCard(key: ValueKey('o${p.id}'), post: p)),
            ]),
          ),
        ],
      ),
    );
  }
}

class _Heading extends StatelessWidget {
  const _Heading(this.text);
  final String text;
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.fromLTRB(16, 24, 16, 10),
        child: Text(text, style: context.tt.titleLarge),
      );
}

class _CardPad extends StatelessWidget {
  const _CardPad({required this.child});
  final Widget child;
  @override
  Widget build(BuildContext context) => Padding(padding: const EdgeInsets.fromLTRB(16, 0, 16, 12), child: child);
}

// ------------------------------------------------------------------ the ask form (askHTML / bindAskForm for rent)

class _AskForm extends StatefulWidget {
  const _AskForm();
  @override
  State<_AskForm> createState() => _AskFormState();
}

class _AskFormState extends State<_AskForm> with AutomaticKeepAliveClientMixin {
  // keep what the person typed when the form scrolls out of the list
  @override
  bool get wantKeepAlive => true;

  final _title = TextEditingController();
  final _price = TextEditingController(text: '50');
  final _note = TextEditingController();
  String _dur = '3 hours';
  String _need = '30 min';

  @override
  void dispose() {
    _title.dispose();
    _price.dispose();
    _note.dispose();
    super.dispose();
  }

  Future<void> _submit() async {
    if (!checkPostAllowed(context, 'rent')) return;
    final title = cut(_title.text, 80);
    if (title.isEmpty) {
      showToast(context, 'Tell neighbors what you need');
      return;
    }
    final price = intField(context, _price.text, 0, 100000, 'Rent');
    if (price == null) return;
    final body = <String, dynamic>{
      'kind': 'rent',
      'title': title,
      'details': cut(_note.text, 140),
      'price': price,
      'dur': durOptions.contains(_dur) ? _dur : durOptions[1],
      'need': rentNeedOptions.contains(_need) ? _need : '30 min',
    };
    final r = await runAction(context, () => Api.instance.post('/posts', body),
        success: 'Request sent. Neighbors within ${AppConfig.radiusKm.toStringAsFixed(0)} km can see it.');
    if (r == null || !mounted) return;
    lastPostAt = DateTime.now().millisecondsSinceEpoch;
    FocusScope.of(context).unfocus();
    setState(() {
      _title.clear();
      _price.text = '50';
      _note.clear();
      _dur = '3 hours';
      _need = '30 min';
    });
  }

  @override
  Widget build(BuildContext context) {
    super.build(context);
    final s = context.store;
    final c = context.c;
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
          TextField(
            controller: _title,
            maxLength: 80,
            textCapitalization: TextCapitalization.sentences,
            decoration: const InputDecoration(labelText: 'What do you need', hintText: 'Helmet', counterText: ''),
          ),
          gap8,
          Wrap(spacing: 8, runSpacing: 8, children: [
            for (final t in _rentChips)
              ActionChip(
                label: Text(t),
                onPressed: () => setState(() {
                  _title.text = t;
                  _title.selection = TextSelection.collapsed(offset: t.length);
                }),
              ),
          ]),
          gap16,
          ChoiceChips<String>(label: 'For how long', options: durOptions, value: _dur, color: c.rent, onChanged: (v) => setState(() => _dur = v)),
          gap16,
          TextField(
            controller: _price,
            keyboardType: TextInputType.number,
            inputFormatters: [FilteringTextInputFormatter.digitsOnly, LengthLimitingTextInputFormatter(6)],
            decoration: const InputDecoration(labelText: 'Rent (₹)', prefixText: '₹ '),
          ),
          gap16,
          ChoiceChips<String>(label: 'I need it within', options: rentNeedOptions, value: _need, color: c.rent, onChanged: (v) => setState(() => _need = v)),
          gap16,
          TextField(
            controller: _note,
            maxLength: 140,
            textCapitalization: TextCapitalization.sentences,
            decoration: const InputDecoration(labelText: 'Note', hintText: 'Will return it by 7 pm'),
          ),
          gap8,
          AsyncButton(label: 'Request to rent', color: c.rent, onPressed: s.canWrite ? _submit : null),
          gap12,
          Text(
            "Neighbors within ${AppConfig.radiusKm.toStringAsFixed(0)} km will see your request. If nobody accepts in the time you pick, it's removed and saved in your Order history, so you can post it again.",
            textAlign: TextAlign.center,
            style: TextStyle(color: c.muted, fontSize: 13),
          ),
        ]),
      ),
    );
  }
}
