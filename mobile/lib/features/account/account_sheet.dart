import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:google_sign_in/google_sign_in.dart';

import '../../core/google_auth.dart';
import '../../core/api.dart';
import '../../core/format.dart';
import '../../core/json.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../auth/profile_screen.dart';
import '../notify/push.dart';
import '../bazaar/bazaar_api.dart';
import '../bazaar/order_screen.dart';
import '../accounts/account_switcher.dart';
import '../accounts/accounts.dart';
import '../updates/app_update_host.dart';
import 'about_screen.dart';
import 'account_bits.dart';
import 'payout_screen.dart';
import 'careers_screen.dart';
import 'earnings_sheet.dart';
import 'help_sheet.dart';

/// The account menu (tap on my avatar): history, earnings, help, about, careers, profile,
/// Google login, PIN, admin panel and log out.
Future<void> showAccountSheet(BuildContext context) async {
  await showAppSheet<void>(
    context,
    builder: (ctx) => _AccountSheet(outer: context),
  );
}

/// The server's Google client id (GET /auth/config), loaded once. Empty = Google login is off.
String? _googleClientId;

class _AccountSheet extends StatefulWidget {
  const _AccountSheet({required this.outer});

  /// The screen that opened the sheet; things opened from the menu use it once the sheet is closed.
  final BuildContext outer;

  @override
  State<_AccountSheet> createState() => _AccountSheetState();
}

class _AccountSheetState extends State<_AccountSheet> {
  @override
  void initState() {
    super.initState();
    if (_googleClientId == null) unawaited(_loadAuthConfig());
    unawaited(_loadAccounts());
  }

  /// What "Start a business" can offer (GET /me/accounts); the row is hidden while unknown or empty.
  AccountsData? _accounts;

  Future<void> _loadAccounts() async {
    try {
      final d = await AccountsClient.instance.accounts();
      if (mounted) setState(() => _accounts = d);
    } on ApiException {
      // no "Start a business" row this time; "Switch account" still works
    }
  }

  Future<void> _loadAuthConfig() async {
    try {
      final r = await Api.instance.get('/auth/config');
      _googleClientId = asStr(r['googleClientId'], 200);
      shopHomeFlag.value = r['shopHome'] == true;
      if (mounted) setState(() {});
    } on ApiException {
      // no Google option this time; try again next time the menu opens
    }
  }

  /// Closes the menu and runs [then] with the screen underneath.
  void _then(void Function(BuildContext outer) then) {
    Navigator.pop(context);
    final outer = widget.outer;
    if (outer.mounted) then(outer);
  }

  void _push(Widget page) => _then(
    (o) => Navigator.of(o).push(MaterialPageRoute<void>(builder: (_) => page)),
  );

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final me = s.me;
    final due = s.feeDue;
    final gid = _googleClientId ?? '';
    final title = me.nick.isNotEmpty ? me.nick : 'Your account';
    final sub = [
      me.login,
      me.area.isNotEmpty ? me.area : 'Area not set',
    ].where((x) => x.isNotEmpty).join(' · ');

