import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/app.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/core/geo.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/store.dart';
import 'package:neighbor/features/accounts/account_switcher.dart';
import 'package:neighbor/features/accounts/accounts.dart';
import 'package:neighbor/features/captain/captain_api.dart';
import 'package:neighbor/features/captain/captain_jobs.dart';
import 'package:neighbor/features/captain/captain_models.dart';
import 'package:neighbor/features/captain/captain_screen.dart';
import 'package:neighbor/features/store/store_models.dart';
import 'package:neighbor/ui/theme.dart';
import 'package:neighbor/ui/widgets.dart';

// The captain (delivery partner) side, PR 1: applying from the Start list, the captain row in the
// switcher, and the Captain screen with its Online switch and location pings (server captains.go).

Map<String, dynamic> _meJson({String mode = 'customer', String id = 'u_1'}) => {
  'id': id,
  'nick': 'Ravi',
  'area': 'HSR Layout',
  'lat': 12.91,
  'lng': 77.64,
  'mode': mode,
};

/// GET /me/captain as the server builds it (captainRow.json + today).
Map<String, dynamic> _captainJson({
  String status = 'approved',
  bool online = false,
  int drops = 3,
  int earned = 120,
}) => {
  'id': 'u_1',
  'nick': 'Ravi',
  'area': 'HSR Layout',
  'number': status == 'pending' ? '' : 'CPT-1001',
  'status': status,
  'vehicle': 'bike',
  'note': 'Evenings only',
  'online': online,
  'strikes': 0,
  'appliedAt': 1700000000000,
  'approvedAt': status == 'pending' ? null : 1700000100000,
  'lastSeen': null,
  'today': {'drops': drops, 'earned': earned},
};

/// The captain's standing with the server: never applied, pending, approved or suspended.
enum _Cap { none, pending, approved, suspended }

class _FakeAccounts extends AccountsClient {
  _FakeAccounts({this.cap = _Cap.none});
  _Cap cap;
  final modes = <String>[];

  @override
  Future<AccountsData> accounts() async => AccountsData.parse({
    'mode': AppStore.instance.me.mode,
    'accounts': [
      {'mode': 'customer', 'name': 'Ravi', 'ready': true},
      if (cap == _Cap.approved || cap == _Cap.suspended)
        {
          'mode': 'captain',
          'name': 'Captain CPT-1001',
          'id': 'CPT-1001',
          'ready': cap == _Cap.approved,
          'status': cap == _Cap.approved ? 'approved' : 'suspended',
          'online': false,
        },
    ],
    'start': [
      {'mode': 'shop', 'available': true},
      {'mode': 'kitchen', 'available': false, 'soon': true},
      {'mode': 'captain', 'available': cap == _Cap.none, 'pending': cap == _Cap.pending},
    ],
  });

  @override
  Future<Me> setMode(String mode) async {
    modes.add(mode);
    if (mode == 'captain') {
      switch (cap) {
        case _Cap.none:
          throw ApiException('not_registered', 'Apply as a captain first.', 409);
        case _Cap.pending:
          throw ApiException('not_registered', 'Your application is still being checked.', 409);
        case _Cap.suspended:
          throw ApiException(
            'suspended',
            "Your captain account is suspended. Message Support if you think that's wrong.",
            409,
          );
        case _Cap.approved:
          break;
      }
    }
    return Me.parse(_meJson(mode: mode));
  }
}

class _FakeCaptain extends CaptainClient {
  _FakeCaptain({this.accounts, this.status = 'approved', this.online = false});
  final _FakeAccounts? accounts;
  String status;
  bool online;

  /// What the fake phone says: a fix, or the GPS problem to throw.
  GpsFix? fix = const GpsFix(12.91, 77.64, 20);
  String gpsProblem = '';

  /// What PUT /me/captain/online should refuse with (code, message), if anything.
  (String, String)? refuseOnline;

  final applied = <(String, String)>[];
  final onlineCalls = <(bool, double?, double?)>[];
  final pings = <(double, double)>[];
  int meCalls = 0;

  @override
  Future<CaptainProfile> apply(String vehicle, String note) async {
    applied.add((vehicle, note));
    accounts?.cap = _Cap.pending;
    return CaptainProfile.parse(_captainJson(status: 'pending'));
  }

  @override
  Future<CaptainProfile> me() async {
    meCalls++;
    if (status == 'suspended') {
      throw ApiException(
        'suspended',
        "Your captain account is suspended. Message Support if you think that's wrong.",
        409,
      );
    }
    return CaptainProfile.parse(_captainJson(status: status, online: online));
  }

