import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'search_api.dart';

// The search box shared by the Food, Rent and Market sections (and the suggestions part of the
// bazaar search screen). The server does the matching; this file only asks it at the right moments:
//   - suggestions while typing (200 ms after the last key), or recent/popular when the box is empty;
//   - a search when the person submits (keyboard "search", a suggestion, or "Did you mean");
//   - the next page on "Load more", keeping the widened radius page 0 came back with.
// Every answer carries a sequence number, so a slow older answer never overwrites a newer one.

// ---------------------------------------------------------------- suggestions

/// Fetches type-ahead suggestions for one scope, debounced, ignoring answers that arrive late.
class Suggester extends ChangeNotifier {
  Suggester({required this.scope, SearchClient? client, this.debounce = const Duration(milliseconds: 200)})
      : _client = client ?? SearchClient.instance;
  final String scope;
  final SearchClient _client;
  final Duration debounce;

  /// The lines to show now (empty while nothing is known).
  List<Suggestion> items = const [];

  /// The query [items] answer ('' = recent/popular).
  String shownFor = '';

  int _seq = 0;
  Timer? _timer;

  /// Asks again once typing pauses.
  void update(String q) {
    _timer?.cancel();
    _timer = Timer(debounce, () => unawaited(fetch(q)));
  }

  /// Asks right away (the box got focus, or was cleared).
  Future<void> fetch(String q) async {
    _timer?.cancel();
    final my = ++_seq;
    final clean = cleanQuery(q);
    List<Suggestion> got;
    try {
      got = await _client.suggest(scope, clean);
    } on ApiException {
      got = const []; // offline or rate-limited: no suggestions is fine
    }
    if (my != _seq) return; // a newer request (or clear/dispose) came after this one
    items = got;
    shownFor = clean;
    notifyListeners();
  }

  /// Hides the list (a search was submitted) and ignores what is still on its way.
  void clear() {
    _timer?.cancel();
    _seq++;
    if (items.isEmpty) return;
    items = const [];
    notifyListeners();
  }

  @override
  void dispose() {
    _timer?.cancel();
    _seq++; // answers still on their way must not notify a disposed notifier
    super.dispose();
  }
}

IconData _suggestionIcon(String kind) => switch (kind) {
      'recent' => Icons.history_rounded,
      'popular' => Icons.trending_up_rounded,
      'shop' => Icons.storefront_outlined,
      'product' => Icons.inventory_2_outlined,
      'word' => Icons.lightbulb_outline_rounded,
      _ => Icons.search_rounded,
    };

/// The suggestion lines under a search box. Nothing is drawn while there are no lines.
class SuggestionList extends StatelessWidget {
  const SuggestionList({super.key, required this.suggester, required this.onPick});
  final Suggester suggester;
  final void Function(Suggestion s) onPick;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return ListenableBuilder(
      listenable: suggester,
      builder: (context, _) {
        final items = suggester.items;
        if (items.isEmpty) return const SizedBox.shrink();
        final rows = <Widget>[];
        var lastKind = '';
        for (final s in items) {
          // group headings for the empty box: my recent searches, then what the area looks for
          if (s.kind != lastKind && (s.kind == 'recent' || s.kind == 'popular')) {
            rows.add(Padding(
              padding: const EdgeInsets.fromLTRB(16, 10, 16, 2),
              child: FieldLabel(s.kind == 'recent' ? 'Recent searches' : 'Popular near you'),
            ));
          }
          lastKind = s.kind;
          rows.add(ListTile(
            dense: true,
            visualDensity: VisualDensity.compact,
            leading: Icon(_suggestionIcon(s.kind), size: 20, color: s.isWord ? c.accent : c.muted),
            // the text comes from the server (names, words typed by others): shown as-is, never interpreted
            title: Text(s.label, maxLines: 1, overflow: TextOverflow.ellipsis),
            onTap: () => onPick(s),
          ));
        }
        // a Material (not a decorated Container), so the tiles' tap ink shows
        return Padding(
          padding: const EdgeInsets.only(top: 4),
          child: Material(
            color: c.surface,
            shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14), side: BorderSide(color: c.line)),
            clipBehavior: Clip.antiAlias,
            child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: rows),
          ),
        );
      },
    );
  }
}

