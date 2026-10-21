import 'dart:math' as math;

import 'package:flutter/material.dart';

import '../../core/config.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'account_bits.dart';
import 'careers_screen.dart';

/// About NeighborDoor: what we do, how it works, where the money goes, our vision, safety.
class AboutScreen extends StatelessWidget {
  const AboutScreen({super.key});

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final radius = AppConfig.radiusKm.round();
    final pct = s.config.feeNow;
    final keep = 100 - pct;

    const what = [
      ('bike', 'Bike Friend', 'Share a ride with someone going your way. Cheaper than a cab, and you meet a neighbor.', 'Office drop · College · Metro'),
      ('food', 'Food Friend', 'Order home food your neighbors cooked today, or ask someone nearby to cook for you.', 'Rajma chawal · Parathas · Tiffin'),
      ('rent', 'Rent Friend', 'Borrow a helmet, a drill or a ladder for a few hours instead of buying one.', 'Helmet · Charger · Ladder'),
      ('sell', 'Marketplace', "Sell what you don't use and buy what you need, from people you can actually meet.", 'Phones · Cycles · Furniture'),
    ];
    final steps = [
      ('Ask or offer', 'Post a request or list something. It takes under a minute.', '30 seconds'),
      ('A neighbor says yes', 'Only people within $radius km see it. Someone accepts, you confirm the one you like.', 'Requests stay up 30 min'),
      ('Chat and meet', 'Talk in the app, share photos, voice notes and the exact spot. Your address goes only to the person you choose.', 'Private by default'),
      ('Pay and rate', 'Pay them directly by UPI or cash. Rate each other, so good neighbors stand out.', 'No middlemen'),
    ];
    final safe = [
      ('📱 Real people', 'Every account is a verified Indian phone number.'),
      ('📍 Only $radius km', 'You see neighbors, not strangers across the city. Locations are rounded to about 100 m.'),
      ('🔒 Address stays private', 'Shared only with the person you confirm, never on the public post.'),
      ('💬 Chat that closes', 'When a deal is done or goes to someone else, the chat closes.'),
      ('⭐ Ratings', 'After every deal. Good helpers and cooks get noticed.'),
      ('🧾 Bills on request', "A seller's bill opens only for buyers who sent a request."),
    ];
    final muted = TextStyle(color: c.muted, height: 1.35);

