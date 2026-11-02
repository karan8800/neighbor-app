import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/store.dart';
import 'package:neighbor/features/support/support_api.dart';
import 'package:neighbor/features/support/support_screen.dart';
import 'package:neighbor/ui/theme.dart';
import 'package:neighbor/ui/widgets.dart';

Map<String, dynamic> _ticket({String status = 'open', bool call = false}) => {
      'id': 'T-100001',
      'topic': 'payment',
      'status': status,
      'post': '',
      'callRequested': call,
      'createdAt': 1761900000000,
      'updatedAt': 1761900000000,
    };

Map<String, dynamic> _thread({String status = 'open', bool call = false}) => {
      'ticket': _ticket(status: status, call: call),
      'messages': [
        {'id': 1, 'fromAgent': false, 'body': 'My payment failed', 'at': 1761900000000},
        {'id': 2, 'fromAgent': true, 'body': 'We are checking it', 'at': 1761900060000, 'name': 'Asha · NeighborDoor Care'},
      ],
    };

class _FakeClient extends SupportClient {
  _FakeClient(this.current);
  SupportThread current;
  final sent = <(String, String?)>[];
  int calls = 0;
  ApiException? sendError;

  @override
  Future<SupportThread> load() async => current;

  @override
  Future<SupportThread> send(String body, {String? topic}) async {
    if (sendError != null) throw sendError!;
    sent.add((body, topic));
    current = SupportThread.parse({
      'ticket': _ticket(),
      'messages': [
        {'id': 9, 'fromAgent': false, 'body': body, 'at': 1761900000000},
      ],
    });
    return current;
  }

  @override
  Future<SupportThread> requestCall() async {
    calls++;
    current = SupportThread.parse(_thread(call: true));
    return current;
  }
}

