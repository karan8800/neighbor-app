import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/features/updates/app_update_controller.dart';
import 'package:neighbor/features/updates/app_update_host.dart';
import 'package:neighbor/features/updates/app_update_io.dart';
import 'package:neighbor/features/updates/app_update_model.dart';
import 'package:neighbor/food/screens/profile_screen.dart';
import 'package:neighbor/food/theme.dart';

const _hash = 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa';

AppUpdateRelease _sampleRelease({int version = 9}) => AppUpdateRelease.parse({
  'available': true,
  'release': <String, Object?>{
    'schema_version': 1,
    'package_name': updatePackageName,
    'version_code': version,
    'version_name': '1.4.$version',
    'min_sdk': 26,
    'apk_sha256': _hash,
    'apk_size': 100,
    'certificate_sha256': _hash,
    'notes': 'Bug fixes',
    'download_path': '/v1/app-update/apk/123/456',
  },
})!;

class _Transport implements AppUpdateTransport {
  AppUpdateRelease? release = _sampleRelease();
  Completer<AppUpdateRelease?>? pending;
  int fetches = 0;

  @override
  Future<AppUpdateRelease?> fetch(UpdateCancellation cancellation) async {
    fetches++;
    cancellation.check();
    if (pending != null) return pending!.future;
    return release;
  }

  @override
  Future<String> download(
    AppUpdateRelease release,
    UpdateCancellation cancellation,
    void Function(int bytes) onProgress,
  ) async => '/tmp/update.apk';

  @override
  Future<void> remove(String path) async {}
}

class _Installer implements AppUpdateInstaller {
  @override
  Future<InstalledAppInfo> installedInfo() async => const InstalledAppInfo(
    versionCode: 8,
    versionName: '1.4.0',
    packageName: updatePackageName,
    certificateSha256: _hash,
    sdkInt: 35,
  );

  @override
  Future<bool> openInstallSettings() async => true;

  @override
  Future<String> verifyAndInstall(String path, AppUpdateRelease release) async => 'installer_opened';
}

class _Prefs implements AppUpdatePreferences {
  UpdateSnooze? value;

  @override
  Future<UpdateSnooze?> load() async => value;

  @override
  Future<void> save(UpdateSnooze value) async => this.value = value;
}

Widget _wrap(AppUpdateController controller, {Brightness brightness = Brightness.light, double textScale = 1.0}) => MaterialApp(
  theme: foodTheme(brightness),
  builder: (context, child) => MediaQuery(
    data: MediaQuery.of(context).copyWith(textScaler: TextScaler.linear(textScale)),
    child: AppUpdateHost(controller: controller, child: child!),
  ),
  home: const FoodProfileScreen(),
);

void main() {
  testWidgets('Update app row is hidden when no updater host is present', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    await tester.pumpWidget(MaterialApp(theme: foodTheme(Brightness.light), home: const FoodProfileScreen()));
    await tester.pumpAndSettle();

    expect(find.text('Log out'), findsOneWidget);
    expect(find.text('Update app'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('Update app fits 360dp phone in light, dark and 2.0x text scale', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    for (final (b, scale) in const [(Brightness.light, 1.0), (Brightness.dark, 1.0), (Brightness.light, 2.0)]) {
      final controller = AppUpdateController(transport: _Transport(), installer: _Installer(), preferences: _Prefs());
      try {
        await tester.pumpWidget(_wrap(controller, brightness: b, textScale: scale));
        await tester.pumpAndSettle();
        // Dismiss the initial banner so we inspect the Profile row directly.
        controller.later();
        await tester.pumpAndSettle();

        await tester.scrollUntilVisible(find.text('Update app'), 200, scrollable: find.byType(Scrollable).first);
        expect(find.text('Update app'), findsOneWidget);
        expect(find.text('Check for the latest version'), findsOneWidget);
        expect(find.text('Log out'), findsOneWidget);
        expect(tester.takeException(), isNull);
      } finally {
        await tester.pumpWidget(const SizedBox());
        controller.dispose();
      }
    }
  });

  testWidgets('Update app re-opens a snoozed update and shows progress while checking', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final transport = _Transport();
    final prefs = _Prefs();
    final controller = AppUpdateController(transport: transport, installer: _Installer(), preferences: prefs);
    try {
      await tester.pumpWidget(_wrap(controller));
      await tester.pumpAndSettle();
      expect(find.text('Update Now'), findsOneWidget);

      // Simulate user tapping Later to dismiss/snooze the update.
      await tester.tap(find.text('Later'));
      await tester.pumpAndSettle();
      expect(find.text('Update Now'), findsNothing);
      expect(prefs.value?.versionCode, 9);

      // Tapping Update app checks immediately, shows checking state, and ignores duplicate taps.
      final pending = Completer<AppUpdateRelease?>();
      transport.pending = pending;
      await tester.tap(find.text('Update app'));
      await tester.pump();
      expect(find.text('Checking for updates…'), findsOneWidget);
      expect(find.byType(CircularProgressIndicator), findsOneWidget);
      await tester.tap(find.text('Update app'), warnIfMissed: false);
      await tester.pump();
      expect(transport.fetches, 2);

      pending.complete(_sampleRelease());
      transport.pending = null;
      await tester.pumpAndSettle();
      expect(find.text('Update Now'), findsOneWidget);
      expect(find.text('Check for the latest version'), findsOneWidget);
      expect(tester.takeException(), isNull);
    } finally {
      await tester.pumpWidget(const SizedBox());
      controller.dispose();
    }
  });

  testWidgets('Update app reports when already on the latest version', (tester) async {
    tester.view.physicalSize = const Size(360, 720);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final transport = _Transport()..release = null;
    final controller = AppUpdateController(transport: transport, installer: _Installer(), preferences: _Prefs());
    try {
      await tester.pumpWidget(_wrap(controller));
      await tester.pumpAndSettle();
      expect(find.text('Update Now'), findsNothing);

      await tester.tap(find.text('Update app'));
      await tester.pumpAndSettle();
      expect(transport.fetches, 2);
      expect(find.text('You are using the latest available version.'), findsOneWidget);
      expect(find.text('Dismiss'), findsOneWidget);
      expect(tester.takeException(), isNull);
    } finally {
      await tester.pumpWidget(const SizedBox());
      controller.dispose();
    }
  });
}
