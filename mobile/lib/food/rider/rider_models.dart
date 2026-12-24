import '../../core/json.dart';

/// Data models for the Food v1 rider endpoints (`server/internal/app/food_rider.go`).
/// All money values are integer paise computed by the server.

DateTime? _parseTime(Object? v) => v is String && v.isNotEmpty ? DateTime.tryParse(v)?.toLocal() : null;

class FoodRiderProfile {
  const FoodRiderProfile({
    this.number = '',
    this.vehicle = 'bike',
    this.online = false,
    this.battery,
    this.breakUntil,
    this.offersPausedUntil,
  });

  final String number, vehicle;
  final bool online;
  final int? battery;
  final DateTime? breakUntil, offersPausedUntil;

  bool onBreakAt(DateTime now) => breakUntil != null && breakUntil!.isAfter(now);
  bool offersPausedAt(DateTime now) => offersPausedUntil != null && offersPausedUntil!.isAfter(now);

  static FoodRiderProfile parse(Object? v) {
    final d = asMap(v);
    final b = d['battery'];
    return FoodRiderProfile(
      number: asStr(d['number'], 30),
      vehicle: asStr(d['vehicle'], 20),
      online: asBool(d['online']),
      battery: b is num && b.isFinite ? b.round().clamp(0, 100) : null,
      breakUntil: _parseTime(d['breakUntil']),
      offersPausedUntil: _parseTime(d['offersPausedUntil']),
    );
  }
}

class FoodRiderOffer {
  const FoodRiderOffer({
    required this.id,
    required this.payPaise,
    required this.feePaise,
    required this.tipPaise,
    required this.restaurantName,
    this.orderStatus = '',
    this.promisedAt,
    this.restaurantAddress = '',
    this.dropArea = '',
    this.toRestaurantM = 0,
    this.distanceM = 0,
    this.expiresAt,
  });

  final String id, orderStatus, restaurantName, restaurantAddress, dropArea;
  final int payPaise, feePaise, tipPaise, toRestaurantM, distanceM;
  final DateTime? expiresAt, promisedAt;

  bool get isReady => orderStatus == 'ready';

  int secondsLeftAt(DateTime now) {
    final exp = expiresAt;
    if (exp == null) return 0;
    final secs = exp.difference(now).inSeconds;
    return secs < 0 ? 0 : secs;
  }

  static FoodRiderOffer? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']);
    if (id == null) return null;
    final rest = asMap(d['restaurant']);
    return FoodRiderOffer(
      id: id,
      payPaise: asInt(d['payPaise'], 0, 0, 1 << 40),
      feePaise: asInt(d['feePaise'], 0, 0, 1 << 40),
      tipPaise: asInt(d['tipPaise'], 0, 0, 1 << 40),
      orderStatus: asStr(d['orderStatus'], 30),
      promisedAt: _parseTime(d['promisedAt']),
      restaurantName: asStr(rest['name'], 80),
      restaurantAddress: asStr(rest['address'], 200),
      dropArea: asStr(d['dropArea'], 120),
      toRestaurantM: asInt(d['toRestaurantM'], 0, 0),
      distanceM: asInt(d['distanceM'], 0, 0),
      expiresAt: _parseTime(d['expiresAt']),
    );
  }
}

class FoodRiderTask {
  const FoodRiderTask({
    required this.id,
    required this.status,
    required this.ref,
    this.orderStatus = '',
    this.itemCount = 0,
    this.distanceM = 0,
    this.feePaise = 0,
    this.tipPaise = 0,
    this.waitBonusPaise = 0,
    this.restaurantName = '',
    this.restaurantAddress = '',
    this.restaurantPhone = '',
    this.restaurantLat,
    this.restaurantLng,
    this.note = '',
    this.dropArea = '',
    this.dropFlat = '',
    this.dropLandmark = '',
    this.dropLat,
    this.dropLng,
    this.customerName = '',
    this.customerPhone = '',
    this.sealPhoto = '',
    this.pickupOtp = '',
    this.callTries = 0,
    this.notFoundAt,
  });

  final String id, status, ref, orderStatus, note;
  final String restaurantName, restaurantAddress, restaurantPhone;
  final String dropArea, dropFlat, dropLandmark, customerName, customerPhone;
  final String sealPhoto, pickupOtp;
  final int itemCount, distanceM, feePaise, tipPaise, waitBonusPaise, callTries;
  final double? restaurantLat, restaurantLng, dropLat, dropLng;
  final DateTime? notFoundAt;

