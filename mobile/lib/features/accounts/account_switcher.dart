import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../bazaar/bazaar_api.dart';
import '../bazaar/bazaar_widgets.dart';
import '../bazaar/my_shop.dart';
import '../captain/captain_api.dart';
import '../captain/captain_apply.dart';
import 'accounts.dart';

/// "Switch account": the customer account and every business account of this login.
Future<void> showSwitchAccount(
  BuildContext context, {
  AccountsClient? client,
}) => showAppSheet<void>(
  context,
  builder: (ctx) => _SwitchSheet(outer: context, client: client),
);

/// "Start a business" → "What would you like to do?".
Future<void> showStartBusiness(
  BuildContext context, {
  AccountsClient? client,
  BazaarClient? bazaar,
  CaptainClient? captain,
}) => showAppSheet<void>(
  context,
  builder: (ctx) => _StartSheet(
    outer: context,
    client: client,
    bazaar: bazaar,
    captain: captain,
  ),
);

/// Loads GET /me/accounts for a sheet; shows a spinner, then the content or the error.
abstract class _AccountsSheetState<T extends StatefulWidget> extends State<T> {
  AccountsClient get client;
  AccountsData? data;
  String error = '';

  @override
  void initState() {
    super.initState();
    unawaited(load());
  }

  Future<void> load() async {
    try {
      final d = await client.accounts();
      if (!mounted) return;
      setState(() {
        data = d;
        error = '';
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() => error = e.message);
    }
  }

  List<Widget> loadingOr(List<Widget> Function(AccountsData d) content) {
    final d = data;
    if (d != null) return content(d);
    if (error.isNotEmpty) {
      return [
        EmptyState(
          icon: Icons.wifi_off_rounded,
          title: error,
          actions: [
            OutlinedButton(
              onPressed: () {
                setState(() => error = '');
                unawaited(load());
              },
              child: const Text('Try again'),
            ),
          ],
        ),
      ];
    }
    return const [
      Padding(
        padding: EdgeInsets.all(24),
        child: Center(child: CircularProgressIndicator()),
      ),
    ];
  }
}

class _SwitchSheet extends StatefulWidget {
  const _SwitchSheet({required this.outer, this.client});
  final BuildContext outer;
  final AccountsClient? client;
  @override
  State<_SwitchSheet> createState() => _SwitchSheetState();
}

class _SwitchSheetState extends _AccountsSheetState<_SwitchSheet> {
  @override
  AccountsClient get client => widget.client ?? AccountsClient.instance;

  void _pick(AccountsData d, SideAccount a) {
    Navigator.pop(context);
    if (a.mode == d.mode) return;
    final outer = widget.outer;
    if (!outer.mounted) return;
    unawaited(
      switchSide(
        outer,
        a.mode,
        client: widget.client,
        success: a.mode == 'customer'
            ? 'Switched to your customer account'
            : 'Switched to ${a.name}',
      ),
    );
  }

  @override
  Widget build(BuildContext context) => SheetBody(
    title: 'Switch account',
    subtitle: 'One login for shopping and for your business',
    children: loadingOr(
      (d) => [
        for (final a in d.accounts) ...[
          _AccountRow(account: a, current: a.mode == d.mode, onTap: () => _pick(d, a)),
          gap8,
        ],
      ],
    ),
  );
}

class _AccountRow extends StatelessWidget {
  const _AccountRow({
    required this.account,
    required this.current,
    required this.onTap,
  });
  final SideAccount account;
  final bool current;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Material(
      color: current ? c.accent.withValues(alpha: .08) : c.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: BorderSide(color: current ? c.accent : c.line),
      ),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Row(
            children: [
              ShopLogo(logo: account.logo, name: account.name, size: 44),
              gap12,
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      account.name,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(fontWeight: FontWeight.w800),
                    ),
                    if (account.mode == 'captain')
                      // the pills say what the captain side is and whether it can be used
                      Padding(
                        padding: const EdgeInsets.only(top: 4),
                        child: Wrap(
                          spacing: 6,
                          runSpacing: 4,
                          children: [
                            Pill(account.label, color: c.accent),
                            if (account.suspended)
                              Pill('Suspended', color: c.danger)
                            else if (account.online)
                              Pill('Online', color: c.ok),
                          ],
                        ),
                      )
                    else
                      Text(
                        account.label,
                        style: TextStyle(color: c.muted, fontSize: 13),
                      ),
                  ],
                ),
              ),
              if (current)
                Icon(
                  Icons.check_circle_rounded,
                  color: c.accent,
                  semanticLabel: 'Current account',
                ),
            ],
          ),
        ),
      ),
    );
  }
}

