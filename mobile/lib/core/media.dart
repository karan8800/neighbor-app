import 'dart:async';
import 'dart:io';

import 'package:audioplayers/audioplayers.dart';
import 'package:file_selector/file_selector.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:image_picker/image_picker.dart';
import 'package:path_provider/path_provider.dart';
import 'package:record/record.dart';
import 'package:url_launcher/url_launcher.dart';

import 'api.dart';
import 'config.dart';
import 'json.dart';
import 'models.dart';
import '../ui/widgets.dart' show toast;

/// A file on the server, as returned by POST /v1/uploads.
class Uploaded {
  const Uploaded({required this.id, required this.kind, required this.name, required this.size, required this.dur});
  final String id, kind, name; // kind: img | pdf | voice
  final int size, dur;

  static Uploaded parse(Map<String, dynamic> r) =>
      Uploaded(id: asStr(r['id'], 64), kind: asStr(r['k'], 8), name: asStr(r['n'], 60), size: asInt(r['s']), dur: asInt(r['d']));

  Attachment get asAttachment => Attachment(id: id, kind: kind, name: name, size: size, dur: dur);
}

/// Picking, uploading and playing photos, PDFs and voice notes.
class Media {
  Media._();
  static final _picker = ImagePicker();

  /// Lets the person take a photo or choose one. Photos are resized on the phone (max 1600 px).
  static Future<Uint8List?> pickPhoto(BuildContext context, {String title = 'Add a photo'}) async {
    final source = await showModalBottomSheet<ImageSource>(
      context: context,
      showDragHandle: true,
      builder: (ctx) => SafeArea(
        child: Column(mainAxisSize: MainAxisSize.min, children: [
          Padding(padding: const EdgeInsets.only(bottom: 8), child: Text(title, style: Theme.of(ctx).textTheme.titleMedium)),
          ListTile(leading: const Icon(Icons.photo_camera_outlined), title: const Text('Take a photo'), onTap: () => Navigator.pop(ctx, ImageSource.camera)),
          ListTile(leading: const Icon(Icons.photo_library_outlined), title: const Text('Choose from gallery'), onTap: () => Navigator.pop(ctx, ImageSource.gallery)),
          const SizedBox(height: 8),
        ]),
      ),
    );
    if (source == null) return null;
    try {
      final f = await _picker.pickImage(source: source, maxWidth: 1600, maxHeight: 1600, imageQuality: 80, requestFullMetadata: false);
      return f == null ? null : await f.readAsBytes();
    } on Object {
      if (context.mounted) _toast(context, "Couldn't open the camera or gallery. Allow access in Settings and try again.");
      return null;
    }
  }

  /// Several photos from the gallery (up to [limit]).
  static Future<List<Uint8List>> pickPhotos(BuildContext context, {int limit = 6}) async {
    try {
      final files = await _picker.pickMultiImage(maxWidth: 1600, maxHeight: 1600, imageQuality: 80, limit: limit < 2 ? 2 : limit, requestFullMetadata: false);
      final out = <Uint8List>[];
      for (final f in files.take(limit)) {
        out.add(await f.readAsBytes());
      }
      return out;
    } on Object {
      if (context.mounted) _toast(context, "Couldn't open the gallery. Allow access in Settings and try again.");
      return const [];
    }
  }

  /// A PDF from the phone (max 5 MB on the server).
  static Future<({Uint8List bytes, String name})?> pickPdf(BuildContext context) async {
    try {
      final f = await openFile(acceptedTypeGroups: const [
        XTypeGroup(label: 'PDF', extensions: ['pdf'], mimeTypes: ['application/pdf']),
      ]);
      if (f == null) return null;
      final bytes = await f.readAsBytes();
      if (bytes.length > 5 << 20) {
        if (context.mounted) _toast(context, 'That PDF is too big. Pick one under 5 MB.');
        return null;
      }
      return (bytes: bytes, name: f.name.isEmpty ? 'document.pdf' : f.name);
    } on Object {
      if (context.mounted) _toast(context, "Couldn't open your files. Try again.");
      return null;
    }
  }

  static Future<Uploaded> uploadPhoto(Uint8List bytes) async =>
      Uploaded.parse(await Api.instance.upload(bytes, kind: 'photo', contentType: _imageType(bytes)));

  static Future<Uploaded> uploadPdf(Uint8List bytes, String name) async =>
      Uploaded.parse(await Api.instance.upload(bytes, kind: 'pdf', query: {'name': name.length > 60 ? name.substring(0, 60) : name}, contentType: 'application/pdf'));

  static Future<Uploaded> uploadVoice(Uint8List bytes, int seconds) async =>
      Uploaded.parse(await Api.instance.upload(bytes, kind: 'voice', query: {'dur': '$seconds'}, contentType: 'audio/mp4'));

  static String _imageType(Uint8List b) {
    if (b.length > 3 && b[0] == 0x89 && b[1] == 0x50) return 'image/png';
    if (b.length > 12 && b[8] == 0x57 && b[9] == 0x45) return 'image/webp';
    return 'image/jpeg';
  }

