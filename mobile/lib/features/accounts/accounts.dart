import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/json.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/nav.dart';
import '../../ui/widgets.dart';

/// Account switching (server modes.go). One login has a customer side and, once registered,
/// business sides (a shop now; a kitchen and a captain later). Each session is on one side and
/// the app shows only that side's interface: the customer app or the Seller Hub.

/// One side this login can switch to (GET /me/accounts → accounts).
class SideAccount {
  const SideAccount({
    required this.mode,
    required this.name,
    this.id = '',
    this.logo = '',
    this.status = '',
    this.ready = true,
  });
  final String mode, name, id, logo, status;
  final bool ready;

  /// What the switcher shows under the name.
  String get label => sideLabel(mode);

  static SideAccount? parse(Object? v) {
    final m = asMap(v);
    final mode = m['mode'];
    if (mode is! String || !accountModes.contains(mode)) return null;
    final name = asStr(m['name'], 60);
    final logo = m['logo'];
    return SideAccount(
      mode: mode,
      name: name.isEmpty ? (mode == 'customer' ? 'Me' : 'My business') : name,
      id: asId(m['id']) ?? '',
      logo: okFileId(logo) ? logo as String : '',
      status: asStr(m['status'], 20),
      ready: m['ready'] != false,
    );
  }
}

String sideLabel(String mode) => switch (mode) {
  'shop' => 'Seller · Shop',
  'kitchen' => 'Seller · Kitchen',
  'captain' => 'Rider',
  _ => 'Customer',
};

/// Something the "Start a business" screen can offer (GET /me/accounts → start).
class StartOption {
  const StartOption({
    required this.mode,
    this.available = false,
    this.soon = false,
  });
  final String mode;
  final bool available, soon;

  static StartOption? parse(Object? v) {
    final m = asMap(v);
    final mode = m['mode'];
    if (mode is! String || mode == 'customer' || !accountModes.contains(mode)) {
      return null;
    }
    return StartOption(
      mode: mode,
      available: m['available'] == true,
      soon: m['soon'] == true,
    );
  }
}

/// GET /me/accounts.
class AccountsData {
  const AccountsData({
    this.mode = 'customer',
    this.accounts = const [],
    this.start = const [],
  });
  final String mode;
  final List<SideAccount> accounts;
  final List<StartOption> start;

  SideAccount? account(String mode) {
    for (final a in accounts) {
      if (a.mode == mode) return a;
    }
    return null;
  }

  SideAccount? get shop => account('shop');

  /// "Start a business" shows while the server lists something to start.
  bool get canStart => start.isNotEmpty;

  static AccountsData parse(Object? v) {
    final m = asMap(v);
    final accounts = <SideAccount>[];
    for (final a in asList(m['accounts'])) {
      final x = SideAccount.parse(a);
      if (x != null && !accounts.any((y) => y.mode == x.mode)) accounts.add(x);
    }
    if (!accounts.any((a) => a.mode == 'customer')) {
      accounts.insert(0, const SideAccount(mode: 'customer', name: 'Me'));
    }
    return AccountsData(
      mode: accountMode(m['mode']),
      accounts: accounts,
      start: [
        for (final s in asList(m['start'])) ?StartOption.parse(s),
      ],
    );
  }
}

/// How a card on the "Start a business" screen behaves.
enum StartState {
  /// Can be started now (opens the form).
  open,

  /// Already registered: tapping switches to it.
  have,

  /// Not ready yet: shown disabled with "Coming soon".
  soon,
}

/// The cards on "What would you like to do?", in order.
const startCards = <({String mode, String title, String body, IconData icon})>[
  (
    mode: 'shop',
    title: 'Sell products',
    body: 'Open your shop. Customers within 3 km can order from you.',
    icon: Icons.storefront_outlined,
  ),
  (
    mode: 'kitchen',
    title: 'Sell food',
    body: 'Home cooks and restaurants',
    icon: Icons.soup_kitchen_outlined,
  ),
  (
    mode: 'captain',
    title: 'Become a rider',
    body: 'Deliver orders and give rides. Earn on your time.',
    icon: Icons.two_wheeler_outlined,
  ),
];

/// Only the shop can be started in this version of the app; the rest are "Coming soon".
StartState startState(AccountsData d, String mode) {
  if (mode != 'shop') return StartState.soon;
  if (d.shop != null) return StartState.have;
  for (final s in d.start) {
    if (s.mode == mode && s.available) return StartState.open;
  }
  return StartState.soon;
}

/// The server calls for switching sides. Screens take a client so tests can pass a fake one.
class AccountsClient {
  const AccountsClient();
  static AccountsClient instance = const AccountsClient();

  Future<AccountsData> accounts() async =>
      AccountsData.parse(await Api.instance.get('/me/accounts'));

  /// PUT /me/mode → the new /me.
  Future<Me> setMode(String mode) async =>
      Me.parse(await Api.instance.put('/me/mode', {'mode': mode}));
}

/// Moves this session to [mode] and shows that side (the app root re-routes on Me.mode).
/// Returns false (after a toast) when the server said no.
Future<bool> switchSide(
  BuildContext context,
  String mode, {
  AccountsClient? client,
  String? success,
}) async {
  final me = await runAction(
    context,
    () => (client ?? AccountsClient.instance).setMode(mode),
    refresh: false,
    success: success,
  );
  if (me == null) return false;
  if (!me.isShop) AppNav.instance.go('home');
  AppStore.instance.applyMe(me);
  return true;
}
