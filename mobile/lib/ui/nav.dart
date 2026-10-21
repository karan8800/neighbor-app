import 'package:flutter/foundation.dart';

/// Which bottom tab is open, and which inner tab each section shows.
///
/// Tabs: home, bike, food, rent, sell, chats.
/// Inner tabs: food → 'ready' | 'ask' | 'sell'; bike → 'direct' | 'seg'; sell → 'buy' | 'sell'; home → 'offer' | 'need'.
class AppNav extends ChangeNotifier {
  AppNav._();
  static final AppNav instance = AppNav._();

  static const tabs = ['home', 'bike', 'food', 'rent', 'sell', 'chats'];

  String tab = 'home';
  final Map<String, String> _sub = {};

  /// Opens a bottom tab, optionally on an inner tab.
  void go(String t, {String? sub}) {
    if (!tabs.contains(t)) t = 'home';
    tab = t;
    if (sub != null) _sub[t] = sub;
    notifyListeners();
  }

  String? sub(String t) => _sub[t];

  void setSub(String t, String s) {
    if (_sub[t] == s) return;
    _sub[t] = s;
    notifyListeners();
  }

  int get index => tabs.indexOf(tab).clamp(0, tabs.length - 1);
}
