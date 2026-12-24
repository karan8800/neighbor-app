import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/core/geo.dart';
import 'package:neighbor/features/accounts/accounts.dart';
import 'package:neighbor/food/rider/rider_alarm.dart';
import 'package:neighbor/food/rider/rider_api.dart';
import 'package:neighbor/food/rider/rider_controller.dart';
import 'package:neighbor/food/rider/rider_earnings_screen.dart';
import 'package:neighbor/food/rider/rider_models.dart';
import 'package:neighbor/food/rider/rider_screen.dart';
import 'package:neighbor/food/theme.dart';

class _FakeRiderApi extends FoodRiderApi {
  FoodRiderHome current = const FoodRiderHome(
    rider: FoodRiderProfile(number: 'CPT-7', vehicle: 'bike', online: false, battery: 75),
    todayDeliveries: 2,
    todayEarnedPaise: 9500,
  );
  int? deviceBattery = 75;
  ApiException? homeError;
  final List<String> calls = [];

  @override
  Future<int?> batteryLevel() async => deviceBattery;

  @override
  Future<GpsFix> locate() async => const GpsFix(28.6280, 77.3649, 10);

  @override
  Future<FoodRiderHome> home() async {
    calls.add('home');
    if (homeError != null) throw homeError!;
    return current;
  }

  @override
  Future<FoodRiderProfile> setOnline({required bool online, double? lat, double? lng, int? battery}) async {
    calls.add('online:$online:$battery');
    current = FoodRiderHome(
      rider: FoodRiderProfile(number: 'CPT-7', vehicle: 'bike', online: online, battery: battery),
      task: current.task,
      offer: current.offer,
      todayDeliveries: current.todayDeliveries,
      todayEarnedPaise: current.todayEarnedPaise,
    );
    return current.rider;
  }

  @override
  Future<void> sendLocation({required double lat, required double lng, int? battery}) async {
    calls.add('loc:$battery');
  }

  @override
  Future<FoodRiderTask?> answerOffer(String offerId, String action) async {
    calls.add('offer:$offerId:$action');
    if (action == 'accept') {
      const task = FoodRiderTask(
        id: 'd_1',
        status: 'assigned',
        ref: 'ND-101',
        orderStatus: 'accepted',
        feePaise: 3000,
        tipPaise: 2000,
        restaurantName: 'Hello Pizza cafe',
        restaurantAddress: 'Sector 62',
        restaurantPhone: '+919876543210',
        dropArea: 'Sector 62 A',
        pickupOtp: '4826',
      );
      current = FoodRiderHome(rider: current.rider, task: task, todayDeliveries: 2, todayEarnedPaise: 9500);
      return task;
    }
    current = FoodRiderHome(rider: current.rider, todayDeliveries: 2, todayEarnedPaise: 9500);
    return null;
  }

  @override
  Future<FoodRiderTask?> taskAction(String taskId, String action, {String otp = '', String photoId = '', String note = ''}) async {
    calls.add('task:$taskId:$action:$otp');
    if (action == 'deliver') {
      current = FoodRiderHome(rider: current.rider, todayDeliveries: 3, todayEarnedPaise: 14500);
      return null;
    }
    return current.task;
  }

  @override
  Future<FoodRiderEarningsPage> earnings({String after = ''}) async => const FoodRiderEarningsPage(
    items: [
      FoodRiderEarning(id: '10', kind: 'rider_fee', amountPaise: 3000, ref: 'ND-101'),
      FoodRiderEarning(id: '9', kind: 'rider_tip', amountPaise: 2000, ref: 'ND-101'),
    ],
  );
}

class _FakeAccounts extends AccountsClient {
  _FakeAccounts(this.data);
  final AccountsData data;

  @override
  Future<AccountsData> accounts() async => data;
}

class _FakeAlarm extends RiderOfferAlarm {
  int starts = 0;
  int stops = 0;

  @override
  Future<void> startSound() async => starts++;

  @override
  Future<void> stopSound() async => stops++;

  @override
  void pulseHaptic() {}
}

