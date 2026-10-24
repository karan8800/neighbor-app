import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/features/updates/app_update_io.dart';

void main() {
  late Directory directory;
  FileAppUpdatePreferences preferences() =>
      FileAppUpdatePreferences(supportDirectory: () async => directory);

  setUp(() async {
    directory = await Directory.systemTemp.createTemp('neighbor-snooze-test-');
  });
  tearDown(() async {
    await directory.delete(recursive: true);
  });

  test(
    'Later survives a fresh preferences instance with its exact deadline',
    () async {
      expect(await preferences().load(), isNull);
      final deadline = DateTime.utc(2026, 10, 26, 12, 30);
      await preferences().save(UpdateSnooze(9, deadline));
      final restored = await preferences().load();
      expect(restored?.versionCode, 9);
      expect(
        restored?.until.millisecondsSinceEpoch,
        deadline.millisecondsSinceEpoch,
      );
    },
  );

  test('malformed, oversized and invalid preferences are ignored', () async {
    final file = File('${directory.path}/app-update-snooze.json');
    for (final value in [
      '{',
      'x' * 1025,
      '[]',
      '{"version":"9","until":1}',
      '{"version":9}',
    ]) {
      await file.writeAsString(value);
      expect(await preferences().load(), isNull);
    }
  });

  test(
    'queued saves preserve the last version and complete atomically',
    () async {
      final store = preferences();
      final first = DateTime.utc(2026, 10, 26);
      final last = first.add(const Duration(hours: 1));
      await Future.wait([
        store.save(UpdateSnooze(9, first)),
        store.save(UpdateSnooze(10, last)),
      ]);
      final restored = await preferences().load();
      expect(restored?.versionCode, 10);
      expect(
        restored?.until.millisecondsSinceEpoch,
        last.millisecondsSinceEpoch,
      );
      expect(
        await File('${directory.path}/app-update-snooze.json.tmp').exists(),
        isFalse,
      );
    },
  );

  test('unavailable storage does not prevent later recovery', () async {
    var unavailable = true;
    final store = FileAppUpdatePreferences(
      supportDirectory: () async {
        if (unavailable) throw const FileSystemException('Storage unavailable');
        return directory;
      },
    );
    final value = UpdateSnooze(9, DateTime.utc(2026, 10, 26));
    await store.save(value);
    expect(await store.load(), isNull);
    unavailable = false;
    await store.save(value);
    expect((await store.load())?.versionCode, 9);
  });
}