    return Scaffold(
      appBar: AppBar(title: const Text('About NeighborDoor')),
      body: ListView(padding: const EdgeInsets.fromLTRB(16, 4, 16, 32), children: [
        // hero
        Container(
          padding: const EdgeInsets.fromLTRB(16, 22, 16, 10),
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(24),
            border: Border.all(color: c.line),
            gradient: RadialGradient(
              center: Alignment.topCenter,
              radius: 1.2,
              colors: [Color.alphaBlend(c.accent.withValues(alpha: .16), c.surface), c.surface],
              stops: const [0, .7],
            ),
          ),
          child: Column(children: [
            const _Kicker('About NeighborDoor'),
            gap8,
            Text('Everything you need is already in your neighborhood.',
                textAlign: TextAlign.center, style: context.tt.headlineSmall?.copyWith(fontSize: 26, height: 1.15)),
            gap8,
            Text('NeighborDoor connects people within $radius km to share rides, home-cooked food, everyday things and secondhand finds. Fair prices, real people, no middlemen.',
                textAlign: TextAlign.center, style: muted),
            const SizedBox(height: 6),
            ConstrainedBox(constraints: const BoxConstraints(maxWidth: 420), child: _HeroArt(radiusKm: radius)),
          ]),
        ),
        gap16,
        _Sec(kicker: 'What we do', title: 'Four ways neighbors help each other', children: [
          _Grid(children: [
            for (final w in what)
              Container(
                padding: const EdgeInsets.all(14),
                decoration: BoxDecoration(
                  color: Color.alphaBlend(c.kind(w.$1).withValues(alpha: .09), c.surface),
                  borderRadius: BorderRadius.circular(16),
                  border: Border.all(color: Color.alphaBlend(c.kind(w.$1).withValues(alpha: .28), c.line)),
                ),
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, spacing: 6, children: [
                  Container(
                    width: 40,
                    height: 40,
                    decoration: BoxDecoration(color: c.kind(w.$1), borderRadius: BorderRadius.circular(12)),
                    child: Icon(kindIcon(w.$1), color: c.surface, size: 22),
                  ),
                  Text(w.$2, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 16.5)),
                  Text(w.$3, style: muted.copyWith(fontSize: 14)),
                  Text(w.$4, style: TextStyle(color: c.kind(w.$1), fontWeight: FontWeight.w700, fontSize: 12.5)),
                ]),
              ),
          ]),
        ]),
        gap16,
        _Sec(kicker: 'How it works', title: 'From "I need" to "done" in four steps', children: [
          for (var i = 0; i < steps.length; i++)
            Padding(
              padding: EdgeInsets.only(bottom: i == steps.length - 1 ? 0 : 16),
              child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Container(
                  width: 44,
                  height: 44,
                  alignment: Alignment.center,
                  decoration: BoxDecoration(
                    color: c.accent,
                    shape: BoxShape.circle,
                    boxShadow: [BoxShadow(color: c.accent.withValues(alpha: .16), spreadRadius: 5)],
                  ),
                  child: Text('${i + 1}', style: TextStyle(color: c.onAccent, fontWeight: FontWeight.w800, fontSize: 19)),
                ),
                const SizedBox(width: 14),
                Expanded(
                  child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                    const SizedBox(height: 2),
                    Text(steps[i].$1, style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 16)),
                    Text(steps[i].$2, style: muted.copyWith(fontSize: 14)),
                    const SizedBox(height: 4),
                    Container(
                      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 1),
                      decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(99)),
                      child: Text(steps[i].$3, style: TextStyle(color: c.muted, fontSize: 12, fontWeight: FontWeight.w700)),
                    ),
                  ]),
                ),
              ]),
            ),
        ]),
        gap16,
        _Sec(kicker: 'Where your money goes', title: 'It stays in your neighborhood', children: [
          Text("Say you pay ₹100 for a meal. Here's where it goes:", style: muted),
          Semantics(
            label: pct > 0 ? '${pctText(keep)} rupees to your neighbor, ${pctText(pct)} rupees app fee' : '100 rupees to your neighbor',
            child: ExcludeSemantics(
              child: ClipRRect(
                borderRadius: BorderRadius.circular(12),
                child: SizedBox(
                  height: 46,
                  child: Row(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
                    Expanded(
                      flex: (keep * 10).round().clamp(1, 1000),
                      child: Container(
                        color: c.accent,
                        alignment: Alignment.center,
                        padding: const EdgeInsets.symmetric(horizontal: 8),
                        child: FittedBox(
                          child: Text('₹${pct > 0 ? pctText(keep) : '100'} to your neighbor', style: TextStyle(color: c.onAccent, fontWeight: FontWeight.w800)),
                        ),
                      ),
                    ),
                    if (pct > 0)
                      Expanded(
                        flex: (math.max(pct, 8) * 10).round(),
                        child: Container(
                          constraints: const BoxConstraints(minWidth: 52),
                          color: c.sell,
                          alignment: Alignment.center,
                          child: FittedBox(child: Text('₹${pctText(pct)}', style: const TextStyle(color: Colors.white, fontWeight: FontWeight.w800))),
                        ),
                      ),
                  ]),
                ),
              ),
            ),
          ),
          Column(crossAxisAlignment: CrossAxisAlignment.start, spacing: 4, children: [
            _Legend(color: c.accent, text: 'Your neighbor earns it'),
            if (pct > 0)
              _Legend(color: c.sell, text: 'App fee on online (UPI) payments, keeps NeighborDoor running')
            else
              Text('No app fee right now', style: TextStyle(color: c.muted, fontSize: 13.5)),
          ]),
          Text('Paying in cash? All of it goes to your neighbor.', style: muted.copyWith(fontSize: 14)),
        ]),
        gap16,
        _Sec(kicker: 'Our vision', title: 'A trusted, self-sufficient neighborhood in every Indian city', children: [
          Container(
            padding: const EdgeInsets.only(left: 14),
            decoration: BoxDecoration(border: Border(left: BorderSide(color: c.accent, width: 4))),
            child: const Text('Every street already has a cook, a rider, a toolbox and a cupboard full of things nobody uses.',
                style: TextStyle(fontSize: 19, fontWeight: FontWeight.w700, height: 1.3)),
          ),
          Text(
              'We want help to be minutes away, for everyone. People earn from what they already have, money stays local, and neighbors become friends. '
              'Each good deal builds a little more trust, and trust brings the next neighbor in.',
              style: muted),
          Center(child: ConstrainedBox(constraints: const BoxConstraints(maxWidth: 360), child: _CycleArt(radiusKm: radius))),
          Text('Ideas for later:', style: muted.copyWith(fontSize: 14)),
          Wrap(spacing: 8, runSpacing: 8, children: [
            for (final t in const ['🔧 Local services', '🏢 Society groups', '🏙️ More cities'])
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
                decoration: BoxDecoration(borderRadius: BorderRadius.circular(99), border: Border.all(color: c.line, width: 1.5)),
                child: Text(t, style: TextStyle(color: c.muted, fontWeight: FontWeight.w600, fontSize: 13.5)),
              ),
          ]),
        ]),
        gap16,
        _Sec(kicker: 'Safe by design', title: 'Built for trust', children: [
          _Grid(children: [
            for (final x in safe)
              Container(
                padding: const EdgeInsets.all(12),
                decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(14)),
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text(x.$1, style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 14.5)),
                  const SizedBox(height: 2),
                  Text(x.$2, style: TextStyle(color: c.muted, fontSize: 13, height: 1.35)),
                ]),
              ),
          ]),
        ]),
        gap24,
        // footer
        Column(spacing: 10, children: [
          Text('Made in India 🇮🇳 for neighbors.', style: TextStyle(color: c.muted)),
          const CopyRow(AppConfig.helpEmail, label: 'Email'),
          OutlinedButton(
            onPressed: () => Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const CareersScreen())),
            child: const Text('🚀 Careers at NeighborDoor'),
          ),
          Row(mainAxisAlignment: MainAxisAlignment.center, children: [
            TextButton(onPressed: () => openLink(context, AppConfig.web('/privacy')), child: const Text('Privacy Policy')),
            Text('·', style: TextStyle(color: c.muted)),
            TextButton(onPressed: () => openLink(context, AppConfig.web('/terms')), child: const Text('Terms of Use')),
          ]),
        ]),
      ]),
    );
  }
}

