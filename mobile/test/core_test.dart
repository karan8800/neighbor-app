import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/format.dart';
import 'package:neighbor/core/geo.dart';
import 'package:neighbor/core/json.dart';
import 'package:neighbor/core/models.dart';

void main() {
  test('rupees use Indian digit grouping', () {
    expect(inr(0), '₹0');
    expect(inr(999), '₹999');
    expect(inr(1000), '₹1,000');
    expect(inr(123456), '₹1,23,456');
    expect(inr(12345678), '₹1,23,45,678');
  });

  test('distances and durations read naturally', () {
    expect(fmtKm(0.32), '300 m');
    expect(fmtKm(2.46), '2.5 km');
    expect(fmtDur(65), '1:05');
    expect(etaLabel(90), '1 h 30 min');
  });

  test('fares match the website', () {
    final f = fareFor(5);
    expect(f.rapido, 63); // 20 + 8.5 * 5 = 62.5 -> 63
    expect(f.friend, 55); // 63 * 0.85 = 53.55 -> rounded to 5 -> 55
    expect(kmBetween(28.42, 77.33, 28.42, 77.33), 0);
  });

  test('json readers never throw on bad input', () {
    expect(asInt('x', 7), 7);
    expect(asInt(3.6), 4);
    expect(asInt(500, 0, 0, 100), 100);
    expect(asStr('a\u0000b  '), 'a b');
    expect(asLat(91), isNull);
    expect(okUpi('name@okaxis'), isTrue);
    expect(okUpi('bad upi'), isFalse);
  });

  test('posts are validated like on the website', () {
    expect(Post.parse({'id': 'p1', 'kind': 'nope', 'by': 'u1', 'lat': 1, 'lng': 1}), isNull);
    // a bike request needs a destination
    expect(Post.parse({'id': 'p1', 'kind': 'bike', 'by': 'u1', 'lat': 28.4, 'lng': 77.3}), isNull);
    final p = Post.parse({
      'id': 'p_abc', 'kind': 'food', 'by': 'u_1', 'lat': 28.4, 'lng': 77.3, 'title': 'Dal rice', 'price': 150,
      'status': 'accepted', 'helper': 'u_1', // the poster can't be their own helper
      'offers': {'u_2': {'price': 140, 'eta': 45, 'note': 'ok'}},
    })!;
    expect(p.status, 'open');
    expect(p.helper, isNull);
    expect(p.offers['u_2']!.price, 140);
    expect(p.plates, 1);
  });
}
