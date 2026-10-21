import 'dart:async';

import 'package:flutter/foundation.dart';

import '../../core/api.dart';
import '../../core/json.dart';

// Segmented rides: shapes from GET /v1/rides and POST /v1/rides/plan (server/internal/app/rides.go).

/// A point on the map with coordinates (server `geoPt`).
class GeoPoint {
  const GeoPoint(this.lat, this.lng);
  final double lat, lng;

  static GeoPoint? parse(Object? v) {
    final m = asMap(v);
    final lat = asLat(m['lat']), lng = asLng(m['lng']);
    return lat == null || lng == null ? null : GeoPoint(lat, lng);
  }
}

double _km(Object? v) => (asDouble(v) ?? 0).clamp(0, 999).toDouble();
int _fare(Object? v) => asInt(v, 0, 0, 100000);
int _ms(Object? v) => asInt(v, 0, 0);

/// A neighbor who searched for a ride that one of my trips can give (`matchJSON`).
class RideMatch {
  const RideMatch({
    required this.want,
    required this.user,
    required this.name,
    required this.fromName,
    required this.toName,
    required this.at,
    required this.pickAt,
    required this.drop,
    required this.km,
    required this.fare,
    required this.door,
    required this.leftKm,
    required this.offered,
  });
  final String want, user, name, fromName, toName;
  final int at, pickAt, fare;
  final GeoPoint? drop;
  final double km, leftKm;
  final bool door, offered;

  static RideMatch? parse(Object? v) {
    final m = asMap(v);
    final want = asId(m['want']);
    if (want == null) return null;
    return RideMatch(
      want: want,
      user: asId(m['user']) ?? '',
      name: asStr(m['name'], 30),
      fromName: asStr(m['fromName'], 60),
      toName: asStr(m['toName'], 60),
      at: _ms(m['at']),
      pickAt: _ms(m['pickAt']),
      drop: GeoPoint.parse(m['drop']),
      km: _km(m['km']),
      fare: _fare(m['fare']),
      door: asBool(m['door']),
      leftKm: _km(m['leftKm']),
      offered: asBool(m['offered']),
    );
  }
}

/// A trip I shared ("I'm going to X at T"), with the neighbors it can take along (`tripJSON`).
class RideTrip {
  const RideTrip({
    required this.id,
    required this.vehicle,
    required this.seats,
    required this.seatsLeft,
    required this.fromName,
    required this.toName,
    required this.departAt,
    required this.detourKm,
    required this.note,
    required this.matches,
  });
  final String id, vehicle, fromName, toName, note;
  final int seats, seatsLeft, departAt;
  final double detourKm;
  final List<RideMatch> matches;

  static RideTrip? parse(Object? v) {
    final m = asMap(v);
    final id = asId(m['id']);
    if (id == null) return null;
    return RideTrip(
      id: id,
      vehicle: m['vehicle'] == 'car' ? 'car' : 'bike',
      seats: asInt(m['seats'], 1, 1, 9),
      seatsLeft: asInt(m['seatsLeft'], 0, 0, 9),
      fromName: asStr(m['fromName'], 60),
      toName: asStr(m['toName'], 60),
      departAt: _ms(m['departAt']),
      detourKm: (asDouble(m['detourKm']) ?? 0).clamp(0, 50).toDouble(),
      note: asStr(m['note'], 140),
      matches: asList(m['matches']).map(RideMatch.parse).whereType<RideMatch>().take(50).toList(),
    );
  }
}

/// My saved search ("tell me when a ride going my way appears").
class RideWant {
  const RideWant({required this.id, required this.fromName, required this.toName, required this.at, required this.flex});
  final String id, fromName, toName;
  final int at, flex;

  static RideWant? parse(Object? v) {
    final m = asMap(v);
    if (m.isEmpty) return null;
    return RideWant(
      id: asStr(m['id'], 40),
      fromName: asStr(m['fromName'], 60),
      toName: asStr(m['toName'], 60),
      at: _ms(m['at']),
      flex: asInt(m['flex'], 30, 0, 240),
    );
  }
}

