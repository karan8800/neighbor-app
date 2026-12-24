import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'core/store.dart';
import 'rider_app.dart';

/// Standalone entrypoint for the NeighborDoor Rider APK (`com.aitainment.neighbor.rider`):
///   flutter build apk --release -t lib/main_rider.dart --dart-define=API_BASE=https://neighbor-app.onrender.com
void main() {
  runZonedGuarded(() {
    WidgetsFlutterBinding.ensureInitialized();
    FlutterError.onError = (details) {
      FlutterError.presentError(details);
      if (kReleaseMode) {
        debugPrint('Flutter error: ${details.exceptionAsString()}');
      }
    };
    PlatformDispatcher.instance.onError = (error, stack) {
      debugPrint('Uncaught: $error');
      return true;
    };
    unawaited(
      SystemChrome.setPreferredOrientations([DeviceOrientation.portraitUp]),
    );
    runApp(const RiderApp());
    unawaited(AppStore.instance.start());
  }, (error, stack) => debugPrint('Uncaught (zone): $error'));
}
