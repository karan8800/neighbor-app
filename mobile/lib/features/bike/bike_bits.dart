import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/format.dart';
import '../../core/geo.dart';
import '../../core/json.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../auth/profile_screen.dart';

/// Milliseconds between two new posts (the website's POST_GAP).
const postGapMs = 8000;

/// When I last posted a ride request from this phone.
int get lastPostAt => AppStore.instance.lastPostAt;
set lastPostAt(int v) => AppStore.instance.lastPostAt = v;

/// Shown in a place field while the phone finds its location.
const findingText = 'Finding your location…';

/// A place chosen for a ride (pickup, destination, trip end).
class RidePoint {
  const RidePoint({required this.name, required this.lat, required this.lng, this.sub = '', this.exact = false});
  final String name, sub;
  final double lat, lng;
  final bool exact; // pinned on the map or from GPS
}

double round5(double v) => (v * 1e5).round() / 1e5;

String clip(String s, int n) => s.length > n ? s.substring(0, n) : s;

/// "2.4" or "3" (numbers printed the way the website prints them).
String kmNum(double v) {
  final r = (v * 10).round() / 10;
  return r == r.roundToDouble() ? r.round().toString() : r.toString();
}

String vehWord(String v) => v == 'car' ? 'car' : 'bike';

/// The website's openLocSheet: ask the person to set their area first.
void askForArea(BuildContext context) {
  showToast(context, 'Set your area first.');
  Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const ProfileScreen()));
}

/// The website's checkPostAllowed: area set, not too fast, not too many open requests.
/// Shows why when it isn't allowed.
bool checkPostAllowed(BuildContext context, String kind) {
  final s = AppStore.instance;
  if (!s.me.hasLocation) {
    askForArea(context);
    return false;
  }
  if (DateTime.now().millisecondsSinceEpoch - lastPostAt < postGapMs) {
    showToast(context, errorWords['rate_limited']!);
    return false;
  }
  final open = s.posts.values.where((p) => p.by == s.me.id && p.kind == kind && p.status == 'open' && !s.expired(p)).length;
  if (open >= AppConfig.maxOpen) {
    showToast(context, errorWords['limit']!);
    return false;
  }
  return true;
}

/// The rider and the passenger of a confirmed ride may see the route.
bool isRideParty(Post p, AppStore s) =>
    p.kind == 'bike' && (p.status == 'accepted' || p.status == 'done') && (p.by == s.me.id || p.helper == s.me.id);

/// POST /posts/{id}/actions {action} with a toast when it worked.
Future<void> postAction(BuildContext context, Post p, String action, String success) async {
  await runAction(context, () => Api.instance.post('/posts/${p.id}/actions', {'action': action}), success: success);
}

/// A small heading inside a tab ("My requests", "Your trips").
class SubHead extends StatelessWidget {
  const SubHead(this.text, {super.key, this.top = 20});
  final String text;
  final double top;
  @override
  Widget build(BuildContext context) =>
      Padding(padding: EdgeInsets.fromLTRB(0, top, 0, 10), child: Text(text, style: context.tt.titleMedium?.copyWith(fontWeight: FontWeight.w800)));
}

/// A white rounded box (the website's `.card`).
class BoxCard extends StatelessWidget {
  const BoxCard({super.key, required this.child, this.padding = const EdgeInsets.all(16), this.color, this.border});
  final Widget child;
  final EdgeInsets padding;
  final Color? color, border;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Container(
      padding: padding,
      decoration: BoxDecoration(color: color ?? c.surface, borderRadius: BorderRadius.circular(16), border: Border.all(color: border ?? c.line)),
      child: child,
    );
  }
}

// ------------------------------------------------------------------ when (segmented ride)

/// The website's WHEN_SEG: minutes from now, or -1 for "Pick a time…".
const whenSeg = [(0, 'Now'), (15, 'In 15 min'), (30, 'In 30 min'), (60, 'In 1 hour'), (120, 'In 2 hours'), (-1, 'Pick a time…')];

/// The chosen "when" of a segmented-ride form.
class WhenChoice extends ChangeNotifier {
  int value = 0;
  TimeOfDay? time;

  void set(int v) {
    value = v;
    notifyListeners();
  }

  void setTime(TimeOfDay t) {
    time = t;
    notifyListeners();
  }

  void reset() {
    value = 0;
    time = null;
    notifyListeners();
  }

  /// The time picked today (tomorrow when it's already past), in ms.
  int? get atMs {
    final t = time;
    if (t == null) return null;
    final now = DateTime.now();
    var d = DateTime(now.year, now.month, now.day, t.hour, t.minute);
    if (d.isBefore(now.subtract(const Duration(minutes: 5)))) d = d.add(const Duration(days: 1));
    return d.millisecondsSinceEpoch;
  }

  /// The website's readWhen: {inMin} or {[atKey]: ms}; null when "Pick a time…" has no time yet.
  Map<String, int>? read(String atKey) {
    if (value >= 0) return {'inMin': value};
    final at = atMs;
    return at == null ? null : {atKey: at};
  }
}

/// WHEN chips, and the time of day when "Pick a time…" is chosen.
class WhenField extends StatelessWidget {
  const WhenField({super.key, required this.choice});
  final WhenChoice choice;

  Future<void> _pickTime(BuildContext context) async {
    final t = await showTimePicker(context: context, initialTime: choice.time ?? TimeOfDay.now());
    // the form may be gone (logged out) while the clock was open
    if (t != null && context.mounted) choice.setTime(t);
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return ListenableBuilder(
      listenable: choice,
      builder: (ctx, _) => Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        ChoiceChips<int>(
          label: 'When',
          options: [for (final w in whenSeg) w.$1],
          value: choice.value,
          labelOf: (v) => whenSeg.firstWhere((w) => w.$1 == v).$2,
          color: c.bike,
          onChanged: (v) {
            choice.set(v);
            if (v == -1 && choice.time == null) _pickTime(ctx);
          },
        ),
        if (choice.value == -1) ...[
          gap12,
          const FieldLabel('Time (today)'),
          const SizedBox(height: 6),
          OutlinedButton.icon(
            onPressed: () => _pickTime(ctx),
            icon: const Icon(Icons.schedule_rounded, size: 18),
            label: Text(choice.atMs == null ? 'Choose a time' : clock(choice.atMs!)),
          ),
        ],
      ]),
    );
  }
}

/// A place name for a point on the way, looked up once (the website's fillGeoNames).
class GeoName extends StatefulWidget {
  const GeoName({super.key, required this.lat, required this.lng, required this.fallback, this.style});
  final double lat, lng;
  final String fallback;
  final TextStyle? style;
  @override
  State<GeoName> createState() => _GeoNameState();
}

class _GeoNameState extends State<GeoName> {
  String? _name;

  @override
  void initState() {
    super.initState();
    _look();
  }

  @override
  void didUpdateWidget(GeoName old) {
    super.didUpdateWidget(old);
    if (old.lat != widget.lat || old.lng != widget.lng) {
      _name = null;
      _look();
    }
  }

  Future<void> _look() async {
    if (asLat(widget.lat) == null || asLng(widget.lng) == null) return;
    final lat = widget.lat, lng = widget.lng;
    final p = await Geo.reverse(lat, lng);
    if (!mounted || lat != widget.lat || lng != widget.lng || p == null) return;
    final n = p.label.isNotEmpty ? p.label : p.name;
    if (n.isNotEmpty) setState(() => _name = n);
  }

  @override
  Widget build(BuildContext context) => Text(_name ?? widget.fallback, style: widget.style);
}
