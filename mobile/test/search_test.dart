import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/store.dart';
import 'package:neighbor/features/bazaar/bazaar_api.dart';
import 'package:neighbor/features/bazaar/bazaar_models.dart';
import 'package:neighbor/features/bazaar/bazaar_search.dart';
import 'package:neighbor/features/food/food_screen.dart';
import 'package:neighbor/features/market/market_screen.dart';
import 'package:neighbor/features/rent/rent_screen.dart';
import 'package:neighbor/features/search/search_api.dart';
import 'package:neighbor/ui/theme.dart';
import 'package:neighbor/ui/widgets.dart';

final _vertical = find.byWidgetPredicate((w) => w is Scrollable && w.axisDirection == AxisDirection.down).first;

/// Two frames: the first lets a just-completed answer run its code and schedule a frame, the second draws it.
Future<void> _tick(WidgetTester tester) async {
  await tester.pump();
  await tester.pump();
}

/// A fake search engine: suggestions by query, searches answered through completers.
class _Fake extends SearchClient {
  final suggestCalls = <(String, String)>[];
  final searchCalls = <(String scope, String q, int page, bool wide)>[];
  Map<String, List<Suggestion>> suggestions = {};
  final pending = <String, Completer<SearchResult>>{};

  @override
  Future<List<Suggestion>> suggest(String scope, String q) async {
    suggestCalls.add((scope, q));
    return suggestions[q] ?? const [];
  }

  @override
  Future<SearchResult> search(String scope, String q, {int page = 0, bool wide = false}) {
    searchCalls.add((scope, q, page, wide));
    return (pending['$q|$page'] = Completer<SearchResult>()).future;
  }
}

/// The bazaar's product search, answered through completers.
class _BazaarFake extends BazaarClient {
  final searches = <(String, int, bool)>[];
  final pending = <String, Completer<SearchPage>>{};
  @override
  Future<SearchPage> search({String q = '', String cat = '', String sort = 'relevance', int page = 0, bool wide = false}) {
    searches.add((q, page, wide));
    return (pending[q] = Completer<SearchPage>()).future;
  }
}

Map<String, dynamic> _post(String id, String kind, {String by = 'u_2', String title = 'Drill machine', Map<String, dynamic> extra = const {}}) => {
      'id': id,
      'kind': kind,
      'by': by,
      'lat': 28.41,
      'lng': 77.31,
      'at': 1761900000000,
      'status': 'open',
      'title': title,
      'details': '',
      'price': 50,
      'expiresAt': 4102444800000,
      if (kind == 'dish') ...{
        'items': [
          {'name': 'Rajma', 'price': 80, 'left': 3},
        ],
        'cookedAt': 1761900000000,
        'pickup': true,
      },
      ...extra,
    };

Map<String, dynamic> _people() => {
      'u_2': {'nick': 'Meera', 'area': 'Sector 15'},
      'u_3': {'nick': 'Ravi', 'area': 'Sector 16'},
    };

