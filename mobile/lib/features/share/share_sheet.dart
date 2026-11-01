import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/json.dart';
import '../../core/models.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';

// Sharing a listing, a request or a trip as a link (POST /v1/share). The server decides who may share
// what; these rules only decide where a Share button is shown, and match the server's `shareMode`.

/// Whether [me] should see a Share button for [p].
/// - Market items ("sell") and ready home food ("dish"): anyone, while the listing is live.
/// - Requests ("food", "rent", "bike"): only the person who posted them, while open.
/// - Never a food order placed from a dish listing, or a segmented ride leg.
bool canSharePost(Post p, String? me, {bool expired = false}) {
  if (p.fromDish.isNotEmpty || p.seg != null || p.raw['seg'] != null) return false;
  if (p.status != 'open' || expired || p.raw['hidden'] == true) return false;
  switch (p.kind) {
    case 'sell':
    case 'dish':
      return true;
    case 'food':
    case 'rent':
    case 'bike':
      return me != null && me.isNotEmpty && p.by == me;
  }
  return false;
}

/// Whether the driver should see a Share button for one of their own open trips.
bool canShareTrip(int departAt, int nowMs) => departAt > nowMs;

/// The full link to send, from the server's link (usually relative, like "/s/abc?k=..."). Null when
/// the server sent nothing usable.
String? shareLink(String base, String url) {
  final u = url.trim();
  if (u.isEmpty) return null;
  final Uri abs;
  try {
    abs = Uri.parse(base).resolve(u);
  } on FormatException {
    return null;
  }
  if (abs.scheme != 'https' && abs.scheme != 'http') return null;
  if (abs.host.isEmpty) return null;
  return abs.toString();
}

/// The WhatsApp link that opens a new message with [text] and [link] filled in.
Uri whatsAppShareUri(String text, String link) {
  final msg = text.trim().isEmpty ? link : '${text.trim()}\n$link';
  return Uri.parse('https://wa.me/?text=${Uri.encodeComponent(msg)}');
}

/// Asks the server for a share link for a post (or, with [trip], one of my trips) and shows the Share
/// sheet. Errors (owner only, no longer available...) are shown as toasts.
Future<void> shareThing(BuildContext context, {String? post, String? trip}) async {
  final body = trip != null ? {'trip': trip} : {'post': post ?? ''};
  final r = await runAction(context, () => Api.instance.post('/share', body), refresh: false);
  if (r == null || !context.mounted) return;
  final link = shareLink(AppConfig.apiBase, asStr(r['url'], 500));
  if (link == null) {
    showToast(context, "Couldn't make a link right now. Please try again.");
    return;
  }
  await showShareSheet(context, title: asStr(r['title'], 120), text: asStr(r['text'], 300), link: link);
}

/// The Share sheet: WhatsApp or copy the link.
Future<void> showShareSheet(BuildContext context, {required String title, required String text, required String link}) {
  return showAppSheet<void>(context, builder: (sheet) {
    final c = sheet.c;
    return SheetBody(
      title: 'Share',
      subtitle: title.isEmpty ? null : title,
      children: [
        FilledButton.icon(
          style: FilledButton.styleFrom(minimumSize: const Size(64, 48), backgroundColor: const Color(0xFF1DA851), foregroundColor: Colors.white),
          onPressed: () async {
            final ok = await openLink(sheet, whatsAppShareUri(text, link), failText: "WhatsApp isn't available. Use Copy link instead.");
            if (ok && sheet.mounted) Navigator.pop(sheet);
          },
          icon: const Icon(Icons.chat_rounded, size: 20),
          label: const Text('Share on WhatsApp'),
        ),
        gap8,
        OutlinedButton.icon(
          style: OutlinedButton.styleFrom(minimumSize: const Size(64, 48)),
          onPressed: () async {
            await Clipboard.setData(ClipboardData(text: link));
            if (sheet.mounted) Navigator.pop(sheet);
            toast('Link copied');
          },
          icon: const Icon(Icons.link_rounded, size: 20),
          label: const Text('Copy link'),
        ),
        gap12,
        Text(link, maxLines: 2, overflow: TextOverflow.ellipsis, style: TextStyle(color: c.muted, fontSize: 12.5)),
      ],
    );
  });
}

/// A Share button for a post or one of my trips. [compact] shows only an icon (for card corners and
/// sheet headers); otherwise it's a small outlined "Share" button for a row of actions.
class ShareButton extends StatefulWidget {
  const ShareButton({super.key, this.postId, this.tripId, this.compact = false, this.onPhoto = false})
      : assert(postId != null || tripId != null);
  final String? postId, tripId;
  final bool compact;

  /// Drawn over a photo: a white round background so it stays visible.
  final bool onPhoto;

  @override
  State<ShareButton> createState() => _ShareButtonState();
}

class _ShareButtonState extends State<ShareButton> {
  bool _busy = false;

  Future<void> _run() async {
    if (_busy) return;
    setState(() => _busy = true);
    try {
      await shareThing(context, post: widget.postId, trip: widget.tripId);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    if (widget.compact) {
      final icon = _busy
          ? const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(strokeWidth: 2.2))
          : Icon(Icons.share_outlined, size: 20, color: widget.onPhoto ? Colors.black87 : null);
      return IconButton(
        tooltip: 'Share',
        onPressed: _busy ? null : _run,
        style: widget.onPhoto
            ? IconButton.styleFrom(backgroundColor: Colors.white.withValues(alpha: .9), minimumSize: const Size(36, 36), padding: EdgeInsets.zero)
            : null,
        icon: icon,
      );
    }
    return AsyncButton(
      label: 'Share',
      icon: Icons.share_outlined,
      small: true,
      expand: false,
      outlined: true,
      onPressed: () => shareThing(context, post: widget.postId, trip: widget.tripId),
    );
  }
}
