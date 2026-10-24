import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/features/updates/app_update_controller.dart';
import 'package:neighbor/features/updates/app_update_host.dart';
import 'package:neighbor/features/updates/app_update_io.dart';
import 'package:neighbor/features/updates/app_update_model.dart';

String get hash => 'a' * 64;

Map<String, Object?> metadata({int version = 9}) => {
  'available': true,
  'release': <String, Object?>{
    'schema_version': 1,
    'package_name': updatePackageName,
    'version_code': version,
    'version_name': '1.4.$version',
    'min_sdk': 26,
    'apk_sha256': hash,
    'apk_size': 100,
    'certificate_sha256': hash,
    'notes': 'An improvement',
    'download_path': '/v1/app-update/apk/123/456',
  },
};

InstalledAppInfo installed({
  int version = 8,
  int sdk = 35,
  String? certificate,
}) => InstalledAppInfo(
  versionCode: version,
  versionName: '1.4.0',
  packageName: updatePackageName,
  certificateSha256: certificate ?? hash,
  sdkInt: sdk,
);

class FakeTransport implements AppUpdateTransport {
  AppUpdateRelease? release = AppUpdateRelease.parse(metadata());
  Object? fetchError;
  Completer<String>? pendingDownload;
  Completer<AppUpdateRelease?>? pendingFetch;
  int fetches = 0;
  int downloads = 0;
  UpdateCancellation? token;
  final List<String> removed = [];

  @override
  Future<AppUpdateRelease?> fetch(UpdateCancellation cancellation) async {
    fetches++;
    cancellation.check();
    if (pendingFetch != null) return pendingFetch!.future;
    if (fetchError != null) throw fetchError!;
    return release;
  }

  @override
  Future<String> download(
    AppUpdateRelease release,
    UpdateCancellation cancellation,
    void Function(int bytes) onProgress,
  ) async {
    downloads++;
    token = cancellation;
    onProgress(50);
    return pendingDownload == null
        ? '/tmp/update.apk'
        : pendingDownload!.future;
  }

  @override
  Future<void> remove(String path) async => removed.add(path);
}

class FakeInstaller implements AppUpdateInstaller {
  InstalledAppInfo info = installed();
  String outcome = 'installer_opened';
  int installs = 0;
  int settingsOpened = 0;
  Object? installError;
  AppUpdateRelease? verified;

  @override
  Future<InstalledAppInfo> installedInfo() async => info;
  @override
  Future<bool> openInstallSettings() async {
    settingsOpened++;
    return true;
  }

  @override
  Future<String> verifyAndInstall(String path, AppUpdateRelease release) async {
    installs++;
    verified = release;
    if (installError != null) throw installError!;
    return outcome;
  }
}

class FakePreferences implements AppUpdatePreferences {
  UpdateSnooze? value;
  @override
  Future<UpdateSnooze?> load() async => value;
  @override
  Future<void> save(UpdateSnooze value) async => this.value = value;
}

