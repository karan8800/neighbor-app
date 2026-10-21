// Safe readers for JSON from the server. Everything is checked, so a bad or missing field becomes
// a sensible default instead of a crash.

Map<String, dynamic> asMap(Object? v) {
  if (v is Map<String, dynamic>) return v;
  if (v is Map) return v.map((k, val) => MapEntry(k.toString(), val));
  return <String, dynamic>{};
}

List<Object?> asList(Object? v) => v is List ? v.cast<Object?>() : const <Object?>[];

final RegExp _ctrl = RegExp(r'[\u0000-\u001f\u007f]');

String asStr(Object? v, [int max = 1000]) {
  if (v is! String) return '';
  final s = v.replaceAll(_ctrl, ' ').trim();
  return s.length > max ? s.substring(0, max) : s;
}

int asInt(Object? v, [int def = 0, int? lo, int? hi]) {
  num? n;
  if (v is num) {
    n = v;
  } else if (v is String) {
    n = num.tryParse(v);
  }
  if (n == null || n.isNaN || n.isInfinite) return def;
  var i = n.round();
  if (lo != null && i < lo) i = lo;
  if (hi != null && i > hi) i = hi;
  return i;
}

double? asDouble(Object? v) {
  if (v is num && v.isFinite) return v.toDouble();
  if (v is String) {
    final d = double.tryParse(v);
    if (d != null && d.isFinite) return d;
  }
  return null;
}

bool asBool(Object? v) => v == true;

double? asLat(Object? v) {
  final d = asDouble(v);
  return d != null && d.abs() <= 90 ? d : null;
}

double? asLng(Object? v) {
  final d = asDouble(v);
  return d != null && d.abs() <= 180 ? d : null;
}

final RegExp idRe = RegExp(r'^[A-Za-z0-9_\-.~:@+]{1,200}$');
final RegExp fileIdRe = RegExp(r'^[a-z2-7]{32}$');
final RegExp upiRe = RegExp(r'^[A-Za-z0-9._-]{2,256}@[A-Za-z][A-Za-z0-9]{1,63}$');

bool okId(Object? v) => v is String && idRe.hasMatch(v);
bool okFileId(Object? v) => v is String && fileIdRe.hasMatch(v);
bool okUpi(Object? v) => v is String && upiRe.hasMatch(v);

String? asId(Object? v) => okId(v) ? v as String : null;

List<String> fileIds(Object? v, [int max = 6]) =>
    asList(v).whereType<String>().where(fileIdRe.hasMatch).take(max).toList();

T pickOf<T>(Object? v, List<T> allowed, T def) => (v is T && allowed.contains(v)) ? v : def;