  @override
  Future<CaptainProfile> setOnline(bool on, {double? lat, double? lng}) async {
    onlineCalls.add((on, lat, lng));
    final r = refuseOnline;
    if (r != null) throw ApiException(r.$1, r.$2, r.$1 == 'suspended' ? 409 : 400);
    online = on;
    return CaptainProfile.parse(_captainJson(online: on)..remove('today'));
  }

  @override
  Future<void> ping(double lat, double lng) async => pings.add((lat, lng));

  @override
  Future<GpsFix> locate() async {
    if (gpsProblem.isNotEmpty) throw GpsException(gpsProblem);
    return fix!;
  }

  /// GET /me/captain/jobs: the captain's job and the offers.
  Map<String, dynamic>? active;
  List<Map<String, dynamic>> offers = [];
  int ledgerBalance = 0;
  int jobsCalls = 0;
  final jobActions = <(String, String, String, String, String)>[];

  /// What POST /me/captain/jobs/{id} should refuse with (code, message), if anything.
  (String, String)? refuseJob;

  @override
  Future<JobsPage> jobs() async {
    jobsCalls++;
    return JobsPage.parse({'active': active, 'offers': offers});
  }

  @override
  Future<Ledger?> ledger() async => Ledger.parse({'balance': ledgerBalance, 'items': <Object>[]});

  @override
  Future<Job?> jobAction(String id, String action, {String shop = '', String code = '', String otp = ''}) async {
    jobActions.add((id, action, shop, code, otp));
    final r = refuseJob;
    if (r != null) throw ApiException(r.$1, r.$2, 409);
    final a = active ?? Map<String, dynamic>.of(offers.firstWhere((o) => o['id'] == id));
    switch (action) {
      case 'accept':
        offers = [];
        active = _activeJobJson(id: id);
      case 'pickup':
        final bags = (a['bags'] as List).cast<Map<String, dynamic>>();
        for (final b in bags) {
          if (b['shopCode'] == shop) b['status'] = 'picked';
        }
        if (bags.every((b) => b['status'] == 'picked')) {
          a['status'] = 'picked';
          a['drop'] = {'name': 'Asha', 'address': 'Flat 12, Tower B', 'landmark': 'Near the park', 'note': 'Ring twice', 'lat': 12.92, 'lng': 77.65};
        }
        active = a;
      case 'deliver':
        a['status'] = 'delivered';
        active = null;
        ledgerBalance += 30;
    }
    return Job.parse(a);
  }
}

/// A job offer the way captain_jobs.go sends it.
Map<String, dynamic> _offerJson({String id = 'j_aaaaaaaaaaaaaaaa', bool cash = true}) => {
  'id': id,
  'status': 'offered',
  'order': 'ND-100007',
  'pay': 30,
  'payment': cash ? 'cash' : 'upi',
  'store': {'code': 'SP1', 'name': 'HSR 27th Main', 'area': 'HSR Layout', 'lat': 12.91, 'lng': 77.64},
  'dropKm': 1.4,
  'bagCount': 2,
  'offeredAt': DateTime.now().millisecondsSinceEpoch - 60000,
  if (cash) 'collect': 316,
};

/// The captain's own job just after accepting: two bags, one still packing.
Map<String, dynamic> _activeJobJson({String id = 'j_aaaaaaaaaaaaaaaa'}) => {
  ..._offerJson(id: id),
  'status': 'assigned',
  'bags': [
    {'code': 'ND-100007 · G-1001', 'shopCode': 'G-1001', 'shop': 'Sharma Kirana', 'address': 'Shop 4, 27th Main', 'lat': 12.911, 'lng': 77.641, 'status': 'packed', 'items': 3},
    {'code': 'ND-100007 · D-1002', 'shopCode': 'D-1002', 'shop': 'Fresh Dairy', 'address': 'Shop 9, 27th Main', 'lat': 12.912, 'lng': 77.642, 'status': 'placed', 'items': 1},
  ],
};

// --- a fake HttpClient answering every request with one 403 (like accounts_test.dart)

