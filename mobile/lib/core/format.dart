import 'dart:math' as math;

/// ₹1,23,456 (Indian digit grouping).
String inr(num n) => '₹${groupIndian(n.round())}';

String groupIndian(int n) {
  final neg = n < 0;
  var s = n.abs().toString();
  if (s.length > 3) {
    final last3 = s.substring(s.length - 3);
    var rest = s.substring(0, s.length - 3);
    final parts = <String>[];
    while (rest.length > 2) {
      parts.insert(0, rest.substring(rest.length - 2));
      rest = rest.substring(0, rest.length - 2);
    }
    if (rest.isNotEmpty) parts.insert(0, rest);
    s = '${parts.join(',')},$last3';
  }
  return neg ? '-$s' : s;
}

String priceText(int price) => price == 0 ? 'Free' : inr(price);

String plural(int n, String one, String many) => n == 1 ? one : many;

/// "just now", "5 min ago", "3 h ago", "2 days ago"
String ago(int ms, [int? nowMs]) {
  final now = nowMs ?? DateTime.now().millisecondsSinceEpoch;
  final m = math.max(0, (now - ms) ~/ 60000);
  if (m < 1) return 'just now';
  if (m < 60) return '$m min ago';
  final h = m ~/ 60;
  if (h < 24) return '$h h ago';
  final d = h ~/ 24;
  return d == 1 ? '1 day ago' : '$d days ago';
}

/// 7:05 pm in India time style.
String clock(int ms) {
  if (ms <= 0) return '';
  final t = DateTime.fromMillisecondsSinceEpoch(ms);
  final h = t.hour % 12 == 0 ? 12 : t.hour % 12;
  return '$h:${t.minute.toString().padLeft(2, '0')} ${t.hour < 12 ? 'am' : 'pm'}';
}

const _months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/// 21 Oct 2026, 7:05 pm
String dateTime(int ms) {
  if (ms <= 0) return '';
  final t = DateTime.fromMillisecondsSinceEpoch(ms);
  return '${t.day} ${_months[t.month - 1]} ${t.year}, ${clock(ms)}';
}

String dateOnly(int ms) {
  if (ms <= 0) return '';
  final t = DateTime.fromMillisecondsSinceEpoch(ms);
  return '${t.day} ${_months[t.month - 1]} ${t.year}';
}

/// 350 m / 2.4 km
String fmtKm(double k) => k < 1 ? '${math.max(50, (k * 1000 / 50).round() * 50)} m' : '${k.toStringAsFixed(1)} km';

String fmtSize(int b) => b < 1048576 ? '${math.max(1, (b / 1024).round())} KB' : '${(b / 1048576).toStringAsFixed(1)} MB';

/// 1:05
String fmtDur(num seconds) {
  final s = math.max(0, seconds.round());
  return '${s ~/ 60}:${(s % 60).toString().padLeft(2, '0')}';
}

/// "45 min", "1 h", "1 h 30 min"
String etaLabel(int min) {
  if (min < 60) return '$min min';
  final h = min ~/ 60, m = min % 60;
  return m == 0 ? '$h h' : '$h h $m min';
}

/// "12 min left", "1 h 20 min left"
String timeLeftText(int expiresAt, int nowMs) {
  if (expiresAt <= 0) return '';
  final m = ((expiresAt - nowMs) / 60000).ceil();
  if (m <= 0) return '';
  if (m < 60) return '$m min left';
  return '${m ~/ 60} h${m % 60 != 0 ? ' ${m % 60} min' : ''} left';
}
