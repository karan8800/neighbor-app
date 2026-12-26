import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:path_provider/path_provider.dart';

import 'app_update_model.dart';

class UpdateCancellation {
  bool cancelled = false;
  void Function()? _abort;
  void cancel() {
    cancelled = true;
    _abort?.call();
  }

  void check() {
    if (cancelled) throw const AppUpdateException('Download cancelled.');
  }
}

abstract interface class AppUpdateTransport {
  Future<AppUpdateRelease?> fetch(UpdateCancellation cancellation);
  Future<String> download(
    AppUpdateRelease release,
    UpdateCancellation cancellation,
    void Function(int bytes) onProgress,
  );
  Future<void> remove(String path);
}

class HttpAppUpdateTransport implements AppUpdateTransport {
  HttpAppUpdateTransport({
    required Uri base,
    this.metadataPath = '/v1/app-update',
    this.packageName = updatePackageName,
    this.allowLocalhostForTests = false,
    this.metadataTimeout = const Duration(seconds: 15),
    this.downloadTimeout = const Duration(minutes: 15),
    this.idleTimeout = const Duration(seconds: 30),
    Future<Directory> Function()? temporaryDirectory,
  }) : _base = base,
       _temporaryDirectory = temporaryDirectory ?? getTemporaryDirectory;

  final Uri _base;
  final String metadataPath;
  final String packageName;
  final bool allowLocalhostForTests;
  final Duration metadataTimeout;
  final Duration downloadTimeout;
  final Duration idleTimeout;
  final Future<Directory> Function() _temporaryDirectory;

  Uri _uri(String path) {
    final local =
        allowLocalhostForTests &&
        {'localhost', '127.0.0.1', '::1'}.contains(_base.host) &&
        _base.scheme == 'http';
    if ((_base.scheme != 'https' && !local) ||
        _base.host.isEmpty ||
        _base.userInfo.isNotEmpty ||
        _base.hasQuery ||
        _base.hasFragment ||
        (_base.path.isNotEmpty && _base.path != '/')) {
      throw const AppUpdateException(
        'Updates need a secure server connection.',
      );
    }
    return _base.replace(path: path);
  }

  Future<T> _request<T>(
    UpdateCancellation cancellation,
    Duration timeout,
    Future<T> Function(HttpClient client) action,
  ) async {
    cancellation.check();
    final client = HttpClient()
      ..connectionTimeout = metadataTimeout
      ..autoUncompress = false;
    cancellation._abort = () => client.close(force: true);
    try {
      return await action(client).timeout(
        timeout,
        onTimeout: () {
          cancellation.cancel();
          throw const AppUpdateException(
            'The update connection timed out. Please retry.',
          );
        },
      );
    } finally {
      cancellation._abort = null;
      client.close(force: true);
    }
  }

  Future<HttpClientResponse> _response(HttpClient client, Uri uri) async {
    final request = await client.getUrl(uri);
    request.followRedirects = false;
    request.headers.set(HttpHeaders.acceptEncodingHeader, 'identity');
    final response = await request.close();
    if (response.statusCode != HttpStatus.ok) {
      throw const AppUpdateException(
        'The update could not be downloaded. Please retry later.',
      );
    }
    if (response.headers.value(HttpHeaders.contentEncodingHeader) != null &&
        response.headers.value(HttpHeaders.contentEncodingHeader) !=
            'identity') {
      throw const AppUpdateException('The update response is not supported.');
    }
    return response;
  }

  bool _allowedDirectAssetUri(Uri uri) {
    final local =
        allowLocalhostForTests &&
        {'localhost', '127.0.0.1', '::1'}.contains(uri.host) &&
        uri.scheme == 'http';
    if (local) return uri.userInfo.isEmpty && !uri.hasFragment;
    if (uri.scheme != 'https' ||
        uri.userInfo.isNotEmpty ||
        uri.hasFragment ||
        (uri.hasPort && uri.port != 443)) {
      return false;
    }
    return const {
      'release-assets.githubusercontent.com',
      'objects.githubusercontent.com',
      'github-releases.githubusercontent.com',
    }.contains(uri.host.toLowerCase());
  }