// ---------------------------------------------------------------- a section's search

/// Search for one section (Food, Rent or Market). The section's own screen stays in charge of the
/// layout: [builder] gets the state and puts `search.bar(context)` at the top, then shows
/// `search.results(context, body)` while `search.active`, or its normal lists otherwise.
///
/// Results live here, apart from the feed in [AppStore]: the live lists keep working and nothing in
/// the store is replaced. Only the posters' names are added to the store's people (never removed),
/// so the section's cards can name a neighbor who lives 5 km away and isn't in the feed.
class SectionSearch extends StatefulWidget {
  const SectionSearch({super.key, required this.scope, required this.builder, this.client, this.debounce = const Duration(milliseconds: 200)});

  /// food | rent | market.
  final String scope;
  final SearchClient? client;

  /// Pause after the last key before suggestions are fetched.
  final Duration debounce;
  final Widget Function(BuildContext context, SectionSearchState search) builder;

  @override
  State<SectionSearch> createState() => SectionSearchState();
}

class SectionSearchState extends State<SectionSearch> {
  final TextEditingController _q = TextEditingController();
  final FocusNode _focus = FocusNode();
  late final Suggester _suggester = Suggester(scope: widget.scope, client: widget.client, debounce: widget.debounce);
  SearchClient get _client => widget.client ?? SearchClient.instance;
  final AppStore _store = AppStore.instance;

  /// The query whose results are shown; '' while the section shows its normal lists.
  String _query = '';
  SearchResult? _result;

  /// Page 0 came back widened to 5 km: later pages ask for the same radius (`wide=1`).
  bool _wider = false;
  final List<Post> _posts = [];
  final Map<String, Person> _people = {};
  bool _loading = false, _loadingMore = false;
  String _error = '';

  /// Bumped on every new search and on clear; an answer for an older number is ignored.
  int _seq = 0;

  /// True while search results replace the section's lists.
  bool get active => _query.isNotEmpty;

  /// The results so far, best match first.
  List<Post> get posts => List.unmodifiable(_posts);

  @override
  void initState() {
    super.initState();
    _focus.addListener(_onFocus);
    _store.addListener(_mergePeople);
  }

  @override
  void dispose() {
    _store.removeListener(_mergePeople);
    _focus.removeListener(_onFocus);
    _focus.dispose();
    _suggester.dispose();
    _q.dispose();
    super.dispose();
  }

  void _onFocus() {
    // opening the box shows recent/popular (empty) or suggestions for what's already typed
    if (_focus.hasFocus) unawaited(_suggester.fetch(_q.text));
    if (mounted) setState(() {});
  }

  void _onChanged(String v) {
    if (active && cleanQuery(v).isEmpty) {
      clear(); // everything deleted by hand works like the × button
      return;
    }
    _suggester.update(v);
    setState(() {}); // the × button follows the text
  }

