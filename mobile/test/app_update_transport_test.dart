import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/features/updates/app_update_io.dart';
import 'package:neighbor/features/updates/app_update_model.dart';

AppUpdateRelease release(int size) => AppUpdateRelease(
  versionCode: 9,
  versionName: '1.4.1',
  minSdk: 26,
  apkSha256: 'a' * 64,
  apkSize: size,
  certificateSha256: 'a' * 64,
  notes: '',
  downloadPath: '/v1/app-update/apk/123/456',
);

void main() {
  late HttpServer server;
  late Directory temp;
  late StreamSubscription<HttpRequest> subscription;
  late HttpAppUpdateTransport transport;
  late Future<void> Function(HttpRequest) handler;
  setUp(() async {
    server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    temp = await Directory.systemTemp.createTemp('neighbor-update-test-');
    handler = (request) async {
      request.response.write(jsonEncode({'available': false}));
      await request.response.close();
    };
    subscription = server.listen((request) => unawaited(handler(request)));
    transport = HttpAppUpdateTransport(
      base: Uri.parse('http://127.0.0.1:${server.port}'),
      allowLocalhostForTests: true,
      temporaryDirectory: () async => temp,
      metadataTimeout: const Duration(seconds: 2),
      idleTimeout: const Duration(seconds: 1),
      downloadTimeout: const Duration(seconds: 5),
    );
  });
  tearDown(() async {
    await subscription.cancel();
    await server.close(force: true);
    if (await temp.exists()) await temp.delete(recursive: true);
  });

  test('production rejects HTTP even on localhost', () async {
    final production = HttpAppUpdateTransport(
      base: Uri.parse('http://127.0.0.1:${server.port}'),
    );
    await expectLater(
      production.fetch(UpdateCancellation()),
      throwsA(isA<AppUpdateException>()),
    );
  });

  test('metadata is anonymous and bounded', () async {
    handler = (request) async {
      expect(request.uri.path, '/v1/app-update');
      expect(request.headers.value(HttpHeaders.authorizationHeader), isNull);
      expect(request.headers.value(HttpHeaders.cookieHeader), isNull);
      request.response.write(jsonEncode({'available': false}));
      await request.response.close();
    };
    expect(await transport.fetch(UpdateCancellation()), isNull);
  });

  test('rejects redirects without requesting their target', () async {
    var requests = 0;
    handler = (request) async {
      requests++;
      request.response.statusCode = 302;
      request.response.headers.set(HttpHeaders.locationHeader, '/target');
      await request.response.close();
    };
    await expectLater(
      transport.fetch(UpdateCancellation()),
      throwsA(isA<AppUpdateException>()),
    );
    expect(requests, 1);
  });

  test('rejects a chunked oversized metadata response', () async {
    handler = (request) async {
      request.response.write('x' * (17 * 1024));
      await request.response.close();
    };
    await expectLater(
      transport.fetch(UpdateCancellation()),
      throwsA(isA<AppUpdateException>()),
    );
  });

  test('stalled metadata headers time out', () async {
    handler = (_) async {};
    final bounded = HttpAppUpdateTransport(
      base: Uri.parse('http://127.0.0.1:${server.port}'),
      allowLocalhostForTests: true,
      metadataTimeout: const Duration(milliseconds: 200),
    );
    await expectLater(
      bounded.fetch(UpdateCancellation()),
      throwsA(isA<AppUpdateException>()),
    );
  });

  test('writes exact-size APK and reports progress', () async {
    handler = (request) async {
      request.response.contentLength = 4;
      request.response.add([1, 2, 3, 4]);
      await request.response.close();
    };
    final progress = <int>[];
    final path = await transport.download(
      release(4),
      UpdateCancellation(),
      progress.add,
    );
    expect(path, endsWith('.apk'));
    expect(await File(path).readAsBytes(), [1, 2, 3, 4]);
    expect(progress.last, 4);
    await transport.remove(path);
    expect(await File(path).exists(), isFalse);
  });

  test('rejects a different Content-Length before writing', () async {
    handler = (request) async {
      request.response.contentLength = 5;
      request.response.add([1, 2, 3, 4, 5]);
      await request.response.close();
    };
    await expectLater(
      transport.download(release(4), UpdateCancellation(), (_) {}),
      throwsA(isA<AppUpdateException>()),
    );
    expect(await temp.list(recursive: true).toList(), isEmpty);
  });

  test('rejects oversized chunked APK and cleans partial files', () async {
    handler = (request) async {
      request.response.add([1, 2, 3, 4, 5]);
      await request.response.close();
    };
    await expectLater(
      transport.download(release(4), UpdateCancellation(), (_) {}),
      throwsA(isA<AppUpdateException>()),
    );
    expect(
      await temp.list(recursive: true).where((entry) => entry is File).toList(),
      isEmpty,
    );
  });

  test('short chunked APK cannot become an installable file', () async {
    handler = (request) async {
      request.response.add([1, 2]);
      await request.response.close();
    };
    await expectLater(
      transport.download(release(4), UpdateCancellation(), (_) {}),
      throwsA(isA<AppUpdateException>()),
    );
    expect(
      await temp.list(recursive: true).where((entry) => entry is File).toList(),
      isEmpty,
    );
  });

  test('cancelled download closes network and cleans partial file', () async {
    handler = (request) async {
      request.response.add([1]);
      await request.response.flush();
    };
    final cancellation = UpdateCancellation();
    final operation = transport.download(
      release(4),
      cancellation,
      (_) => cancellation.cancel(),
    );
    await expectLater(operation, throwsA(anything));
    expect(
      await temp.list(recursive: true).where((entry) => entry is File).toList(),
      isEmpty,
    );
  });

  test('stalled download body times out and cleans partial bytes', () async {
    handler = (request) async {
      request.response.add([1]);
      await request.response.flush();
    };
    final bounded = HttpAppUpdateTransport(
      base: Uri.parse('http://127.0.0.1:${server.port}'),
      allowLocalhostForTests: true,
      temporaryDirectory: () async => temp,
      idleTimeout: const Duration(milliseconds: 200),
    );
    await expectLater(
      bounded.download(release(4), UpdateCancellation(), (_) {}),
      throwsA(isA<TimeoutException>()),
    );
    expect(
      await temp.list(recursive: true).where((entry) => entry is File).toList(),
      isEmpty,
    );
  });

  test('download follows allowlisted direct redirect without auth headers', () async {
    final cdn = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final cdnSub = cdn.listen((req) async {
      expect(req.headers.value(HttpHeaders.authorizationHeader), isNull);
      expect(req.headers.value(HttpHeaders.cookieHeader), isNull);
      req.response.contentLength = 4;
      req.response.add([9, 8, 7, 6]);
      await req.response.close();
    });
    addTearDown(() async {
      await cdnSub.cancel();
      await cdn.close(force: true);
    });
    var apiHits = 0;
    handler = (request) async {
      apiHits++;
      expect(request.uri.queryParameters['direct'], '1');
      request.response.statusCode = HttpStatus.temporaryRedirect;
      request.response.headers.set(
        HttpHeaders.locationHeader,
        'http://127.0.0.1:${cdn.port}/neighbordoor.apk',
      );
      await request.response.close();
    };
    final path = await transport.download(
      release(4),
      UpdateCancellation(),
      (_) {},
    );
    expect(apiHits, 1);
    expect(await File(path).readAsBytes(), [9, 8, 7, 6]);
    await transport.remove(path);
  });

  test('download rejects redirects to disallowed hosts without following', () async {
    var apiHits = 0;
    handler = (request) async {
      apiHits++;
      request.response.statusCode = HttpStatus.temporaryRedirect;
      request.response.headers.set(
        HttpHeaders.locationHeader,
        'https://evil.invalid/neighbordoor.apk',
      );
      await request.response.close();
    };
    await expectLater(
      transport.download(release(4), UpdateCancellation(), (_) {}),
      throwsA(isA<AppUpdateException>()),
    );
    expect(apiHits, 1);
  });
}