    return SheetBody(
      title: title,
      subtitle: sub,
      children: [
        if (earningsOf(s).count > 0) ...[
          EarningsCard(
            onTap: () => _then((o) => unawaited(showEarningsSheet(o))),
          ),
          gap8,
        ],
        MenuRow(
          icon: Icons.receipt_long_outlined,
          title: 'Order history',
          subtitle: 'Bills for every order you made or delivered',
          trailing: due > 0
              ? Text(
                  '${inr(due)} due',
                  style: TextStyle(
                    color: c.food,
                    fontWeight: FontWeight.w800,
                    fontSize: 13,
                  ),
                )
              : null,
          onTap: () => _then((o) => unawaited(openHistory(o))),
        ),
        gap8,
        MenuRow(
          icon: Icons.shopping_bag_outlined,
          title: 'My orders',
          subtitle: 'What you ordered from shops near you',
          onTap: () => _then((o) => unawaited(openMyOrders(o))),
        ),
        gap8,
        MenuRow(
          icon: Icons.swap_horiz_rounded,
          title: 'Switch account',
          subtitle: 'Your customer account and your business',
          onTap: () => _then((o) => unawaited(showSwitchAccount(o))),
        ),
        if (_accounts?.canStart ?? false) ...[
          gap8,
          MenuRow(
            icon: Icons.storefront_outlined,
            title: 'Start a business',
            subtitle: 'Sell products or food, or become a rider',
            onTap: () => _then((o) => unawaited(showStartBusiness(o))),
          ),
        ],
        gap8,
        MenuRow(
          icon: Icons.account_balance_wallet_outlined,
          title: 'Your earnings',
          subtitle: 'What you earned helping neighbors',
          onTap: () => _then((o) => unawaited(showEarningsSheet(o))),
        ),
        gap8,
        MenuRow(
          icon: Icons.help_outline_rounded,
          title: 'Help & contact',
          subtitle: 'Questions, problems, write to us',
          onTap: () => _then((o) => unawaited(showHelpSheet(o))),
        ),
        gap8,
        MenuRow(
          icon: Icons.cottage_outlined,
          title: 'About NeighborDoor',
          subtitle: 'What we do, how it works, our vision',
          onTap: () => _push(const AboutScreen()),
        ),
        gap8,
        MenuRow(
          icon: Icons.system_update_outlined,
          title: 'Check for updates',
          subtitle: 'Get the latest NeighborDoor version',
          onTap: () => _then((o) => unawaited(AppUpdateHost.checkNow(o))),
        ),
        gap8,
        MenuRow(
          icon: Icons.rocket_launch_outlined,
          title: 'Careers',
          subtitle: 'Work with us',
          onTap: () => _push(const CareersScreen()),
        ),
        gap8,
        MenuRow(
          icon: Icons.edit_outlined,
          title: 'Edit profile',
          subtitle: 'Name, location, UPI ID',
          onTap: () => _push(const ProfileScreen()),
        ),
        if (!me.google && gid.isNotEmpty) ...[
          gap8,
          MenuRow(
            icon: Icons.lock_person_outlined,
            title: 'Add Google login',
            subtitle: 'Log in with one tap next time',
            onTap: () => _then((o) => unawaited(_linkGoogle(o, gid))),
          ),
        ],
        if (s.config.online) ...[
          gap8,
          MenuRow(
            icon: Icons.account_balance_outlined,
            title: 'Get paid online',
            subtitle: 'Buyers pay in the app; money comes to your bank or UPI',
            onTap: () => _push(const PayoutScreen()),
          ),
        ],
        gap8,
        const _NotifyRow(),
        gap8,
        MenuRow(
          icon: Icons.pin_outlined,
          title: me.pinSet ? 'Change PIN' : 'Create a PIN',
          subtitle: 'Asked every time you log in',
          onTap: () => _then(
            (o) => unawaited(
              showAppSheet<void>(o, builder: (ctx) => const _PinSheet()),
            ),
          ),
        ),
        if (me.isAdmin) ...[
          gap8,
          MenuRow(
            icon: Icons.admin_panel_settings_outlined,
            title: 'Admin panel',
            subtitle: 'Admin tools are on the website. Opens in your browser.',
            onTap: () => _then(
              (o) => unawaited(
                openLink(
                  o,
                  adminPanelUri(),
                  failText: "Couldn't open the browser.",
                ),
              ),
            ),
          ),
        ],
        gap8,
        MenuRow(
          icon: Icons.logout_rounded,
          title: 'Log out',
          subtitle: 'Switch to another account',
          color: c.danger,
          onTap: () => _then((o) => unawaited(confirmLogout(o))),
        ),
      ],
    );
  }
}

/// Notifications on this phone: on or off, and why they can't be on.
class _NotifyRow extends StatelessWidget {
  const _NotifyRow();

  @override
  Widget build(BuildContext context) {
    final push = PushService.instance;
    return ValueListenableBuilder<PushStatus>(
      valueListenable: push.status,
      builder: (context, st, _) {
        final on =
            push.wanted &&
            st != PushStatus.unavailable &&
            st != PushStatus.blocked;
        final subtitle = switch (st) {
          PushStatus.unavailable => "Not available in this version of the app",
          PushStatus.unavailableServer =>
            'Waiting for notification service setup',
          PushStatus.starting => 'Connecting notifications…',
          PushStatus.retrying =>
            "Waiting for a connection. We'll retry automatically.",
          PushStatus.stopping => "Turning off. We'll retry when connected.",
          PushStatus.blocked =>
            'Blocked. Allow them in Settings → Apps → NeighborDoor → Notifications',
          PushStatus.on => 'Pop-ups for messages, offers and updates',
          PushStatus.off => 'Off. Turn on to get a pop-up for new messages',
        };
        void toggle() {
          if (st == PushStatus.unavailable) {
            showToast(
              context,
              'Notifications need the newest version of the app.',
            );
            return;
          }
          if (st == PushStatus.blocked) {
            showToast(
              context,
              "Notifications are blocked for NeighborDoor. Open your phone's Settings → Apps → NeighborDoor → Notifications and allow them.",
            );
            return;
          }
          unawaited(push.setWanted(!on));
        }

        return MenuRow(
          icon: on
              ? Icons.notifications_active_outlined
              : Icons.notifications_off_outlined,
          title: 'Notifications',
          subtitle: subtitle,
          trailing: Switch(
            value: on,
            onChanged: st == PushStatus.unavailable ? null : (_) => toggle(),
          ),
          onTap: toggle,
        );
      },
    );
  }
}