class _Kicker extends StatelessWidget {
  const _Kicker(this.text);
  final String text;
  @override
  Widget build(BuildContext context) =>
      Text(text.toUpperCase(), style: TextStyle(color: context.c.accent, fontSize: 12, fontWeight: FontWeight.w800, letterSpacing: 1.1));
}

/// A white card section: kicker, heading, content.
class _Sec extends StatelessWidget {
  const _Sec({required this.kicker, required this.title, required this.children});
  final String kicker, title;
  final List<Widget> children;
  @override
  Widget build(BuildContext context) {
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(18),
        child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, spacing: 12, children: [
          Column(crossAxisAlignment: CrossAxisAlignment.start, spacing: 4, children: [
            _Kicker(kicker),
            Text(title, style: context.tt.titleLarge?.copyWith(fontSize: 21, height: 1.2)),
          ]),
          ...children,
        ]),
      ),
    );
  }
}

/// Two columns (one on very narrow screens).
class _Grid extends StatelessWidget {
  const _Grid({required this.children});
  final List<Widget> children;
  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(builder: (context, box) {
      final cols = box.maxWidth < 300 ? 1 : 2;
      final w = (box.maxWidth - 10 * (cols - 1)) / cols;
      return Wrap(spacing: 10, runSpacing: 10, children: [for (final ch in children) SizedBox(width: w, child: ch)]);
    });
  }
}

class _Legend extends StatelessWidget {
  const _Legend({required this.color, required this.text});
  final Color color;
  final String text;
  @override
  Widget build(BuildContext context) => Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Container(width: 10, height: 10, margin: const EdgeInsets.only(top: 5, right: 6), decoration: BoxDecoration(color: color, borderRadius: BorderRadius.circular(3))),
        Expanded(child: Text(text, style: TextStyle(color: context.c.muted, fontSize: 13.5))),
      ]);
}

// ------------------------------------------------------------------ illustrations

/// Draws [text] so its baseline sits on [y] (like SVG text), anchored start/middle/end at [x].
void _text(Canvas canvas, String text, double x, double y, TextStyle style, {String anchor = 'middle'}) {
  final tp = TextPainter(text: TextSpan(text: text, style: style), textDirection: TextDirection.ltr)..layout();
  final base = tp.computeDistanceToActualBaseline(TextBaseline.alphabetic);
  final dx = anchor == 'start' ? x : anchor == 'end' ? x - tp.width : x - tp.width / 2;
  tp.paint(canvas, Offset(dx, y - base));
  tp.dispose();
}

void _dashedLine(Canvas canvas, Offset a, Offset b, Paint paint, double dash, double gap, double phase) {
  final len = (b - a).distance;
  if (len <= 0) return;
  final dir = (b - a) / len;
  var t = -(phase % (dash + gap));
  while (t < len) {
    final s = math.max(0.0, t), e = math.min(len, t + dash);
    if (e > s) canvas.drawLine(a + dir * s, a + dir * e, paint);
    t += dash + gap;
  }
}

