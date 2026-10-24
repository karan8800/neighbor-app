import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/api.dart';

class _Headers implements HttpHeaders {
  final values = <String, Object>{};
  @override
  void set(String name, Object value, {bool preserveHeaderCase = false}) =>
      values[name] = value;
  @override
  set contentType(ContentType? value) {}
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _Response extends Stream<List<int>> implements HttpClientResponse {
  _Response(this.statusCode);
  @override
  final int statusCode;
  @override
  StreamSubscription<List<int>> listen(
    void Function(List<int>)? onData, {
    Function? onError,
    void Function()? onDone,
    bool? cancelOnError,
  }) =>
      Stream<List<int>>.value(
        utf8.encode(
          statusCode == 200
              ? '{"on":true}'
              : '{"error":{"code":"unauthorized"}}',
        ),
      ).listen(
        onData,
        onError: onError,
        onDone: onDone,
        cancelOnError: cancelOnError,
      );
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _Request implements HttpClientRequest {
  _Request([this.statusCode = 200]);
  final int statusCode;
  @override
  final _Headers headers = _Headers();
  @override
  set contentLength(int value) {}
  @override
  void add(List<int> data) {}
  @override
  Future<HttpClientResponse> close() async => _Response(statusCode);
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _Client implements HttpClient {
  final opening = Completer<HttpClientRequest>();
  int calls = 0;
  @override
  Future<HttpClientRequest> openUrl(String method, Uri url) {
    calls++;
    return opening.future;
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  test(
    'delayed connection retains the bearer from the initiating session',
    () async {
      final client = _Client(), request = _Request();
      final api = Api.forTesting(client)..token = 'session-a';
      final result = api.putForSession('session-a', '/push/device', {
        'token': 'device',
      });
      api.token = 'session-b';
      client.opening.complete(request);
      expect(await result, {'on': true});
      expect(
        request.headers.values[HttpHeaders.authorizationHeader],
        'Bearer session-a',
      );
    },
  );
  test('a late auth failure cannot log out a replacement session', () async {
    final client = _Client();
    final api = Api.forTesting(client)..token = 'session-a';
    var logouts = 0;
    api.onAuthLost = (_) => logouts++;
    final result = api.put('/push/device', {});
    final check = expectLater(result, throwsA(isA<ApiException>()));
    api.token = 'session-b';
    client.opening.complete(_Request(401));
    await check;
    expect(logouts, 0);
  });
  test(
    'current-session auth failure still logs out and mismatched work never sends',
    () async {
      final client = _Client();
      final api = Api.forTesting(client)..token = 'session-a';
      var logouts = 0;
      api.onAuthLost = (_) => logouts++;
      await expectLater(
        api.deleteForSession('old-session', '/push/device', {'all': true}),
        throwsA(
          isA<ApiException>().having((e) => e.code, 'code', 'session_changed'),
        ),
      );
      expect(client.calls, 0);
      final result = api.putForSession('session-a', '/push/device', {});
      final check = expectLater(result, throwsA(isA<ApiException>()));
      client.opening.complete(_Request(401));
      await check;
      expect(logouts, 1);
    },
  );
}