  /// Searches [q] (page 0) and shows the results instead of the section's lists.
  Future<void> submit(String q) async {
    final clean = cleanQuery(q);
    if (clean.isEmpty) {
      clear();
      return;
    }
    _q.text = clean;
    _q.selection = TextSelection.collapsed(offset: clean.length);
    _focus.unfocus();
    _suggester.clear();
    final my = ++_seq;
    setState(() {
      _query = clean;
      _result = null;
      _posts.clear();
      _people.clear();
      _wider = false;
      _loading = true;
      _loadingMore = false;
      _error = '';
    });
    try {
      final r = await _client.search(widget.scope, clean);
      if (!mounted || my != _seq) return;
      setState(() {
        _result = r;
        _wider = r.wider;
        _posts.addAll(r.posts);
        _people.addAll(r.people);
        _loading = false;
      });
      _mergePeople();
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() {
        _loading = false;
        _error = e.message; // "Set your area to search near you." and friends
      });
    }
  }

  /// Fetches the next page and appends it (without repeating a post already shown).
  Future<void> loadMore() async {
    final r = _result;
    if (r == null || !r.more || _loading || _loadingMore) return;
    final my = _seq;
    setState(() => _loadingMore = true);
    try {
      final next = await _client.search(widget.scope, _query, page: r.page + 1, wide: _wider);
      if (!mounted || my != _seq) return;
      setState(() {
        _result = SearchResult(posts: next.posts, people: next.people, more: next.more, page: next.page, radiusKm: next.radiusKm, wider: _wider);
        final have = {for (final p in _posts) p.id};
        _posts.addAll(next.posts.where((p) => have.add(p.id)));
        _people.addAll(next.people);
        _loadingMore = false;
      });
      _mergePeople();
    } on ApiException catch (e) {
      if (!mounted || my != _seq) return;
      setState(() => _loadingMore = false);
      showToast(context, e.message);
    }
  }

  /// Back to the section's normal lists (the × button).
  void clear() {
    _seq++;
    _q.clear();
    _suggester.clear();
    if (!mounted) return;
    setState(() {
      _query = '';
      _result = null;
      _posts.clear();
      _people.clear();
      _wider = false;
      _loading = false;
      _loadingMore = false;
      _error = '';
    });
    if (_focus.hasFocus) unawaited(_suggester.fetch(''));
  }

  /// Adds posters the feed doesn't know (a 5 km result) to the store's people, so `nameOf` works on
  /// the cards. Runs again after every feed refresh, which rebuilds that map.
  void _mergePeople() {
    if (_people.isEmpty) return;
    final known = _store.people;
    for (final e in _people.entries) {
      known.putIfAbsent(e.key, () => e.value);
    }
  }

  /// The search box with its suggestion lines (while the box has focus).
  Widget bar(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        TextField(
          controller: _q,
          focusNode: _focus,
          maxLength: searchMaxQuery,
          textInputAction: TextInputAction.search,
          onChanged: _onChanged,
          onSubmitted: submit,
          decoration: InputDecoration(
            counterText: '',
            hintText: searchPlaceholder(widget.scope),
            prefixIcon: const Icon(Icons.search_rounded),
            suffixIcon: _q.text.isEmpty && !active
                ? null
                : IconButton(tooltip: 'Clear search', icon: const Icon(Icons.close_rounded), onPressed: clear),
          ),
        ),
        if (_focus.hasFocus) SuggestionList(suggester: _suggester, onPick: (s) => unawaited(submit(s.text))),
      ]),
    );
  }

  /// What to show while [active]: the 5 km note, the results laid out by [body] (the section's own
  /// cards), "Load more", or the empty text with "Did you mean".
  List<Widget> results(BuildContext context, Widget Function(List<Post> posts) body) {
    final c = context.c;
    final r = _result;
    if (_loading) return const [Padding(padding: EdgeInsets.all(32), child: Center(child: CircularProgressIndicator()))];
    if (_error.isNotEmpty) {
      return [
        EmptyState(icon: Icons.wifi_off_rounded, title: _error, actions: [OutlinedButton(onPressed: () => submit(_query), child: const Text('Try again'))]),
      ];
    }
    if (r == null) return const [];
    return [
      if (r.wider)
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
          child: Text(widerResultsNote, style: TextStyle(color: c.muted, fontSize: 13)),
        ),
      if (_posts.isEmpty)
        EmptyState(
          icon: Icons.search_off_rounded,
          title: nothingFoundText(_query),
          actions: [
            if (r.didYouMean.isNotEmpty) OutlinedButton(onPressed: () => submit(r.didYouMean), child: Text(didYouMeanText(r.didYouMean))),
          ],
        )
      else ...[
        body(posts),
        if (r.more)
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 4, 16, 8),
            child: Center(
              child: _loadingMore ? const CircularProgressIndicator() : OutlinedButton(onPressed: loadMore, child: const Text('Load more')),
            ),
          ),
      ],
    ];
  }

  @override
  Widget build(BuildContext context) => widget.builder(context, this);
}
