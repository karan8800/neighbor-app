import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/scheduler.dart';
import 'package:flutter/services.dart';
import 'package:url_launcher/url_launcher.dart';

import '../core/api.dart';
import '../core/config.dart';
import '../core/models.dart';
import '../core/store.dart';
import 'theme.dart';

/// The app's navigator and toast host, for the few places that have no BuildContext.
final navigatorKey = GlobalKey<NavigatorState>();
final messengerKey = GlobalKey<ScaffoldMessengerState>();
final appRouteObserver = RouteObserver<PageRoute<dynamic>>();

// ---------------------------------------------------------------- store access

/// Makes the AppStore available to the widget tree; widgets that call [AppScope.of] rebuild when it changes.
class AppScope extends InheritedNotifier<AppStore> {
  const AppScope({super.key, required AppStore store, required super.child}) : super(notifier: store);

  /// Watches the store: the calling widget rebuilds on every change.
  static AppStore of(BuildContext context) => context.dependOnInheritedWidgetOfExactType<AppScope>()!.notifier!;

  /// Reads the store without rebuilding (for button handlers).
  static AppStore read(BuildContext context) => AppStore.instance;
}

extension StoreX on BuildContext {
  /// The store, watched (rebuilds this widget on changes). Use inside build().
  AppStore get store => AppScope.of(this);
}

// ---------------------------------------------------------------- feedback

/// Shows a short message at the bottom. Works even if [context]'s widget is already gone.
///
/// Toasts are drawn in the app navigator's overlay, above every page, bottom sheet and dialog
/// (a SnackBar would sit on the page's Scaffold, hidden behind an open sheet).
void showToast(BuildContext context, String text, {String? actionLabel, VoidCallback? onAction}) =>
    _Toasts.show(text, actionLabel: actionLabel, onAction: onAction);

/// A toast from anywhere (no BuildContext needed).
void toast(String text) => _Toasts.show(text);

class _Toasts {
  static OverlayEntry? _entry;
  static Timer? _timer;

  static void show(String text, {String? actionLabel, VoidCallback? onAction}) {
    if (text.isEmpty) return;
    // inserting into the overlay while a frame is being built is not allowed: wait for the frame
    if (SchedulerBinding.instance.schedulerPhase == SchedulerPhase.persistentCallbacks) {
      SchedulerBinding.instance.addPostFrameCallback((_) => show(text, actionLabel: actionLabel, onAction: onAction));
      return;
    }
    final overlay = navigatorKey.currentState?.overlay;
    final duration = Duration(milliseconds: (2600 + text.length * 35).clamp(3000, 7000));
    if (overlay == null) {
      final m = messengerKey.currentState;
      if (m == null) return;
      m.hideCurrentSnackBar();
      m.showSnackBar(SnackBar(
        content: Text(text),
        duration: duration,
        action: actionLabel != null && onAction != null ? SnackBarAction(label: actionLabel, onPressed: onAction) : null,
      ));
      return;
    }
    hide();
    final entry = OverlayEntry(
      builder: (ctx) => _ToastView(
        text: text,
        actionLabel: onAction == null ? null : actionLabel,
        onAction: () {
          hide();
          onAction?.call();
        },
        onDismiss: hide,
      ),
    );
    _entry = entry;
    overlay.insert(entry);
    _timer = Timer(duration, hide);
  }

  static void hide() {
    _timer?.cancel();
    _timer = null;
    final e = _entry;
    _entry = null;
    if (e != null && e.mounted) e.remove();
  }
}

class _ToastView extends StatelessWidget {
  const _ToastView({required this.text, required this.actionLabel, required this.onAction, required this.onDismiss});
  final String text;
  final String? actionLabel;
  final VoidCallback onAction, onDismiss;

