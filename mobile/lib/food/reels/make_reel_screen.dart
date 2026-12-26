import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:image_picker/image_picker.dart';

import '../../core/api.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../api.dart';
import '../models.dart';
import '../theme.dart';
import '../widgets.dart';
import 'mp4_probe.dart';

void openMakeReel(BuildContext context, FoodOrder order, {FoodApi? api}) =>
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => MakeReelScreen(order: order, api: api))));

void openMyReels(BuildContext context, {FoodApi? api}) =>
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => MyReelsScreen(api: api))));

/// Upload a verified 30-second MP4 review reel linked to one delivered order.
class MakeReelScreen extends StatefulWidget {
  const MakeReelScreen({super.key, required this.order, this.api});
  final FoodOrder order;
  final FoodApi? api;

  @override
  State<MakeReelScreen> createState() => _MakeReelScreenState();
}

class _MakeReelScreenState extends State<MakeReelScreen> {
  late final FoodApi _api = widget.api ?? FoodApi.instance;
  late final List<FoodOrderItem> _dishes = widget.order.items.where((i) => !i.removed && i.itemId.isNotEmpty).toList();
  late String _itemId = _dishes.length == 1 ? _dishes.first.itemId : '';
  final _caption = TextEditingController();
  File? _file;
  int _bytes = 0;
  int? _durationMs;
  double _progress = 0;
  String _stage = '';
  String? _error;
  bool _busy = false;
  bool _picking = false;

  @override
  void dispose() {
    _caption.dispose();
    super.dispose();
  }

  Future<void> _pickVideo(ImageSource source) async {
    if (_busy || _picking) return;
    setState(() {
      _picking = true;
      _error = null;
    });
    try {
      final picked = await ImagePicker().pickVideo(
        source: source,
        preferredCameraDevice: CameraDevice.rear,
        maxDuration: const Duration(seconds: 30),
      );
      if (picked == null || !mounted) return;
      final file = File(picked.path);
      final bytes = await file.length();
      final info = await probeMp4File(file);
      final err = validateReelFile(bytes: bytes, info: info);
      if (!mounted) return;
      if (err != null) {
        setState(() {
          _file = null;
          _bytes = 0;
          _durationMs = null;
          _error = err;
        });
        return;
      }
      setState(() {
        _file = file;
        _bytes = bytes;
        _durationMs = info.durationMs;
        _error = null;
      });
    } on PlatformException catch (e) {
      if (!mounted) return;
      final msg = e.message?.trim() ?? '';
      setState(() {
        _error = msg.isNotEmpty
            ? msg
            : (source == ImageSource.camera
                  ? "Couldn't open the camera. Allow access in Settings and try again."
                  : "Couldn't open the gallery. Allow access in Settings and try again.");
      });
    } on Object {
      if (!mounted) return;
      setState(() {
        _error = source == ImageSource.camera
            ? "Couldn't read the recorded video. Please try again."
            : "Couldn't read that video file. Please choose another MP4.";
      });
    } finally {
      if (mounted) setState(() => _picking = false);
    }
  }

  Future<void> _putToR2(FoodReelUpload upload, File file) async {
    final uri = Uri.parse(upload.url);
    final client = HttpClient()..connectionTimeout = const Duration(seconds: 20);
    try {
      final req = await client.putUrl(uri);
      req.headers.set(HttpHeaders.contentTypeHeader, upload.contentType);
      req.contentLength = await file.length();
      final total = req.contentLength;
      var sent = 0;
      await for (final chunk in file.openRead()) {
        req.add(chunk);
        sent += chunk.length;
        if (mounted && total > 0) {
          setState(() {
            _progress = (sent / total).clamp(0.0, 1.0);
            _stage = 'Uploading video… ${(_progress * 100).round()}%';
          });
        }
      }
      final resp = await req.close().timeout(const Duration(minutes: 3));
      await resp.drain<void>();
      if (resp.statusCode < 200 || resp.statusCode >= 300) {
        throw ApiException('upload_failed', 'Upload failed (HTTP ${resp.statusCode}). Please try again.');
      }
    } finally {
      client.close(force: true);
    }
  }

