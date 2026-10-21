import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:neighbor/ui/theme.dart';
import 'package:neighbor/ui/widgets.dart';

void main() {
  testWidgets('shared widgets render in both themes', (tester) async {
    for (final b in [Brightness.light, Brightness.dark]) {
      await tester.pumpWidget(MaterialApp(
        theme: buildTheme(b),
        home: const Scaffold(
          body: Column(children: [
            Pill('Waiting'),
            EmptyState(title: 'Nothing nearby yet', body: 'Be the first.'),
            Hint('Rounded to about 100 m'),
          ]),
        ),
      ));
      expect(find.text('Waiting'), findsOneWidget);
      expect(find.text('Nothing nearby yet'), findsOneWidget);
    }
  });
}