  @override
  Widget build(BuildContext context) {
    final dark = Theme.of(context).brightness == Brightness.dark;
    final bg = dark ? const Color(0xFFE5EEE9) : const Color(0xFF13211B);
    final fg = dark ? const Color(0xFF13211B) : Colors.white;
    final kb = MediaQuery.viewInsetsOf(context).bottom;
    // above the keyboard, or above the bottom tab bar
    final bottom = kb > 0 ? kb + 12 : MediaQuery.viewPaddingOf(context).bottom + 84;
    return Positioned(
      left: 16,
      right: 16,
      bottom: bottom,
      child: SafeArea(
        top: false,
        bottom: false,
        child: Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 560),
            child: Semantics(
              liveRegion: true,
              child: Material(
                color: bg,
                elevation: 6,
                borderRadius: const BorderRadius.all(Radius.circular(14)),
                child: InkWell(
                  borderRadius: const BorderRadius.all(Radius.circular(14)),
                  onTap: onDismiss,
                  child: Padding(
                    padding: EdgeInsets.fromLTRB(16, 12, actionLabel == null ? 16 : 6, 12),
                    child: Row(children: [
                      Expanded(child: Text(text, style: TextStyle(color: fg, fontSize: 15))),
                      if (actionLabel != null)
                        TextButton(
                          onPressed: onAction,
                          style: TextButton.styleFrom(foregroundColor: dark ? const Color(0xFF1D7A4B) : const Color(0xFF4DBA84)),
                          child: Text(actionLabel!),
                        ),
                    ]),
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// Runs a server action and shows any error as a toast. Returns null when it failed.
/// Login problems are handled for you (the app goes back to the login screen).
Future<T?> runAction<T>(BuildContext context, Future<T> Function() fn, {String? success, bool refresh = true}) async {
  try {
    final r = await fn();
    if (refresh) AppStore.instance.scheduleRefresh();
    if (success != null) context.mounted ? showToast(context, success) : toast(success);
    return r;
  } on ApiException catch (e) {
    if (!e.isAuthLost) context.mounted ? showToast(context, e.message) : toast(e.message);
    return null;
  }
}

Future<bool> confirm(BuildContext context, {required String title, String? body, String ok = 'Yes', String cancel = 'Cancel', bool danger = false}) async {
  final c = context.c;
  final r = await showDialog<bool>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: Text(title),
      content: body == null ? null : Text(body),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx, false), child: Text(cancel)),
        FilledButton(
          style: danger ? FilledButton.styleFrom(backgroundColor: c.danger, foregroundColor: Colors.white) : null,
          onPressed: () => Navigator.pop(ctx, true),
          child: Text(ok),
        ),
      ],
    ),
  );
  return r == true;
}

/// A bottom sheet that scrolls, respects the keyboard and the system bars.
Future<T?> showAppSheet<T>(BuildContext context, {required WidgetBuilder builder, bool dismissible = true}) {
  return showModalBottomSheet<T>(
    context: context,
    isScrollControlled: true,
    useSafeArea: true,
    isDismissible: dismissible,
    enableDrag: dismissible,
    builder: (ctx) => Padding(
      padding: EdgeInsets.only(bottom: MediaQuery.viewInsetsOf(ctx).bottom),
      child: ConstrainedBox(
        constraints: BoxConstraints(maxHeight: MediaQuery.sizeOf(ctx).height * .92),
        child: builder(ctx),
      ),
    ),
  );
}

/// Standard sheet layout: a title row and a scrollable body.
class SheetBody extends StatelessWidget {
  const SheetBody({super.key, required this.title, this.subtitle, this.kind, required this.children, this.padding = const EdgeInsets.fromLTRB(20, 0, 20, 24)});
  final String title;
  final String? subtitle;
  final String? kind;
  final List<Widget> children;
  final EdgeInsets padding;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return SingleChildScrollView(
      padding: padding,
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, mainAxisSize: MainAxisSize.min, children: [
        Row(children: [
          if (kind != null) ...[KindBadge(kind!), const SizedBox(width: 12)],
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(title, style: context.tt.titleLarge),
              if (subtitle != null && subtitle!.isNotEmpty) Text(subtitle!, style: TextStyle(color: c.muted)),
            ]),
          ),
        ]),
        const SizedBox(height: 16),
        ...children,
      ]),
    );
  }
}

// ---------------------------------------------------------------- buttons

/// A button that runs an async action, shows a spinner and ignores taps while busy.
class AsyncButton extends StatefulWidget {
  const AsyncButton({super.key, required this.label, required this.onPressed, this.icon, this.color, this.outlined = false, this.expand = true, this.small = false});
  final String label;
  final Future<void> Function()? onPressed;
  final IconData? icon;
  final Color? color;
  final bool outlined, expand, small;

  @override
  State<AsyncButton> createState() => _AsyncButtonState();
}

class _AsyncButtonState extends State<AsyncButton> {
  bool _busy = false;