class _StartSheet extends StatefulWidget {
  const _StartSheet({
    required this.outer,
    this.client,
    this.bazaar,
    this.captain,
  });
  final BuildContext outer;
  final AccountsClient? client;
  final BazaarClient? bazaar;
  final CaptainClient? captain;
  @override
  State<_StartSheet> createState() => _StartSheetState();
}

class _StartSheetState extends _AccountsSheetState<_StartSheet> {
  @override
  AccountsClient get client => widget.client ?? AccountsClient.instance;

  /// Closes this sheet and moves the session to a side this login already has.
  void _switchTo(SideAccount have) {
    Navigator.pop(context);
    final outer = widget.outer;
    if (!outer.mounted) return;
    unawaited(
      switchSide(
        outer,
        have.mode,
        client: widget.client,
        success: 'Switched to ${have.name}',
      ),
    );
  }

  void _shop(AccountsData d) {
    final have = d.shop;
    if (have != null) {
      _switchTo(have);
      return;
    }
    Navigator.pop(context);
    final outer = widget.outer;
    if (!outer.mounted) return;
    unawaited(_openShop(outer));
  }

  /// "Deliver & Earn": switch to the captain side (the server refuses a suspended one with its
  /// own message), or apply. After applying, the card turns into "Application pending".
  Future<void> _captain(AccountsData d) async {
    final have = d.captain;
    if (have != null) {
      _switchTo(have);
      return;
    }
    final applied = await showCaptainApplySheet(context, client: widget.captain);
    if (applied && mounted) await load();
  }

  String _body(AccountsData d, ({String mode, String title, String body, IconData icon}) card) {
    if (startState(d, card.mode) != StartState.have) return card.body;
    return switch (card.mode) {
      'shop' => 'You already have a shop',
      'captain' => "You're a captain already. Tap to switch.",
      _ => card.body,
    };
  }

  Future<void> _openShop(BuildContext outer) async {
    final saved = await Navigator.of(outer).push<bool>(
      MaterialPageRoute(
        builder: (_) => ShopFormScreen(client: widget.bazaar),
      ),
    );
    // the form already said "Your shop is open! Now add your products."
    if (saved == true && outer.mounted) {
      await switchSide(outer, 'shop', client: widget.client);
    }
  }

  @override
  Widget build(BuildContext context) => SheetBody(
    title: 'What would you like to do?',
    subtitle: 'Use the same login. Switch between shopping and your business any time.',
    children: loadingOr(
      (d) => [
        for (final card in startCards) ...[
          _StartCard(
            icon: card.icon,
            title: card.title,
            body: _body(d, card),
            state: startState(d, card.mode),
            onTap: switch (card.mode) {
              'shop' => () => _shop(d),
              'captain' => () => unawaited(_captain(d)),
              _ => null,
            },
          ),
          gap8,
        ],
      ],
    ),
  );
}

class _StartCard extends StatelessWidget {
  const _StartCard({
    required this.icon,
    required this.title,
    required this.body,
    required this.state,
    this.onTap,
  });
  final IconData icon;
  final String title, body;
  final StartState state;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    // "Coming soon" and "Application pending" cards can't be tapped
    final soon = state == StartState.soon || state == StartState.pending;
    final col = soon ? c.muted : c.accent;
    return Opacity(
      opacity: soon ? .6 : 1,
      child: Material(
        color: c.surface,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(14),
          side: BorderSide(color: c.line),
        ),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: soon ? null : onTap,
          child: Padding(
            padding: const EdgeInsets.all(14),
            child: Row(
              children: [
                Container(
                  width: 48,
                  height: 48,
                  decoration: BoxDecoration(
                    color: col.withValues(alpha: .13),
                    borderRadius: BorderRadius.circular(12),
                  ),
                  child: Icon(icon, color: col),
                ),
                gap12,
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        title,
                        style: const TextStyle(
                          fontWeight: FontWeight.w800,
                          fontSize: 16,
                        ),
                      ),
                      const SizedBox(height: 2),
                      Text(body, style: TextStyle(color: c.muted, fontSize: 13)),
                      if (state == StartState.pending) ...[
                        const SizedBox(height: 6),
                        Pill('Application pending', color: c.warn, icon: Icons.hourglass_top_rounded),
                      ] else if (soon) ...[
                        const SizedBox(height: 6),
                        const Pill('Coming soon'),
                      ],
                    ],
                  ),
                ),
                if (!soon) Icon(Icons.chevron_right_rounded, color: c.muted),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
