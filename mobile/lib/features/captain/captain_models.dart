import '../../core/json.dart';

/// A captain is NeighborDoor's own delivery partner (server captains.go, PR 1 of
/// docs/designs/delivery-captains.md). A person applies from the customer side, the owner approves,
/// and the login gains a captain side (session mode "captain") with an Online/Offline switch.

/// How a captain delivers: the server's `vehicle` values and their words on screen.
const captainVehicles = <({String value, String label})>[
  (value: 'bike', label: 'Bike'),
  (value: 'scooter', label: 'Scooter'),
  (value: 'cycle', label: 'Cycle'),
  (value: 'walk', label: 'On foot'),
];

String vehicleLabel(String value) {
  for (final v in captainVehicles) {
    if (v.value == value) return v.label;
  }
  return value;
}

/// GET /me/captain (and the answer of apply / online): the captain's own profile.
class CaptainProfile {
  const CaptainProfile({
    this.id = '',
    this.nick = '',
    this.area = '',
    this.number = '',
    this.status = 'pending',
    this.vehicle = '',
    this.note = '',
    this.online = false,
    this.strikes = 0,
    this.todayDrops = 0,
    this.todayEarned = 0,
  });

  /// `number` is the public captain id ("CPT-1001"), empty until approval.
  final String id, nick, area, number, status, vehicle, note;
  final bool online;
  final int strikes, todayDrops, todayEarned;

  bool get approved => status == 'approved';
  bool get suspended => status == 'suspended';
  bool get pending => status == 'pending';

  /// "Captain CPT-1001", or just "Captain" before a number is given.
  String get title => number.isEmpty ? 'Captain' : 'Captain $number';

  CaptainProfile copyWith({bool? online, String? status, int? strikes}) => CaptainProfile(
    id: id,
    nick: nick,
    area: area,
    number: number,
    status: status ?? this.status,
    vehicle: vehicle,
    note: note,
    online: online ?? this.online,
    strikes: strikes ?? this.strikes,
    todayDrops: todayDrops,
    todayEarned: todayEarned,
  );

  static CaptainProfile parse(Object? v) {
    final d = asMap(v);
    final today = asMap(d['today']);
    return CaptainProfile(
      id: asId(d['id']) ?? '',
      nick: asStr(d['nick'], 30),
      area: asStr(d['area'], 60),
      number: asStr(d['number'], 20),
      status: pickOf(d['status'], const ['pending', 'approved', 'suspended'], 'pending'),
      vehicle: asStr(d['vehicle'], 20),
      note: asStr(d['note'], 200),
      online: asBool(d['online']),
      strikes: asInt(d['strikes'], 0, 0),
      todayDrops: asInt(today['drops'], 0, 0),
      todayEarned: asInt(today['earned'], 0, 0),
    );
  }
}