  Future<HttpClientResponse> _directDownloadResponse(
    HttpClient client,
    Uri start,
  ) async {
    var current = start;
    for (var hops = 0; ; hops++) {
      final request = await client.getUrl(current);
      request.followRedirects = false;
      request.headers.set(HttpHeaders.acceptEncodingHeader, 'identity');
      final response = await request.close();
      final status = response.statusCode;
      if (const {301, 302, 303, 307, 308}.contains(status)) {
        final location = response.headers.value(HttpHeaders.locationHeader);
        await response.drain<void>();
        if (hops >= 3 || location == null || location.trim().isEmpty) {
          throw const AppUpdateException(
            'The update could not be downloaded. Please retry later.',
          );
        }
        final target = Uri.tryParse(location.trim());
        if (target == null ||
            !target.hasScheme ||
            !_allowedDirectAssetUri(target)) {
          throw const AppUpdateException(
            'The update redirect is not allowed.',
          );
        }
        current = target;
        continue;
      }
      if (status != HttpStatus.ok) {
        throw const AppUpdateException(
          'The update could not be downloaded. Please retry later.',
        );
      }
      if (response.headers.value(HttpHeaders.contentEncodingHeader) != null &&
          response.headers.value(HttpHeaders.contentEncodingHeader) !=
              'identity') {
        throw const AppUpdateException('The update response is not supported.');
      }
      return response;
    }
  }

  @override
  Future<AppUpdateRelease?> fetch(UpdateCancellation cancellation) =>
      _request(cancellation, metadataTimeout, (client) async {
        final response = await _response(client, _uri(metadataPath));
        const limit = 16 * 1024;
        if (response.contentLength > limit) {
          throw const AppUpdateException('The update details are too large.');
        }
        final bytes = <int>[];
        await for (final chunk in response.timeout(idleTimeout)) {
          cancellation.check();
          if (bytes.length + chunk.length > limit) {
            throw const AppUpdateException('The update details are too large.');
          }
          bytes.addAll(chunk);
        }
        return AppUpdateRelease.parse(
          jsonDecode(utf8.decode(bytes)),
          packageName: packageName,
        );
      });

  @override
  Future<String> download(
    AppUpdateRelease release,
    UpdateCancellation cancellation,
    void Function(int bytes) onProgress,
  ) => _request(cancellation, downloadTimeout, (client) async {
    final directUri = _uri(
      release.downloadPath,
    ).replace(queryParameters: const {'direct': '1'});
    final response = await _directDownloadResponse(client, directUri);
    if (response.contentLength != -1 &&
        response.contentLength != release.apkSize) {
      throw const AppUpdateException(
        'The update size changed. Please check for updates again.',
      );
    }
    final temp = await _temporaryDirectory();
    final root = await Directory(
      '${temp.path}/updates',
    ).create(recursive: true);
    await _removeOldAttempts(root);
    // Each attempt owns its directory, so cancelled writes cannot race a retry.
    final dir = await root.createTemp('download-');
    final partial = File(
      '${dir.path}/update-${release.versionCode}-${release.apkSha256}.part',
    );
    RandomAccessFile? output;
    var retained = false;
    try {
      cancellation.check();
      output = await partial.open(mode: FileMode.writeOnly);
      var received = 0;
      await for (final chunk in response.timeout(idleTimeout)) {
        cancellation.check();
        received += chunk.length;
        if (received > release.apkSize || received > maxUpdateBytes) {
          throw const AppUpdateException(
            'The update download is larger than expected.',
          );
        }
        await output.writeFrom(chunk);
        onProgress(received);
      }
      cancellation.check();
      if (received != release.apkSize) {
        throw const AppUpdateException(
          'The download was interrupted. Please retry.',
        );
      }
      await output.flush();
      await output.close();
      output = null;
      final complete = await partial.rename(
        partial.path.replaceFirst(RegExp(r'\.part$'), '.apk'),
      );
      cancellation.check();
      retained = true;
      return complete.path;
    } finally {
      await output?.close();
      if (!retained && await dir.exists()) await dir.delete(recursive: true);
    }
  });

