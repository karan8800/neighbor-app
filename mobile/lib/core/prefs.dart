import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:path_provider/path_provider.dart';

import 'json.dart';

/// Small settings kept on the phone (not secret): read chats, saved items, recent places.
/// Stored as one JSON file; writes are batched.
class Prefs {
  Prefs._();
  static final Prefs instance = Prefs._();

  Map<String, dynamic> _data = {};
  File? _file;
  Timer? _saveTimer;

  Future<void> load() async {
    try {
      final dir = await getApplicationSupportDirectory();
      _file = File('${dir.path}/prefs.json');
      if (await _file!.exists()) _data = asMap(jsonDecode(await _file!.readAsString()));
    } on Object {
      _data = {};
    }
  }

  Object? get(String key) => _data[key];

  void set(String key, Object? value) {
    if (value == null) {
      if (!_data.containsKey(key)) return;
      _data.remove(key);
    } else {
      _data[key] = value;
    }
    if (_file == null) return;
    _saveTimer?.cancel();
    _saveTimer = Timer(const Duration(milliseconds: 400), _save);
  }

  Future<void> _save() async {
    final f = _file;
    if (f == null) return;
    try {
      final tmp = File('${f.path}.tmp');
      await tmp.writeAsString(jsonEncode(_data), flush: true);
      await tmp.rename(f.path);
    } on Object {
      // not critical: these are conveniences
    }
  }

  Future<void> clear() async {
    _data = {};
    await _save();
  }

  // ---- helpers ----
  Set<String> stringSet(String key) => asList(get(key)).whereType<String>().toSet();
  void setStringSet(String key, Set<String> v) => set(key, v.take(500).toList());

  Map<String, int> intMap(String key) {
    final out = <String, int>{};
    asMap(get(key)).forEach((k, v) => out[k] = asInt(v));
    return out;
  }
}
