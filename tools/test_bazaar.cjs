'use strict';
// Bazaar (shops and products) helpers, run against the website's actual helper code.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../web/index.html'), 'utf8');
function helpers() {
  const start = html.indexOf('// ---------- bazaar helpers ----------');
  const end = html.indexOf('// ---------- end bazaar helpers ----------', start);
  assert.ok(start >= 0 && end > start, 'bazaar helpers are a separately testable block');
  const ctx = vm.createContext({});
  vm.runInContext(html.slice(start, end) + ';this.out={SHOP_CATS,SHOP_TYPES,shopType,shopCodeOf,shopCodeInput,catalogNote,shopCat,isShopCat,fmtDist,discountPct,addRecentSearch,productFormError,shopFormError,bzSearchPath};', ctx);
  return ctx.out;
}
const SERVER_CATS = ['grocery', 'fruits-veg', 'dairy-bakery', 'snacks-drinks', 'meat-fish', 'pharmacy', 'personal-care', 'home-kitchen',
  'electronics', 'mobiles', 'fashion', 'stationery', 'pet', 'restaurant', 'other'];

test('categories match the server list, with friendly labels and an Other fallback', () => {
  const { SHOP_CATS, shopCat, isShopCat } = helpers();
  assert.deepEqual([...SHOP_CATS.map(c => c.id)], SERVER_CATS);
  assert.equal(shopCat('grocery').label, 'Grocery & Staples');
  assert.equal(shopCat('grocery').e, '🛒');
  assert.equal(shopCat('dairy-bakery').label, 'Dairy, Bread & Eggs');
  assert.equal(shopCat('mobiles').label, 'Mobiles & Accessories');
  for (const bad of ['', 'toys', 'GROCERY', 'constructor', '__proto__', 'toString', null, undefined, 42]) {
    assert.equal(shopCat(bad).id, 'other', String(bad));
    assert.equal(shopCat(bad).label, 'Other');
    assert.equal(isShopCat(bad), false, String(bad));
  }
});

// The shop types (code letters on the shop's board) must be exactly the server's list in shop_types.go.
const SERVER_TYPES = [...fs.readFileSync(path.join(__dirname, '../server/internal/app/shop_types.go'), 'utf8')
  .matchAll(/^\t"([A-Z]{1,2})":\s+"[a-z-]+",/gm)].map(m => m[1]);

test('shop types match the server list; codes are checked before they are shown', () => {
  const { SHOP_TYPES, shopType, shopCodeOf } = helpers();
  assert.equal(SERVER_TYPES.length, 20);
  assert.deepEqual([...SHOP_TYPES.map(t => t.code)], SERVER_TYPES);
  assert.equal(new Set(SHOP_TYPES.map(t => t.code)).size, SHOP_TYPES.length);
  assert.equal(shopType('G').label, 'Grocery & Kirana');
  assert.equal(shopType('C').label, 'Chemist (Medical store)');
  assert.equal(shopType('AP').label, 'Apparel (Clothes)');
  assert.equal(shopType('H').label, 'Hardware & Paint');
  for (const bad of ['', 'g', 'XY', 'constructor', '__proto__', 'toString', null, undefined, 42]) assert.equal(shopType(bad), null, String(bad));
  assert.equal(shopCodeOf({ code: 'G-1001' }), 'G-1001');
  assert.equal(shopCodeOf({ code: 'AP-1234567' }), 'AP-1234567');
  for (const bad of [{ code: '<b>G-1001</b>' }, { code: 'g-1001' }, { code: 'G1001' }, { code: 'G-12' }, { code: 42 }, {}, null, undefined]) {
    assert.equal(shopCodeOf(bad), '', JSON.stringify(bad));
  }
});

test('distances: metres under 1 km, one decimal in km after', () => {
  const { fmtDist } = helpers();
  assert.equal(fmtDist(850), '850 m');
  assert.equal(fmtDist(0), '0 m');
  assert.equal(fmtDist(849.6), '850 m');
  assert.equal(fmtDist(999.4), '999 m');
  assert.equal(fmtDist(999.6), '1.0 km');
  assert.equal(fmtDist(1234), '1.2 km');
  assert.equal(fmtDist(4960), '5.0 km');
  for (const bad of [null, undefined, '', -5, NaN, Infinity, 'far']) assert.equal(fmtDist(bad), '', String(bad));
});

test('discount is whole percent rounded down, only when MRP is above the price', () => {
  const { discountPct } = helpers();
  assert.equal(discountPct(90, 100), 10);
  assert.equal(discountPct(250, 280), 10); // 10.7 → 10
  assert.equal(discountPct(1, 3), 66);
  assert.equal(discountPct(999, 1000), 0);
  assert.equal(discountPct(100, 100), 0);
  assert.equal(discountPct(120, 100), 0);
  assert.equal(discountPct(100, null), 0);
  assert.equal(discountPct(100, undefined), 0);
  assert.equal(discountPct(0, 100), 0);
});

test('recent searches: newest first, no repeats, at most 5', () => {
  const { addRecentSearch } = helpers();
  const plain = a => JSON.parse(JSON.stringify(a));
  assert.deepEqual(plain(addRecentSearch([], 'atta')), ['atta']);
  assert.deepEqual(plain(addRecentSearch(['milk', 'atta'], '  Atta  ')), ['Atta', 'milk']);
  assert.deepEqual(plain(addRecentSearch(['a1', 'b2', 'c3', 'd4', 'e5'], 'new')), ['new', 'a1', 'b2', 'c3', 'd4']);
  assert.deepEqual(plain(addRecentSearch(['milk'], 'x')), ['milk'], 'one letter is not kept');
  assert.deepEqual(plain(addRecentSearch(['milk'], 'pav   bhaji')), ['pav bhaji', 'milk']);
  assert.deepEqual(plain(addRecentSearch('junk', 'atta')), ['atta']);
  assert.deepEqual(plain(addRecentSearch([null, 42, 'ok', { x: 1 }, 'OK'], '')), ['ok']);
  assert.equal(addRecentSearch([], 'a'.repeat(200))[0].length, 80);
});

