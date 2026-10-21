import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/json.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'account_bits.dart';

const _roles = [
  ('Backend engineer', 'Go · PostgreSQL · AWS'),
  ('Mobile developer', 'Flutter · Android · iOS'),
  ('Product designer', 'Simple screens for everyone'),
  ('City launch lead', 'Bring NeighborDoor to a new city'),
  ('Community & support', 'Hindi and English'),
  ('Trust & safety', 'Keep every deal safe'),
  ('Creative marketing manager', 'Campaigns · Brand · Storytelling'),
  ('Social media manager', 'Instagram · YouTube · Reels'),
];

/// Careers: we're not hiring right now; get notified, see the roles, send a resume.
class CareersScreen extends StatefulWidget {
  const CareersScreen({super.key});
  @override
  State<CareersScreen> createState() => _CareersScreenState();
}

class _CareersScreenState extends State<CareersScreen> {
  bool? _notify; // null while loading
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    try {
      final r = await Api.instance.get('/me/careers');
      if (mounted) setState(() => _notify = asBool(r['notify']));
    } on ApiException {
      if (mounted) setState(() => _notify = false);
    }
  }

  Future<void> _toggle() async {
    final on = !(_notify ?? false);
    setState(() => _busy = true);
    try {
      final r = await runAction(context, () => Api.instance.put('/me/careers', {'notify': on}), refresh: false);
      if (r == null || !mounted) return;
      final now = asBool(r['notify']);
      setState(() => _notify = now);
      showToast(context, now ? "Done! We'll let you know when we start hiring." : 'Okay, no hiring updates.');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final on = _notify ?? false;
    final mail = mailtoUri(AppConfig.helpEmail, subject: 'Resume for NeighborDoor');
    final label = TextStyle(color: c.muted, fontSize: 12.5, fontWeight: FontWeight.w600, letterSpacing: 1.8);

    return Scaffold(
      appBar: AppBar(),
      body: ListView(padding: const EdgeInsets.fromLTRB(20, 0, 20, 36), children: [
        Text('CAREERS', style: label),
        gap8,
        const _OutlinedWord(),
        gap24,
        // status line
        Container(
          padding: const EdgeInsets.symmetric(vertical: 14),
          decoration: BoxDecoration(border: Border(top: BorderSide(color: c.ink), bottom: BorderSide(color: c.line))),
          child: Row(children: [
            const _Ping(),
            const SizedBox(width: 12),
            Expanded(
              child: Text.rich(TextSpan(children: [
                const TextSpan(text: 'Not hiring right now. ', style: TextStyle(fontWeight: FontWeight.w600)),
                TextSpan(text: "We'll notify you when a role opens.", style: TextStyle(color: c.muted, fontWeight: FontWeight.w300)),
              ]), style: const TextStyle(fontSize: 16)),
            ),
          ]),
        ),
        gap16,
        Align(
          alignment: Alignment.centerLeft,
          child: OutlinedButton(
            onPressed: _notify == null || _busy || !s.canWrite ? null : _toggle,
            style: OutlinedButton.styleFrom(
              shape: const StadiumBorder(),
              padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 12),
              foregroundColor: on ? c.accent : c.ink,
              backgroundColor: on ? c.accent.withValues(alpha: .08) : null,
              side: BorderSide(color: on ? c.accent : c.ink),
            ),
            child: _busy
                ? const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(strokeWidth: 2))
                : Text(on ? "✓ You'll be notified · tap to turn off" : '🔔 Notify me when hiring opens', style: const TextStyle(fontWeight: FontWeight.w500, fontSize: 15)),
          ),
        ),
        gap24,
        Container(
          padding: const EdgeInsets.only(bottom: 10),
          decoration: BoxDecoration(border: Border(bottom: BorderSide(color: c.ink))),
          child: const Text('Opportunities', style: TextStyle(fontSize: 27, fontWeight: FontWeight.w400)),
        ),
        for (final r in _roles)
          Container(
            padding: const EdgeInsets.symmetric(vertical: 13),
            decoration: BoxDecoration(border: Border(bottom: BorderSide(color: c.line))),
            child: Row(children: [
              Expanded(
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text(r.$1, style: const TextStyle(fontSize: 16.5)),
                  Text(r.$2, style: TextStyle(color: c.muted, fontSize: 13.5, fontWeight: FontWeight.w300)),
                ]),
              ),
              gap12,
              Text('Not open →', style: TextStyle(color: c.muted, fontSize: 13)),
            ]),
          ),
        gap24,
        const Text('We welcome you if you see the vision in our idea.', style: TextStyle(fontSize: 27, fontWeight: FontWeight.w300, height: 1.25, letterSpacing: -.2)),
        gap24,
        Container(
          padding: const EdgeInsets.only(top: 18),
          decoration: BoxDecoration(border: Border(top: BorderSide(color: c.ink))),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text('SHARE YOUR RESUME ON THIS EMAIL', style: label),
            gap8,
            InkWell(
              onTap: () => openLink(context, mail, failText: 'No email app found. Copy the email address.'),
              child: Container(
                padding: const EdgeInsets.only(bottom: 2),
                decoration: BoxDecoration(border: Border(bottom: BorderSide(color: c.accent, width: 1.5))),
                child: const Text(AppConfig.helpEmail, style: TextStyle(fontSize: 19, fontWeight: FontWeight.w500)),
              ),
            ),
            gap12,
            Wrap(spacing: 8, runSpacing: 8, children: [
              OutlinedButton.icon(
                onPressed: () async {
                  await Clipboard.setData(const ClipboardData(text: AppConfig.helpEmail));
                  if (context.mounted) showToast(context, 'Email copied');
                },
                icon: const Icon(Icons.copy_rounded, size: 18),
                label: const Text('Copy'),
              ),
              FilledButton.icon(
                onPressed: () => openLink(context, mail, failText: 'No email app found. Copy the email address.'),
                icon: const Icon(Icons.mail_outline_rounded, size: 18),
                label: const Text('Send resume'),
              ),
            ]),
          ]),
        ),
      ]),
    );
  }
}