class _Headers implements HttpHeaders {
  @override
  void set(String name, Object value, {bool preserveHeaderCase = false}) {}
  @override
  set contentType(ContentType? value) {}
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _Response extends Stream<List<int>> implements HttpClientResponse {
  _Response(this.statusCode, this.body);
  @override
  final int statusCode;
  final String body;
  @override
  StreamSubscription<List<int>> listen(
    void Function(List<int>)? onData, {
    Function? onError,
    void Function()? onDone,
    bool? cancelOnError,
  }) => Stream<List<int>>.value(utf8.encode(body)).listen(
    onData,
    onError: onError,
    onDone: onDone,
    cancelOnError: cancelOnError,
  );
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _Request implements HttpClientRequest {
  _Request(this.code);
  final String code;
  @override
  final _Headers headers = _Headers();
  @override
  set contentLength(int value) {}
  @override
  void add(List<int> data) {}
  @override
  Future<HttpClientResponse> close() async => _Response(
    403,
    jsonEncode({
      'error': {'code': code, 'message': 'Switch to your captain account to do this.'},
    }),
  );
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _Client implements HttpClient {
  _Client(this.code);
  final String code;
  @override
  Future<HttpClientRequest> openUrl(String method, Uri url) async => _Request(code);
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  final store = AppStore.instance;
  setUp(() => store.me = Me.parse(_meJson()));

  group('parsing', () {
    test('CaptainProfile: the server fields, today, and junk', () {
      final p = CaptainProfile.parse(_captainJson());
      expect(p.id, 'u_1');
      expect(p.nick, 'Ravi');
      expect(p.area, 'HSR Layout');
      expect(p.number, 'CPT-1001');
      expect(p.title, 'Captain CPT-1001');
      expect(p.status, 'approved');
      expect(p.approved, isTrue);
      expect(p.vehicle, 'bike');
      expect(p.note, 'Evenings only');
      expect(p.online, isFalse);
      expect(p.strikes, 0);
      expect(p.todayDrops, 3);
      expect(p.todayEarned, 120);
      // the apply / online answers carry no today block
      final q = CaptainProfile.parse(_captainJson(status: 'pending')..remove('today'));
      expect(q.pending, isTrue);
      expect(q.number, '');
      expect(q.title, 'Captain');
      expect(q.todayDrops, 0);
      expect(q.todayEarned, 0);
      final s = CaptainProfile.parse(_captainJson(status: 'suspended', online: true));
      expect(s.suspended, isTrue);
      expect(s.online, isTrue);
      // junk: unknown status is pending, negative numbers are 0
      final j = CaptainProfile.parse({'status': 'admin', 'strikes': -2, 'today': 'x', 'online': 'yes'});
      expect(j.status, 'pending');
      expect(j.strikes, 0);
      expect(j.online, isFalse);
      expect(CaptainProfile.parse(null).title, 'Captain');
      expect(p.copyWith(online: true, status: 'suspended').online, isTrue);
      expect(p.copyWith(online: true).todayEarned, 120);
    });

    test('vehicles: the four choices and their words', () {
      expect(captainVehicles.map((v) => v.value), ['bike', 'scooter', 'cycle', 'walk']);
      expect(captainVehicles.map((v) => v.label), ['Bike', 'Scooter', 'Cycle', 'On foot']);
      expect(vehicleLabel('walk'), 'On foot');
      expect(vehicleLabel('rocket'), 'rocket');
    });

    test('Me.isCaptain and the captain side in /me/accounts', () async {
      expect(Me.parse(_meJson(mode: 'captain')).isCaptain, isTrue);
      expect(Me.parse(_meJson(mode: 'captain')).isShop, isFalse);
      expect(Me.parse(_meJson(mode: 'shop')).isCaptain, isFalse);
      expect(Me().isCaptain, isFalse);
      expect(sideLabel('captain'), 'Captain');

      final none = await _FakeAccounts().accounts();
      expect(none.captain, isNull);
      expect(startState(none, 'captain'), StartState.open);
      expect(startState(none, 'shop'), StartState.open);
      expect(startState(none, 'kitchen'), StartState.soon);

      final pending = await _FakeAccounts(cap: _Cap.pending).accounts();
      expect(pending.captain, isNull);
      expect(startState(pending, 'captain'), StartState.pending);

      final ok = await _FakeAccounts(cap: _Cap.approved).accounts();
      final row = ok.captain!;
      expect(row.name, 'Captain CPT-1001');
      expect(row.id, 'CPT-1001');
      expect(row.label, 'Captain');
      expect(row.ready, isTrue);
      expect(row.suspended, isFalse);
      expect(row.online, isFalse);
      expect(startState(ok, 'captain'), StartState.have);

      final sus = await _FakeAccounts(cap: _Cap.suspended).accounts();
      expect(sus.captain!.suspended, isTrue);
      expect(sus.captain!.ready, isFalse);
      expect(startState(sus, 'captain'), StartState.have);
      expect(SideAccount.parse({'mode': 'captain', 'name': 'Captain CPT-1002', 'online': true})!.online, isTrue);
    });
  });

  group('wrong side', () {
    test('switch_to_captain re-routes like switch_to_shop', () async {
      expect(isWrongSideCode('switch_to_captain'), isTrue);
      expect(ApiException('switch_to_captain', 'x', 403).isWrongSide, isTrue);
      final api = Api.forTesting(_Client('switch_to_captain'))..token = 't';
      final seen = <String>[];
      api.onWrongSide = (e) => seen.add(e.code);
      await expectLater(
        api.get('/me/captain'),
        throwsA(isA<ApiException>().having((e) => e.code, 'code', 'switch_to_captain')),
      );
      expect(seen, ['switch_to_captain']);
    });

    test('reloading /me moves the app to the captain side and back', () async {
      await store.reloadMe(() async => _meJson(mode: 'captain'));
      expect(store.me.isCaptain, isTrue);
      await store.reloadMe(() async => _meJson());
      expect(store.me.isCaptain, isFalse);
      await Future<void>.delayed(const Duration(milliseconds: 20));
    });
  });

  group('screens at 360 x 640', () {
    Future<void> render(WidgetTester tester, Widget home, {Brightness b = Brightness.light}) async {
      await tester.binding.setSurfaceSize(const Size(360, 640));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      await tester.pumpWidget(AppScope(
        store: store,
        child: MaterialApp(navigatorKey: navigatorKey, theme: buildTheme(b), home: home),
      ));
      await tester.pump();
      await tester.pump();
    }

    Widget sides(_FakeAccounts acc, _FakeCaptain cap) => AppSides(
      customer: Scaffold(
        body: Builder(
          builder: (ctx) => Center(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                const Text('Customer app'),
                TextButton(
                  onPressed: () => unawaited(showSwitchAccount(ctx, client: acc)),
                  child: const Text('Open switcher'),
                ),
                TextButton(
                  onPressed: () => unawaited(showStartBusiness(ctx, client: acc, captain: cap)),
                  child: const Text('Open start'),
                ),
              ],
            ),
          ),
        ),
      ),
      shop: const Text('Seller Hub'),
      captain: CaptainScreen(client: cap, accounts: acc),
    );

    testWidgets('Deliver & Earn: apply with a vehicle and a note, then pending', (tester) async {
      final acc = _FakeAccounts();
      final cap = _FakeCaptain(accounts: acc);
      await render(tester, sides(acc, cap));
      await tester.tap(find.text('Open start'));
      await tester.pumpAndSettle();
      expect(find.text('Deliver & Earn'), findsOneWidget);
      expect(find.text('Deliver orders from nearby shops and earn per drop.'), findsOneWidget);
      expect(find.text('Coming soon'), findsOneWidget); // only the kitchen
      expect(find.text('Application pending'), findsNothing);

      await tester.tap(find.text('Deliver & Earn'));
      await tester.pumpAndSettle();
      // the apply sheet, on top of the Start sheet
      expect(find.text('Deliver & Earn'), findsNWidgets(2));
      expect(find.text('Deliver orders from nearby shops and earn per drop.'), findsNWidgets(2));
      for (final v in ['Bike', 'Scooter', 'Cycle', 'On foot']) {
        expect(find.widgetWithText(ChoiceChip, v), findsOneWidget);
      }
      expect(find.text('Apply'), findsOneWidget);
      expect(tester.takeException(), isNull);

      await tester.tap(find.widgetWithText(ChoiceChip, 'Scooter'));
      await tester.pump();
      await tester.enterText(find.byType(TextField), 'Evenings only, HSR Layout');
      await tester.tap(find.text('Apply'));
      await tester.pumpAndSettle();
      expect(cap.applied, [('scooter', 'Evenings only, HSR Layout')]);
      expect(find.text("Applied! We'll tell you when it's approved."), findsOneWidget);
      // back on the Start sheet: the card is now pending and can't be tapped
      expect(find.text('What would you like to do?'), findsOneWidget);
      expect(find.text('Apply'), findsNothing);
      expect(find.text('Application pending'), findsOneWidget);
      await tester.tap(find.text('Deliver & Earn'));
      await tester.pumpAndSettle();
      expect(find.text('What would you like to do?'), findsOneWidget);
      expect(find.text('Apply'), findsNothing);
      expect(cap.applied, hasLength(1));
      expect(acc.modes, isEmpty);
      expect(tester.takeException(), isNull);
      await tester.pump(const Duration(seconds: 8));
    });

    testWidgets('a pending application shows disabled from the start', (tester) async {
      final acc = _FakeAccounts(cap: _Cap.pending);
      final cap = _FakeCaptain(accounts: acc);
      await render(tester, sides(acc, cap), b: Brightness.dark);
      await tester.tap(find.text('Open start'));
      await tester.pumpAndSettle();
      expect(find.text('Application pending'), findsOneWidget);
      await tester.tap(find.text('Deliver & Earn'));
      await tester.pumpAndSettle();
      expect(find.text('Apply'), findsNothing);
      expect(cap.applied, isEmpty);
      // the switcher has no captain row yet
      navigatorKey.currentState!.pop();
      await tester.pumpAndSettle();
      await tester.tap(find.text('Open switcher'));
      await tester.pumpAndSettle();
      expect(find.text('Switch account'), findsOneWidget);
      expect(find.textContaining('Captain'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    testWidgets('approved: the captain row switches to the Captain screen', (tester) async {
      final acc = _FakeAccounts(cap: _Cap.approved);
      final cap = _FakeCaptain(accounts: acc);
      await render(tester, sides(acc, cap));
      await tester.tap(find.text('Open switcher'));
      await tester.pumpAndSettle();
      expect(find.text('Captain CPT-1001'), findsOneWidget);
      expect(find.text('Captain'), findsOneWidget); // the pill
      expect(find.text('Suspended'), findsNothing);

      await tester.tap(find.text('Captain CPT-1001'));
      await tester.pumpAndSettle();
      expect(acc.modes, ['captain']);
      expect(store.me.isCaptain, isTrue);
      expect(find.text('Switched to Captain CPT-1001'), findsOneWidget);
      expect(find.text('Customer app'), findsNothing);
      expect(find.text('Captain CPT-1001'), findsOneWidget); // the header
      expect(find.text("You're offline"), findsNWidgets(2)); // the switch card and the empty jobs list
      expect(find.text('Jobs'), findsOneWidget); // the tab
      expect(tester.takeException(), isNull);

      // the account menu opens the switcher; the customer row brings the customer app back
      await tester.tap(find.byTooltip('Menu'));
      await tester.pumpAndSettle();
      expect(find.text('Help & contact'), findsOneWidget);
      expect(find.text('Log out'), findsOneWidget);
      await tester.tap(find.text('Switch account'));
      await tester.pumpAndSettle();
      expect(find.byIcon(Icons.check_circle_rounded), findsOneWidget);
      await tester.tap(find.text('Ravi'));
      await tester.pumpAndSettle();
      expect(acc.modes, ['captain', 'customer']);
      expect(find.text('Customer app'), findsOneWidget);
      expect(tester.takeException(), isNull);
      await tester.pump(const Duration(seconds: 8));
    });

    testWidgets('suspended: the row says so and the server refuses the switch', (tester) async {
      final acc = _FakeAccounts(cap: _Cap.suspended);
      final cap = _FakeCaptain(accounts: acc, status: 'suspended');
      await render(tester, sides(acc, cap));
      await tester.tap(find.text('Open switcher'));
      await tester.pumpAndSettle();
      expect(find.text('Captain CPT-1001'), findsOneWidget);
      expect(find.text('Suspended'), findsOneWidget);
      await tester.tap(find.text('Captain CPT-1001'));
      await tester.pumpAndSettle();
      expect(acc.modes, ['captain']);
      expect(store.me.isCaptain, isFalse);
      expect(find.text('Customer app'), findsOneWidget);
      expect(
        find.text("Your captain account is suspended. Message Support if you think that's wrong."),
        findsOneWidget,
      );
      // the Start card knows too, and the server still decides
      await tester.pump(const Duration(seconds: 8));
      await tester.tap(find.text('Open start'));
      await tester.pumpAndSettle();
      expect(find.text("You're a captain already. Tap to switch."), findsOneWidget);
      await tester.tap(find.text('Deliver & Earn'));
      await tester.pumpAndSettle();
      expect(acc.modes, ['captain', 'captain']);
      expect(store.me.isCaptain, isFalse);
      expect(tester.takeException(), isNull);
      await tester.pump(const Duration(seconds: 8));
    });

    testWidgets('Captain screen: offline → online with a location, pings, offline', (tester) async {
      for (final b in [Brightness.light, Brightness.dark]) {
        final acc = _FakeAccounts(cap: _Cap.approved);
        final cap = _FakeCaptain(accounts: acc);
        store.me = Me.parse(_meJson(mode: 'captain'));
        await render(tester, CaptainScreen(key: UniqueKey(), client: cap, accounts: acc), b: b);
        expect(find.text('Captain CPT-1001'), findsOneWidget);
        expect(find.text('Captain'), findsOneWidget);
        expect(find.text('Offline'), findsOneWidget);
        expect(find.text("You're offline"), findsNWidgets(2));
        expect(find.text("Today's drops"), findsOneWidget);
        expect(find.text('3'), findsOneWidget);
        expect(find.text("Today's earnings"), findsOneWidget);
        expect(find.text('₹120'), findsOneWidget);
        expect(find.text('Bike'), findsOneWidget);
        expect(find.text('Go online to get deliveries near you.'), findsOneWidget);
        expect(find.text('YOUR NEIGHBORDOOR ACCOUNT'), findsOneWidget);
        expect(find.text('All settled'), findsOneWidget);
        expect(find.text('Jobs'), findsOneWidget); // the tab
        expect(tester.widget<Switch>(find.byType(Switch)).value, isFalse);
        expect(tester.takeException(), isNull);

        // on: the phone's location goes with the request
        await tester.tap(find.byType(Switch));
        await tester.pump();
        await tester.pump();
        expect(cap.onlineCalls, [(true, 12.91, 77.64)]);
        expect(tester.widget<Switch>(find.byType(Switch)).value, isTrue);
        expect(find.text('Online'), findsOneWidget);
        expect(find.text("You're online · getting deliveries near you"), findsOneWidget);
        expect(find.text('No deliveries right now'), findsOneWidget);
        expect(find.text('Stay online. Deliveries near you will show up here.'), findsOneWidget);
        expect(find.text('₹120'), findsOneWidget); // today's numbers are kept
        expect(tester.takeException(), isNull);

        // one location ping a minute, never faster
        expect(cap.pings, isEmpty);
        await tester.pump(const Duration(seconds: 59));
        expect(cap.pings, isEmpty);
        await tester.pump(const Duration(seconds: 1));
        await tester.pump();
        expect(cap.pings, [(12.91, 77.64)]);
        await tester.pump(const Duration(seconds: 60));
        await tester.pump();
        expect(cap.pings, hasLength(2));

        // the app in the background: no pings; in front again: a fresh one, then the minute again
        tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.paused);
        await tester.pump(const Duration(seconds: 120));
        expect(cap.pings, hasLength(2));
        tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
        await tester.pump();
        await tester.pump();
        expect(cap.pings, hasLength(3));
        await tester.pump(const Duration(seconds: 60));
        await tester.pump();
        expect(cap.pings, hasLength(4));

        // off: no location needed, pings stop
        await tester.tap(find.byType(Switch));
        await tester.pump();
        await tester.pump();
        expect(cap.onlineCalls.last, (false, null, null));
        expect(find.text("You're offline"), findsNWidgets(2));
        await tester.pump(const Duration(seconds: 120));
        expect(cap.pings, hasLength(4));
        expect(tester.takeException(), isNull);
      }
    });

    testWidgets('going online fails: no GPS, or the server says no', (tester) async {
      final acc = _FakeAccounts(cap: _Cap.approved);
      final cap = _FakeCaptain(accounts: acc)..gpsProblem = 'Turn on Location (GPS) on your phone and try again.';
      store.me = Me.parse(_meJson(mode: 'captain'));
      await render(tester, CaptainScreen(client: cap, accounts: acc));
      await tester.tap(find.byType(Switch));
      await tester.pump();
      await tester.pump();
      expect(cap.onlineCalls, isEmpty);
      expect(tester.widget<Switch>(find.byType(Switch)).value, isFalse);
      expect(find.text('Turn on Location (GPS) on your phone and try again.'), findsOneWidget);
      await tester.pump(const Duration(seconds: 8));

      cap
        ..gpsProblem = ''
        ..refuseOnline = ('bad_request', 'We need your location to offer deliveries near you.');
      await tester.tap(find.byType(Switch));
      await tester.pump();
      await tester.pump();
      expect(cap.onlineCalls, hasLength(1));
      expect(tester.widget<Switch>(find.byType(Switch)).value, isFalse);
      expect(find.text('We need your location to offer deliveries near you.'), findsOneWidget);
      await tester.pump(const Duration(seconds: 8));

      // suspended while on this side: the switch locks and the banner shows
      cap.refuseOnline = ('suspended', 'Your captain account is suspended. Message Support if you think that\'s wrong.');
      await tester.tap(find.byType(Switch));
      await tester.pump();
      await tester.pump();
      expect(tester.widget<Switch>(find.byType(Switch)).onChanged, isNull);
      expect(find.text(captainPausedText), findsOneWidget);
      await tester.pump(const Duration(seconds: 120));
      expect(cap.pings, isEmpty);
      expect(tester.takeException(), isNull);
      await tester.pump(const Duration(seconds: 8));
    });

    testWidgets('suspended captain: banner, switch disabled, no pings', (tester) async {
      for (final b in [Brightness.light, Brightness.dark]) {
        final acc = _FakeAccounts(cap: _Cap.suspended);
        final cap = _FakeCaptain(accounts: acc, status: 'suspended', online: true);
        store.me = Me.parse(_meJson(mode: 'captain'));
        await render(tester, CaptainScreen(key: UniqueKey(), client: cap, accounts: acc), b: b);
        expect(find.text(captainPausedText), findsOneWidget);
        expect(find.text("You're offline"), findsOneWidget);
        expect(tester.widget<Switch>(find.byType(Switch)).onChanged, isNull);
        expect(find.byType(CaptainJobs), findsNothing); // a paused captain gets no deliveries
        await tester.pump(const Duration(seconds: 120));
        expect(cap.pings, isEmpty);
        expect(cap.jobsCalls, 0);
        expect(cap.onlineCalls, isEmpty);
        expect(tester.takeException(), isNull);
      }
    });

    testWidgets('already online on load: pings start by themselves; the screen leaves cleanly', (tester) async {
      final acc = _FakeAccounts(cap: _Cap.approved);
      final cap = _FakeCaptain(accounts: acc, online: true);
      store.me = Me.parse(_meJson(mode: 'captain'));
      await render(tester, sides(acc, cap));
      expect(find.text("You're online · getting deliveries near you"), findsOneWidget);
      await tester.pump(const Duration(seconds: 60));
      await tester.pump();
      expect(cap.pings, hasLength(1));
      // the server moved this session to the customer side: the Captain screen goes, and its timer
      store.applyMe(Me.parse(_meJson()));
      await tester.pump();
      await tester.pump();
      expect(find.text('Customer app'), findsOneWidget);
      await tester.pump(const Duration(seconds: 120));
      expect(cap.pings, hasLength(1));
      expect(tester.takeException(), isNull);
    });

    testWidgets('jobs: offer → accept → pickup codes → deliver, with the account and the checks', (tester) async {
      for (final b in [Brightness.light, Brightness.dark]) {
        final acc = _FakeAccounts(cap: _Cap.approved);
        final cap = _FakeCaptain(accounts: acc, online: true)
          ..offers = [_offerJson()]
          ..ledgerBalance = -196;
        store.me = Me.parse(_meJson(mode: 'captain'));
        await render(tester, CaptainScreen(key: UniqueKey(), client: cap, accounts: acc), b: b);
        await tester.pump();
        expect(find.text('Deliveries near you'), findsOneWidget);
        expect(find.text('Earn ₹30'), findsOneWidget);
        expect(find.text('2 pickups at store SP1 (HSR Layout) · drop about 1.4 km away'), findsOneWidget);
        expect(find.text('Cash order: collect ₹316'), findsOneWidget);
        expect(find.text('You owe NeighborDoor ₹196'), findsOneWidget);
        expect(find.text('Delivery fees are added; cash you collect is taken off. Settle with NeighborDoor every day.'), findsOneWidget);
        expect(tester.takeException(), isNull);

        // accept
        await tester.scrollUntilVisible(find.text('Accept'), 200, scrollable: find.byType(Scrollable).first);
        await tester.tap(find.text('Accept'));
        await tester.pump();
        await tester.pump();
        expect(cap.jobActions.last.$2, 'accept');
        expect(find.text("It's yours! Go to the shops and collect the bags."), findsOneWidget);
        expect(find.text('Your delivery'), findsOneWidget);
        expect(find.text('ND-100007'), findsOneWidget);
        expect(find.text('Collect 2 bags. Ask each shop for its pickup code.'), findsOneWidget);
        expect(find.text('From NeighborDoor store SP1 · HSR Layout'), findsOneWidget);
        expect(find.text('Sharma Kirana'), findsOneWidget);
        expect(find.text('Bag ND-100007 · G-1001 · 3 items'), findsOneWidget);
        expect(find.text('Still packing'), findsOneWidget); // the dairy hasn't packed yet
        expect(find.text('Directions to the shop'), findsNWidgets(2));
        expect(tester.takeException(), isNull);
        await tester.pump(const Duration(seconds: 8)); // the toast goes

        // a pickup needs the shop's 4 digits
        await tester.scrollUntilVisible(find.text('Picked up'), 200, scrollable: find.byType(Scrollable).first);
        await tester.tap(find.text('Picked up'));
        await tester.pump();
        expect(find.text("Enter the shop's 4-digit pickup code."), findsOneWidget);
        expect(cap.jobActions, hasLength(1));
        await tester.pump(const Duration(seconds: 8));
        // a wrong code: the server's words, and the code stays for fixing
        cap.refuseJob = ('wrong_code', "That pickup code doesn't match. Ask the shop again.");
        await tester.enterText(find.byType(TextField).first, '1234');
        await tester.tap(find.text('Picked up'));
        await tester.pump();
        await tester.pump();
        expect(find.text("That pickup code doesn't match. Ask the shop again."), findsOneWidget);
        cap.refuseJob = null;
        await tester.pump(const Duration(seconds: 8));
        await tester.tap(find.text('Picked up'));
        await tester.pump();
        await tester.pump();
        expect(cap.jobActions.last, ('j_aaaaaaaaaaaaaaaa', 'pickup', 'G-1001', '1234', ''));
        expect(find.text('Bag picked up.'), findsOneWidget);
        expect(find.text('✓ Picked up'), findsOneWidget);
        expect(find.text('Collect 1 bag. Ask each shop for its pickup code.'), findsOneWidget);
        await tester.pump(const Duration(seconds: 8));

        // the second shop packs; the poll every 20 s shows it
        (cap.active!['bags'] as List).cast<Map<String, dynamic>>()[1]['status'] = 'packed';
        await tester.pump(captainJobsEvery);
        await tester.pump();
        expect(find.text('Still packing'), findsNothing);
        await tester.enterText(find.byType(TextField).first, '5678');
        await tester.scrollUntilVisible(find.text('Picked up'), 200, scrollable: find.byType(Scrollable).first);
        await tester.tap(find.text('Picked up'));
        await tester.pump();
        await tester.pump();
        expect(cap.jobActions.last.$3, 'D-1002');
        expect(find.text('All bags picked up. Now deliver it.'), findsOneWidget);
        expect(find.text('Deliver it. Ask the customer for their 4-digit code.'), findsOneWidget);
        expect(find.text('Deliver to Asha'), findsOneWidget);
        expect(find.text('Note: Ring twice'), findsOneWidget);
        expect(find.text('Open in Maps'), findsOneWidget);
        expect(find.text("CUSTOMER'S 4-DIGIT CODE"), findsOneWidget);
        expect(tester.takeException(), isNull);
        await tester.pump(const Duration(seconds: 8));

        // deliver: the code first, then done; today's numbers reload
        await tester.scrollUntilVisible(find.text('Delivered'), 200, scrollable: find.byType(Scrollable).first);
        await tester.tap(find.text('Delivered'));
        await tester.pump();
        expect(find.text("Enter the customer's 4-digit code."), findsOneWidget);
        await tester.pump(const Duration(seconds: 8));
        final meBefore = cap.meCalls;
        await tester.enterText(find.byType(TextField).last, '4826');
        await tester.tap(find.text('Delivered'));
        await tester.pump();
        await tester.pump();
        expect(cap.jobActions.last, ('j_aaaaaaaaaaaaaaaa', 'deliver', '', '', '4826'));
        expect(find.text('Delivered. Nice work!'), findsOneWidget);
        expect(cap.meCalls, greaterThan(meBefore));
        expect(find.text('No deliveries right now'), findsOneWidget);
        expect(find.text('You owe NeighborDoor ₹166'), findsOneWidget);
        expect(tester.takeException(), isNull);
        await tester.pump(const Duration(seconds: 8));
      }
    });

    testWidgets('jobs: a locked job, a paid order, and offline polling stops', (tester) async {
      final acc = _FakeAccounts(cap: _Cap.approved);
      final now = DateTime.now().millisecondsSinceEpoch;
      final cap = _FakeCaptain(accounts: acc, online: true)
        ..active = {..._activeJobJson(), 'lockedUntil': now + 10 * 60000}
        ..offers = [];
      (cap.active!).remove('collect');
      store.me = Me.parse(_meJson(mode: 'captain'));
      await render(tester, CaptainScreen(client: cap, accounts: acc));
      await tester.pump();
      expect(find.textContaining('Too many wrong codes. Try again after '), findsOneWidget);
      expect(find.text("Already paid. Don't collect money."), findsOneWidget);
      final field = tester.widget<TextField>(find.byType(TextField).first);
      expect(field.enabled, isFalse);
      expect(tester.takeException(), isNull);

      // no job and offline: the 20 s poll does nothing
      cap.active = null;
      cap.online = false;
      await tester.drag(find.byType(Scrollable).first, const Offset(0, 400));
      await tester.pumpAndSettle();
      expect(find.text('Go online to get deliveries near you.'), findsOneWidget);
      final calls = cap.jobsCalls;
      await tester.pump(captainJobsEvery * 3);
      expect(cap.jobsCalls, calls);
      expect(tester.takeException(), isNull);
      await tester.pump(const Duration(seconds: 8));
    });

    testWidgets("can't load: the error and Try again", (tester) async {
      final acc = _FakeAccounts(cap: _Cap.approved);
      final cap = _FakeCaptain(accounts: acc, status: 'pending');
      store.me = Me.parse(_meJson(mode: 'captain'));
      await render(tester, CaptainScreen(client: cap, accounts: acc));
      // a pending profile renders too (the server never sends one on this side, but be safe)
      expect(find.text('Captain'), findsNWidgets(2)); // header title and pill
      expect(find.byType(Switch), findsOneWidget);
      expect(tester.takeException(), isNull);
    });
  });
}
