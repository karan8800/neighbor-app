import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/features/auth/login_screen.dart';
import 'package:neighbor/ui/brand.dart';
import 'package:neighbor/ui/theme.dart';

void main() {
  testWidgets('login page: brand name, mint Login, the five steps and Create new account fit a small phone', (tester) async {
    for (final b in Brightness.values) {
      for (final size in const [Size(320, 568), Size(360, 760)]) {
        await tester.binding.setSurfaceSize(size);
        await tester.pumpWidget(MaterialApp(key: UniqueKey(), theme: buildTheme(b), home: const LoginScreen()));
        await tester.pump(const Duration(seconds: 1));

        expect(find.byType(BrandWordmark), findsOneWidget);
        expect(find.text('NeighborDoor'), findsOneWidget);
        expect(find.text('Technologies'), findsOneWidget);
        expect(find.descendant(of: find.byType(BrandStory), matching: find.byType(Icon)), findsNWidgets(5));
        expect(find.text("I don't have an account"), findsOneWidget);
        expect(find.text('Create new account'), findsOneWidget);
        expect(find.textContaining('Rides, home food'), findsNothing);

        final login = tester.widget<Material>(find.ancestor(of: find.text('Login'), matching: find.byType(Material)).first);
        expect(login.color, kBrandMint);
        expect(tester.takeException(), isNull);
      }
    }
    await tester.binding.setSurfaceSize(null);
  });

  testWidgets('Sign in with Google button: one tap at a time, in light and dark mode', (tester) async {
    for (final b in Brightness.values) {
      var taps = 0;
      await tester.binding.setSurfaceSize(const Size(320, 200));
      await tester.pumpWidget(MaterialApp(
        key: UniqueKey(),
        theme: buildTheme(b),
        home: Scaffold(body: Center(child: GoogleButton(onPressed: () async {
          taps++;
          await Future<void>.delayed(const Duration(milliseconds: 300));
        }))),
      ));
      expect(find.text('Sign in with Google'), findsOneWidget);
      await tester.tap(find.byType(GoogleButton));
      await tester.pump();
      expect(find.byType(CircularProgressIndicator), findsOneWidget);
      await tester.tap(find.byType(GoogleButton), warnIfMissed: false);
      await tester.pump(const Duration(milliseconds: 400));
      expect(taps, 1);
      expect(find.text('Sign in with Google'), findsOneWidget);
      expect(tester.takeException(), isNull);
    }
    await tester.binding.setSurfaceSize(null);
  });
}
