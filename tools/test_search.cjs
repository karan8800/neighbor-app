'use strict';
// Search helpers (Home bazaar, Food, Rent, Market and the owner's search report), run against the
// website's actual helper code between the "search helpers" markers in web/index.html.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../web/index.html'), 'utf8');
function helpers() {
  const start = html.indexOf('// ---------- search helpers ----------');
  const end = html.indexOf('// ---------- end search helpers ----------', start);
  assert.ok(start >= 0 && end > start, 'search helpers are a separately testable block');
  const ctx = vm.createContext({});
  vm.runInContext(html.slice(start, end) + ';this.out={SEARCH_SCOPES,isSearchScope,searchPlaceholder,scopeLabel,viewScope,tidyQuery,searchPath,suggestPath,suggestItems,suggestLabel,suggestHead,nothingFoundText,didYouMeanText,widerNote,orderResults,reportDays,searchReportTotals,reportRow};', ctx);
  return ctx.out;
}
const plain = v => JSON.parse(JSON.stringify(v));

test('every section has its own placeholder; views map to the server scopes; Bike has none', () => {
  const { searchPlaceholder, viewScope, isSearchScope, scopeLabel } = helpers();
  assert.equal(searchPlaceholder('bazaar'), 'Search for atta, milk, earphones…');
  assert.equal(searchPlaceholder('food'), 'Search dishes, cooks, cuisines…');
  assert.equal(searchPlaceholder('rent'), 'Search chargers, tools, cycles…');
  assert.equal(searchPlaceholder('market'), 'Search items and services…');
  assert.equal(searchPlaceholder('bike'), 'Search…');
  assert.deepEqual(plain(['home', 'food', 'rent', 'sell'].map(viewScope)), ['bazaar', 'food', 'rent', 'market']);
  for (const v of ['bike', 'chats', 'admin', 'about', '', undefined, 'constructor', '__proto__']) assert.equal(viewScope(v), '', String(v));
  for (const bad of ['bike', 'sell', '', null, 42, 'constructor', '__proto__', 'hasOwnProperty']) assert.equal(isSearchScope(bad), false, String(bad));
  assert.equal(scopeLabel('bazaar'), 'Home'); assert.equal(scopeLabel('market'), 'Market'); assert.equal(scopeLabel('toString'), '');
});

test('queries are trimmed, single-spaced and cut at 80 characters', () => {
  const { tidyQuery } = helpers();
  assert.equal(tidyQuery('  pav   bhaji  '), 'pav bhaji');
  assert.equal(tidyQuery('😀'.repeat(100)).length, 160); // 80 characters, each two UTF-16 units
  assert.equal([...tidyQuery('a'.repeat(200))].length, 80);
  for (const bad of [null, undefined, 42, {}, []]) assert.equal(tidyQuery(bad), '', String(bad));
});

test('search path: scope, query, later pages, wide and the point; never the bazaar or junk scopes', () => {
  const { searchPath } = helpers();
  assert.equal(searchPath({ scope: 'food', q: ' dal & rice ' }), '/search?scope=food&q=dal%20%26%20rice');
  assert.equal(searchPath({ scope: 'rent', q: 'charger', page: 2, wide: true, lat: 28.4, lng: 77.3 }), '/search?scope=rent&q=charger&page=2&wide=1&lat=28.4&lng=77.3');
  assert.equal(searchPath({ scope: 'market', q: 'cycle', page: 0, wide: false }), '/search?scope=market&q=cycle');
  assert.equal(searchPath({ scope: 'market', q: 'cycle', page: -1, wide: 'yes', lat: 'x', lng: 77 }), '/search?scope=market&q=cycle');
  assert.equal(searchPath({ scope: 'market', q: 'cycle', page: 1.5 }), '/search?scope=market&q=cycle');
  assert.equal(searchPath({ scope: 'food', q: '   ' }), '', 'an empty query is not sent');
  assert.equal(searchPath({ scope: 'bazaar', q: 'atta' }), '', 'the bazaar keeps /bazaar/search');
  assert.equal(searchPath({ scope: 'bike', q: 'metro' }), '');
  assert.equal(searchPath({ scope: 'food&x=1', q: 'a' }), '');
  assert.equal(searchPath(null), '');
  assert.equal(searchPath({ scope: 'food', q: 'x'.repeat(100) }), '/search?scope=food&q=' + 'x'.repeat(80));
});

test('suggest path: all four scopes, an empty query asks for recent and popular', () => {
  const { suggestPath } = helpers();
  assert.equal(suggestPath({ scope: 'bazaar', q: '' }), '/search/suggest?scope=bazaar');
  assert.equal(suggestPath({ scope: 'bazaar', q: '  ' }), '/search/suggest?scope=bazaar');
  assert.equal(suggestPath({ scope: 'food', q: 'doo', lat: 28.4, lng: 77.3 }), '/search/suggest?scope=food&q=doo&lat=28.4&lng=77.3');
  assert.equal(suggestPath({ scope: 'market', q: 'a&b' }), '/search/suggest?scope=market&q=a%26b');
  assert.equal(suggestPath({ scope: 'bike', q: 'x' }), '');
  assert.equal(suggestPath(undefined), '');
});

