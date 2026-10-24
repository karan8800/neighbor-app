import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

import 'app_update_io.dart';
import 'app_update_model.dart';

enum AppUpdatePhase {
  hidden,
  available,
  downloading,
  verifying,
  permission,
  ready,
  installerOpened,
  error,
  information,
}

class AppUpdateController extends ChangeNotifier {
  AppUpdateController({
    required this.transport,
    required this.installer,
    required this.preferences,
    DateTime Function()? clock,
  }) : _clock = clock ?? DateTime.now;

  final AppUpdateTransport transport;
  final AppUpdateInstaller installer;
  final AppUpdatePreferences preferences;
  final DateTime Function() _clock;
  AppUpdatePhase phase = AppUpdatePhase.hidden;
  AppUpdateRelease? release;
  String? message;
  int downloadedBytes = 0;
  bool checking = false;
  bool _disposed = false;
  bool _started = false;
  bool _operation = false;
  int _generation = 0;
  DateTime? _lastCheck;
  UpdateSnooze? _snooze;
  Timer? _snoozeTimer;
  UpdateCancellation? _cancellation;
  String? _downloadedPath;
  Future<void>? _initialization;
  Completer<void>? _checkCompleted;
  bool _manualChecking = false;

  bool get busy => _operation;
  bool get visible => phase != AppUpdatePhase.hidden;
  double get progress => release == null
      ? 0
      : (downloadedBytes / release!.apkSize).clamp(0, 1).toDouble();

  Future<void> start() => _initialization ??= _start();

  Future<void> _start() async {
    if (_started || _disposed) return;
    _started = true;
    _snooze = await preferences.load();
    if (_disposed) return;
    await check();
  }

  bool _current(int generation) => !_disposed && generation == _generation;

  void _emit() {
    if (!_disposed) notifyListeners();
  }

  void _discardDownload() {
    final path = _downloadedPath;
    _downloadedPath = null;
    if (path != null) unawaited(transport.remove(path));
  }

  bool _snoozed(AppUpdateRelease candidate) {
    final snooze = _snooze;
    if (snooze == null || snooze.versionCode != candidate.versionCode) {
      return false;
    }
    final remaining = snooze.until.difference(_clock());
    return remaining > Duration.zero && remaining <= const Duration(hours: 24);
  }

  void _scheduleSnooze() {
    _snoozeTimer?.cancel();
    final candidate = release;
    if (candidate == null || !_snoozed(candidate)) return;
    _snoozeTimer = Timer(_snooze!.until.difference(_clock()), () {
      if (!_disposed) unawaited(check(force: true));
    });
  }

  Future<void> check({bool force = false, bool manual = false}) async {
    if (_disposed || _operation) return;
    if (checking) {
      // A manual tap promotes an in-flight resume check instead of losing its feedback.
      _manualChecking = _manualChecking || manual;
      await _checkCompleted?.future;
      return;
    }
    final now = _clock();
    if (!force &&
        _lastCheck != null &&
        now.difference(_lastCheck!) >= Duration.zero &&
        now.difference(_lastCheck!) < const Duration(minutes: 15)) {
      return;
    }
    final generation = ++_generation;
    final cancellation = UpdateCancellation();
    final completed = Completer<void>();
    _checkCompleted = completed;
    _manualChecking = manual;
    _cancellation = cancellation;
    checking = true;
    _lastCheck = now;
    _emit();
    try {
      final installed = await installer.installedInfo();
      if (!_current(generation)) return;
      final candidate = await transport.fetch(cancellation);
      if (!_current(generation)) return;
      if (candidate == null || !candidate.canUpdate(installed)) {
        release = null;
        phase = _manualChecking
            ? AppUpdatePhase.information
            : AppUpdatePhase.hidden;
        message =
            candidate != null && candidate.versionCode > installed.versionCode
            ? 'This release is not compatible with this installed app or Android version.'
            : 'You are using the latest available version.';
        _discardDownload();
      } else {
        final same = release?.sameArtifact(candidate) ?? false;
        release = candidate;
        if (!same) {
          _discardDownload();
        }
        if (!_manualChecking && _snoozed(candidate)) {
          phase = AppUpdatePhase.hidden;
          _scheduleSnooze();
        } else {
          phase = _downloadedPath == null
              ? AppUpdatePhase.available
              : AppUpdatePhase.ready;
          message = null;
        }
      }
    } on Object {
      if (_current(generation) && _manualChecking) {
        phase = AppUpdatePhase.information;
        message =
            'Could not check for updates. Your app is still available. Please try again later.';
      }
      // Automatic checks never block login, browsing, or existing app work.
    } finally {
      if (_current(generation)) {
        checking = false;
        _manualChecking = false;
        _cancellation = null;
        _emit();
      }
      if (identical(_checkCompleted, completed)) _checkCompleted = null;
      completed.complete();
    }
  }