test('product form messages match the server rules', () => {
  const { productFormError } = helpers();
  const good = { name: 'Aashirvaad Atta', category: 'grocery', price: 250, mrp: 280, stock: null, photos: ['p1'] };
  assert.equal(productFormError(good), '');
  assert.equal(productFormError({ ...good, mrp: 0 }), '');
  assert.equal(productFormError({ ...good, mrp: null }), '');
  assert.equal(productFormError({ ...good, mrp: 250 }), '');
  assert.equal(productFormError({ ...good, stock: 0 }), '');
  assert.equal(productFormError({ ...good, stock: 100000 }), '');
  assert.equal(productFormError({ ...good, photos: ['1', '2', '3', '4', '5', '6'] }), '');
  assert.equal(productFormError({ ...good, name: ' A ' }), "Write the product's name.");
  assert.equal(productFormError({ ...good, category: 'toys' }), 'Pick a category.');
  assert.equal(productFormError({ ...good, category: '' }), 'Pick a category.');
  for (const price of [0, 500001, null, NaN, 12.5])
    assert.equal(productFormError({ ...good, price }), 'Set a price between ₹1 and ₹5,00,000.', String(price));
  assert.equal(productFormError({ ...good, price: 500000, mrp: null }), '');
  assert.equal(productFormError({ ...good, mrp: 200 }), "The MRP can't be less than your price.");
  assert.equal(productFormError({ ...good, mrp: 500001 }), "The MRP can't be less than your price.");
  for (const stock of [-1, 100001, 2.5, NaN])
    assert.equal(productFormError({ ...good, stock }), 'Stock must be between 0 and 1,00,000.', String(stock));
  assert.equal(productFormError({ ...good, photos: [] }), 'Add 1 to 6 photos.');
  assert.equal(productFormError({ ...good, photos: ['1', '2', '3', '4', '5', '6', '7'] }), 'Add 1 to 6 photos.');
});

test('shop form messages match the server rules', () => {
  const { shopFormError } = helpers();
  const good = { name: 'Sharma Store', type: 'G', lat: 28.41, lng: 77.31, address: 'Shop 4, Main Market' };
  assert.equal(shopFormError(good), '');
  assert.equal(shopFormError({ ...good, name: 'S' }), 'Give your shop a name.');
  for (const bad of ['', 'x', 'g', 'XY', 'constructor', '__proto__', null, undefined]) {
    assert.equal(shopFormError({ ...good, type: bad }), 'Pick what kind of shop this is.', String(bad));
  }
  assert.equal(shopFormError({ ...good, lat: null, lng: null }), "Set your shop's location on the map.");
  assert.equal(shopFormError({ ...good, lat: 0, lng: 0 }), "Set your shop's location on the map.");
  assert.equal(shopFormError({ ...good, lat: 95 }), "Set your shop's location on the map.");
  assert.equal(shopFormError({ ...good, address: '   ' }), "Add your shop's address, so riders and customers can find it.");
});

test('search URL carries only known values, encoded', () => {
  const { bzSearchPath } = helpers();
  assert.equal(bzSearchPath({ q: '' }), '/bazaar/search');
  assert.equal(bzSearchPath({ q: ' atta & dal ', cat: 'grocery', sort: 'price_low', page: 2, lat: 28.4, lng: 77.3 }),
    '/bazaar/search?q=atta%20%26%20dal&cat=grocery&sort=price_low&page=2&lat=28.4&lng=77.3');
  assert.equal(bzSearchPath({ q: 'milk', cat: 'evil&x=1', sort: 'drop', page: -1 }), '/bazaar/search?q=milk');
  assert.equal(bzSearchPath({ q: 'milk', sort: 'relevance', page: 0 }), '/bazaar/search?q=milk');
  assert.equal(bzSearchPath({ q: '😀'.repeat(100) }), '/bazaar/search?q=' + encodeURIComponent('😀'.repeat(80)));
});
test('a shop code typed by staff is read in any spelling, only for known shop types', () => {
  const { shopCodeInput } = helpers();
  for (const [raw, want] of [['g-1001', 'G-1001'], [' ap 1002 ', 'AP-1002'], ['C1003', 'C-1003'], ['sw - 1004', 'SW-1004'],
    ['XY-1001', ''], ['1001', ''], ['Ramesh', ''], ['G-12', ''], ['', ''], [null, ''], [42, '']]) {
    assert.equal(shopCodeInput(raw), want, String(raw));
  }
});
test('catalogue products tell the seller where they come from and their share; others say nothing', () => {
  const { catalogNote } = helpers();
  assert.equal(catalogNote({ catalog: true, shopPrice: 225 }), 'From the NeighborDoor catalogue · You get ₹225');
  assert.equal(catalogNote({ catalog: true, shopPrice: 125000 }), 'From the NeighborDoor catalogue · You get ₹1,25,000');
  assert.equal(catalogNote({ catalog: true }), 'From the NeighborDoor catalogue');
  assert.equal(catalogNote({ catalog: true, shopPrice: -5 }), 'From the NeighborDoor catalogue');
  for (const p of [{}, { catalog: 'yes', shopPrice: 9 }, null]) assert.equal(catalogNote(p), '');
});