/// "Log out?" and then logs out (the account menu and the Seller Hub menu).
Future<void> confirmLogout(BuildContext context) async {
  final ok = await confirm(
    context,
    title: 'Log out?',
    body:
        'You can log in again with your phone number or Google, and your PIN.',
    ok: 'Log out',
    danger: true,
  );
  if (!ok) return;
  hasShopFlag.value = null;
  await AppStore.instance.logout();
}

/// Adds Google to the account I'm logged in with (POST /auth/google {credential, link: true}).
Future<void> _linkGoogle(BuildContext context, String clientId) async {
  final s = AppStore.instance;
  try {
    final token = await GoogleAuth.idToken(clientId);
    if (token == null) return; // closed the picker
    final r = await Api.instance.post('/auth/google', {
      'credential': token,
      'link': true,
    });
    final email = asStr(r['email'], 120);
    s.me.google = true;
    if (email.isNotEmpty) s.me.email = email;
    s.scheduleRefresh();
    if (context.mounted) showToast(context, 'Google account added: $email');
  } on GoogleSignInException {
    if (context.mounted) {
      showToast(
        context,
        "Google sign-in didn't work on this phone. Try again later.",
      );
    }
  } on ApiException catch (e) {
    if (context.mounted && !e.isAuthLost) showToast(context, e.message);
  } on Object {
    if (context.mounted) {
      showToast(context, "Google sign-in didn't work. Try again later.");
    }
  }
}

// ------------------------------------------------------------------ change (or create) the PIN

/// Change (or create) the login PIN.
Future<void> showPinSheet(BuildContext context) =>
    showAppSheet<void>(context, builder: (ctx) => const _PinSheet());

const _pinRule = '4 to 8 digits. Not easy ones like 1234 or 1111.';

class _PinSheet extends StatefulWidget {
  const _PinSheet();
  @override
  State<_PinSheet> createState() => _PinSheetState();
}

class _PinSheetState extends State<_PinSheet> {
  final _cur = TextEditingController(),
      _pin = TextEditingController(),
      _again = TextEditingController();
  late final bool _has = AppStore.instance.me.pinSet;

  @override
  void dispose() {
    _cur.dispose();
    _pin.dispose();
    _again.dispose();
    super.dispose();
  }

  String _digits(TextEditingController t) =>
      t.text.replaceAll(RegExp(r'\D'), '');

  bool _saving = false;

  // the keyboard's "done" key calls this too, so it guards itself against a second send
  Future<void> _save() async {
    if (_saving) return;
    _saving = true;
    try {
      await _send();
    } finally {
      _saving = false;
    }
  }

  Future<void> _send() async {
    final pin = _digits(_pin);
    if (pin.length < 4) {
      showToast(context, 'The PIN has 4 to 8 digits');
      return;
    }
    if (pin != _digits(_again)) {
      showToast(context, "The two PINs don't match");
      return;
    }
    final r = await runAction(
      context,
      () => Api.instance.put('/me/pin', {
        'current': _has ? _digits(_cur) : '',
        'pin': pin,
      }),
    );
    if (r == null || !mounted) return;
    AppStore.instance.me.pinSet = true;
    Navigator.pop(context);
    showToast(context, 'PIN changed');
  }

  Widget _field(
    TextEditingController t,
    String label, {
    bool autofocus = false,
    bool last = false,
  }) => TextField(
    controller: t,
    autofocus: autofocus,
    obscureText: true,
    keyboardType: TextInputType.number,
    maxLength: 8,
    textInputAction: last ? TextInputAction.done : TextInputAction.next,
    inputFormatters: [FilteringTextInputFormatter.digitsOnly],
    style: const TextStyle(
      fontSize: 20,
      letterSpacing: 6,
      fontWeight: FontWeight.w700,
    ),
    decoration: InputDecoration(labelText: label, counterText: ''),
    onSubmitted: last ? (_) => unawaited(_save()) : null,
  );

  @override
  Widget build(BuildContext context) {
    return SheetBody(
      title: _has ? 'Change PIN' : 'Create a PIN',
      subtitle: 'Asked every time you log in',
      children: [
        if (_has) ...[_field(_cur, 'Current PIN', autofocus: true), gap12],
        _field(_pin, 'New PIN', autofocus: !_has),
        gap12,
        _field(_again, 'Type it again', last: true),
        gap8,
        const Hint(_pinRule),
        gap16,
        AsyncButton(label: 'Save PIN', onPressed: _save),
      ],
    );
  }
}
