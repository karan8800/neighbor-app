import 'dart:io';
import 'dart:typed_data';

const int reelMaxBytes = 40 * 1024 * 1024;
const int reelMinMs = 3000;
const int reelMaxMs = 30000;

class Mp4Info {
  const Mp4Info({required this.isMp4, this.durationMs});
  final bool isMp4;
  final int? durationMs;
}

/// Validates a picked video file size and MP4 duration against server reel limits (3–30 s, <= 40 MB).
String? validateReelFile({required int bytes, required Mp4Info info}) {
  if (bytes < 1) return 'That video file is empty.';
  if (bytes > reelMaxBytes) return 'That video is too big. Keep it under 40 MB.';
  if (!info.isMp4) return 'Choose an MP4 video (.mp4).';
  final d = info.durationMs;
  if (d == null || d <= 0) return "Couldn't read the length of that MP4 video. Re-export it as a standard MP4.";
  if (d < reelMinMs) return 'The video is too short. Keep it between 3 and 30 seconds.';
  if (d > reelMaxMs) return 'The video is ${(d / 1000).round()} s long. Keep it between 3 and 30 seconds.';
  return null;
}

String _tag4(Uint8List b, int o) => String.fromCharCodes(b.sublist(o, o + 4));

/// Reads duration (ms) from child boxes inside an MP4 `moov` box payload.
int? parseMoovDurationMs(Uint8List bytes) {
  if (bytes.length < 28) return null;
  final bd = ByteData.sublistView(bytes);
  var pos = 0;
  for (var i = 0; i < 64 && pos + 8 <= bytes.length; i++) {
    var size = bd.getUint32(pos);
    var hdr = 8;
    final type = _tag4(bytes, pos + 4);
    if (size == 1) {
      if (pos + 16 > bytes.length) return null;
      size = bd.getUint32(pos + 8) * 4294967296 + bd.getUint32(pos + 12);
      hdr = 16;
    } else if (size == 0) {
      size = bytes.length - pos;
    }
    if (size < hdr || pos + size > bytes.length) return null;
    if (type == 'mvhd') {
      final base = pos + hdr;
      if (base + 20 > bytes.length) return null;
      final ver = bd.getUint8(base);
      int scale = 0;
      int dur = 0;
      if (ver == 0) {
        scale = bd.getUint32(base + 12);
        dur = bd.getUint32(base + 16);
      } else if (ver == 1) {
        if (base + 32 > bytes.length) return null;
        scale = bd.getUint32(base + 20);
        dur = bd.getUint32(base + 24) * 4294967296 + bd.getUint32(base + 28);
      } else {
        return null;
      }
      return scale > 0 ? ((dur / scale) * 1000).round() : null;
    }
    pos += size;
  }
  return null;
}

/// Streams only top-level MP4 box headers and the `moov` box from disk (never loads 40 MB into RAM).
Future<Mp4Info> probeMp4File(File file) async {
  const maxMoov = 16 * 1024 * 1024;
  final raf = await file.open();
  try {
    final len = await raf.length();
    var pos = 0;
    var isMp4 = false;
    int? durationMs;
    for (var i = 0; i < 64 && pos + 8 <= len; i++) {
      await raf.setPosition(pos);
      final head = await raf.read(16);
      if (head.length < 8) break;
      final bd = ByteData.sublistView(head);
      var size = bd.getUint32(0);
      var hdr = 8;
      final type = _tag4(head, 4);
      if (size == 1) {
        if (head.length < 16) break;
        size = bd.getUint32(8) * 4294967296 + bd.getUint32(12);
        hdr = 16;
      } else if (size == 0) {
        size = len - pos;
      }
      if (i == 0) isMp4 = type == 'ftyp';
      if (!isMp4 || size < hdr || pos + size > len) break;
      if (type == 'moov') {
        final payloadLen = size - hdr;
        if (payloadLen > 0 && payloadLen <= maxMoov) {
          await raf.setPosition(pos + hdr);
          final body = await raf.read(payloadLen);
          durationMs = parseMoovDurationMs(body);
        }
        break;
      }
      pos += size;
    }
    return Mp4Info(isMp4: isMp4, durationMs: durationMs);
  } finally {
    await raf.close();
  }
}