  Future<void> _run() async {
    if (_busy || widget.onPressed == null) return;
    setState(() => _busy = true);
    try {
      await widget.onPressed!();
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final onTap = widget.onPressed == null || _busy ? null : _run;
    final size = widget.small ? const Size(40, 38) : const Size(64, 48);
    final pad = widget.small ? const EdgeInsets.symmetric(horizontal: 14) : null;
    final child = _busy
        ? const SizedBox(width: 20, height: 20, child: CircularProgressIndicator(strokeWidth: 2.4))
        : Row(mainAxisSize: MainAxisSize.min, children: [
            if (widget.icon != null) ...[Icon(widget.icon, size: widget.small ? 18 : 20), const SizedBox(width: 8)],
            Flexible(child: Text(widget.label, overflow: TextOverflow.ellipsis)),
          ]);
    final Widget b = widget.outlined
        ? OutlinedButton(onPressed: onTap, style: OutlinedButton.styleFrom(minimumSize: size, padding: pad, foregroundColor: widget.color), child: child)
        : FilledButton(
            onPressed: onTap,
            style: FilledButton.styleFrom(
              minimumSize: size,
              padding: pad,
              backgroundColor: widget.color,
              foregroundColor: widget.color == null ? null : (ThemeData.estimateBrightnessForColor(widget.color!) == Brightness.dark ? Colors.white : Colors.black),
            ),
            child: child);
    return widget.expand ? SizedBox(width: double.infinity, child: b) : b;
  }
}

// ---------------------------------------------------------------- small pieces

IconData kindIcon(String kind) => switch (kind) {
      'bike' => Icons.two_wheeler_rounded,
      'food' => Icons.soup_kitchen_rounded,
      'dish' => Icons.ramen_dining_rounded,
      'rent' => Icons.key_rounded,
      'sell' => Icons.sell_rounded,
      'chat' => Icons.chat_bubble_outline_rounded,
      _ => Icons.home_rounded,
    };

class KindBadge extends StatelessWidget {
  const KindBadge(this.kind, {super.key, this.size = 44});
  final String kind;
  final double size;
  @override
  Widget build(BuildContext context) {
    final col = context.c.kind(kind);
    return Container(
      width: size,
      height: size,
      decoration: BoxDecoration(color: col.withValues(alpha: .14), borderRadius: BorderRadius.circular(size * .3)),
      child: Icon(kindIcon(kind), color: col, size: size * .55),
    );
  }
}

const _palette = [Color(0xFF1D7A4B), Color(0xFF0A7387), Color(0xFFC2452A), Color(0xFF5650C4), Color(0xFF946507), Color(0xFFA23B72), Color(0xFF2F6DB5), Color(0xFF7A5C2E)];

Color avatarColor(String id) {
  var h = 0;
  for (final c in id.codeUnits) {
    h = (h * 31 + c) & 0xFFFFFFFF;
  }
  return _palette[h % _palette.length];
}

/// A round letter avatar for a person.
class Avatar extends StatelessWidget {
  const Avatar(this.personId, {super.key, this.size = 40});
  final String? personId;
  final double size;
  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final name = s.nameOf(personId);
    return CircleAvatar(
      radius: size / 2,
      backgroundColor: avatarColor(personId ?? 'x'),
      child: Text(name.isEmpty ? 'N' : name.characters.first.toUpperCase(), style: TextStyle(color: Colors.white, fontWeight: FontWeight.w800, fontSize: size * .42)),
    );
  }
}

class Pill extends StatelessWidget {
  const Pill(this.text, {super.key, this.color, this.icon});
  final String text;
  final Color? color;
  final IconData? icon;
  @override
  Widget build(BuildContext context) {
    final col = color ?? context.c.muted;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
      decoration: BoxDecoration(color: col.withValues(alpha: .13), borderRadius: BorderRadius.circular(99)),
      child: Row(mainAxisSize: MainAxisSize.min, children: [
        if (icon != null) ...[Icon(icon, size: 14, color: col), const SizedBox(width: 4)],
        Flexible(child: Text(text, style: TextStyle(color: col, fontWeight: FontWeight.w700, fontSize: 12.5), overflow: TextOverflow.ellipsis)),
      ]),
    );
  }
}

