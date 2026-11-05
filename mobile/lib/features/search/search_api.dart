import '../../core/api.dart';
import '../../core/json.dart';
import '../../core/models.dart';

// One search engine for the customer side (server/internal/app/search.go, docs/api.md "Search"):
//   GET /search/suggest?scope=bazaar|food|rent|market&q=   → type-ahead (recent/popular with an empty q)
//   GET /search?scope=food|rent|market&q=&page=&wide=1      → posts in the same shape as /feed
//   GET /bazaar/search?q=                                   → products (bazaar_api.dart), now with didYouMean
// The server matches spellings and Hindi↔English synonyms (doodh ↔ milk); the app only shows what it
// says and never interprets suggestion text. Bike has no search.

/// The bazaar box's hint (also the fallback for an unknown scope).
const bazaarSearchHint = 'Search for atta, milk, earphones…';

/// What the search box says in each section (same wording as the website).
const searchPlaceholders = <String, String>{
  'bazaar': bazaarSearchHint,
  'food': 'Search dishes, cooks, cuisines…',
  'rent': 'Search chargers, tools, cycles…',
  'market': 'Search items and services…',
};

String searchPlaceholder(String scope) => searchPlaceholders[scope] ?? bazaarSearchHint;

/// The scopes the engine knows. Bike is not searchable.
const searchScopes = ['bazaar', 'food', 'rent', 'market'];

/// The server reads at most 80 characters of a query.
const searchMaxQuery = 80;

/// Shown above section results when 3 km had nothing and the server widened to 5 km.
const widerResultsNote = 'No results within 3 km — showing up to 5 km.';

String nothingFoundText(String q) => 'Nothing found for “$q”.';
String didYouMeanText(String word) => 'Did you mean “$word”?';

/// Trims, squeezes repeated spaces and cuts at 80 characters (the server's limit), so what is sent is
/// exactly what the box shows.
String cleanQuery(String q) {
  final t = q.replaceAll(RegExp(r'[\u0000-\u001f\u007f]'), ' ').replaceAll(RegExp(r'\s+'), ' ').trim();
  return t.length > searchMaxQuery ? t.substring(0, searchMaxQuery).trimRight() : t;
}

/// Query string for GET /search.
Map<String, String> searchParams(String scope, String q, {int page = 0, bool wide = false}) => {
      'scope': scope,
      'q': cleanQuery(q),
      if (page > 0) 'page': '$page',
      // keep the 5 km radius the first page widened to
      if (page > 0 && wide) 'wide': '1',
    };

/// Query string for GET /search/suggest (no `q` → the person's recent and the area's popular searches).
Map<String, String> suggestParams(String scope, String q) {
  final t = cleanQuery(q);
  return {'scope': scope, if (t.isNotEmpty) 'q': t};
}

// ---------------------------------------------------------------- suggestions

/// The kinds the server sends; anything else is shown as a plain suggestion.
const suggestionKinds = {'product', 'shop', 'post', 'word', 'recent', 'popular'};

/// One type-ahead line: `{text, kind}`.
class Suggestion {
  const Suggestion(this.text, this.kind);
  final String text;

  /// product | shop | post (a name that matches), word (a synonym the person may not have typed),
  /// recent (my own), popular (this area).
  final String kind;

  bool get isWord => kind == 'word';

  /// What the line says: a synonym shows as "Also try: Milk"; everything else is the text itself.
  String get label => isWord ? 'Also try: $text' : text;

  static Suggestion? parse(Object? v) {
    final m = asMap(v);
    final text = asStr(m['text'], searchMaxQuery);
    if (text.isEmpty) return null;
    final kind = asStr(m['kind'], 20);
    return Suggestion(text, suggestionKinds.contains(kind) ? kind : 'post');
  }

  /// Parses `items`, drops junk and duplicates (ignoring case) and keeps at most 10.
  static List<Suggestion> list(Object? v) {
    final out = <Suggestion>[];
    final seen = <String>{};
    for (final s in asList(v).map(parse).whereType<Suggestion>()) {
      if (seen.add(s.text.toLowerCase())) out.add(s);
      if (out.length >= 10) break;
    }
    return out;
  }
}

// ---------------------------------------------------------------- results

/// One page of GET /search: posts in the feed's shape, ranked by `order`.
class SearchResult {
  const SearchResult({
    this.posts = const [],
    this.people = const {},
    this.more = false,
    this.page = 0,
    this.radiusKm = 3,
    this.wider = false,
    this.didYouMean = '',
  });

  /// Best match first (the server's `order`).
  final List<Post> posts;

  /// The posters, keyed by id, as /feed sends them (so cards can show names).
  final Map<String, Person> people;
  final bool more, wider;
  final int page, radiusKm;

  /// A close word to offer when nothing matched; empty otherwise.
  final String didYouMean;

  static SearchResult parse(Map<String, dynamic> m) {
    final posts = asList(m['posts']).map(Post.parse).whereType<Post>().toList();
    final order = [for (final v in asList(m['order'])) if (v is String || v is num) '$v'];
    final people = <String, Person>{};
    asMap(m['people']).forEach((id, v) {
      if (okId(id)) people[id] = Person.parse(v);
    });
    return SearchResult(
      posts: orderPosts(posts, order),
      people: people,
      more: asBool(m['more']),
      page: asInt(m['page'], 0, 0, 50),
      radiusKm: asInt(m['radiusKm'], 3, 1, 50),
      wider: asBool(m['wider']),
      didYouMean: asStr(m['didYouMean'], searchMaxQuery),
    );
  }
}

/// Puts [posts] in the server's ranked [order] (a list of post ids). Posts the order doesn't name keep
/// their place after the ranked ones, so an answer with a missing or unusable `order` still shows.
List<Post> orderPosts(List<Post> posts, List<String> order) {
  final byId = {for (final p in posts) p.id: p};
  final out = <Post>[];
  final placed = <String>{};
  for (final id in order) {
    final p = byId[id];
    if (p != null && placed.add(id)) out.add(p);
  }
  for (final p in posts) {
    if (placed.add(p.id)) out.add(p);
  }
  return out;
}

// ---------------------------------------------------------------- client

/// The search calls. Screens take a client so tests can pass a fake one.
class SearchClient {
  const SearchClient();
  static SearchClient instance = const SearchClient();

  Api get _api => Api.instance;

  /// GET /search/suggest. An empty [q] returns the person's recent and the area's popular searches.
  Future<List<Suggestion>> suggest(String scope, String q) async =>
      Suggestion.list((await _api.get('/search/suggest', suggestParams(scope, q)))['items']);

  /// GET /search for the Food, Rent and Market sections (the bazaar uses BazaarClient.search).
  Future<SearchResult> search(String scope, String q, {int page = 0, bool wide = false}) async =>
      SearchResult.parse(await _api.get('/search', searchParams(scope, q, page: page, wide: wide)));
}