  Future<void> _removeOldAttempts(Directory root) async {
    try {
      final oldest = DateTime.now().subtract(const Duration(hours: 24));
      await for (final entry in root.list(followLinks: false)) {
        if (entry is! Directory ||
            !entry.path
                .split(Platform.pathSeparator)
                .last
                .startsWith('download-')) {
          continue;
        }
        if ((await entry.stat()).modified.isBefore(oldest)) {
          await entry.delete(recursive: true);
        }
      }
    } on FileSystemException {
      // Cleanup is best effort and never touches another feature's storage.
    }
  }

  @override
  Future<void> remove(String path) async {
    try {
      final file = File(path);
      if (await file.exists()) await file.delete();
      if (await file.parent.exists() && await file.parent.list().isEmpty) {
        await file.parent.delete();
      }
    } on FileSystemException {
      // Temporary storage is also reclaimed by Android.
    }
  }
}

abstract interface class AppUpdateInstaller {
  Future<InstalledAppInfo> installedInfo();
  Future<String> verifyAndInstall(String path, AppUpdateRelease release);
  Future<bool> openInstallSettings();
}

class AndroidAppUpdateInstaller implements AppUpdateInstaller {
  static const _channel = MethodChannel('neighbor/app_updates');

  @override
  Future<InstalledAppInfo> installedInfo() async {
    final result = await _channel
        .invokeMapMethod<Object?, Object?>('getInstalledInfo')
        .timeout(const Duration(seconds: 10));
    if (result == null) {
      throw const AppUpdateException('Device update details are unavailable.');
    }
    return InstalledAppInfo.parse(result);
  }

  @override
  Future<String> verifyAndInstall(String path, AppUpdateRelease release) async {
    final result = await _channel.invokeMethod<String>('verifyAndInstall', {
      'path': path,
      'version_code': release.versionCode,
      'apk_sha256': release.apkSha256,
      'apk_size': release.apkSize,
      'certificate_sha256': release.certificateSha256,
    });
    if (result != 'installer_opened' && result != 'permission_required') {
      throw const AppUpdateException(
        'Android could not open the update installer.',
      );
    }
    return result!;
  }

  @override
  Future<bool> openInstallSettings() async =>
      await _channel
          .invokeMethod<bool>('openInstallSettings')
          .timeout(const Duration(seconds: 10)) ??
      false;
}

class UpdateSnooze {
  const UpdateSnooze(this.versionCode, this.until);
  final int versionCode;
  final DateTime until;
}

abstract interface class AppUpdatePreferences {
  Future<UpdateSnooze?> load();
  Future<void> save(UpdateSnooze value);
}

class FileAppUpdatePreferences implements AppUpdatePreferences {
  FileAppUpdatePreferences({Future<Directory> Function()? supportDirectory})
    : _supportDirectory = supportDirectory ?? getApplicationSupportDirectory;

  final Future<Directory> Function() _supportDirectory;
  Future<void> _saving = Future<void>.value();
  Future<File> _file() async =>
      File('${(await _supportDirectory()).path}/app-update-snooze.json');

  @override
  Future<UpdateSnooze?> load() async {
    try {
      final file = await _file();
      if (!await file.exists() || await file.length() > 1024) return null;
      final value = jsonDecode(await file.readAsString());
      if (value is! Map<String, Object?> ||
          value['version'] is! int ||
          value['until'] is! int) {
        return null;
      }
      return UpdateSnooze(
        value['version']! as int,
        DateTime.fromMillisecondsSinceEpoch(value['until']! as int),
      );
    } on Object {
      return null;
    }
  }

  @override
  Future<void> save(UpdateSnooze value) {
    _saving = _saving.then((_) => _save(value));
    return _saving;
  }

  Future<void> _save(UpdateSnooze value) async {
    try {
      final file = await _file();
      await file.parent.create(recursive: true);
      final partial = File('${file.path}.tmp');
      await partial.writeAsString(
        jsonEncode({
          'version': value.versionCode,
          'until': value.until.millisecondsSinceEpoch,
        }),
        flush: true,
      );
      await partial.rename(file.path);
    } on Object {
      // An unavailable preferences directory must not stop the app.
    }
  }
}
