import 'dart:async';

import 'package:google_sign_in/google_sign_in.dart';

/// Google's account picker on the phone. Set up once per app run (google_sign_in allows one initialize).
class GoogleAuth {
  GoogleAuth._();
  static Future<void>? _ready;

  /// Shows the Google account picker and returns the ID token for the server, or null if the person
  /// closed the picker. Throws GoogleSignInException for real failures.
  static Future<String?> idToken(String serverClientId) async {
    final g = GoogleSignIn.instance;
    _ready ??= g.initialize(serverClientId: serverClientId).catchError((Object e) {
      _ready = null; // let a later tap try again
      throw e;
    });
    await _ready;
    try {
      final account = await g.authenticate(scopeHint: const ['email']);
      final token = account.authentication.idToken;
      return (token == null || token.isEmpty) ? null : token;
    } on GoogleSignInException catch (e) {
      if (e.code == GoogleSignInExceptionCode.canceled || e.code == GoogleSignInExceptionCode.interrupted) return null;
      rethrow;
    } finally {
      // forget the choice so the next login can pick another account
      unawaited(g.signOut().catchError((Object _) {}));
    }
  }
}
