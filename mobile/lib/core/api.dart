import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:flutter/foundation.dart';

import 'config.dart';
import 'json.dart';

/// An error from the server (or from the network) with a message that can be shown to people.
class ApiException implements Exception {
  ApiException(this.code, this.message, [this.status = 0, this.detail]);

  final String code;
  final String message;
  final int status;
  final String? detail;

  bool get isAuthLost =>
      code == 'unauthorized' || code == 'signed_out_elsewhere';
  bool get isNetwork => code == 'unavailable';

  /// The server refused because this session is on the other side of the app
  /// (customer vs business). The app reloads /me and shows the right side.
  bool get isWrongSide => isWrongSideCode(code);

  @override
  String toString() => 'ApiException($code, $status): $message';
}

/// Error codes for "this needs your other account" (server modes.go).
bool isWrongSideCode(String code) =>
    code == 'switch_to_customer' ||
    code == 'switch_to_shop' ||
    code == 'switch_to_captain' ||
    code == 'switch_account';

/// Friendly words for error codes the server sends without a message.
const Map<String, String> errorWords = {
  'unavailable': "Can't reach NeighborDoor. Check your internet and try again.",
  'unauthorized': 'Please log in again.',
  'signed_out_elsewhere':
      'You were logged out because your account was opened on another device.',
  'rate_limited': 'Slow down a little and try again in a few seconds.',
  'taken': 'Someone else already said yes to this request.',
  'busy': 'Someone is responding to this right now. Try again in a moment.',
  'gone': 'This request was removed.',
  'forbidden': 'Only the person who posted this can change it.',
  'expired': 'This request has expired.',
  'limit':
      'You already have ${AppConfig.maxOpen} open requests here. Remove one first.',
  'toolarge': 'That file is too big.',
  'admin_locked': 'Unlock the admin panel with your PIN first.',
  'csrf': 'Request blocked. Please update the app.',
};

/// Talks to the NeighborDoor server. One instance for the whole app.
///
/// Every request carries the login token (Authorization: Bearer) and the X-Requested-With header
/// the server requires for changes. Network errors become ApiException('unavailable').
class Api {
  Api._() : _client = _newClient();
  @visibleForTesting
  Api.forTesting(this._client);
  static final Api instance = Api._();

  final HttpClient _client;
  static HttpClient _newClient() => HttpClient()
    ..connectionTimeout = const Duration(seconds: 15)
    ..idleTimeout = const Duration(seconds: 30)
    ..userAgent = AppConfig.userAgent;

  String? _token;
  String? get token => _token;
  set token(String? t) => _token = (t == null || t.isEmpty) ? null : t;

  /// Called when the server says the login is no longer valid (logged out, or opened elsewhere).
  void Function(ApiException e)? onAuthLost;

  /// Called when the server says this session is on the wrong side (customer vs business),
  /// so the app can reload /me and show the right interface.
  void Function(ApiException e)? onWrongSide;

  static const Duration _timeout = Duration(seconds: 30);

  Map<String, String> get authHeaders => {
    if (_token != null) HttpHeaders.authorizationHeader: 'Bearer $_token',
    'X-Requested-With': 'neighbor',
  };

  Future<Map<String, dynamic>> get(String path, [Map<String, String>? query]) =>
      _send('GET', path, query: query, retry: true);
  Future<Map<String, dynamic>> post(String path, [Object? body]) =>
      _send('POST', path, body: body ?? const <String, dynamic>{});
  Future<Map<String, dynamic>> put(String path, [Object? body]) =>
      _send('PUT', path, body: body ?? const <String, dynamic>{});
  Future<Map<String, dynamic>> patch(String path, [Object? body]) =>
      _send('PATCH', path, body: body ?? const <String, dynamic>{});
  Future<Map<String, dynamic>> delete(String path, [Object? body]) =>
      _send('DELETE', path, body: body);

  /// Notification work must stay attached to the login that started it.
  Future<Map<String, dynamic>> getForSession(
    String session,
    String path, [
    Map<String, String>? query,
  ]) => _send('GET', path, query: query, retry: true, expectedSession: session);
  Future<Map<String, dynamic>> putForSession(
    String session,
    String path, [
    Object? body,
  ]) => _send(
    'PUT',
    path,
    body: body ?? const <String, dynamic>{},
    expectedSession: session,
  );
  Future<Map<String, dynamic>> deleteForSession(
    String session,
    String path, [
    Object? body,
  ]) => _send('DELETE', path, body: body, expectedSession: session);

  /// Uploads a file (photo, pdf or voice). Returns {id, k, n, s, d}.
  Future<Map<String, dynamic>> upload(
    Uint8List bytes, {
    required String kind,
    Map<String, String> query = const {},
    String contentType = 'application/octet-stream',
  }) => _send(
    'POST',
    '/uploads',
    query: {'kind': kind, ...query},
    raw: bytes,
    rawType: contentType,
    timeout: const Duration(seconds: 90),
  );

