import 'dart:async';

import 'package:flutter/material.dart';

import '../../features/account/account_sheet.dart';
import '../../features/support/support_screen.dart';
import '../../ui/theme.dart';
import '../session.dart';
import '../theme.dart';
import 'about_screen.dart';
import 'address.dart';
import 'orders_screen.dart';
import 'personal_screen.dart';

/// Opens Profile over the tabs (the round button at the top of Home).
void openFoodProfile(BuildContext context) => unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const FoodProfileScreen())));

/// The Profile page: a grid of the customer's places in the app, then Log out.
class FoodProfileScreen extends StatelessWidget {
  const FoodProfileScreen({super.key});

  void _push(BuildContext context, Widget screen) => unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => screen)));

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final tiles = [
      _Tile(Icons.person_outline_rounded, 'Personal Details', () => _push(context, const FoodPersonalScreen())),
      _Tile(Icons.receipt_long_outlined, 'Previous Orders', () => openOrderHistory(context)),
      _Tile(Icons.location_on_outlined, 'Saved Addresses', () => _push(context, const FoodAddressesScreen()), tint: c.danger),
      _Tile(Icons.favorite_rounded, 'Saved Items', () => _push(context, const FoodSoonScreen(title: 'Saved Items', icon: Icons.favorite_rounded, body: 'Soon you can save dishes you love and order them again in one tap.')), tint: c.danger),
      _Tile(Icons.support_agent_rounded, 'Help Center', () => unawaited(openSupport(context))),
      _Tile(
        Icons.account_balance_wallet_outlined,
        'Payment Methods',
        () => _push(
          context,
          const FoodSoonScreen(
            title: 'Payment Methods',
            icon: Icons.account_balance_wallet_outlined,
            heading: 'Pay by UPI or card',
            body: 'You choose UPI or a card on the secure Razorpay page each time you order. NeighborDoor never stores your card or UPI details.',
          ),
        ),
      ),
      _Tile(Icons.campaign_outlined, 'Refer & Earn', () => _push(context, const FoodSoonScreen(title: 'Refer & Earn', icon: Icons.campaign_outlined, body: 'Soon you can invite friends to NeighborDoor.'))),
      _Tile(Icons.info_outline_rounded, 'About Us', () => _push(context, const FoodAboutScreen())),
      _Tile(Icons.play_circle_outline_rounded, 'Reels Profile', () {
        // back to the tabs, on Reels
        Navigator.of(context).popUntil((r) => r.isFirst);
        foodTab.value = FoodTab.reels;
      }, tint: c.accent),
    ];
    return Scaffold(
      appBar: AppBar(title: const Text('Profile')),
      body: LayoutBuilder(
        builder: (context, box) {
          final scale = MediaQuery.textScalerOf(context).scale(1);
          return CustomScrollView(
            slivers: [
              SliverPadding(
                padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x2, Sp.side, 0),
                sliver: SliverGrid(
                  // three tiles a row as in the design; more on a wide screen
                  gridDelegate: SliverGridDelegateWithFixedCrossAxisCount(crossAxisCount: box.maxWidth >= 600 ? 5 : 3, mainAxisSpacing: Sp.x3, crossAxisSpacing: Sp.x3, mainAxisExtent: 64 + 40 * scale),
                  delegate: SliverChildListDelegate(tiles),
                ),
              ),
              SliverPadding(
                padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x6, Sp.side, Sp.x6),
                sliver: SliverToBoxAdapter(
                  child: Material(
                    color: c.surface,
                    borderRadius: BorderRadius.circular(Rd.l),
                    child: InkWell(
                      borderRadius: BorderRadius.circular(Rd.l),
                      onTap: () => unawaited(confirmLogout(context)),
                      child: Padding(
                        padding: const EdgeInsets.symmetric(vertical: Sp.x4),
                        child: Row(
                          mainAxisAlignment: MainAxisAlignment.center,
                          children: [
                            Icon(Icons.logout_rounded, color: c.danger, size: 20),
                            const SizedBox(width: Sp.x2),
                            Text('Log out', style: tt.titleSmall?.copyWith(color: c.danger)),
                          ],
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ],
          );
        },
      ),
    );
  }
}

class _Tile extends StatelessWidget {
  const _Tile(this.icon, this.label, this.onTap, {this.tint});
  final IconData icon;
  final String label;
  final VoidCallback onTap;
  final Color? tint;

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    return Material(
      color: c.surface,
      borderRadius: BorderRadius.circular(Rd.l),
      child: InkWell(
        borderRadius: BorderRadius.circular(Rd.l),
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 6, vertical: Sp.x3),
          child: Column(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              Container(
                width: 44,
                height: 44,
                decoration: BoxDecoration(color: c.bg, borderRadius: BorderRadius.circular(Rd.m)),
                child: Icon(icon, color: tint ?? c.ink, size: 26),
              ),
              const SizedBox(height: Sp.x2),
              Flexible(
                child: Text(label, textAlign: TextAlign.center, maxLines: 2, overflow: TextOverflow.ellipsis, style: context.tt.labelMedium?.copyWith(fontWeight: FontWeight.w600)),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