void _dashedCircle(Canvas canvas, Offset c, double r, Paint paint, double dash, double gap) {
  final circ = 2 * math.pi * r;
  final n = (circ / (dash + gap)).floor();
  final step = 2 * math.pi / n, sweep = step * dash / (dash + gap);
  final rect = Rect.fromCircle(center: c, radius: r);
  for (var i = 0; i < n; i++) {
    canvas.drawArc(rect, i * step, sweep, false, paint);
  }
}

/// You in the middle of your 3 km, with the four ways neighbors help each other around you.
class _HeroArt extends StatefulWidget {
  const _HeroArt({required this.radiusKm});
  final int radiusKm;
  @override
  State<_HeroArt> createState() => _HeroArtState();
}

class _HeroArtState extends State<_HeroArt> with SingleTickerProviderStateMixin {
  late final AnimationController _a = AnimationController(vsync: this, duration: const Duration(milliseconds: 2800));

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
    final still = MediaQuery.disableAnimationsOf(context);
    return Semantics(
      label: 'You in the middle of your ${widget.radiusKm} km neighborhood, connected to rides, home food, borrowing and buying and selling',
      child: AspectRatio(
        aspectRatio: 320 / 236,
        child: CustomPaint(painter: _HeroPainter(c: context.c, anim: _a, still: still, km: widget.radiusKm)),
      ),
    );
  }
}

class _HeroPainter extends CustomPainter {
  _HeroPainter({required this.c, required this.anim, required this.still, required this.km}) : super(repaint: anim);
  final NColors c;
  final Animation<double> anim;
  final bool still;
  final int km;

  static const _nodes = [('bike', 62.0, 52.0, 'Ride'), ('food', 258.0, 52.0, 'Home food'), ('rent', 62.0, 190.0, 'Borrow'), ('sell', 258.0, 190.0, 'Buy & sell')];

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.scale(size.width / 320);
    const ctr = Offset(160, 118);
    final t = anim.value;

    if (!still) {
      // a soft pulse spreading from the middle
      canvas.drawCircle(ctr, 60 * (1 + .55 * t), Paint()..color = c.accent.withValues(alpha: .22 * (1 - t)));
    }
    _dashedCircle(canvas, ctr, 104, Paint()
      ..color = c.line
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1.5, 4, 6);
    canvas.drawCircle(ctr, 62, Paint()..color = c.accent.withValues(alpha: .07));
    canvas.drawCircle(ctr, 62, Paint()
      ..color = c.line
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1);
    _text(canvas, '$km km', ctr.dx, ctr.dy - 108, TextStyle(fontSize: 10.5, fontWeight: FontWeight.w700, color: c.muted));

    for (final n in _nodes) {
      _dashedLine(canvas, ctr, Offset(n.$2, n.$3), Paint()
        ..color = c.kind(n.$1)
        ..strokeWidth = 2.2
        ..strokeCap = StrokeCap.round, 3, 6, still ? 0 : -t * 18 * 2);
    }

    // the house
    canvas.save();
    canvas.translate(ctr.dx - 24, ctr.dy - 26);
    final house = Path()
      ..moveTo(24, 2)
      ..lineTo(46, 20)
      ..lineTo(46, 48)
      ..lineTo(2, 48)
      ..lineTo(2, 20)
      ..close();
    canvas.drawPath(house, Paint()..color = c.accent);
    canvas.drawRRect(RRect.fromRectAndRadius(const Rect.fromLTWH(18, 30, 12, 18), const Radius.circular(2)), Paint()..color = c.surface);
    canvas.restore();
    _text(canvas, 'You', ctr.dx, ctr.dy + 40, TextStyle(fontSize: 12, fontWeight: FontWeight.w800, color: c.ink));

    for (final n in _nodes) {
      final p = Offset(n.$2, n.$3);
      canvas.drawCircle(p, 25, Paint()..color = c.kind(n.$1));
      canvas.drawCircle(p, 25, Paint()
        ..color = c.surface
        ..style = PaintingStyle.stroke
        ..strokeWidth = 3);
      final icon = kindIcon(n.$1);
      final tp = TextPainter(
        text: TextSpan(text: String.fromCharCode(icon.codePoint), style: TextStyle(fontSize: 24, fontFamily: icon.fontFamily, package: icon.fontPackage, color: c.surface)),
        textDirection: TextDirection.ltr,
      )..layout();
      tp.paint(canvas, p - Offset(tp.width / 2, tp.height / 2));
      tp.dispose();
      _text(canvas, n.$4, p.dx, p.dy + 40, TextStyle(fontSize: 12, fontWeight: FontWeight.w700, color: c.ink));
    }
    canvas.restore();
  }

  @override
  bool shouldRepaint(_HeroPainter old) => old.c != c || old.still != still || old.km != km;
}