test('suggestions: typed-ahead names first, synonyms as "Also try:", unknown kinds dropped, no repeats, max 10', () => {
  const { suggestItems, suggestLabel, suggestHead } = helpers();
  const got = plain(suggestItems([
    { text: 'Amul Doodh 500ml', kind: 'product' }, { text: 'Sharma Dairy', kind: 'shop' }, { text: 'amul doodh 500ml', kind: 'product' },
    { text: 'Milk', kind: 'word' }, { text: '<b>x</b>', kind: 'evil' }, { text: '', kind: 'word' }, { kind: 'product' }, null, 'junk',
    { text: 'Aloo paratha', kind: 'post' }
  ], 'doodh'));
  assert.deepEqual(got.map(x => [x.text, x.kind]), [['Amul Doodh 500ml', 'product'], ['Sharma Dairy', 'shop'], ['Milk', 'word'], ['Aloo paratha', 'post']]);
  assert.deepEqual(got.map(x => x.label), ['Amul Doodh 500ml', 'Sharma Dairy', 'Also try: Milk', 'Aloo paratha']);
  assert.deepEqual(got.map(x => x.hint), ['Product', 'Shop', '', 'Nearby']);
  assert.deepEqual(got.map(x => x.head), ['Suggestions', 'Suggestions', 'Also try', 'Suggestions']);
  assert.equal(suggestLabel('Milk', 'word'), 'Also try: Milk');
  assert.equal(suggestLabel('Milk', 'product'), 'Milk');
  // an empty box: my recent searches, then what the area searches for
  const empty = plain(suggestItems([{ text: 'atta', kind: 'recent' }, { text: 'milk', kind: 'popular' }, { text: 'Atta', kind: 'popular' }], ''));
  assert.deepEqual(empty.map(x => [x.text, x.kind, x.head]), [['atta', 'recent', 'Recent'], ['milk', 'popular', 'Popular nearby']]);
  assert.equal(suggestHead('product', ''), '');
  assert.equal(suggestHead('word', 'x'), 'Also try');
  const many = suggestItems(Array.from({ length: 30 }, (_, i) => ({ text: 'item ' + i, kind: 'product' })), 'item');
  assert.equal(many.length, 10);
  assert.deepEqual(plain(suggestItems('nope', 'x')), []);
  assert.deepEqual(plain(suggestItems(null, 'x')), []);
});

test('nothing found, did-you-mean and the wider note read as plain English', () => {
  const { nothingFoundText, didYouMeanText, widerNote } = helpers();
  assert.equal(nothingFoundText('  plumbr '), 'Nothing found for “plumbr”.');
  assert.equal(didYouMeanText('plumber'), 'Did you mean “plumber”?');
  assert.equal(didYouMeanText(''), '');
  assert.equal(didYouMeanText(undefined), '');
  assert.equal(didYouMeanText(null), '');
  assert.equal(didYouMeanText(42), '');
  assert.equal(widerNote(true), 'No results within 3 km — showing up to 5 km.');
  assert.equal(widerNote(false), '');
  assert.equal(widerNote('true'), '');
});

test('results follow the server ranking; unknown ids are skipped; forgotten posts come last, newest first', () => {
  const { orderResults } = helpers();
  const posts = [{ id: 'a', at: 1 }, { id: 'b', at: 5 }, { id: 'c', at: 3 }, { id: 'd', at: 9 }];
  assert.deepEqual(plain(orderResults(['c', 'a', 'zz', 'c'], posts).map(p => p.id)), ['c', 'a', 'd', 'b']);
  assert.deepEqual(plain(orderResults(['b', 'a'], new Map(posts.map(p => [p.id, p]))).map(p => p.id)), ['b', 'a', 'd', 'c']);
  assert.deepEqual(plain(orderResults([], posts).map(p => p.id)), ['d', 'b', 'c', 'a']);
  assert.deepEqual(plain(orderResults(['a'], [])), []);
  assert.deepEqual(plain(orderResults(null, null)), []);
  assert.deepEqual(plain(orderResults([1, 2], [{ id: 2 }, { id: 1 }]).map(p => p.id)), [1, 2], 'numeric ids match as strings');
});

test('the owner report: 7 or 30 days, totals line, rows with section and area', () => {
  const { reportDays, searchReportTotals, reportRow } = helpers();
  assert.equal(reportDays(30), 30); assert.equal(reportDays('30'), 30);
  for (const d of [7, '7', 0, 90, -1, 'x', null, undefined]) assert.equal(reportDays(d), 7, String(d));
  assert.equal(searchReportTotals({ total: 412, zeroResults: 38 }), '412 searches · 38 found nothing');
  assert.equal(searchReportTotals({ total: 1, zeroResults: 0 }), '1 search · 0 found nothing');
  assert.equal(searchReportTotals({ total: 125000, zeroResults: 1200 }), '1,25,000 searches · 1,200 found nothing');
  assert.equal(searchReportTotals({ total: 5, zeroResults: 9 }), '5 searches · 5 found nothing', 'never more misses than searches');
  assert.equal(searchReportTotals({ total: 0, zeroResults: 0 }), 'No searches yet');
  assert.equal(searchReportTotals({}), 'No searches yet');
  assert.equal(searchReportTotals(null), 'No searches yet');
  assert.deepEqual(plain(reportRow({ query: ' plumber ', scope: 'market', area: 'Sector 15', count: 12 })), { query: 'plumber', where: 'Market · Sector 15', count: 12 });
  assert.deepEqual(plain(reportRow({ query: 'doodh', scope: 'bazaar', area: '', count: '3' })), { query: 'doodh', where: 'Home', count: 3 });
  assert.deepEqual(plain(reportRow({ query: 'x', scope: 'weird', area: 'A', count: -2 })), { query: 'x', where: 'Other · A', count: 0 });
  assert.equal(reportRow({ query: '', scope: 'food', count: 2 }), null);
  assert.equal(reportRow(null), null);
});
