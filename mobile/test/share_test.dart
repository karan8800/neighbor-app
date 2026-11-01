import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/features/share/share_sheet.dart';

Post _post(String kind, {String by = 'u_owner', String status = 'open', Map<String, Object?> extra = const {}}) {
  final p = Post.parse({
    'id': 'p_$kind',
    'kind': kind,
    'by': by,
    'lat': 28.4,
    'lng': 77.3,
    'title': 'Something',
    'status': status,
    if (status == 'accepted') 'helper': 'u_helper',
    if (kind == 'bike') ...{'toLat': 28.5, 'toLng': 77.4, 'toName': 'Metro'},
    if (kind == 'dish') 'items': [<String, Object?>{'name': 'Rajma chawal', 'price': 80, 'left': 3}],
    ...extra,
  });
  expect(p, isNotNull, reason: 'test post for $kind must parse');
  return p!;
}

void main() {
  group('shareLink', () {
    const base = 'https://neighbor-app.onrender.com';

    test('makes a relative link absolute', () {
      expect(shareLink(base, '/s/p_abc'), 'https://neighbor-app.onrender.com/s/p_abc');
    });

    test('keeps the owner key in the query', () {
      expect(shareLink(base, '/s/t_abc?k=0123456789abcdef0123'), 'https://neighbor-app.onrender.com/s/t_abc?k=0123456789abcdef0123');
    });

    test('works with a base that has a trailing slash or a port', () {
      expect(shareLink('https://neighbor-app.onrender.com/', '/s/x'), 'https://neighbor-app.onrender.com/s/x');
      expect(shareLink('http://127.0.0.1:8089', '/s/x?k=1'), 'http://127.0.0.1:8089/s/x?k=1');
    });

    test('rejects empty or non-web links', () {
      expect(shareLink(base, ''), isNull);
      expect(shareLink(base, '   '), isNull);
      expect(shareLink(base, 'javascript:alert(1)'), isNull);
    });
  });

  group('whatsAppShareUri', () {
    test('puts the text and link on two lines, fully encoded', () {
      final u = whatsAppShareUri('Rajma chawal · ₹80 on NeighborDoor', 'https://neighbor-app.onrender.com/s/p_1?k=ab&x=1');
      expect(u.scheme, 'https');
      expect(u.host, 'wa.me');
      expect(u.path, '/');
      final raw = u.toString();
      expect(raw.startsWith('https://wa.me/?text='), isTrue);
      expect(raw.contains(' '), isFalse);
      expect(raw.contains('%0A'), isTrue); // the new line
      expect(raw.contains('%26x%3D1'), isTrue); // & and = inside the link are encoded
      expect(u.queryParameters['text'], 'Rajma chawal · ₹80 on NeighborDoor\nhttps://neighbor-app.onrender.com/s/p_1?k=ab&x=1');
    });

    test('sends only the link when there is no text', () {
      final u = whatsAppShareUri('  ', 'https://neighbor-app.onrender.com/s/p_1');
      expect(u.queryParameters['text'], 'https://neighbor-app.onrender.com/s/p_1');
    });
  });

  group('canSharePost', () {
    test('market items and home food: anyone, while live', () {
      for (final kind in ['sell', 'dish']) {
        expect(canSharePost(_post(kind), 'u_other'), isTrue, reason: kind);
        expect(canSharePost(_post(kind), 'u_owner'), isTrue, reason: kind);
        expect(canSharePost(_post(kind), null), isTrue, reason: kind);
        expect(canSharePost(_post(kind, status: 'closed'), 'u_other'), isFalse, reason: kind);
        expect(canSharePost(_post(kind), 'u_other', expired: true), isFalse, reason: kind);
      }
    });

    test('requests: only the owner, only while open', () {
      for (final kind in ['food', 'rent', 'bike']) {
        expect(canSharePost(_post(kind), 'u_owner'), isTrue, reason: kind);
        expect(canSharePost(_post(kind), 'u_other'), isFalse, reason: kind);
        expect(canSharePost(_post(kind), null), isFalse, reason: kind);
        expect(canSharePost(_post(kind, status: 'accepted'), 'u_owner'), isFalse, reason: kind);
        expect(canSharePost(_post(kind, status: 'done'), 'u_owner'), isFalse, reason: kind);
        expect(canSharePost(_post(kind), 'u_owner', expired: true), isFalse, reason: kind);
      }
    });

    test('never a food order from a dish listing', () {
      final order = _post('food', extra: {
        'fromDish': 'p_dish',
        'items': [<String, Object?>{'name': 'Rajma chawal', 'price': 80, 'qty': 1}],
      });
      expect(order.isOrder, isTrue);
      expect(canSharePost(order, 'u_owner'), isFalse);
    });

    test('never a segmented ride leg', () {
      final leg = _post('bike', extra: {
        'seg': <String, Object?>{'plan': 'pl1', 'i': 0, 'n': 2, 'trip': 't_1', 'driver': 'u_driver'},
      });
      expect(leg.seg, isNotNull);
      expect(canSharePost(leg, 'u_owner'), isFalse);
    });

    test('never a hidden post', () {
      expect(canSharePost(_post('sell', extra: {'hidden': true}), 'u_owner'), isFalse);
    });
  });

  test('canShareTrip: only before the trip leaves', () {
    expect(canShareTrip(2000, 1000), isTrue);
    expect(canShareTrip(1000, 1000), isFalse);
    expect(canShareTrip(500, 1000), isFalse);
  });
}