  int get totalPayPaise => feePaise + tipPaise + waitBonusPaise;
  bool get pickedUp => status == 'picked_up' || status == 'at_door';

  static FoodRiderTask? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']);
    if (id == null) return null;
    final pay = asMap(d['pay']);
    final rest = asMap(d['restaurant']);
    final drop = asMap(d['drop']);
    final customer = asMap(d['customer']);
    final seals = fileIds([d['sealPhoto']], 1);
    return FoodRiderTask(
      id: id,
      status: asStr(d['status'], 30),
      ref: asStr(d['ref'], 30),
      orderStatus: asStr(d['orderStatus'], 30),
      itemCount: asInt(d['itemCount'], 0, 0, 500),
      distanceM: asInt(d['distanceM'], 0, 0),
      feePaise: asInt(pay['feePaise'], 0, 0, 1 << 40),
      tipPaise: asInt(pay['tipPaise'], 0, 0, 1 << 40),
      waitBonusPaise: asInt(pay['waitBonusPaise'], 0, 0, 1 << 40),
      restaurantName: asStr(rest['name'], 80),
      restaurantAddress: asStr(rest['address'], 200),
      restaurantPhone: asStr(rest['phone'], 24),
      restaurantLat: asLat(rest['lat']),
      restaurantLng: asLng(rest['lng']),
      note: asStr(d['note'], 200),
      dropArea: asStr(drop['area'], 120),
      dropFlat: asStr(drop['flat'], 80),
      dropLandmark: asStr(drop['landmark'], 80),
      dropLat: asLat(drop['lat']),
      dropLng: asLng(drop['lng']),
      customerName: asStr(customer['name'], 80),
      customerPhone: asStr(customer['phone'], 24),
      sealPhoto: seals.isEmpty ? '' : seals.first,
      pickupOtp: asStr(d['pickupOtp'], 8),
      callTries: asInt(d['callTries'], 0, 0, 20),
      notFoundAt: _parseTime(d['notFoundAt']),
    );
  }
}

class FoodRiderHome {
  const FoodRiderHome({
    required this.rider,
    this.task,
    this.offer,
    this.todayDeliveries = 0,
    this.todayEarnedPaise = 0,
  });

  final FoodRiderProfile rider;
  final FoodRiderTask? task;
  final FoodRiderOffer? offer;
  final int todayDeliveries, todayEarnedPaise;

  static FoodRiderHome parse(Map<String, dynamic> d) {
    final today = asMap(d['today']);
    return FoodRiderHome(
      rider: FoodRiderProfile.parse(d['rider']),
      task: FoodRiderTask.parse(d['task']),
      offer: FoodRiderOffer.parse(d['offer']),
      todayDeliveries: asInt(today['deliveries'], 0, 0),
      todayEarnedPaise: asInt(today['earnedPaise'], 0, 0, 1 << 40),
    );
  }
}

class FoodRiderEarning {
  const FoodRiderEarning({
    required this.id,
    required this.kind,
    required this.amountPaise,
    required this.ref,
    this.at,
  });

  final String id, kind, ref;
  final int amountPaise;
  final DateTime? at;

  static FoodRiderEarning? parse(Object? v) {
    final d = asMap(v);
    final id = asId(d['id']);
    if (id == null) return null;
    return FoodRiderEarning(
      id: id,
      kind: asStr(d['kind'], 40),
      amountPaise: asInt(d['amountPaise'], 0, -(1 << 40), 1 << 40),
      ref: asStr(d['ref'], 30),
      at: _parseTime(d['at']),
    );
  }
}

class FoodRiderEarningsPage {
  const FoodRiderEarningsPage({this.items = const [], this.next = ''});
  final List<FoodRiderEarning> items;
  final String next;
}

String riderTaskStatusLabel(String status) => switch (status) {
  'assigned' => 'Go to restaurant',
  'at_restaurant' => 'Waiting for pickup',
  'picked_up' => 'Go to customer',
  'at_door' => 'At the door',
  _ => 'Active delivery',
};

String riderEarningLabel(String kind) => switch (kind) {
  'rider_fee' || 'delivery_fee' => 'Delivery fee',
  'rider_tip' || 'tip' => 'Customer tip',
  'wait_bonus' || 'rider_wait' => 'Waiting bonus',
  _ => kind.replaceAll('_', ' '),
};
