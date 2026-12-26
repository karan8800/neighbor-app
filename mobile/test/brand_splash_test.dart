import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/ui/brand.dart';

void main() {
  testWidgets(
    'opening screen: brand mint with the black name, in light and dark mode',
    (tester) async {
      for (final mode in [ThemeMode.light, ThemeMode.dark]) {
        await tester.binding.setSurfaceSize(const Size(360, 640));
        await tester.pumpWidget(
          MaterialApp(
            theme: ThemeData.light(),
            darkTheme: ThemeData.dark(),
            themeMode: mode,
            home: const BrandSplash(),
          ),
        );
        await tester.pump();
        expect(
          tester.widget<Scaffold>(find.byType(Scaffold)).backgroundColor,
          kBrandMint,
        );
        final name = tester.widget<Text>(find.text('NeighborDoor'));
        expect(name.style?.color, kBrandInk);
        expect(name.style?.fontFamily, 'DMSans');
        expect(find.byType(Icon), findsNothing);
        expect(find.byType(CircularProgressIndicator), findsOneWidget);
        expect(tester.takeException(), isNull);
      }
      await tester.binding.setSurfaceSize(null);
    },
  );

  testWidgets('offline splash shows Retry and Log out callbacks cleanly', (
    tester,
  ) async {
    var retries = 0, logouts = 0;
    await tester.binding.setSurfaceSize(const Size(360, 640));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    await tester.pumpWidget(
      MaterialApp(
        home: BrandSplash(
          offline: true,
          onRetry: () => retries++,
          onLogout: () => logouts++,
        ),
      ),
    );
    await tester.pump();
    expect(find.textContaining("Couldn't reach the server"), findsOneWidget);
    await tester.tap(find.text('Retry'));
    await tester.tap(find.text('Log out'));
    expect(retries, 1);
    expect(logouts, 1);
    expect(tester.takeException(), isNull);
  });

  testWidgets('offline splash renders custom startup diagnostic message', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(360, 640));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    await tester.pumpWidget(
      const MaterialApp(
        home: BrandSplash(
          offline: true,
          message: 'Server is waking up or slow.\nRetrying automatically… (timeout)',
        ),
      ),
    );
    await tester.pump();
    expect(find.textContaining('waking up'), findsOneWidget);
    expect(find.textContaining('(timeout)'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