  Future<void> _submit() async {
    if (_busy) return;
    final file = _file;
    final dur = _durationMs;
    if (file == null || dur == null) {
      setState(() => _error = 'Choose a 3–30 second MP4 video first.');
      return;
    }
    if (_dishes.length > 1 && _itemId.isEmpty) {
      setState(() => _error = 'Choose which dish from this order is shown in your reel.');
      return;
    }
    setState(() {
      _busy = true;
      _error = null;
      _progress = 0.05;
      _stage = 'Preparing upload…';
    });
    var createdId = '';
    try {
      final upload = await _api.createReel(
        orderId: widget.order.id,
        bytes: _bytes,
        durationMs: dur,
        caption: _caption.text.trim(),
        itemId: _itemId,
      );
      createdId = upload.reel.id;
      await _putToR2(upload, file);
      if (mounted) {
        setState(() {
          _progress = 1.0;
          _stage = 'Verifying video…';
        });
      }
      await _api.reelUploaded(createdId);
      createdId = '';
      if (!mounted) return;
      showToast(context, 'Reel submitted! Our team will review it shortly.');
      Navigator.of(context).pop(true);
    } on ApiException catch (e) {
      if (createdId.isNotEmpty) unawaited(_api.deleteReel(createdId).catchError((_) {}));
      if (mounted) setState(() => _error = e.message);
    } on SocketException {
      if (createdId.isNotEmpty) unawaited(_api.deleteReel(createdId).catchError((_) {}));
      if (mounted) setState(() => _error = 'Check your internet connection and try again.');
    } finally {
      if (mounted) {
        setState(() {
          _busy = false;
          _stage = '';
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final mb = (_bytes / (1024 * 1024)).toStringAsFixed(1);
    return Scaffold(
      appBar: AppBar(title: const Text('Make reel on this food')),
      body: ListView(
        padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x2, Sp.side, Sp.x6),
        children: [
          FoodCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(widget.order.restaurantName, style: tt.titleMedium),
                const SizedBox(height: 2),
                Text('Verified order ${widget.order.ref} · 3 to 30 second MP4 (max 40 MB)', style: tt.bodySmall?.copyWith(color: c.muted)),
              ],
            ),
          ),
          const SizedBox(height: Sp.x3),
          FoodCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Wrap(
                  spacing: Sp.x2,
                  runSpacing: Sp.x2,
                  children: [
                    FilledButton.tonalIcon(
                      onPressed: (_busy || _picking) ? null : () => unawaited(_pickVideo(ImageSource.camera)),
                      icon: const Icon(Icons.videocam_outlined),
                      label: Text(_file == null ? 'Record video' : 'Record again'),
                    ),
                    OutlinedButton.icon(
                      onPressed: (_busy || _picking) ? null : () => unawaited(_pickVideo(ImageSource.gallery)),
                      icon: const Icon(Icons.video_library_outlined),
                      label: Text(_file == null ? 'Choose from gallery' : 'Choose another'),
                    ),
                  ],
                ),
                const SizedBox(height: Sp.x2),
                Text(
                  'Tip: Record in 720p or 1080p so a 30 s video stays under 40 MB.',
                  style: tt.bodySmall?.copyWith(color: c.muted),
                ),
                if (_file != null && _durationMs != null) ...[
                  const SizedBox(height: Sp.x2),
                  Text('Ready: $mb MB · ${(_durationMs! / 1000).round()} s MP4', style: tt.bodySmall?.copyWith(color: c.ok, fontWeight: FontWeight.w600)),
                ],
                if (_dishes.length > 1) ...[
                  const SizedBox(height: Sp.x4),
                  Text('Which dish is in this reel?', style: tt.titleSmall),
                  const SizedBox(height: Sp.x2),
                  for (final d in _dishes)
                    InkWell(
                      borderRadius: BorderRadius.circular(Rd.m),
                      onTap: (_busy || _picking) ? null : () => setState(() => _itemId = d.itemId),
                      child: Padding(
                        padding: const EdgeInsets.symmetric(vertical: Sp.x2, horizontal: 2),
                        child: Row(
                          children: [
                            Icon(
                              _itemId == d.itemId ? Icons.radio_button_checked_rounded : Icons.radio_button_off_rounded,
                              color: _itemId == d.itemId ? c.accent : c.muted,
                              size: 20,
                            ),
                            const SizedBox(width: Sp.x2),
                            VegMark(d.isVeg, size: 13),
                            const SizedBox(width: 6),
                            Expanded(child: Text(d.name, maxLines: 1, overflow: TextOverflow.ellipsis)),
                          ],
                        ),
                      ),
                    ),
                ],
                const SizedBox(height: Sp.x4),
                TextField(
                  controller: _caption,
                  enabled: !_busy && !_picking,
                  maxLength: 300,
                  maxLines: 3,
                  decoration: const InputDecoration(
                    labelText: 'Caption (optional)',
                    hintText: 'Honest review of how the food tasted',
                    border: OutlineInputBorder(),
                  ),
                ),
                if (_busy) ...[
                  const SizedBox(height: Sp.x2),
                  Text(_stage, style: tt.bodySmall?.copyWith(color: c.muted)),
                  const SizedBox(height: 6),
                  LinearProgressIndicator(value: _progress > 0 ? _progress : null),
                ],
                if (_error != null) ...[
                  const SizedBox(height: Sp.x2),
                  Text(_error!, style: tt.bodySmall?.copyWith(color: c.danger, fontWeight: FontWeight.w600)),
                ],
                const SizedBox(height: Sp.x4),
                CtaButton(label: 'Submit reel', onPressed: (_busy || _picking) ? null : _submit),
                const SizedBox(height: Sp.x2),
                Text(
                  'Our team checks every reel before it goes live. When others order from your reel, you earn commission from NeighborDoor’s fee after the restaurant is paid out.',
                  style: tt.bodySmall?.copyWith(color: c.muted),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// Shows the user's own uploaded reels and lets them delete any of them.
class MyReelsScreen extends StatefulWidget {
  const MyReelsScreen({super.key, this.api});
  final FoodApi? api;

  @override
  State<MyReelsScreen> createState() => _MyReelsScreenState();
}

class _MyReelsScreenState extends State<MyReelsScreen> {
  late final FoodApi _api = widget.api ?? FoodApi.instance;
  final List<FoodReel> _items = [];
  bool _loading = true;
  String? _error;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final page = await _api.myReels();
      if (!mounted) return;
      setState(() {
        _items
          ..clear()
          ..addAll(page.items);
      });
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  Future<void> _delete(FoodReel r) async {
    if (!await confirm(context, title: 'Delete this reel?', body: 'Customers will stop seeing it and the video will be removed.', ok: 'Delete', cancel: 'Keep', danger: true)) {
      return;
    }
    try {
      await _api.deleteReel(r.id);
      if (!mounted) return;
      setState(() => _items.removeWhere((x) => x.id == r.id));
      showToast(context, 'Reel deleted.');
    } on ApiException catch (e) {
      if (mounted) showToast(context, e.message);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    return Scaffold(
      appBar: AppBar(title: const Text('My reels')),
      body: _loading
          ? const LoadState()
          : _items.isEmpty
          ? (_error != null
                ? LoadState(error: _error, onRetry: _load)
                : const Center(
                    child: FoodEmpty(
                      icon: Icons.video_library_outlined,
                      title: 'No reels yet',
                      body: 'Open any delivered order in Previous Orders and tap Make reel on this food.',
                    ),
                  ))
          : RefreshIndicator(
              onRefresh: _load,
              child: ListView.separated(
                padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x2, Sp.side, Sp.x6),
                itemCount: _items.length,
                separatorBuilder: (_, _) => const SizedBox(height: Sp.x3),
                itemBuilder: (context, i) {
                  final r = _items[i];
                  final (label, color) = switch (r.status) {
                    'live' => ('Live', c.ok),
                    'rejected' => ('Rejected', c.danger),
                    'uploading' => ('Uploading', c.warn),
                    _ => ('In review', c.warn),
                  };
                  return FoodCard(
                    child: Row(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Row(
                                children: [
                                  Tag(label, color: color),
                                  const SizedBox(width: Sp.x2),
                                  Text(r.durationLabel, style: tt.bodySmall?.copyWith(color: c.muted)),
                                ],
                              ),
                              const SizedBox(height: 6),
                              if (r.item != null) Text(r.item!.name, style: tt.titleSmall) else if (r.restaurantName.isNotEmpty) Text(r.restaurantName, style: tt.titleSmall),
                              if (r.caption.isNotEmpty) Text(r.caption, maxLines: 2, overflow: TextOverflow.ellipsis, style: tt.bodySmall),
                              if (r.reason.isNotEmpty) ...[
                                const SizedBox(height: 4),
                                Text('Reason: ${r.reason}', style: tt.bodySmall?.copyWith(color: c.danger)),
                              ],
                            ],
                          ),
                        ),
                        IconButton(
                          tooltip: 'Delete reel',
                          onPressed: () => unawaited(_delete(r)),
                          icon: Icon(Icons.delete_outline_rounded, color: c.danger),
                        ),
                      ],
                    ),
                  );
                },
              ),
            ),
    );
  }
}
