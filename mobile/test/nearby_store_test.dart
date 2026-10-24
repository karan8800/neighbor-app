import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/core/api.dart';
import 'package:neighbor/core/models.dart';
import 'package:neighbor/core/store.dart';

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
  _Response(this.body);
  final Map<String, Object?> body;
  @override
  int get statusCode => 200;
  @override
  StreamSubscription<List<int>> listen(
    void Function(List<int>)? onData, {
    Function? onError,
    void Function()? onDone,
    bool? cancelOnError,
  }) => Stream<List<int>>.value(utf8.encode(jsonEncode(body))).listen(
    onData,
    onError: onError,
    onDone: onDone,
    cancelOnError: cancelOnError,
  );
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _Request implements HttpClientRequest {
  _Request(this.response);
  final Future<Map<String, Object?>> response;
  @override
  final _Headers headers = _Headers();
  @override
  set contentLength(int value) {}
  @override
  void add(List<int> data) {}
  @override
  Future<HttpClientResponse> close() async => _Response(await response);
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _Client implements HttpClient {
  final responses = <Completer<Map<String, Object?>>>[];
  final requests = <({String method, Uri uri, _Request request})>[];
  Completer<Map<String, Object?>> enqueue() {
    final response = Completer<Map<String, Object?>>();
    responses.add(response);
    return response;
  }

  @override
  set connectionTimeout(Duration? value) {}
  @override
  set idleTimeout(Duration value) {}
  @override
  set userAgent(String? value) {}
  @override
  Future<HttpClientRequest> openUrl(String method, Uri url) async {
    final request = _Request(responses[requests.length].future);
    requests.add((method: method, uri: url, request: request));
    return request;
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

Map<String, Object?> _me(
  int revision, {
  String area = 'Saved area',
  double lat = 28.6,
}) => {
  'id': 'member',
  'nick': 'Member',
  'area': 'Saved home',
  'lat': 28.6,
  'lng': 77.2,
  'nearby': {
    'context': 'private-context',
    'revision': revision,
    'mode': 'manual',
    'source': 'manual',
    'area': area,
    'lat': lat,
    'lng': 77.2,
  },
};

Map<String, Object?> _post(String id) => {
  'id': id,
  'by': 'neighbor',
  'kind': 'sell',
  'status': 'open',
  'title': 'A useful item',
  'lat': 28.6,
  'lng': 77.2,
};

Map<String, Object?> _feed(
  int revision,
  String postId, {
  String area = 'Saved area',
  double lat = 28.6,
}) => {
  'me': _me(revision, area: area, lat: lat),
  'posts': [_post(postId)],
};

void main() {
  testWidgets(
    'real store rejects old-area feed and obsolete ACKs while keeping posts until refetch',
    (tester) async {
      // This file runs in its own isolate. Install the HTTP boundary before the
      // first Api.instance access so the actual store and API logic are exercised.
      final client = _Client();
      const storage = MethodChannel(
        'plugins.it_nomads.com/flutter_secure_storage',
      );
      tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
        storage,
        (_) async => null,
      );
      await HttpOverrides.runZoned(() async {
        final store = AppStore.instance;
        final api = Api.instance;
        api.token = 'session-A';
        store.phase =
            AppPhase.live; // Avoid starting unrelated sockets/polling.
        store.me = Me.parse(_me(1));
        final kept = Post.parse(_post('kept-post'))!;
        store.posts = {kept.id: kept};
        final oldFeed = client.enqueue();
        final freshFeed = client.enqueue();
        final staleAfterAck = client.enqueue();
        final secondFreshFeed = client.enqueue();
        final logoutReply = client.enqueue();
        try {
          final oldRefresh = store.refresh();
          await tester.pump();
          expect(client.requests, hasLength(1));
          final next = Me.parse(_me(2, area: 'Travel area', lat: 19));
          expect(store.applyNearbyMe('session-A', next), isTrue);
          expect(store.posts['kept-post'], same(kept));
          await tester
              .pump(); // The ACK schedules refresh while the old request is busy.

          oldFeed.complete(_feed(1, 'old-area-post'));
          await tester.pump();
          await oldRefresh;
          expect(store.me.nearby.revision, 2);
          expect(store.me.area, 'Travel area');
          expect(store.posts.keys, ['kept-post']);
          await tester.pump(const Duration(milliseconds: 150));
          expect(client.requests, hasLength(2));
          expect(store.posts.keys, ['kept-post']);
          freshFeed.complete(
            _feed(2, 'fresh-post', area: 'Travel area', lat: 19),
          );
          await tester.pump();
          expect(store.posts.keys, ['fresh-post']);
          expect(store.me.savedLat, 28.6);
          expect(store.me.lat, 19);

          // Also reject an older revision requested AFTER the ACK, where the
          // request generation is current and only the revision guard protects it.
          final staleRefresh = store.refresh();
          await tester.pump();
          staleAfterAck.complete(_feed(1, 'stale-post'));
          await tester.pump();
          await staleRefresh;
          expect(store.me.nearby.revision, 2);
          expect(store.posts.keys, ['fresh-post']);
          await tester.pump(const Duration(milliseconds: 150));
          expect(client.requests, hasLength(4));
          secondFreshFeed.complete(
            _feed(2, 'fresh-post', area: 'Travel area', lat: 19),
          );
          await tester.pump();

          final acknowledged = store.me;
          final posts = store.posts;
          expect(store.applyNearbyMe('old-session', Me.parse(_me(3))), isFalse);
          expect(store.applyNearbyMe('session-A', Me.parse(_me(1))), isFalse);
          expect(store.me, same(acknowledged));
          expect(store.posts, same(posts));

          final loggingOut = store.logout();
          expect(store.nearbyEnabled, isFalse);
          expect(
            api.token,
            'session-A',
          ); // The network logout is still pending.
          expect(store.applyNearbyMe('session-A', Me.parse(_me(3))), isFalse);
          expect(store.me, same(acknowledged));
          expect(store.posts, same(posts));
          await tester.pump();
          expect(client.requests.map((r) => '${r.method} ${r.uri.path}'), [
            'GET /v1/feed',
            'GET /v1/feed',
            'GET /v1/feed',
            'GET /v1/feed',
            'POST /v1/auth/logout',
          ]);
          expect(
            client.requests.map(
              (r) => r.request.headers.values[HttpHeaders.authorizationHeader],
            ),
            everyElement('Bearer session-A'),
          );
          logoutReply.complete({});
          await tester.pump();
          await loggingOut;
          expect(api.token, isNull);
          expect(store.phase, AppPhase.loggedOut);
          expect(store.posts, isEmpty);
        } finally {
          final cleanup = store.logout(tellServer: false);
          for (final response in client.responses) {
            if (!response.isCompleted) response.complete({});
          }
          await tester.pump();
          await cleanup;
        }
      }, createHttpClient: (_) => client);
      tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
        storage,
        null,
      );
    },
  );
}