void main() {
  group('labels', () {
    test('customer status labels', () {
      expect(supportStatusLabel('open'), "We'll reply soon");
      expect(supportStatusLabel('waiting'), 'We replied');
      expect(supportStatusLabel('resolved'), 'Resolved');
    });

    test('subtitle with and without a ticket', () {
      expect(supportSubtitle(null), 'We usually reply within a few hours');
      expect(supportSubtitle(SupportTicket.parse(_ticket(status: 'waiting'))), 'Ticket T-100001 · We replied');
    });

    test('topics match the server list, default other', () {
      expect(supportTopics.map((t) => t.$1), ['payment', 'order', 'ride', 'account', 'safety', 'other']);
      expect(supportTopics.map((t) => t.$2), ['Payment', 'Order', 'Ride', 'Account', 'Safety', 'Something else']);
      expect(supportTopicDefault, 'other');
    });
  });

  group('parsing GET /support', () {
    test('no ticket yet', () {
      final t = SupportThread.parse({'ticket': null, 'messages': <Object?>[]});
      expect(t.ticket, isNull);
      expect(t.messages, isEmpty);
      expect(t.startsNew, isTrue);
      expect(t.resolved, isFalse);
    });

    test('a ticket with customer and agent messages', () {
      final t = SupportThread.parse(_thread(status: 'waiting'));
      expect(t.ticket!.id, 'T-100001');
      expect(t.ticket!.topic, 'payment');
      expect(t.ticket!.status, 'waiting');
      expect(t.ticket!.active, isTrue);
      expect(t.startsNew, isFalse);
      expect(t.messages, hasLength(2));
      expect(t.messages[0].fromAgent, isFalse);
      expect(t.messages[0].name, '');
      expect(t.messages[1].fromAgent, isTrue);
      expect(t.messages[1].name, 'Asha · NeighborDoor Care');
      expect(t.messages[1].at, 1761900060000);
    });

    test('a resolved ticket starts a new one on the next message', () {
      final t = SupportThread.parse(_thread(status: 'resolved'));
      expect(t.startsNew, isTrue);
      expect(t.resolved, isTrue);
      expect(t.ticket!.active, isFalse);
    });

    test('bad data is ignored safely', () {
      expect(SupportThread.parse(<String, dynamic>{}).ticket, isNull);
      expect(SupportThread.parse({'ticket': {'id': '<script>'}}).ticket, isNull);
      final t = SupportThread.parse({
        'ticket': {'id': 'T-5', 'status': 'weird', 'topic': 'nope'},
        'messages': [
          'x',
          {'id': 1, 'fromAgent': true, 'body': '  '},
          {'id': 2, 'fromAgent': true, 'body': 'Hi'},
        ],
      });
      expect(t.ticket!.status, 'open');
      expect(t.ticket!.topic, 'other');
      expect(t.messages, hasLength(1));
      expect(t.messages.single.name, 'NeighborDoor Care');
    });
  });

  group('call button', () {
    SupportThread th({String status = 'open', bool call = false}) => SupportThread.parse(_thread(status: status, call: call));

    test('only on an active ticket without a pending call, with a phone', () {
      expect(canRequestCall(th(), hasPhone: true), isTrue);
      expect(canRequestCall(th(status: 'waiting'), hasPhone: true), isTrue);
      expect(canRequestCall(th(), hasPhone: false), isFalse);
      expect(canRequestCall(th(call: true), hasPhone: true), isFalse);
      expect(canRequestCall(th(status: 'resolved'), hasPhone: true), isFalse);
      expect(canRequestCall(SupportThread.empty, hasPhone: true), isFalse);
    });

    test('call pending note', () {
      expect(callPending(th(call: true)), isTrue);
      expect(callPending(th()), isFalse);
      expect(callPending(th(status: 'resolved', call: true)), isFalse);
    });
  });

  group('screen', () {
    final store = AppStore.instance;
    late Me previousMe;
    setUp(() => previousMe = store.me);
    tearDown(() => store.me = previousMe);

    Future<void> render(WidgetTester tester, _FakeClient client, {Brightness b = Brightness.light}) async {
      await tester.binding.setSurfaceSize(const Size(360, 640));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      await tester.pumpWidget(AppScope(
        store: store,
        child: MaterialApp(navigatorKey: navigatorKey, theme: buildTheme(b), home: SupportScreen(key: UniqueKey(), client: client)),
      ));
      await tester.pumpAndSettle();
    }

    testWidgets('first message sends the chosen topic', (tester) async {
      store.me = Me(id: 'u_me', phone: '+919999999999');
      final client = _FakeClient(SupportThread.empty);
      for (final b in [Brightness.light, Brightness.dark]) {
        client.current = SupportThread.empty;
        client.sent.clear();
        await render(tester, client, b: b);
        expect(find.text('NeighborDoor Care'), findsOneWidget);
        expect(find.text('We usually reply within a few hours'), findsOneWidget);
        expect(find.text('Tell us what happened. Our team replies here, usually within a few hours.'), findsOneWidget);
        expect(find.text('Request a call'), findsNothing);
        expect(find.text('Something else'), findsOneWidget);
        await tester.tap(find.text('Payment'));
        await tester.pump();
        await tester.enterText(find.byType(TextField), '  My UPI payment failed  ');
        await tester.pump();
        await tester.tap(find.text('Send'));
        await tester.pumpAndSettle();
        expect(client.sent, [('My UPI payment failed', 'payment')]);
        expect(find.text('My UPI payment failed'), findsOneWidget);
        expect(find.text("Ticket T-100001 · We'll reply soon"), findsOneWidget);
        expect(find.text('Payment'), findsNothing); // topics only before the first message
        expect(tester.takeException(), isNull);
      }
    });

    testWidgets('an active ticket: no topic, call button, then call note', (tester) async {
      store.me = Me(id: 'u_me', phone: '+919999999999');
      final client = _FakeClient(SupportThread.parse(_thread(status: 'waiting')));
      await render(tester, client);
      expect(find.text('Ticket T-100001 · We replied'), findsOneWidget);
      expect(find.text('Asha · NeighborDoor Care'), findsOneWidget);
      expect(find.text('We are checking it'), findsOneWidget);
      expect(find.text('Something else'), findsNothing);
      await tester.tap(find.text('Request a call'));
      await tester.pumpAndSettle();
      expect(client.calls, 1);
      expect(find.text('Request a call'), findsNothing);
      expect(find.text("📞 We'll call you soon on your registered number."), findsOneWidget);

      await tester.enterText(find.byType(TextField), 'Thanks');
      await tester.pump();
      await tester.tap(find.text('Send'));
      await tester.pumpAndSettle();
      expect(client.sent, [('Thanks', null)]);
      expect(tester.takeException(), isNull);
    });

    testWidgets('no phone: no call button; resolved shows the note and topics', (tester) async {
      store.me = Me(id: 'u_me', email: 'a@b.in');
      await render(tester, _FakeClient(SupportThread.parse(_thread())));
      expect(find.text('Request a call'), findsNothing);

      await render(tester, _FakeClient(SupportThread.parse(_thread(status: 'resolved'))));
      expect(find.text('Ticket T-100001 · Resolved'), findsOneWidget);
      expect(find.text('This ticket is resolved. Write again if you still need help.'), findsOneWidget);
      expect(find.text('Something else'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    testWidgets('a paused account can still reach support', (tester) async {
      store.me = Me(id: 'u_me', phone: '+919999999999', paused: true);
      final client = _FakeClient(SupportThread.parse(_thread()));
      await render(tester, client);
      await tester.enterText(find.byType(TextField), 'Hello');
      await tester.pump();
      await tester.tap(find.text('Send'));
      await tester.pumpAndSettle();
      expect(client.sent, hasLength(1));
    });

    testWidgets('a server error keeps the text', (tester) async {
      store.me = Me(id: 'u_me', phone: '+919999999999');
      final client = _FakeClient(SupportThread.parse(_thread()))..sendError = ApiException('rate_limited', 'Too many tries. Wait a minute.', 429);
      await render(tester, client);
      await tester.enterText(find.byType(TextField), 'Hello');
      await tester.pump();
      await tester.tap(find.text('Send'));
      await tester.pumpAndSettle();
      expect(find.text('Too many tries. Wait a minute.'), findsOneWidget);
      expect(find.widgetWithText(TextField, 'Hello'), findsOneWidget);
      await tester.pump(const Duration(seconds: 10)); // let the toast go away
      await tester.pumpAndSettle();
    });
  });
}