/// Status of a request/deal in plain words.
class StatusPill extends StatelessWidget {
  const StatusPill(this.post, {super.key});
  final Post post;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final s = context.store;
    return switch (post.status) {
      'open' => s.expired(post) ? Pill('Expired', color: c.muted) : Pill(post.offerCount > 0 ? '${post.offerCount} ${post.offerCount == 1 ? 'reply' : 'replies'}' : 'Waiting', color: c.warn),
      'accepted' => Pill('In progress', color: c.accent),
      'done' => Pill('Done', color: c.ok, icon: Icons.check_rounded),
      _ => Pill('Closed', color: c.muted),
    };
  }
}

class EmptyState extends StatelessWidget {
  const EmptyState({super.key, required this.title, this.body, this.icon, this.actions = const []});
  final String title;
  final String? body;
  final IconData? icon;
  final List<Widget> actions;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 36, horizontal: 24),
      child: Column(children: [
        if (icon != null) Icon(icon, size: 48, color: c.muted.withValues(alpha: .6)),
        if (icon != null) const SizedBox(height: 12),
        Text(title, textAlign: TextAlign.center, style: context.tt.titleMedium),
        if (body != null) ...[const SizedBox(height: 6), Text(body!, textAlign: TextAlign.center, style: TextStyle(color: c.muted))],
        if (actions.isNotEmpty) ...[const SizedBox(height: 16), Wrap(spacing: 8, runSpacing: 8, alignment: WrapAlignment.center, children: actions)],
      ]),
    );
  }
}

/// A section heading at the top of a tab: icon, title and a short line.
class SectionHeader extends StatelessWidget {
  const SectionHeader({super.key, required this.kind, required this.title, required this.subtitle, this.trailing});
  final String kind, title, subtitle;
  final Widget? trailing;
  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 8, 16, 12),
      child: Row(children: [
        KindBadge(kind, size: 48),
        const SizedBox(width: 14),
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(title, style: context.tt.headlineSmall),
            Text(subtitle, style: TextStyle(color: context.c.muted)),
          ]),
        ),
        ?trailing,
      ]),
    );
  }
}

/// Shows text with a copy button (UPI IDs, landmarks, emails).
class CopyRow extends StatelessWidget {
  const CopyRow(this.text, {super.key, this.label});
  final String text;
  final String? label;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Container(
      padding: const EdgeInsets.fromLTRB(14, 6, 6, 6),
      decoration: BoxDecoration(color: c.sunk, borderRadius: BorderRadius.circular(12)),
      child: Row(children: [
        Expanded(child: SelectableText(text, style: const TextStyle(fontWeight: FontWeight.w700, fontFeatures: [FontFeature.tabularFigures()]))),
        IconButton(
          tooltip: 'Copy',
          icon: const Icon(Icons.copy_rounded, size: 20),
          onPressed: () async {
            await Clipboard.setData(ClipboardData(text: text));
            if (context.mounted) showToast(context, '${label ?? 'Text'} copied');
          },
        ),
      ]),
    );
  }
}

/// A photo stored on the server. These need the login token, so they're loaded with it.
class AuthImage extends StatelessWidget {
  const AuthImage(this.fileId, {super.key, this.fit = BoxFit.cover, this.width, this.height, this.radius = 12, this.placeholderIcon = Icons.image_outlined});
  final String fileId;
  final BoxFit fit;
  final double? width, height;
  final double radius;
  final IconData placeholderIcon;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    Widget ph([IconData? i]) => Container(width: width, height: height, color: c.sunk, child: Icon(i ?? placeholderIcon, color: c.muted));
    return ClipRRect(
      borderRadius: BorderRadius.circular(radius),
      child: Image.network(
        AppConfig.upload(fileId).toString(),
        headers: Api.instance.authHeaders,
        width: width,
        height: height,
        fit: fit,
        cacheWidth: width != null && width!.isFinite ? (width! * MediaQuery.devicePixelRatioOf(context)).round() : null,
        gaplessPlayback: true,
        loadingBuilder: (ctx, child, progress) => progress == null ? child : ph(),
        errorBuilder: (ctx, e, st) => ph(Icons.broken_image_outlined),
      ),
    );
  }
}

