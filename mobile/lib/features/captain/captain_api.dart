import '../../core/api.dart';
import '../../core/geo.dart';
import '../../core/store.dart';
import '../store/store_models.dart';
import 'captain_models.dart';

/// The captain's server calls (captains.go). Screens take a client so tests can pass a fake one.
class CaptainClient {
  const CaptainClient();
  static CaptainClient instance = const CaptainClient();

  Api get _api => Api.instance;

  /// POST /me/captain/apply (customer side) → the pending application.
  Future<CaptainProfile> apply(String vehicle, String note) async => CaptainProfile.parse(
    await _api.post('/me/captain/apply', {'vehicle': vehicle, if (note.isNotEmpty) 'note': note}),
  );

  /// GET /me/captain (captain side): profile and today's numbers.
  Future<CaptainProfile> me() async => CaptainProfile.parse(await _api.get('/me/captain'));

  /// PUT /me/captain/online. Going online needs where the captain is.
  Future<CaptainProfile> setOnline(bool online, {double? lat, double? lng}) async =>
      CaptainProfile.parse(
        await _api.put('/me/captain/online', {
          'online': online,
          if (online) 'lat': lat,
          if (online) 'lng': lng,
        }),
      );

  /// PUT /me/captain/loc: a fresh location while online (the screen sends one a minute, never faster;
  /// the server allows 12 a minute).
  Future<void> ping(double lat, double lng) =>
      _api.put('/me/captain/loc', {'lat': lat, 'lng': lng});

  /// Where the captain is: the phone's GPS, or the saved home location when GPS is off or refused.
  /// Throws [GpsException] with a plain message when neither is known.
  Future<GpsFix> locate() async {
    try {
      return await currentLocation();
    } on GpsException {
      final me = AppStore.instance.me;
      final lat = me.lat, lng = me.lng;
      if (lat != null && lng != null) return GpsFix(lat, lng, 0);
      rethrow;
    }
  }

  /// GET /me/captain/jobs: my job (if any) and the offers near me.
  Future<JobsPage> jobs() async => JobsPage.parse(await _api.get('/me/captain/jobs'));

  /// POST /me/captain/jobs/{id} {action: accept | pickup {shop, code} | deliver {otp}}; the answer is the job.
  Future<Job?> jobAction(String id, String action, {String shop = '', String code = '', String otp = ''}) async => Job.parse(
        await _api.post('/me/captain/jobs/${Uri.encodeComponent(id)}', {
          'action': action,
          if (action == 'pickup') 'shop': shop,
          if (action == 'pickup') 'code': code,
          if (action == 'deliver') 'otp': otp,
        }),
      );

  /// GET /me/captain/ledger: delivery fees added, cash collected taken off.
  Future<Ledger?> ledger() async => Ledger.parse(await _api.get('/me/captain/ledger'));
}