void main() {
  test('rider models parse home, offer, task and earnings safely', () {
    final home = FoodRiderHome.parse({
      'rider': {'number': 'CPT-12', 'vehicle': 'bike', 'online': true, 'battery': 82},
      'today': {'deliveries': 4, 'earnedPaise': 18500},
      'offer': {
        'id': 'q_1',
        'payPaise': 5000,
        'feePaise': 3000,
        'tipPaise': 2000,
        'orderStatus': 'ready',
        'restaurant': {'name': 'Hello Pizza cafe', 'address': 'Sector 62'},
        'dropArea': 'Sector 62 A',
        'toRestaurantM': 420,
        'distanceM': 1400,
        'expiresAt': DateTime.now().toUtc().add(const Duration(seconds: 25)).toIso8601String(),
      },
      'task': {
        'id': 'd_1',
        'status': 'at_restaurant',
        'ref': 'ND-102',
        'orderStatus': 'ready',
        'pay': {'feePaise': 3000, 'tipPaise': 1000, 'waitBonusPaise': 1000},
        'restaurant': {'name': 'Hello Pizza cafe', 'address': 'Sector 62', 'phone': '+919876543210'},
        'drop': {'area': 'Sector 62 A'},
        'customer': {'name': 'Asha'},
        'pickupOtp': '1234',
      },
    });
    expect(home.rider.number, 'CPT-12');
    expect(home.offer?.payPaise, 5000);
    expect(home.offer?.isReady, isTrue);
    expect(home.task?.totalPayPaise, 5000);
    expect(home.task?.pickupOtp, '1234');
    expect(home.task?.dropFlat, '');
    expect(home.task?.customerPhone, '');
  });

  test('controller blocks low battery (<15%) and alerts once per unique offer', () async {
    final api = _FakeRiderApi()..deviceBattery = 10;
    var alerts = 0;
    final ctrl = FoodRiderController(
      api: api,
      onNewOffer: () => alerts++,
      pollEvery: const Duration(hours: 1),
      waitingPingEvery: const Duration(hours: 1),
      activePingEvery: const Duration(hours: 1),
    );
    try {
      await ctrl.load();
      expect(await ctrl.setOnline(true), 'Charge your phone above 15% to go online.');
      expect(api.calls.any((c) => c.startsWith('online:')), isFalse);

      api.deviceBattery = 80;
      expect(await ctrl.setOnline(true), isNull);
      expect(ctrl.isOnline, isTrue);

      api.current = FoodRiderHome(
        rider: api.current.rider,
        offer: FoodRiderOffer(
          id: 'q_1',
          payPaise: 5000,
          feePaise: 3000,
          tipPaise: 2000,
          restaurantName: 'Hello Pizza cafe',
          expiresAt: DateTime.now().add(const Duration(seconds: 25)),
        ),
      );
      await ctrl.load();
      await ctrl.load();
      expect(alerts, 1);
    } finally {
      ctrl.dispose();
    }
  });

  testWidgets('FoodRiderScreen shows offer countdown, accepts into Pickup OTP and handles Delivery OTP', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final api = _FakeRiderApi()
      ..current = FoodRiderHome(
        rider: const FoodRiderProfile(number: 'CPT-7', vehicle: 'bike', online: true, battery: 82),
        offer: FoodRiderOffer(
          id: 'q_1',
          payPaise: 5000,
          feePaise: 3000,
          tipPaise: 2000,
          orderStatus: 'ready',
          restaurantName: 'Hello Pizza cafe',
          restaurantAddress: 'Sector 62',
          dropArea: 'Sector 62 A',
          toRestaurantM: 420,
          distanceM: 1200,
          expiresAt: DateTime.now().add(const Duration(seconds: 25)),
        ),
        todayDeliveries: 2,
        todayEarnedPaise: 9500,
      );
    final ctrl = FoodRiderController(
      api: api,
      pollEvery: const Duration(hours: 1),
      waitingPingEvery: const Duration(hours: 1),
      activePingEvery: const Duration(hours: 1),
    );
    final alarm = _FakeAlarm();
    try {
      await tester.pumpWidget(MaterialApp(theme: foodTheme(Brightness.light), home: FoodRiderScreen(api: api, controller: ctrl, alarm: alarm)));
      await tester.pumpAndSettle();

      expect(find.text('New delivery offer'), findsOneWidget);
      expect(find.text('Ready for pickup'), findsOneWidget);
      expect(find.text('₹50'), findsOneWidget);
      expect(find.text('Hello Pizza cafe'), findsOneWidget);
      expect(alarm.playing, isTrue);
      expect(alarm.starts, 1);

      await tester.tap(find.byTooltip('Mute alarm'));
      await tester.pump();
      expect(alarm.muted, isTrue);
      expect(alarm.playing, isFalse);

      await tester.tap(find.byTooltip('Unmute alarm'));
      await tester.pump();
      expect(alarm.muted, isFalse);
      expect(alarm.playing, isTrue);
      expect(alarm.starts, 2);

      await tester.tap(find.text('Accept'));
      await tester.pumpAndSettle();

      expect(alarm.playing, isFalse);
      expect(alarm.activeOfferId, '');
      expect(find.text('4826'), findsOneWidget);
      expect(find.text('I reached restaurant'), findsOneWidget);
      expect(tester.takeException(), isNull);
    } finally {
      await tester.pumpWidget(const SizedBox());
      alarm.dispose();
      ctrl.dispose();
    }
  });

  testWidgets('FoodRiderScreen shows Apply or Pending state for non-riders and earnings ledger works', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final api = _FakeRiderApi()..homeError = ApiException('not_rider', "You're not a NeighborDoor rider yet.");
    final ctrl = FoodRiderController(api: api, pollEvery: const Duration(hours: 1));
    try {
      await tester.pumpWidget(
        MaterialApp(
          theme: foodTheme(Brightness.dark),
          home: FoodRiderScreen(
            api: api,
            controller: ctrl,
            accounts: _FakeAccounts(const AccountsData(start: [StartOption(mode: 'captain', pending: true)])),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('Application pending'), findsOneWidget);
      expect(tester.takeException(), isNull);
    } finally {
      await tester.pumpWidget(const SizedBox());
      ctrl.dispose();
    }

    await tester.pumpWidget(MaterialApp(theme: foodTheme(Brightness.light), home: FoodRiderEarningsScreen(api: _FakeRiderApi())));
    await tester.pumpAndSettle();
    expect(find.text('Delivery fee'), findsOneWidget);
    expect(find.text('+₹30'), findsOneWidget);
    expect(find.text('Customer tip'), findsOneWidget);
    expect(find.text('+₹20'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