/// One ride of a plan (`legJSON`).
class PlanLeg {
  const PlanLeg({
    required this.trip,
    required this.driver,
    required this.name,
    required this.vehicle,
    required this.tripTo,
    required this.drop,
    required this.pickAt,
    required this.dropAt,
    required this.km,
    required this.fare,
    required this.door,
  });
  final String trip, driver, name, vehicle, tripTo;
  final GeoPoint? drop;
  final int pickAt, dropAt, fare;
  final double km;
  final bool door;

  static PlanLeg? parse(Object? v) {
    final m = asMap(v);
    final trip = asId(m['trip']);
    if (trip == null) return null;
    return PlanLeg(
      trip: trip,
      driver: asId(m['driver']) ?? '',
      name: asStr(m['name'], 30),
      vehicle: m['vehicle'] == 'car' ? 'car' : 'bike',
      tripTo: asStr(m['tripTo'], 60),
      drop: GeoPoint.parse(m['drop']),
      pickAt: _ms(m['pickAt']),
      dropAt: _ms(m['dropAt']),
      km: _km(m['km']),
      fare: _fare(m['fare']),
      door: asBool(m['door']),
    );
  }
}

/// A way to get there, made of 1 to 3 neighbors' trips (`planJSON`).
class RidePlan {
  const RidePlan({required this.legs, required this.arriveAt, required this.leftKm, required this.fare, required this.complete, required this.save});
  final List<PlanLeg> legs;
  final int arriveAt, fare, save;
  final double leftKm;
  final bool complete;

  static RidePlan? parse(Object? v) {
    final m = asMap(v);
    final legs = asList(m['legs']).map(PlanLeg.parse).whereType<PlanLeg>().take(5).toList();
    if (legs.isEmpty) return null;
    return RidePlan(
      legs: legs,
      arriveAt: _ms(m['arriveAt']),
      leftKm: _km(m['leftKm']),
      fare: _fare(m['fare']),
      complete: asBool(m['complete']),
      save: _fare(m['save']),
    );
  }
}

/// The answer to POST /v1/rides/plan.
class PlanResult {
  const PlanResult({required this.plans, required this.directKm, required this.cabFare, required this.fromName, required this.toName, required this.saved});
  final List<RidePlan> plans;
  final double directKm;
  final int cabFare;
  final String fromName, toName;

  /// The search was kept, so new trips going this way can find me.
  final bool saved;

  static PlanResult parse(Map<String, dynamic> m) => PlanResult(
        plans: asList(m['plans']).map(RidePlan.parse).whereType<RidePlan>().take(20).toList(),
        directKm: _km(m['directKm']),
        cabFare: _fare(m['cabFare']),
        fromName: asStr(m['fromName'], 60),
        toName: asStr(m['toName'], 60),
        saved: asStr(m['want'], 40).isNotEmpty,
      );
}

/// What the Segmented ride tab shows from the server: my trips, my saved search and the last plans
/// (the website's RIDES object). Lives as long as the Bike screen.
class Rides extends ChangeNotifier {
  List<RideTrip> trips = const [];
  RideWant? want;
  bool loaded = false;

  /// The last search's plans and the query that made them (sent again when booking).
  PlanResult? plans;
  Map<String, dynamic>? query;

  bool _busy = false, _again = false, _gone = false;
  Timer? _timer;

  /// Reloads GET /v1/rides shortly (several calls close together load once).
  void load() {
    _timer?.cancel();
    _timer = Timer(const Duration(milliseconds: 200), _run);
  }

  Future<void> _run() async {
    if (_gone) return;
    if (_busy) {
      _again = true;
      return;
    }
    _busy = true;
    try {
      final r = await Api.instance.get('/rides');
      if (_gone) return;
      trips = asList(r['trips']).map(RideTrip.parse).whereType<RideTrip>().toList();
      want = RideWant.parse(r['want']);
      loaded = true;
      notifyListeners();
    } on ApiException {
      // not shown: the lists stay as they were and reload with the next change
    } finally {
      _busy = false;
      if (_again && !_gone) {
        _again = false;
        load();
      }
    }
  }

  void setPlans(PlanResult? p, Map<String, dynamic>? q) {
    plans = p;
    query = q;
    notifyListeners();
  }

  void clearWant() {
    want = null;
    notifyListeners();
  }

  @override
  void dispose() {
    _gone = true;
    _timer?.cancel();
    super.dispose();
  }
}