  Future<void> updateNow() async {
    if (_disposed || _operation || checking || release == null) return;
    _operation = true;
    final generation = ++_generation;
    final cancellation = UpdateCancellation();
    _cancellation = cancellation;
    phase = AppUpdatePhase.downloading;
    message = 'Checking the latest release…';
    downloadedBytes = 0;
    _emit();
    try {
      // Refetch before every retry/install so a withdrawn or replaced release cannot be installed from stale UI.
      final installed = await installer.installedInfo();
      final latest = await transport.fetch(cancellation);
      if (!_current(generation)) return;
      if (latest == null || !latest.canUpdate(installed)) {
        release = null;
        phase = AppUpdatePhase.information;
        message =
            'This update is no longer available for your app. Please check again later.';
        _discardDownload();
        return;
      }
      if (!latest.sameArtifact(release!)) {
        _discardDownload();
      }
      release = latest;
      message = 'Downloading update…';
      _emit();
      if (_downloadedPath == null) {
        final path = await transport.download(latest, cancellation, (bytes) {
          if (_current(generation) && !cancellation.cancelled) {
            downloadedBytes = bytes;
            _emit();
          }
        });
        if (!_current(generation)) {
          unawaited(transport.remove(path));
          return;
        }
        _downloadedPath = path;
      }
      cancellation.check();
      phase = AppUpdatePhase.verifying;
      message = 'Checking update security…';
      _emit();
      final result = await installer.verifyAndInstall(_downloadedPath!, latest);
      if (!_current(generation)) return;
      if (result == 'permission_required') {
        phase = AppUpdatePhase.permission;
        message =
            'Allow NeighborDoor to request app installs in Android settings, then return here.';
      } else if (result == 'installer_opened') {
        phase = AppUpdatePhase.installerOpened;
        message =
            'Finish the update in the Android installer. You can retry if you cancelled it.';
      } else {
        throw const AppUpdateException(
          'Android could not open the update installer.',
        );
      }
    } on Object catch (error) {
      if (_current(generation)) {
        _discardDownload();
        phase = AppUpdatePhase.error;
        message = _friendlyError(error);
      }
    } finally {
      if (_current(generation)) {
        _operation = false;
        _cancellation = null;
        _emit();
      }
    }
  }

  Future<void> enableInstalls() async {
    if (_disposed || _operation || phase != AppUpdatePhase.permission) return;
    _operation = true;
    _emit();
    try {
      final opened = await installer.openInstallSettings();
      if (_disposed) return;
      phase = AppUpdatePhase.ready;
      message = opened
          ? 'After allowing installs, tap Install update to continue.'
          : 'Android settings could not be opened. Try Install update again.';
    } on Object {
      if (!_disposed) {
        message = 'Android settings could not be opened. Please try again.';
      }
    } finally {
      if (!_disposed) {
        _operation = false;
        _emit();
      }
    }
  }

  Future<void> onResume() async {
    if (_disposed || _operation) return;
    if (phase == AppUpdatePhase.permission ||
        phase == AppUpdatePhase.installerOpened ||
        phase == AppUpdatePhase.ready) {
      // Returning from settings/installer only refreshes state; installation always needs another tap.
      await check(force: true);
    } else {
      await check();
    }
  }

  void cancelDownload() {
    if (_disposed || phase != AppUpdatePhase.downloading) return;
    ++_generation;
    _cancellation?.cancel();
    _cancellation = null;
    _operation = false;
    phase = AppUpdatePhase.available;
    message = 'Download cancelled. You can update later.';
    downloadedBytes = 0;
    _emit();
  }

  void later() {
    if (_disposed || _operation) return;
    final candidate = release;
    if (candidate != null) {
      final snooze = UpdateSnooze(
        candidate.versionCode,
        _clock().add(const Duration(hours: 24)),
      );
      _snooze = snooze;
      unawaited(preferences.save(snooze));
      _scheduleSnooze();
    }
    phase = AppUpdatePhase.hidden;
    _emit();
  }

  @override
  void dispose() {
    _disposed = true;
    ++_generation;
    _snoozeTimer?.cancel();
    _cancellation?.cancel();
    // An Android installer may still be reading the APK. Do not delete that file here.
    super.dispose();
  }
}

String _friendlyError(Object error) {
  if (error is AppUpdateException) return error.message;
  if (error is PlatformException) {
    return 'Android could not verify or install this update. Please retry or contact support.';
  }
  return 'The update did not finish. Check your connection and free storage, then retry.';
}
