/// App-wide settings. The server address can be changed at build time:
///   flutter build apk --dart-define=API_BASE=https://your-server.example
class AppConfig {
  AppConfig._();

  static const String apiBase = String.fromEnvironment('API_BASE', defaultValue: 'https://neighbor-app.onrender.com');

  /// Neighbors within this distance (km) see each other's posts.
  static const double radiusKm = 3;

  /// Open requests one person may have per section.
  static const int maxOpen = 5;

  static const String helpEmail = 'karanshrivastav359@gmail.com';
  static const String appName = 'NeighborDoor';
  static const String userAgent = 'NeighborAndroid/1.0';

  static Uri api(String path, [Map<String, String>? query]) {
    final base = Uri.parse(apiBase);
    return base.replace(path: '/v1$path', queryParameters: (query == null || query.isEmpty) ? null : query);
  }

  static Uri web(String path) => Uri.parse(apiBase).replace(path: path);

  static Uri ws() {
    final base = Uri.parse(apiBase);
    return base.replace(scheme: base.scheme == 'https' ? 'wss' : 'ws', path: '/v1/ws');
  }

  /// A file stored on the server (photo, PDF, voice note). Needs the login token to open.
  static Uri upload(String id) => api('/uploads/$id');
}