void main() {
  group('parsing and helpers', () {
    test('suggestions: kinds, "Also try", junk and duplicates', () {
      final items = Suggestion.list([
        {'text': 'Amul Milk', 'kind': 'product'},
        {'text': 'Sharma Kirana', 'kind': 'shop'},
        {'text': 'Milk', 'kind': 'word'},
        {'text': 'amul milk', 'kind': 'product'}, // duplicate, ignoring case
        {'text': '', 'kind': 'product'},
        {'text': 'odd', 'kind': 'weird'},
        'junk',
        {'text': 'dal', 'kind': 'recent'},
        {'text': 'atta', 'kind': 'popular'},
      ]);
      expect(items.map((s) => s.label), ['Amul Milk', 'Sharma Kirana', 'Also try: Milk', 'odd', 'dal', 'atta']);
      expect(items[2].isWord, isTrue);
      expect(items[3].kind, 'post'); // unknown kinds show as plain suggestions
      expect(Suggestion.list(List.generate(14, (i) => {'text': 'w$i', 'kind': 'post'})), hasLength(10));
      expect(Suggestion.parse(null), isNull);
    });

    test('search result: posts ordered by `order`, people, did-you-mean, wider', () {
      final r = SearchResult.parse({
        'posts': [_post('p_a', 'rent', title: 'A'), _post('p_b', 'rent', title: 'B'), _post('p_c', 'rent', title: 'C'), 'junk'],
        'people': {..._people(), '<bad>': {'nick': 'x'}},
        'order': ['p_c', 'p_a', 'p_zzz', 'p_c'],
        'more': true,
        'page': 2,
        'radiusKm': 5,
        'wider': true,
        'didYouMean': 'drill',
      });
      // ranked ones first, the rest keep their place; unknown ids and repeats are ignored
      expect(r.posts.map((p) => p.id), ['p_c', 'p_a', 'p_b']);
      expect(r.people.keys, ['u_2', 'u_3']);
      expect(r.people['u_2']!.nick, 'Meera');
      expect(r.more, isTrue);
      expect(r.page, 2);
      expect(r.radiusKm, 5);
      expect(r.wider, isTrue);
      expect(r.didYouMean, 'drill');
      // numeric ids in `order` are matched as text; a missing order keeps the server's list
      expect(SearchResult.parse({'posts': [_post('7', 'rent'), _post('8', 'rent')], 'order': [8, 7]}).posts.map((p) => p.id), ['8', '7']);
      final plain = SearchResult.parse({'posts': [_post('p_a', 'rent'), _post('p_b', 'rent')]});
      expect(plain.posts.map((p) => p.id), ['p_a', 'p_b']);
      expect(plain.didYouMean, '');
      expect(plain.wider, isFalse);
      expect(plain.radiusKm, 3);
      expect(SearchPage.parse({'items': <Object>[], 'didYouMean': 'plumber'}).didYouMean, 'plumber');
    });

    test('request params: scope, q, page and wide', () {
      expect(searchParams('food', '  dal   rice '), {'scope': 'food', 'q': 'dal rice'});
      expect(searchParams('rent', 'drill', page: 2, wide: true), {'scope': 'rent', 'q': 'drill', 'page': '2', 'wide': '1'});
      expect(searchParams('rent', 'drill', page: 2), {'scope': 'rent', 'q': 'drill', 'page': '2'});
      expect(searchParams('rent', 'drill', wide: true), {'scope': 'rent', 'q': 'drill'}); // page 0 never sends wide
      expect(suggestParams('bazaar', ''), {'scope': 'bazaar'});
      expect(suggestParams('market', ' sofa '), {'scope': 'market', 'q': 'sofa'});
      expect(cleanQuery('a' * 100).length, 80);
      expect(cleanQuery('x\u0000y'), 'x y');
    });

    test('placeholders per scope', () {
      expect(searchPlaceholder('food'), 'Search dishes, cooks, cuisines…');
      expect(searchPlaceholder('rent'), 'Search chargers, tools, cycles…');
      expect(searchPlaceholder('market'), 'Search items and services…');
      expect(searchPlaceholder('bazaar'), searchHint);
      expect(searchPlaceholder('bike'), searchHint); // Bike has no search; the fallback is harmless
      expect(nothingFoundText('q'), 'Nothing found for “q”.');
      expect(didYouMeanText('plumber'), 'Did you mean “plumber”?');
      expect(widerResultsNote, 'No results within 3 km — showing up to 5 km.');
    });
  });

  group('screens at 360 x 640', () {
    final store = AppStore.instance;
    late Me oldMe;
    late Map<String, Person> oldPeople;

    setUp(() {
      oldMe = store.me;
      oldPeople = store.people;
      store.me = Me(id: 'u_1', nick: 'Asha', area: 'Sector 15', lat: 28.4, lng: 77.3);
      store.people = {};
    });
    tearDown(() {
      store.me = oldMe;
      store.people = oldPeople;
    });

    Future<void> render(WidgetTester tester, Widget home, {Brightness b = Brightness.light}) async {
      await tester.binding.setSurfaceSize(const Size(360, 640));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      await tester.pumpWidget(AppScope(
        store: store,
        child: MaterialApp(navigatorKey: navigatorKey, theme: buildTheme(b), home: Scaffold(body: home)),
      ));
      await _tick(tester);
      await _tick(tester);
    }

    Finder box(String scope) => find.widgetWithText(TextField, searchPlaceholder(scope));

    testWidgets('bazaar: recent/popular, typed suggestions, tap searches, did you mean', (tester) async {
      RecentSearches.clear();
      final fake = _Fake()
        ..suggestions = {
          '': const [Suggestion('atta', 'recent'), Suggestion('milk', 'popular')],
          'mi': const [Suggestion('Amul Milk', 'product'), Suggestion('Milk Shop', 'shop'), Suggestion('doodh', 'word')],
        };
      final bz = _BazaarFake();
      for (final b in [Brightness.light, Brightness.dark]) {
        fake.suggestCalls.clear();
        await render(tester, BazaarSearchScreen(key: UniqueKey(), client: bz, searchClient: fake), b: b);
        await _tick(tester);
        // the box opens focused and empty: my recent searches, then the area's popular ones
        expect(fake.suggestCalls, [('bazaar', '')]);
        expect(find.text('RECENT SEARCHES'), findsOneWidget);
        expect(find.text('atta'), findsOneWidget);
        expect(find.text('POPULAR NEAR YOU'), findsOneWidget);
        expect(find.text('milk'), findsOneWidget);
        expect(tester.takeException(), isNull);
      }

      await tester.enterText(find.byType(TextField), 'mi');
      await tester.pump(const Duration(milliseconds: 100));
      expect(fake.suggestCalls.last, ('bazaar', '')); // still typing
      await tester.pump(const Duration(milliseconds: 150));
      expect(fake.suggestCalls.last, ('bazaar', 'mi'));
      await _tick(tester);
      expect(find.text('Amul Milk'), findsOneWidget);
      expect(find.text('Milk Shop'), findsOneWidget);
      expect(find.text('Also try: doodh'), findsOneWidget);
      await tester.pump(const Duration(milliseconds: 300)); // the product search for "mi" fires too
      expect(bz.searches.last.$1, 'mi');

      // tapping a suggestion searches it and remembers it
      await tester.tap(find.text('Amul Milk'));
      await _tick(tester);
      expect(bz.searches.last, ('Amul Milk', 0, false));
      expect(RecentSearches.read().first, 'Amul Milk');
      expect(find.text('Also try: doodh'), findsNothing); // the list closes
      bz.pending['Amul Milk']!.complete(SearchPage.parse({
        'items': [
          {'id': 'g_1', 'name': 'Amul Milk', 'price': 30},
        ],
      }));
      await _tick(tester);
      expect(find.text('Amul Milk'), findsWidgets); // the product card (name shown on the card)

      // nothing found → the server's close word is offered and searched on tap
      await tester.enterText(find.byType(TextField), 'plumbr');
      await tester.pump(const Duration(milliseconds: 300));
      bz.pending['plumbr']!.complete(SearchPage.parse({'items': <Object>[], 'didYouMean': 'plumber'}));
      await _tick(tester);
      expect(find.text('Nothing found for “plumbr”.'), findsOneWidget);
      await tester.tap(find.text('Did you mean “plumber”?'));
      await _tick(tester);
      expect(bz.searches.last.$1, 'plumber');
      expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, 'plumber');
      bz.pending['plumber']!.complete(const SearchPage());
      await _tick(tester);
      expect(tester.takeException(), isNull);
      RecentSearches.clear();
      await tester.pump(const Duration(seconds: 1)); // let the settings file timer run
    });

    testWidgets('food: search bar → results with cards → load more (wide) → clear', (tester) async {
      final fake = _Fake()..suggestions = {'da': const [Suggestion('Dal rice', 'post'), Suggestion('lentils', 'word')]};
      for (final b in [Brightness.light, Brightness.dark]) {
        fake.searchCalls.clear();
        await render(tester, FoodScreen(key: UniqueKey(), searchClient: fake), b: b);
        expect(box('food'), findsOneWidget);
        expect(find.text('Ask someone to cook'), findsOneWidget);

        await tester.enterText(box('food'), 'da');
        await tester.pump(const Duration(milliseconds: 250));
        await _tick(tester);
        expect(fake.suggestCalls.last, ('food', 'da'));
        expect(find.text('Also try: lentils'), findsOneWidget);
        await tester.enterText(box('food'), 'dal');
        await tester.testTextInput.receiveAction(TextInputAction.search);
        await _tick(tester);
        expect(fake.searchCalls, [('food', 'dal', 0, false)]);
        expect(find.byType(CircularProgressIndicator), findsOneWidget);
        expect(find.text('Also try: lentils'), findsNothing);

        fake.pending['dal|0']!.complete(SearchResult.parse({
          'posts': [
            _post('p_req', 'food', title: 'Dal rice for two', extra: {'plates': 2, 'until': '1 hour'}),
            _post('p_dish', 'dish', by: 'u_3', title: 'Rajma chawal'),
          ],
          'people': _people(),
          'order': ['p_dish', 'p_req'],
          'more': true,
          'wider': true,
          'radiusKm': 5,
        }));
        await _tick(tester);
        expect(find.text(widerResultsNote), findsOneWidget);
        expect(find.text('Rajma chawal'), findsOneWidget); // DishCard
        expect(find.text('Dal rice for two'), findsOneWidget); // FoodPostCard
        expect(find.text('Meera'), findsOneWidget); // the poster's name came with the results
        expect(find.text('Ask someone to cook'), findsNothing); // the tabs are hidden meanwhile
        await tester.scrollUntilVisible(find.text('Load more'), 200, scrollable: _vertical);
        await tester.tap(find.text('Load more'));
        await _tick(tester);
        expect(fake.searchCalls.last, ('food', 'dal', 1, true)); // page 1 keeps the 5 km radius
        fake.pending['dal|1']!.complete(SearchResult.parse({
          'posts': [_post('p_req', 'food', title: 'Dal rice for two'), _post('p_more', 'food', title: 'Khichdi please')],
          'people': _people(),
          'more': false,
        }));
        await _tick(tester);
        await tester.scrollUntilVisible(find.text('Khichdi please'), 200, scrollable: _vertical);
        expect(find.text('Dal rice for two'), findsOneWidget); // not repeated
        expect(find.text('Load more'), findsNothing);
        expect(tester.takeException(), isNull);

        // × brings the normal tabs back
        await tester.scrollUntilVisible(find.byTooltip('Clear search'), -200, scrollable: _vertical);
        await tester.tap(find.byTooltip('Clear search'));
        await _tick(tester);
        expect(find.text('Ask someone to cook'), findsOneWidget);
        expect(find.text('Rajma chawal'), findsNothing);
        expect(tester.takeException(), isNull);
      }
      await tester.pump(const Duration(seconds: 1));
    });

    testWidgets('rent: zero results with did you mean; a stale answer is ignored', (tester) async {
      final fake = _Fake();
      await render(tester, RentScreen(searchClient: fake));
      expect(box('rent'), findsOneWidget);
      await tester.enterText(box('rent'), 'dril');
      await tester.testTextInput.receiveAction(TextInputAction.search);
      await _tick(tester);
      expect(fake.searchCalls, [('rent', 'dril', 0, false)]);
      fake.pending['dril|0']!.complete(SearchResult.parse({'posts': <Object>[], 'didYouMean': 'drill'}));
      await _tick(tester);
      expect(find.text('Nothing found for “dril”.'), findsOneWidget);
      expect(find.text('My requests'), findsNothing);
      await tester.tap(find.text('Did you mean “drill”?'));
      await _tick(tester);
      expect(fake.searchCalls.last, ('rent', 'drill', 0, false));

      // the person searches again before the answer; the older answer must not show
      await tester.enterText(box('rent'), 'ladder');
      await tester.testTextInput.receiveAction(TextInputAction.search);
      await _tick(tester);
      fake.pending['ladder|0']!.complete(SearchResult.parse({'posts': [_post('p_l', 'rent', title: 'Ladder')], 'people': _people()}));
      await _tick(tester);
      fake.pending['drill|0']!.complete(SearchResult.parse({'posts': [_post('p_d', 'rent', title: 'Drill machine')], 'people': _people()}));
      await _tick(tester);
      expect(find.text('Needs: Ladder'), findsOneWidget); // DealCard
      expect(find.text('Needs: Drill machine'), findsNothing);
      expect(find.text('Meera'), findsOneWidget);

      // deleting the text by hand works like ×
      await tester.enterText(box('rent'), '');
      await _tick(tester);
      expect(find.text('My requests'), findsOneWidget);
      expect(find.text('Needs: Ladder'), findsNothing);
      expect(tester.takeException(), isNull);
      await tester.pump(const Duration(seconds: 1));
    });

    testWidgets('market: results in the Buy grid, light and dark', (tester) async {
      final fake = _Fake();
      for (final b in [Brightness.light, Brightness.dark]) {
        fake.searchCalls.clear();
        await render(tester, MarketScreen(key: UniqueKey(), searchClient: fake), b: b);
        expect(box('market'), findsOneWidget);
        expect(find.text('Buy'), findsOneWidget);
        await tester.enterText(box('market'), 'sofa');
        await tester.testTextInput.receiveAction(TextInputAction.search);
        await _tick(tester);
        expect(fake.searchCalls, [('market', 'sofa', 0, false)]);
        fake.pending['sofa|0']!.complete(SearchResult.parse({
          'posts': [
            _post('p_s1', 'sell', title: 'Three seater sofa', extra: {'price': 4000, 'cond': 'Good', 'cat': 'furniture'}),
            _post('p_s2', 'sell', by: 'u_3', title: 'Sofa cum bed', extra: {'price': 2500, 'cond': 'Fair', 'cat': 'furniture'}),
            _post('p_s3', 'sell', title: 'Office chair', extra: {'price': 900, 'cond': 'Good', 'cat': 'furniture'}),
          ],
          'people': _people(),
          'order': ['p_s2', 'p_s1', 'p_s3'],
        }));
        await _tick(tester);
        expect(find.text('Buy'), findsNothing);
        expect(find.text('Sofa cum bed'), findsOneWidget);
        expect(find.text('Three seater sofa'), findsOneWidget);
        await tester.scrollUntilVisible(find.text('Office chair'), 200, scrollable: _vertical);
        expect(find.text('₹900'), findsOneWidget);
        expect(find.text('Load more'), findsNothing);
        expect(tester.takeException(), isNull);
        await tester.scrollUntilVisible(find.byTooltip('Clear search'), -200, scrollable: _vertical);
        await tester.tap(find.byTooltip('Clear search'));
        await _tick(tester);
        expect(find.text('Buy'), findsOneWidget);
        expect(find.text('Sofa cum bed'), findsNothing);
        expect(tester.takeException(), isNull);
      }
      await tester.pump(const Duration(seconds: 1));
    });
  });
}