/// "WORK / WITH US" in big outlined letters with the section colours as a gradient stroke.
class _OutlinedWord extends StatelessWidget {
  const _OutlinedWord();

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return LayoutBuilder(builder: (context, box) {
      final w = box.maxWidth;
      // the website draws WORK at 468/620 of the width and WITH US across all of it
      final shader = LinearGradient(begin: Alignment.topLeft, end: Alignment.bottomRight, colors: [c.bike, c.rent, c.food, c.sell], stops: const [0, .35, .7, 1])
          .createShader(Rect.fromLTWH(0, 0, w, w * 250 / 620));
      TextStyle style() => TextStyle(
            fontSize: 150,
            fontWeight: FontWeight.w600,
            height: 1,
            letterSpacing: 2,
            foreground: Paint()
              ..style = PaintingStyle.stroke
              ..strokeWidth = 3
              ..strokeJoin = StrokeJoin.round
              ..shader = shader,
          );
      Widget line(String t, double frac) => SizedBox(
            width: w * frac,
            child: FittedBox(fit: BoxFit.fitWidth, alignment: Alignment.centerLeft, child: Text(t, style: style())),
          );
      return Semantics(
        label: 'Work with us',
        child: ExcludeSemantics(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            line('WORK', 468 / 620),
            const SizedBox(height: 6),
            line('WITH US', 1),
          ]),
        ),
      );
    });
  }
}

/// The small pulsing dot next to "Not hiring right now".
class _Ping extends StatefulWidget {
  const _Ping();
  @override
  State<_Ping> createState() => _PingState();
}

class _PingState extends State<_Ping> with SingleTickerProviderStateMixin {
  late final AnimationController _a = AnimationController(vsync: this, duration: const Duration(milliseconds: 2200));

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (MediaQuery.disableAnimationsOf(context)) {
      _a.stop();
    } else if (!_a.isAnimating) {
      _a.repeat();
    }
  }

  @override
  void dispose() {
    _a.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final warn = context.c.warn;
    return AnimatedBuilder(
      animation: _a,
      builder: (context, _) {
        final t = (_a.value / .7).clamp(0.0, 1.0);
        return Container(
          width: 10,
          height: 10,
          decoration: BoxDecoration(
            color: warn,
            shape: BoxShape.circle,
            boxShadow: [BoxShadow(color: warn.withValues(alpha: .5 * (1 - t)), spreadRadius: 9 * t)],
          ),
        );
      },
    );
  }
}