/// Opens a photo full screen with pinch-to-zoom.
Future<void> openPhoto(BuildContext context, String fileId) {
  return Navigator.of(context).push(MaterialPageRoute<void>(
    fullscreenDialog: true,
    builder: (ctx) => Scaffold(
      backgroundColor: Colors.black,
      appBar: AppBar(backgroundColor: Colors.black, foregroundColor: Colors.white),
      body: Center(
        child: InteractiveViewer(
          maxScale: 5,
          child: Image.network(AppConfig.upload(fileId).toString(), headers: Api.instance.authHeaders, fit: BoxFit.contain,
              errorBuilder: (c, e, s) => const Icon(Icons.broken_image_outlined, color: Colors.white54, size: 64)),
        ),
      ),
    ),
  ));
}

/// Opens a link outside the app (maps, UPI apps, email).
Future<bool> openLink(BuildContext context, Uri uri, {String? failText}) async {
  try {
    if (await launchUrl(uri, mode: LaunchMode.externalApplication)) return true;
  } on Object {
    // fall through
  }
  if (context.mounted) showToast(context, failText ?? "Couldn't open that. Is the app installed?");
  return false;
}

Uri googleMapsDirections(double lat, double lng, {String travel = 'two-wheeler'}) =>
    Uri.https('www.google.com', '/maps/dir/', {'api': '1', 'destination': '$lat,$lng', 'travelmode': travel});

/// A labelled row of choices (single select) shown as chips.
class ChoiceChips<T> extends StatelessWidget {
  const ChoiceChips({super.key, required this.options, required this.value, required this.onChanged, this.label, this.labelOf, this.color});
  final List<T> options;
  final T value;
  final ValueChanged<T> onChanged;
  final String? label;
  final String Function(T)? labelOf;
  final Color? color;
  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      if (label != null) Padding(padding: const EdgeInsets.only(bottom: 6), child: FieldLabel(label!)),
      Wrap(spacing: 8, runSpacing: 8, children: [
        for (final o in options)
          ChoiceChip(
            label: Text(labelOf?.call(o) ?? '$o'),
            selected: o == value,
            selectedColor: (color ?? c.accent).withValues(alpha: .18),
            onSelected: (_) => onChanged(o),
          ),
      ]),
    ]);
  }
}

class FieldLabel extends StatelessWidget {
  const FieldLabel(this.text, {super.key});
  final String text;
  @override
  Widget build(BuildContext context) => Text(text.toUpperCase(), style: TextStyle(color: context.c.muted, fontWeight: FontWeight.w800, fontSize: 12, letterSpacing: .6));
}

/// Space between form fields.
const gap8 = SizedBox(height: 8, width: 8);
const gap12 = SizedBox(height: 12, width: 12);
const gap16 = SizedBox(height: 16, width: 16);
const gap24 = SizedBox(height: 24, width: 24);

/// Muted helper text under a field.
class Hint extends StatelessWidget {
  const Hint(this.text, {super.key, this.icon});
  final String text;
  final IconData? icon;
  @override
  Widget build(BuildContext context) {
    final t = Text(text, style: TextStyle(color: context.c.muted, fontSize: 13.5));
    if (icon == null) return t;
    return Row(crossAxisAlignment: CrossAxisAlignment.start, children: [Icon(icon, size: 16, color: context.c.muted), const SizedBox(width: 6), Expanded(child: t)]);
  }
}

/// A coloured info/warning box.
class Banner2 extends StatelessWidget {
  const Banner2({super.key, required this.child, this.color, this.icon});
  final Widget child;
  final Color? color;
  final IconData? icon;
  @override
  Widget build(BuildContext context) {
    final col = color ?? context.c.warn;
    return Container(
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(color: col.withValues(alpha: .10), borderRadius: BorderRadius.circular(14), border: Border.all(color: col.withValues(alpha: .35))),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        if (icon != null) ...[Icon(icon, color: col, size: 22), const SizedBox(width: 10)],
        Expanded(child: DefaultTextStyle.merge(style: TextStyle(color: context.c.ink), child: child)),
      ]),
    );
  }
}

/// Rebuilds every [period] (for "5 min left" style text).
class Ticker extends StatefulWidget {
  const Ticker({super.key, required this.builder, this.period = const Duration(seconds: 30)});
  final WidgetBuilder builder;
  final Duration period;
  @override
  State<Ticker> createState() => _TickerState();
}

class _TickerState extends State<Ticker> {
  Timer? _t;
  @override
  void initState() {
    super.initState();
    _t = Timer.periodic(widget.period, (_) {
      if (mounted) setState(() {});
    });
  }

  @override
  void dispose() {
    _t?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => widget.builder(context);
}
