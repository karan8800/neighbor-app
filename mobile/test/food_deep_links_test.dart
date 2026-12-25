import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/food/cart.dart';
import 'package:neighbor/food/models.dart';
import 'package:neighbor/food/reels/deep_links.dart';

const _garlicBread = FoodDish(
  id: 'i_bread1',
  name: 'Sandwich Garlic Bread',
  pricePaise: 14900,
  isVeg: true,
  portion: '300g',
  restaurantId: 'k_hello1',
  restaurantName: 'Hello Pizza cafe',
);

const _otherDish = FoodDish(
  id: 'i_pasta1',
  name: 'White Sauce Pasta',
  pricePaise: 19900,
  isVeg: true,
  portion: '350g',
  restaurantId: 'k_hello1',
  restaurantName: 'Hello Pizza cafe',
);

void main() {
  final base = Uri.parse('https://neighbor-app.onrender.com');

  test('parseFoodDeepLink accepts valid dish and restaurant https links only', () {
    final dish = parseFoodDeepLink('https://neighbor-app.onrender.com/f/d/i_bread1?ref=bje6esyrkj', base: base);
    expect(dish?.kind, 'dish');
    expect(dish?.id, 'i_bread1');
    expect(dish?.refCode, 'bje6esyrkj');

    final rest = parseFoodDeepLink('https://neighbor-app.onrender.com/f/r/k_hello1?ref=BAD!REF', base: base);
    expect(rest?.kind, 'restaurant');
    expect(rest?.id, 'k_hello1');
    expect(rest?.refCode, isEmpty);

    for (final bad in [
      '',
      'http://neighbor-app.onrender.com/f/d/i_bread1',
      'https://evil.example/f/d/i_bread1',
      'https://neighbor-app.onrender.com/v1/food/home',
      'https://neighbor-app.onrender.com/f/x/i_bread1',
      'https://user:pass@neighbor-app.onrender.com/f/d/i_bread1',
    ]) {
      expect(parseFoodDeepLink(bad, base: base), isNull, reason: bad);
    }
  });

  test('FoodCart attaches remembered dish and restaurant share attribution only to matching items', () {
    final cart = FoodCart()..rememberShare(ref: 'bje6esyrkj', kind: 'dish', dishId: 'i_bread1', restaurantId: 'k_hello1');
    expect(cart.add(_otherDish), isTrue);
    expect(cart.shareRef, isEmpty);

    expect(cart.add(_garlicBread), isTrue);
    expect(cart.shareRef, 'bje6esyrkj');
    expect(cart.shareKind, 'dish');

    final cart2 = FoodCart()..rememberShare(ref: 'abcdefgh23', kind: 'restaurant', restaurantId: 'k_hello1');
    expect(cart2.add(_otherDish), isTrue);
    expect(cart2.shareRef, 'abcdefgh23');
    expect(cart2.shareKind, 'restaurant');
  });
}
