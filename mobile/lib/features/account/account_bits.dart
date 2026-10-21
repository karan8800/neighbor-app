import 'package:flutter/material.dart';

import '../../core/config.dart';
import 'history_screen.dart';

/// A percentage as the website prints it: 5 → "5", 2.5 → "2.5".
String pctText(double v) {
  final r = (v * 10).round() / 10;
  return r == r.roundToDouble() ? r.round().toString() : r.toString();
}

/// mailto: link with a subject (and optional body). Spaces are encoded as %20 so every mail app
/// shows them correctly.
Uri mailtoUri(String to, {String subject = '', String body = ''}) {
  final q = [
    if (subject.isNotEmpty) 'subject=${Uri.encodeComponent(subject)}',
    if (body.isNotEmpty) 'body=${Uri.encodeComponent(body)}',
  ].join('&');
  return Uri.parse('mailto:$to${q.isEmpty ? '' : '?$q'}');
}

/// The admin panel on the website (the app links to it; admin tools live there).
Uri adminPanelUri() => AppConfig.web('/').replace(fragment: 'admin');

/// Order history numbers: the last 6 characters of the id, e.g. "#4KX9QZ".
String orderNo(String id) => '#${(id.length > 6 ? id.substring(id.length - 6) : id).toUpperCase()}';

/// Opens Order history. If it's already open under the current sheet(s), goes back to it
/// instead of opening a second copy.
Future<void> openHistory(BuildContext context) async {
  final nav = Navigator.of(context);
  if (HistoryScreen.openCount > 0) {
    nav.popUntil((r) => r.settings.name == HistoryScreen.routeName || r.isFirst);
    return;
  }
  await nav.push(MaterialPageRoute<void>(settings: const RouteSettings(name: HistoryScreen.routeName), builder: (_) => const HistoryScreen()));
}

/// A tappable menu row like the website's account menu: icon, title, small line, optional trailing.
class MenuRow extends StatelessWidget {
  const MenuRow({super.key, required this.icon, required this.title, required this.subtitle, required this.onTap, this.trailing, this.color});
  final IconData icon;
  final String title, subtitle;
  final VoidCallback? onTap;
  final Widget? trailing;
  final Color? color;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context);
    final line = t.colorScheme.outline;
    final muted = t.colorScheme.onSurfaceVariant;
    return Material(
      color: t.colorScheme.surface,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12), side: BorderSide(color: line)),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.all(14),
          child: Row(children: [
            Icon(icon, color: color ?? t.colorScheme.primary, size: 24),
            const SizedBox(width: 14),
            Expanded(
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text(title, style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 16)),
                Text(subtitle, style: TextStyle(color: muted, fontSize: 13.5)),
              ]),
            ),
            if (trailing != null) ...[const SizedBox(width: 8), trailing!],
          ]),
        ),
      ),
    );
  }
}