void main() {
  group('release validation', () {
    test('accepts Unicode notes using the server code point limit', () {
      for (final notes in [
        '🚀' * 2000,
        'अ' * 2000,
        '${'a' * 1900}${'🚀' * 60}',
      ]) {
        final json = metadata();
        (json['release']! as Map<String, Object?>)['notes'] = notes;
        expect(AppUpdateRelease.parse(json)!.notes, notes);
      }
      final tooLong = metadata();
      (tooLong['release']! as Map<String, Object?>)['notes'] = '🚀' * 2001;
      expect(
        () => AppUpdateRelease.parse(tooLong),
        throwsA(isA<AppUpdateException>()),
      );
    });

    test(
      'available false is supported; newer compatible release is accepted',
      () {
        expect(AppUpdateRelease.parse({'available': false}), isNull);
        final candidate = AppUpdateRelease.parse(metadata())!;
        expect(candidate.canUpdate(installed()), isTrue);
        expect(candidate.canUpdate(installed(version: 9)), isFalse);
        expect(candidate.canUpdate(installed(version: 10)), isFalse);
        expect(candidate.canUpdate(installed(sdk: 25)), isFalse);
        expect(candidate.canUpdate(installed(certificate: 'b' * 64)), isFalse);
      },
    );

    for (final bad in <String, Object?>{
      'schema_version': 2,
      'version_code': '9',
      'version_name': '1.0\nforged',
      'min_sdk': 0,
      'apk_size': maxUpdateBytes + 1,
      'apk_sha256': 'broken',
      'certificate_sha256': 'broken',
      'package_name': 'com.other.app',
      'notes': 'x' * 2001,
    }.entries) {
      test('rejects invalid ${bad.key}', () {
        final json = metadata();
        (json['release']! as Map<String, Object?>)[bad.key] = bad.value;
        expect(
          () => AppUpdateRelease.parse(json),
          throwsA(isA<AppUpdateException>()),
        );
      });
    }
    for (final path in [
      'https://evil.test/app.apk',
      '//evil.test/app.apk',
      '/v1/app-update/apk/1/2?secret=x',
      '/v1/app-update/apk/../2',
      '/v1/app-update/apk/0/2',
      '/v1/app-update/apk/1/2#x',
      '/v1/app-update/apk/1/2%2f3',
    ]) {
      test('rejects noncanonical download path $path', () {
        final json = metadata();
        (json['release']! as Map<String, Object?>)['download_path'] = path;
        expect(
          () => AppUpdateRelease.parse(json),
          throwsA(isA<AppUpdateException>()),
        );
      });
    }
    test('rejects coercions and missing availability', () {
      for (final value in [
        null,
        <String, Object?>{},
        {'available': 1},
        {'available': 'true'},
      ]) {
        expect(
          () => AppUpdateRelease.parse(value),
          throwsA(isA<AppUpdateException>()),
        );
      }
    });
    test('a hash cannot include a trailing newline', () {
      final json = metadata();
      (json['release']! as Map<String, Object?>)['apk_sha256'] = '$hash\n';
      expect(
        () => AppUpdateRelease.parse(json),
        throwsA(isA<AppUpdateException>()),
      );
    });
  });

  late FakeTransport transport;
  late FakeInstaller installer;
  late FakePreferences preferences;
  late AppUpdateController controller;
  late DateTime now;
  setUp(() {
    now = DateTime.utc(2026, 10, 25);
    transport = FakeTransport();
    installer = FakeInstaller();
    preferences = FakePreferences();
    controller = AppUpdateController(
      transport: transport,
      installer: installer,
      preferences: preferences,
      clock: () => now,
    );
  });
  tearDown(() => controller.dispose());

  test(
    'startup and resume throttle metadata checks without interrupting the app',
    () async {
      await controller.start();
      expect(controller.phase, AppUpdatePhase.available);
      await controller.onResume();
      expect(transport.fetches, 1);
      now = now.add(const Duration(minutes: 16));
      await controller.onResume();
      expect(transport.fetches, 2);
    },
  );

  test(
    'automatic metadata failures are silent; manual failure offers a dismissible message',
    () async {
      transport.fetchError = StateError('network down');
      await controller.start();
      expect(controller.phase, AppUpdatePhase.hidden);
      await controller.check(force: true, manual: true);
      expect(controller.phase, AppUpdatePhase.information);
      expect(controller.message, contains('try again'));
    },
  );

  test(
    'Later persists a per-version 24-hour snooze and a newer version bypasses it',
    () async {
      await controller.start();
      controller.later();
      expect(preferences.value?.versionCode, 9);
      expect(preferences.value?.until, now.add(const Duration(hours: 24)));
      await controller.check(force: true);
      expect(controller.phase, AppUpdatePhase.hidden);
      transport.release = AppUpdateRelease.parse(metadata(version: 10));
      await controller.check(force: true);
      expect(controller.phase, AppUpdatePhase.available);
      expect(controller.release?.versionCode, 10);
    },
  );

  test(
    'snooze survives a fresh controller and expires on next resume',
    () async {
      preferences.value = UpdateSnooze(9, now.add(const Duration(hours: 1)));
      await controller.start();
      expect(controller.phase, AppUpdatePhase.hidden);
      now = now.add(const Duration(hours: 2));
      await controller.onResume();
      expect(controller.phase, AppUpdatePhase.available);
    },
  );

  test('manual check overrides Later', () async {
    await controller.start();
    controller.later();
    await controller.check(force: true, manual: true);
    expect(controller.phase, AppUpdatePhase.available);
  });

  for (final outcome in ['failure', 'no update', 'snoozed update']) {
    test('manual tap joins a pending resume check: $outcome', () async {
      await controller.start();
      controller.later();
      now = now.add(const Duration(minutes: 16));
      transport.pendingFetch = Completer<AppUpdateRelease?>();
      final automatic = controller.onResume();
      await Future<void>.delayed(Duration.zero);
      expect(transport.fetches, 2);
      var manualFinished = false;
      final manual = controller.check(force: true, manual: true).then((_) {
        manualFinished = true;
      });
      await Future<void>.delayed(Duration.zero);
      expect(manualFinished, isFalse);
      if (outcome == 'failure') {
        transport.pendingFetch!.completeError(StateError('Network down'));
      } else {
        transport.pendingFetch!.complete(
          outcome == 'no update' ? null : transport.release,
        );
      }
      await Future.wait([automatic, manual]);
      expect(manualFinished, isTrue);
      expect(transport.fetches, 2);
      expect(controller.checking, isFalse);
      expect(
        controller.phase,
        outcome == 'snoozed update'
            ? AppUpdatePhase.available
            : AppUpdatePhase.information,
      );
      if (outcome == 'failure') {
        expect(controller.message, contains('try again'));
      }
      if (outcome == 'no update') {
        expect(controller.message, contains('latest'));
      }
    });
  }

  test(
    'repeated taps produce one download and one native verification',
    () async {
      await controller.start();
      transport.pendingDownload = Completer<String>();
      final first = controller.updateNow();
      await Future<void>.delayed(Duration.zero);
      await controller.updateNow();
      expect(transport.downloads, 1);
      transport.pendingDownload!.complete('/tmp/update.apk');
      await first;
      expect(installer.installs, 1);
      expect(installer.verified?.apkSha256, hash);
      expect(controller.phase, AppUpdatePhase.installerOpened);
      expect(controller.message, contains('Finish'));
    },
  );

  test('withdrawn release is rechecked before downloading', () async {
    await controller.start();
    transport.release = null;
    await controller.updateNow();
    expect(transport.downloads, 0);
    expect(installer.installs, 0);
    expect(controller.phase, AppUpdatePhase.information);
  });

  test(
    'replacement release uses fresh metadata for native verification',
    () async {
      await controller.start();
      transport.release = AppUpdateRelease.parse(metadata(version: 10));
      await controller.updateNow();
      expect(installer.verified?.versionCode, 10);
      expect(controller.release?.versionCode, 10);
    },
  );

  test(
    'permission settings and installer both require explicit actions',
    () async {
      installer.outcome = 'permission_required';
      await controller.start();
      await controller.updateNow();
      expect(controller.phase, AppUpdatePhase.permission);
      expect(installer.settingsOpened, 0);
      await controller.enableInstalls();
      expect(installer.settingsOpened, 1);
      await controller.onResume();
      expect(controller.phase, AppUpdatePhase.ready);
      expect(installer.installs, 1);
      installer.outcome = 'installer_opened';
      await controller.updateNow();
      expect(installer.installs, 2);
      expect(transport.downloads, 1);
    },
  );

  test(
    'a replaced APK is downloaded again instead of reusing the cached file',
    () async {
      installer.outcome = 'permission_required';
      await controller.start();
      await controller.updateNow();
      final replacement = metadata();
      (replacement['release']! as Map<String, Object?>)['apk_sha256'] =
          'b' * 64;
      transport.release = AppUpdateRelease.parse(replacement);
      await controller.updateNow();
      expect(transport.downloads, 2);
      expect(installer.verified?.apkSha256, 'b' * 64);
      expect(transport.removed, ['/tmp/update.apk']);
    },
  );

  test(
    'returning after installer cancellation offers retry without claiming success',
    () async {
      await controller.start();
      await controller.updateNow();
      await controller.onResume();
      expect(controller.phase, AppUpdatePhase.ready);
      expect(installer.installs, 1);
      installer.info = installed(version: 9);
      await controller.onResume();
      expect(controller.phase, AppUpdatePhase.hidden);
      expect(transport.removed, ['/tmp/update.apk']);
    },
  );

  test('failed native integrity check discards APK and can retry', () async {
    installer.installError = const AppUpdateException('Verification failed');
    await controller.start();
    await controller.updateNow();
    expect(controller.phase, AppUpdatePhase.error);
    expect(transport.removed, ['/tmp/update.apk']);
    installer.installError = null;
    await controller.updateNow();
    expect(transport.downloads, 2);
    expect(controller.phase, AppUpdatePhase.installerOpened);
  });

  test(
    'cancel ignores late completed download and never starts installation',
    () async {
      await controller.start();
      transport.pendingDownload = Completer<String>();
      final operation = controller.updateNow();
      await Future<void>.delayed(Duration.zero);
      controller.cancelDownload();
      expect(transport.token?.cancelled, isTrue);
      transport.pendingDownload!.complete('/tmp/cancelled.apk');
      await operation;
      expect(installer.installs, 0);
      expect(transport.removed, ['/tmp/cancelled.apk']);
      expect(controller.phase, AppUpdatePhase.available);
    },
  );

  test(
    'disposing during download prevents installation and disposes late files',
    () async {
      final disposable = AppUpdateController(
        transport: transport,
        installer: installer,
        preferences: preferences,
      );
      await disposable.start();
      transport.pendingDownload = Completer<String>();
      final operation = disposable.updateNow();
      await Future<void>.delayed(Duration.zero);
      disposable.dispose();
      expect(transport.token?.cancelled, isTrue);
      transport.pendingDownload!.complete('/tmp/disposed.apk');
      await operation;
      expect(installer.installs, 0);
      expect(transport.removed, ['/tmp/disposed.apk']);
    },
  );

  testWidgets(
    'Later restores the prompt after 24 hours while the app stays open',
    (tester) async {
      await controller.start();
      controller.later();
      expect(controller.phase, AppUpdatePhase.hidden);
      now = now.add(const Duration(hours: 24));
      await tester.pump(const Duration(hours: 24));
      await tester.pumpAndSettle();
      expect(controller.phase, AppUpdatePhase.available);
    },
  );

  testWidgets(
    'bottom update actions fit 360dp, dark mode and large text on login',
    (tester) async {
      await tester.binding.setSurfaceSize(const Size(360, 760));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      for (final brightness in [Brightness.light, Brightness.dark]) {
        await tester.pumpWidget(
          MaterialApp(
            theme: ThemeData(brightness: brightness),
            builder: (context, child) => MediaQuery(
              data: MediaQuery.of(
                context,
              ).copyWith(textScaler: const TextScaler.linear(1.8)),
              child: AppUpdateHost(controller: controller, child: child!),
            ),
            home: const Scaffold(body: Center(child: Text('Login'))),
          ),
        );
        await tester.pumpAndSettle();
        expect(find.text('Login'), findsOneWidget);
        expect(find.text('Update Now'), findsOneWidget);
        expect(find.text('Later'), findsOneWidget);
        expect(tester.takeException(), isNull);
      }
    },
  );

  testWidgets(
    'keyboard hides the banner; pushed routes can manually check updates',
    (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          builder: (context, child) => MediaQuery(
            data: MediaQuery.of(
              context,
            ).copyWith(viewInsets: const EdgeInsets.only(bottom: 300)),
            child: AppUpdateHost(controller: controller, child: child!),
          ),
          home: Builder(
            builder: (context) => Scaffold(
              body: TextButton(
                onPressed: () => unawaited(AppUpdateHost.checkNow(context)),
                child: const Text('Check'),
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('Update Now'), findsNothing);
      await tester.tap(find.text('Check'));
      await tester.pumpAndSettle();
      expect(transport.fetches, 2);
      expect(tester.takeException(), isNull);
    },
  );
}