  /// Opens a PDF in the phone's PDF viewer (through a 10-minute link from the server).
  static Future<void> openPdf(BuildContext context, String fileId) async {
    try {
      final r = await Api.instance.post('/uploads/$fileId/link');
      final path = asStr(r['url'], 400);
      if (path.isEmpty) throw ApiException('unknown', "Couldn't open the PDF.");
      final uri = Uri.parse(AppConfig.apiBase).resolve(path);
      if (!await launchUrl(uri, mode: LaunchMode.externalApplication) && context.mounted) _toast(context, "Couldn't open the PDF. Install a PDF viewer or a browser.");
    } on ApiException catch (e) {
      if (context.mounted) _toast(context, e.message);
    }
  }

  // drawn above any open sheet (a SnackBar would be hidden behind the sheet that asked for the file)
  static void _toast(BuildContext context, String t) => toast(t);
}

/// Records a voice note (AAC in .m4a, mono, small files). Max 120 seconds.
class VoiceRecorder {
  final AudioRecorder _rec = AudioRecorder();
  DateTime? _started;
  String? _path;

  static const maxSeconds = 120;

  Future<bool> start() async {
    if (!await _rec.hasPermission()) return false;
    final dir = await getTemporaryDirectory();
    _path = '${dir.path}/voice_${DateTime.now().millisecondsSinceEpoch}.m4a';
    await _rec.start(const RecordConfig(encoder: AudioEncoder.aacLc, bitRate: 48000, sampleRate: 22050, numChannels: 1), path: _path!);
    _started = DateTime.now();
    return true;
  }

  int get seconds => _started == null ? 0 : DateTime.now().difference(_started!).inSeconds;

  /// Stops and returns the recording, or null if it was too short.
  Future<({Uint8List bytes, int seconds})?> stop() async {
    final secs = seconds;
    final path = await _rec.stop();
    _started = null;
    if (path == null) return null;
    final f = File(path);
    try {
      if (secs < 1 || !await f.exists()) return null;
      return (bytes: await f.readAsBytes(), seconds: secs.clamp(1, maxSeconds));
    } finally {
      unawaited(f.delete().then((_) {}, onError: (Object _) {}));
    }
  }

  Future<void> cancel() async {
    _started = null;
    try {
      await _rec.cancel();
    } on Object {
      // nothing recorded
    }
  }

  Future<void> dispose() => _rec.dispose();
}

/// Plays voice notes, one at a time. Screens listen to [state] to draw play/pause and progress.
class VoicePlayer {
  VoicePlayer._() {
    // keep the note loaded after it ends, so tapping play again starts it over
    unawaited(_player.setReleaseMode(ReleaseMode.stop).catchError((Object _) {}));
    _player.onPositionChanged.listen((p) => state.value = state.value.copy(position: p));
    _player.onDurationChanged.listen((d) => state.value = state.value.copy(duration: d));
    _player.onPlayerComplete.listen((_) => state.value = VoiceState(id: state.value.id));
    _player.onPlayerStateChanged.listen((s) => state.value = state.value.copy(playing: s == PlayerState.playing));
  }
  static final VoicePlayer instance = VoicePlayer._();

  final AudioPlayer _player = AudioPlayer();
  final ValueNotifier<VoiceState> state = ValueNotifier(const VoiceState());
  final Map<String, String> _files = {}; // file id -> local path

  Future<void> toggle(String fileId) async {
    final st = state.value;
    if (st.id == fileId && st.loading) return; // a second tap while it downloads
    if (st.id == fileId && st.playing) {
      await _player.pause();
      return;
    }
    if (st.id == fileId && st.position > Duration.zero) {
      await _player.resume();
      return;
    }
    state.value = VoiceState(id: fileId, loading: true);
    try {
      // stop the note that was playing first, so its progress doesn't show on this one
      await _player.stop();
      var path = _files[fileId];
      if (path == null || !File(path).existsSync()) {
        final bytes = await Api.instance.download(fileId, maxBytes: 4 << 20);
        final dir = await getTemporaryDirectory();
        path = '${dir.path}/vn_$fileId';
        await File(path).writeAsBytes(bytes, flush: true);
        _files[fileId] = path;
      }
      if (state.value.id != fileId) return; // another note was tapped (or playback stopped) meanwhile
      await _player.play(DeviceFileSource(path));
      if (state.value.id == fileId) state.value = state.value.copy(loading: false, playing: true);
    } on Object {
      if (state.value.id == fileId) state.value = const VoiceState();
      rethrow;
    }
  }

  Future<void> stop() async {
    await _player.stop();
    state.value = const VoiceState();
  }
}

@immutable
class VoiceState {
  const VoiceState({this.id, this.playing = false, this.loading = false, this.position = Duration.zero, this.duration = Duration.zero});
  final String? id;
  final bool playing, loading;
  final Duration position, duration;

  VoiceState copy({bool? playing, bool? loading, Duration? position, Duration? duration}) =>
      VoiceState(id: id, playing: playing ?? this.playing, loading: loading ?? this.loading, position: position ?? this.position, duration: duration ?? this.duration);
}
