import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'app.dart';
import 'core/store.dart';
import 'features/notify/push.dart';
import 'features/maps/nearby_controller.dart';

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
      return true; // keep the app running
    };
    unawaited(
      SystemChrome.setPreferredOrientations([DeviceOrientation.portraitUp]),
    );
    runApp(const NeighborApp());
    NearbyService.instance.start();
    unawaited(
      AppStore.instance.start().whenComplete(
        () => PushService.instance.start(),
      ),
    );
  }, (error, stack) => debugPrint('Uncaught (zone): $error'));
}
