import 'dart:async';

import 'package:audioplayers/audioplayers.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

/// Plays the custom looping delivery-offer alarm on the Android alarm stream so riders
/// hear incoming offers even when media or ringer volume is turned down.
///
/// The player is created lazily so non-offer sessions and headless tests never touch
/// native audio channels until an offer actually arrives.
class RiderOfferAlarm {
  RiderOfferAlarm({this.assetPath = 'audio/rider_offer.mp3'});

  final String assetPath;

  AudioPlayer? _player;
  Timer? _hapticTimer;
  String _offerId = '';
  bool _muted = false;
  bool _playing = false;
  bool _disposed = false;
  int _gen = 0;

  bool get muted => _muted;
  bool get playing => _playing;
  String get activeOfferId => _offerId;

  static final AudioContext _alarmContext = AudioContext(
    android: const AudioContextAndroid(
      contentType: AndroidContentType.sonification,
      usageType: AndroidUsageType.alarm,
      audioFocus: AndroidAudioFocus.gainTransient,
      stayAwake: true,
    ),
  );

  /// Aligns playback with the currently open offer ID (null stops the alarm immediately).
  void sync({required String? offerId}) {
    if (_disposed) return;
    final next = (offerId ?? '').trim();
    if (next.isEmpty) {
      if (_offerId.isNotEmpty || _playing) stop();
      return;
    }
    if (next == _offerId) return;
    _offerId = next;
    _muted = false;
    unawaited(_startRinging());
  }

  void toggleMute() {
    if (_disposed || _offerId.isEmpty) return;
    _muted = !_muted;
    if (_muted) {
      unawaited(_stopOutput());
    } else {
      unawaited(_startRinging());
    }
  }

  void stop() {
    _gen++;
    _offerId = '';
    _muted = false;
    unawaited(_stopOutput());
  }

  @protected
  Future<void> startSound() async {
    final player = _player ??= AudioPlayer();
    await player.setReleaseMode(ReleaseMode.loop);
    await player.play(AssetSource(assetPath), volume: 1.0, ctx: _alarmContext);
  }

  @protected
  Future<void> stopSound() async {
    final player = _player;
    if (player == null) return;
    await player.stop();
  }

  @protected
  void pulseHaptic() {
    unawaited(HapticFeedback.heavyImpact());
  }

  Future<void> _startRinging() async {
    final my = ++_gen;
    _playing = true;
    _hapticTimer?.cancel();
    pulseHaptic();
    _hapticTimer = Timer.periodic(const Duration(seconds: 2), (_) {
      if (_disposed || _muted || _offerId.isEmpty || my != _gen) return;
      pulseHaptic();
    });
    try {
      await startSound();
      if (_disposed || _muted || _offerId.isEmpty || my != _gen) {
        await stopSound();
      }
    } on Object {
      // Keep the offer card and countdown usable even if audio output fails on a device.
    }
  }

  Future<void> _stopOutput() async {
    _gen++;
    _playing = false;
    _hapticTimer?.cancel();
    _hapticTimer = null;
    try {
      await stopSound();
    } on Object {
      // Ignore teardown errors from an already released audio player.
    }
  }

  void dispose() {
    if (_disposed) return;
    _disposed = true;
    _gen++;
    _offerId = '';
    _playing = false;
    _hapticTimer?.cancel();
    _hapticTimer = null;
    final player = _player;
    _player = null;
    if (player != null) {
      unawaited(player.dispose().catchError((Object _) {}));
    }
  }
}
