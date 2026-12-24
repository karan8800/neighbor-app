const updatePackageName = 'com.aitainment.neighbor';
const maxUpdateBytes = 250 * 1024 * 1024;

class AppUpdateException implements Exception {
  const AppUpdateException(this.message);
  final String message;
}

class InstalledAppInfo {
  const InstalledAppInfo({
    required this.versionCode,
    required this.versionName,
    required this.packageName,
    required this.certificateSha256,
    required this.sdkInt,
  });

  factory InstalledAppInfo.parse(Map<Object?, Object?> value) =>
      InstalledAppInfo(
        versionCode: _positiveInt(value['version_code']),
        versionName: _text(value['version_name'], 80),
        packageName: _text(value['package_name'], 150),
        certificateSha256: _hash(value['certificate_sha256']),
        sdkInt: _positiveInt(value['sdk_int']),
      );

  final int versionCode;
  final String versionName;
  final String packageName;
  final String certificateSha256;
  final int sdkInt;
}

class AppUpdateRelease {
  const AppUpdateRelease({
    required this.versionCode,
    required this.versionName,
    required this.minSdk,
    required this.apkSha256,
    required this.apkSize,
    required this.certificateSha256,
    required this.notes,
    required this.downloadPath,
  });

  static AppUpdateRelease? parse(
    Object? value, {
    String packageName = updatePackageName,
  }) {
    if (value is! Map<String, Object?> || value['available'] is! bool) {
      throw const AppUpdateException(
        'The update details are not valid. Try again later.',
      );
    }
    if (value['available'] == false) return null;
    final release = value['release'];
    if (release is! Map<String, Object?> ||
        release['schema_version'] != 1 ||
        release['schema_version'] is! int ||
        release['package_name'] != packageName) {
      throw const AppUpdateException(
        'This update is not compatible with NeighborDoor.',
      );
    }
    final size = _positiveInt(release['apk_size']);
    final path = _text(release['download_path'], 150);
    if (size > maxUpdateBytes ||
        !RegExp(
          r'^/v1/app-update(?:/rider)?/apk/[1-9][0-9]{0,19}/[1-9][0-9]{0,19}$',
        ).hasMatch(path)) {
      throw const AppUpdateException('The update download is not valid.');
    }
    final notes = release['notes'];
    if (notes is! String || notes.runes.length > 2000) {
      throw const AppUpdateException('The update notes are not valid.');
    }
    return AppUpdateRelease(
      versionCode: _positiveInt(release['version_code']),
      versionName: _text(release['version_name'], 80),
      minSdk: _positiveInt(release['min_sdk']),
      apkSha256: _hash(release['apk_sha256']),
      apkSize: size,
      certificateSha256: _hash(release['certificate_sha256']),
      notes: notes,
      downloadPath: path,
    );
  }

  final int versionCode;
  final String versionName;
  final int minSdk;
  final String apkSha256;
  final int apkSize;
  final String certificateSha256;
  final String notes;
  final String downloadPath;

  bool canUpdate(InstalledAppInfo installed) =>
      installed.packageName == updatePackageName &&
      versionCode > installed.versionCode &&
      minSdk <= installed.sdkInt &&
      certificateSha256 == installed.certificateSha256;

  bool sameArtifact(AppUpdateRelease other) =>
      versionCode == other.versionCode &&
      apkSha256 == other.apkSha256 &&
      apkSize == other.apkSize &&
      certificateSha256 == other.certificateSha256 &&
      downloadPath == other.downloadPath;
}

int _positiveInt(Object? value) {
  if (value is! int || value <= 0 || value > 2147483647) {
    throw const AppUpdateException('The update details are not valid.');
  }
  return value;
}

String _text(Object? value, int max) {
  if (value is! String ||
      value.trim().isEmpty ||
      value.length > max ||
      value.contains(RegExp(r'[\x00-\x1f\x7f]'))) {
    throw const AppUpdateException('The update details are not valid.');
  }
  return value;
}

String _hash(Object? value) {
  if (value is! String ||
      value.length != 64 ||
      !RegExp(r'^[a-fA-F0-9]{64}$').hasMatch(value)) {
    throw const AppUpdateException(
      'The update signature details are not valid.',
    );
  }
  return value.toLowerCase();
}
