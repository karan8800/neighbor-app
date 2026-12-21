import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/appearance.dart';
import '../../core/store.dart';
import '../../features/account/account_sheet.dart';
import '../../features/auth/profile_screen.dart';
import '../../ui/theme.dart';
import '../theme.dart';
import '../widgets.dart';

/// Profile → Personal Details: who I am, my PIN and how the app looks. Nothing else lives here: orders, help
/// and log out have their own tiles on the Profile page, and partners, riders and staff have their own apps.
class FoodPersonalScreen extends StatelessWidget {
  const FoodPersonalScreen({super.key});

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt, me = AppStore.instance.me;
    Widget row(IconData icon, String title, String subtitle, VoidCallback onTap) => ListTile(
      contentPadding: const EdgeInsets.symmetric(horizontal: Sp.x4, vertical: 2),
      leading: Icon(icon, color: c.ink),
      title: Text(title, style: const TextStyle(fontWeight: FontWeight.w600)),
      subtitle: Text(subtitle, style: TextStyle(color: c.muted)),
      trailing: Icon(Icons.chevron_right_rounded, color: c.muted),
      onTap: onTap,
    );
    return Scaffold(
      appBar: AppBar(title: const Text('Personal Details')),
      body: ListView(
        padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x6),
        children: [
          FoodCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(me.nick.isNotEmpty ? me.nick : 'Your account', style: tt.titleLarge, maxLines: 1, overflow: TextOverflow.ellipsis),
                if (me.login.isNotEmpty) ...[
                  const SizedBox(height: 2),
                  Text(me.login, style: TextStyle(color: c.muted), maxLines: 1, overflow: TextOverflow.ellipsis),
                ],
              ],
            ),
          ),
          const SizedBox(height: Sp.x3),
          FoodCard(
            padding: const EdgeInsets.symmetric(vertical: Sp.x2),
            child: Material(
              type: MaterialType.transparency,
              child: Column(
                children: [
                  row(Icons.edit_outlined, 'Edit profile', 'Your name and area', () => unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const ProfileScreen(upi: false))))),
                  Divider(height: 1, color: c.line, indent: Sp.x4, endIndent: Sp.x4),
                  row(Icons.pin_outlined, me.pinSet ? 'Change PIN' : 'Create a PIN', 'Asked every time you log in', () => unawaited(showPinSheet(context))),
                ],
              ),
            ),
          ),
          const SizedBox(height: Sp.x3),
          FoodCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('Appearance', style: tt.titleSmall),
                const SizedBox(height: Sp.x3),
                ValueListenableBuilder<ThemeMode>(
                  valueListenable: Appearance.instance.mode,
                  builder: (context, mode, _) => Wrap(
                    spacing: Sp.x2,
                    runSpacing: Sp.x2,
                    children: [
                      for (final (m, label) in const [(ThemeMode.system, 'Same as phone'), (ThemeMode.light, 'Light'), (ThemeMode.dark, 'Dark')])
                        ChoiceChip(label: Text(label), selected: mode == m, onSelected: (_) => Appearance.instance.choose(m)),
                    ],
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}
