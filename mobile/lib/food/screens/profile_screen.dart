import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/config.dart';
import '../../features/account/account_sheet.dart';
import '../../features/support/support_screen.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../theme.dart';
import '../widgets.dart';
import 'address.dart';
import 'orders_screen.dart';

/// The Profile tab: who is signed in, orders, addresses, help, the legal pages and log out.
class FoodProfileScreen extends StatelessWidget {
  const FoodProfileScreen({super.key});

  void _push(BuildContext context, Widget screen) => unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => screen)));

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt, f = context.fc;
    final me = context.store.me;
    final name = me.nick.isEmpty ? 'Your account' : me.nick;
    return SafeArea(
      bottom: false,
      child: ListView(
        padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x3, Sp.side, Sp.x6),
        children: [
          Text('Profile', style: tt.headlineMedium),
          const SizedBox(height: Sp.x3),
          FoodCard(
            child: Row(
              children: [
                CircleAvatar(
                  radius: 26,
                  backgroundColor: f.tint,
                  foregroundColor: f.onTint,
                  child: Text(name.characters.first.toUpperCase(), style: const TextStyle(fontSize: 20, fontWeight: FontWeight.w700)),
                ),
                const SizedBox(width: Sp.x3),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(name, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.titleMedium),
                      if (me.login.isNotEmpty) Text(me.login, maxLines: 1, overflow: TextOverflow.ellipsis, style: tt.bodySmall?.copyWith(color: c.muted)),
                    ],
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: Sp.x3),
          _Group([
            _Row(Icons.receipt_long_outlined, 'Your orders', () => openOrderHistory(context)),
            _Row(Icons.location_on_outlined, 'Saved addresses', () => _push(context, const FoodAddressesScreen())),
            _Row(Icons.manage_accounts_outlined, 'Account and notifications', () => unawaited(showAccountSheet(context))),
          ]),
          const SizedBox(height: Sp.x3),
          _Group([
            _Row(Icons.support_agent_rounded, 'Help and support', () => unawaited(openSupport(context))),
            _Row(Icons.currency_rupee_rounded, 'Refunds and cancellation', () => openLink(context, AppConfig.web('/refund'))),
            _Row(Icons.description_outlined, 'Terms', () => openLink(context, AppConfig.web('/terms'))),
            _Row(Icons.lock_outline_rounded, 'Privacy', () => openLink(context, AppConfig.web('/privacy'))),
          ]),
          const SizedBox(height: Sp.x3),
          _Group([_Row(Icons.logout_rounded, 'Log out', () => unawaited(confirmLogout(context)), color: c.danger)]),
        ],
      ),
    );
  }
}

class _Group extends StatelessWidget {
  const _Group(this.rows);
  final List<Widget> rows;

  @override
  Widget build(BuildContext context) {
    return Material(
      color: context.c.surface,
      borderRadius: BorderRadius.circular(Rd.l),
      clipBehavior: Clip.antiAlias,
      child: Column(
        children: [
          for (var i = 0; i < rows.length; i++) ...[if (i > 0) Divider(height: 1, indent: 52, color: context.c.line), rows[i]],
        ],
      ),
    );
  }
}

class _Row extends StatelessWidget {
  const _Row(this.icon, this.label, this.onTap, {this.color});
  final IconData icon;
  final String label;
  final VoidCallback onTap;
  final Color? color;

  @override
  Widget build(BuildContext context) {
    return ListTile(
      leading: Icon(icon, color: color ?? context.c.ink),
      title: Text(label, style: TextStyle(color: color, fontWeight: FontWeight.w600)),
      trailing: color == null ? Icon(Icons.chevron_right_rounded, color: context.c.muted) : null,
      onTap: onTap,
    );
  }
}
