import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math';

import 'package:flutter/foundation.dart';
import 'package:path_provider/path_provider.dart';

/// A submitted order stays unchanged until the server confirms or rejects it.
/// Encoding the body also keeps stock refreshes and form edits out of retries.
class FoodOrderAttempt {
  FoodOrderAttempt._(this.saved);

  factory FoodOrderAttempt.create(Map<String, Object?> body) {
    final random = Random.secure();
    final requestId = base64UrlEncode(List<int>.generate(24, (_) => random.nextInt(256)));
    return FoodOrderAttempt._(jsonEncode({...body, 'requestId': requestId}));
  }

  final String saved;

  Map<String, dynamic> get body => jsonDecode(saved) as Map<String, dynamic>;

  static FoodOrderAttempt? restore(Object? saved) {
    if (saved is! String) return null;
    try {
      final body = jsonDecode(saved);
      if (body is! Map<String, dynamic> ||
          body['requestId'] is! String ||
          !RegExp(r'^[A-Za-z0-9_-]{16,128}$').hasMatch(body['requestId'] as String) ||
          body['items'] is! List ||
          (body['mode'] != 'pickup' && body['mode'] != 'delivery')) {
        return null;
      }
      return FoodOrderAttempt._(saved);
    } on FormatException {
      return null;
    }
  }

  /// Network/server/auth errors cannot disprove an earlier successful attempt.
  /// A key conflict also needs resolving with the original request, not a new key.
  static bool isDefinitiveRejection(int status, String code) =>
      code != 'request_conflict' && (status == 400 || status == 404 || status == 409 || status == 410 || status == 422);
}

/// Save before sending: a restart must retry the same order, even after a timeout.
/// Files are scoped to the signed-in account and listing, inside app-private storage.
class FoodOrderJournal extends ChangeNotifier {
  FoodOrderJournal({Future<Directory> Function()? directory}) : _directory = directory ?? getApplicationSupportDirectory;

  static final instance = FoodOrderJournal();
  final Future<Directory> Function() _directory;
  final Map<String, Future<void>> _operations = {};

  Future<T> _serial<T>(String userId, String dishId, Future<T> Function(File file) action) async {
    final key = '$userId:$dishId';
    final previous = _operations[key] ?? Future<void>.value();
    final done = Completer<void>();
    _operations[key] = done.future;
    await previous;
    try {
      return await action(await _file(userId, dishId));
    } finally {
      done.complete();
      if (identical(_operations[key], done.future)) unawaited(_operations.remove(key));
    }
  }

  Future<File> _file(String userId, String dishId) async {
    final root = await _directory();
    final dir = Directory('${root.path}/pending_food_orders');
    await dir.create(recursive: true);
    final name = base64UrlEncode(utf8.encode('$userId:$dishId'));
    return File('${dir.path}/$name.json');
  }

  Future<FoodOrderAttempt?> _read(File file) async {
    if (!await file.exists()) return null;
    final attempt = FoodOrderAttempt.restore(await file.readAsString());
    if (attempt == null) throw const FormatException('Invalid pending order');
    return attempt;
  }

  Future<FoodOrderAttempt?> load(String userId, String dishId) => _serial(userId, dishId, _read);

  /// Recovery must be reachable even when a listing has expired or disappeared.
  Future<Map<String, FoodOrderAttempt>> list(String userId) async {
    final root = await _directory();
    final dir = Directory('${root.path}/pending_food_orders');
    final entries = <String, FoodOrderAttempt>{};
    if (!await dir.exists()) return entries;
    await for (final file in dir.list(followLinks: false)) {
      if (file is! File || !file.path.endsWith('.json')) continue;
      final filename = file.uri.pathSegments.last;
      String identity;
      try {
        identity = utf8.decode(base64Url.decode(filename.substring(0, filename.length - 5)));
      } on FormatException {
        continue;
      }
      final prefix = '$userId:';
      if (!identity.startsWith(prefix)) continue;
      final dishId = identity.substring(prefix.length);
      final attempt = await load(userId, dishId);
      if (attempt != null) entries[dishId] = attempt;
    }
    return entries;
  }

  /// Reopening a sheet while its request is in flight must reuse that request.
  Future<FoodOrderAttempt> save(String userId, String dishId, FoodOrderAttempt attempt) => _serial(userId, dishId, (file) async {
        final pending = await _read(file);
        if (pending != null) return pending;
        final tmp = File('${file.path}.tmp');
        await tmp.writeAsString(attempt.saved, flush: true);
        await tmp.rename(file.path);
        notifyListeners();
        return attempt;
      });

  /// An older response must never remove a newer order's recovery record.
  Future<void> clear(String userId, String dishId, FoodOrderAttempt expected) => _serial(userId, dishId, (file) async {
        final pending = await _read(file);
        if (pending?.body['requestId'] == expected.body['requestId']) {
          await file.delete();
          notifyListeners();
        }
      });
}