  /// Downloads a file the person may see (voice note, PDF bill).
  Future<Uint8List> download(String fileId, {int maxBytes = 12 << 20}) async {
    final headers = authHeaders;
    try {
      final req = await _client
          .getUrl(AppConfig.upload(fileId))
          .timeout(_timeout);
      headers.forEach(req.headers.set);
      final res = await req.close().timeout(_timeout);
      if (res.statusCode != 200) {
        await res.drain<void>();
        throw ApiException(
          res.statusCode == 401 ? 'unauthorized' : 'unavailable',
          res.statusCode == 404
              ? 'This file is no longer available.'
              : "Couldn't open the file.",
          res.statusCode,
        );
      }
      final b = BytesBuilder(copy: false);
      await for (final chunk in res.timeout(const Duration(seconds: 60))) {
        b.add(chunk);
        if (b.length > maxBytes) {
          throw ApiException('toolarge', 'That file is too big to open.');
        }
      }
      return b.takeBytes();
    } on ApiException {
      rethrow;
    } on TimeoutException {
      throw ApiException('unavailable', errorWords['unavailable']!, 0, 'timeout');
    } on HandshakeException {
      throw ApiException('unavailable', errorWords['unavailable']!, 0, 'tls');
    } on SocketException {
      throw ApiException('unavailable', errorWords['unavailable']!, 0, 'network');
    } on Object {
      throw ApiException('unavailable', errorWords['unavailable']!, 0, 'error');
    }
  }

  Future<Map<String, dynamic>> _send(
    String method,
    String path, {
    Map<String, String>? query,
    Object? body,
    Uint8List? raw,
    String? rawType,
    bool retry = false,
    Duration timeout = _timeout,
    String? expectedSession,
  }) async {
    final session = expectedSession ?? _token;
    if (expectedSession != null && expectedSession != _token) {
      throw ApiException(
        'session_changed',
        'Your login changed. Please try again.',
      );
    }
    for (var attempt = 0; ; attempt++) {
      try {
        return await _once(
          method,
          path,
          session: session,
          query: query,
          body: body,
          raw: raw,
          rawType: rawType,
          timeout: timeout,
        );
      } on ApiException catch (e) {
        if (retry && attempt == 0 && e.isNetwork && session == _token) {
          await Future<void>.delayed(const Duration(milliseconds: 600));
          if (session != _token) rethrow;
          continue;
        }
        if (e.isAuthLost && session == _token && !path.startsWith('/auth/')) {
          onAuthLost?.call(e);
        }
        if (e.isWrongSide && session == _token) onWrongSide?.call(e);
        rethrow;
      }
    }
  }

  Future<Map<String, dynamic>> _once(
    String method,
    String path, {
    required String? session,
    Map<String, String>? query,
    Object? body,
    Uint8List? raw,
    String? rawType,
    required Duration timeout,
  }) async {
    HttpClientResponse res;
    String text;
    try {
      final req = await _client
          .openUrl(method, AppConfig.api(path, query))
          .timeout(timeout);
      if (session != null) {
        req.headers.set(HttpHeaders.authorizationHeader, 'Bearer $session');
      }
      req.headers.set('X-Requested-With', 'neighbor');
      req.headers.set(HttpHeaders.acceptHeader, 'application/json');
      if (raw != null) {
        req.headers.contentType = ContentType.parse(
          rawType ?? 'application/octet-stream',
        );
        req.contentLength = raw.length;
        req.add(raw);
      } else if (body != null) {
        final b = utf8.encode(jsonEncode(body));
        req.headers.contentType = ContentType.json;
        req.contentLength = b.length;
        req.add(b);
      }
      res = await req.close().timeout(timeout);
      text = await res.transform(utf8.decoder).join().timeout(timeout);
    } on TimeoutException {
      throw ApiException('unavailable', errorWords['unavailable']!, 0, 'timeout');
    } on HandshakeException {
      throw ApiException('unavailable', errorWords['unavailable']!, 0, 'tls');
    } on SocketException {
      throw ApiException('unavailable', errorWords['unavailable']!, 0, 'network');
    } on Object {
      throw ApiException('unavailable', errorWords['unavailable']!, 0, 'error');
    }
    Object? data;
    if (text.isNotEmpty) {
      try {
        data = jsonDecode(text);
      } on FormatException {
        data = null;
      }
    }
    final m = asMap(data);
    if (res.statusCode >= 200 && res.statusCode < 300) return m;
    final err = asMap(m['error']);
    var code = asStr(err['code'], 40);
    if (code.isEmpty) {
      code = res.statusCode == 401
          ? 'unauthorized'
          : res.statusCode == 423
          ? 'admin_locked'
          : res.statusCode == 429
          ? 'rate_limited'
          : res.statusCode >= 500
          ? 'unavailable'
          : 'unknown';
    }
    var msg = asStr(err['message'], 300);
    if (msg.isEmpty) {
      msg = errorWords[code] ?? "That didn't go through. Try again.";
    }
    throw ApiException(code, msg, res.statusCode);
  }
}