/// The loop we want in every neighborhood: help → trust → earn → more neighbors → help…
class _CycleArt extends StatelessWidget {
  const _CycleArt({required this.radiusKm});
  final int radiusKm;
  @override
  Widget build(BuildContext context) => Semantics(
        label: 'A loop: help a neighbor, trust grows, earn from what you have, more neighbors join, and it starts again',
        child: AspectRatio(aspectRatio: 360 / 240, child: CustomPaint(painter: _CyclePainter(c: context.c, km: radiusKm))),
      );
}

class _CyclePainter extends CustomPainter {
  _CyclePainter({required this.c, required this.km});
  final NColors c;
  final int km;

  static const _cx = 180.0, _cy = 120.0, _r = 74.0;
  // emoji, label lines, angle, label dx, label dy, anchor
  static const _pts = [
    ('🤝', ['Help a neighbor'], 0.0, 0.0, -30.0, 'middle'),
    ('💛', ['Trust', 'grows'], 90.0, 28.0, -3.0, 'start'),
    ('💰', ['Earn from what you have'], 180.0, 0.0, 38.0, 'middle'),
    ('🏘️', ['Neighbors', 'join'], 270.0, -28.0, -3.0, 'end'),
  ];

  static Offset _at(double deg) {
    final a = deg * math.pi / 180;
    return Offset(_cx + _r * math.sin(a), _cy - _r * math.cos(a));
  }

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.scale(size.width / 360);
    final rect = Rect.fromCircle(center: const Offset(_cx, _cy), radius: _r);
    final stroke = Paint()
      ..color = c.accent
      ..style = PaintingStyle.stroke
      ..strokeWidth = 2.5
      ..strokeCap = StrokeCap.round;
    final fill = Paint()..color = c.accent;
    for (final a in const [0.0, 90.0, 180.0, 270.0]) {
      final from = a + 24, to = a + 66;
      // canvas angles start at 3 o'clock; ours start at 12 o'clock, both clockwise
      canvas.drawArc(rect, (from - 90) * math.pi / 180, (to - from) * math.pi / 180, false, stroke);
      // arrowhead along the direction of travel at the end of the arc
      final end = _at(to);
      final th = to * math.pi / 180;
      final dir = Offset(math.cos(th), math.sin(th));
      final nrm = Offset(-dir.dy, dir.dx);
      final tip = end + dir * 3;
      final arrow = Path()
        ..moveTo(tip.dx, tip.dy)
        ..lineTo((tip - dir * 8 + nrm * 4.5).dx, (tip - dir * 8 + nrm * 4.5).dy)
        ..lineTo((tip - dir * 8 - nrm * 4.5).dx, (tip - dir * 8 - nrm * 4.5).dy)
        ..close();
      canvas.drawPath(arrow, fill);
    }
    const ctr = Offset(_cx, _cy);
    canvas.drawCircle(ctr, 36, Paint()..color = Color.alphaBlend(c.accent.withValues(alpha: .12), c.surface));
    canvas.drawCircle(ctr, 36, Paint()
      ..color = c.accent
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1.5);
    final bold = TextStyle(fontSize: 12, fontWeight: FontWeight.w800, color: c.ink);
    _text(canvas, 'Your', _cx, _cy - 3, bold);
    _text(canvas, '$km km', _cx, _cy + 12, bold);

    for (final p in _pts) {
      final at = _at(p.$3);
      canvas.drawCircle(at, 20, Paint()..color = c.surface);
      canvas.drawCircle(at, 20, Paint()
        ..color = c.line
        ..style = PaintingStyle.stroke
        ..strokeWidth = 1.5);
      _text(canvas, p.$1, at.dx, at.dy + 6, const TextStyle(fontSize: 17));
      for (var k = 0; k < p.$2.length; k++) {
        _text(canvas, p.$2[k], at.dx + p.$4, at.dy + p.$5 + k * 14, TextStyle(fontSize: 12, fontWeight: FontWeight.w700, color: c.ink), anchor: p.$6);
      }
    }
    canvas.restore();
  }

  @override
  bool shouldRepaint(_CyclePainter old) => old.c != c || old.km != km;
}
