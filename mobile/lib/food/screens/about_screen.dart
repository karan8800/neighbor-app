import 'package:flutter/material.dart';

import '../../core/config.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../theme.dart';
import '../widgets.dart';

/// A part of the app that is designed but not open yet. It says so plainly instead of showing a dead button.
class FoodSoonScreen extends StatelessWidget {
  const FoodSoonScreen({super.key, required this.title, required this.icon, required this.body, this.heading = 'Coming soon'});
  final String title, body, heading;
  final IconData icon;

  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(title: Text(title)),
    body: Center(child: FoodEmpty(icon: icon, title: heading, body: body)),
  );
}

/// The Reels tab until food stories open (roadmap plan 8).
class FoodReelsScreen extends StatelessWidget {
  const FoodReelsScreen({super.key, required this.onExplore});
  final VoidCallback onExplore;

  @override
  Widget build(BuildContext context) => SafeArea(
    bottom: false,
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x4, Sp.side, 0),
          child: Text('Reels', style: context.tt.headlineMedium),
        ),
        Expanded(
          child: Center(
            child: FoodEmpty(
              icon: Icons.play_circle_outline_rounded,
              title: 'Food stories are coming soon',
              body: 'Real videos from kitchens and neighbors, and you can order the dish right from the video.',
              action: 'Explore food',
              onAction: onExplore,
            ),
          ),
        ),
      ],
    ),
  );
}

class FoodAboutScreen extends StatelessWidget {
  const FoodAboutScreen({super.key});

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    Widget link(String label, String path) => ListTile(
      contentPadding: const EdgeInsets.symmetric(horizontal: Sp.x4),
      title: Text(label, style: const TextStyle(fontWeight: FontWeight.w600)),
      trailing: Icon(Icons.chevron_right_rounded, color: c.muted),
      onTap: () => openLink(context, AppConfig.web(path)),
    );
    return Scaffold(
      appBar: AppBar(title: const Text('About Us')),
      body: ListView(
        padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x6),
        children: [
          FoodCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('NeighborDoor', style: tt.titleLarge),
                const SizedBox(height: Sp.x2),
                Text('Food from kitchens near you, delivered to your door. Honest reviews, clear prices and a sealed bag every time.', style: tt.bodyMedium?.copyWith(color: c.muted)),
              ],
            ),
          ),
          const SizedBox(height: Sp.x3),
          Material(
            color: c.surface,
            borderRadius: BorderRadius.circular(Rd.l),
            clipBehavior: Clip.antiAlias,
            child: Column(
              children: [
                link('Terms', '/terms'),
                Divider(height: 1, color: c.line),
                link('Privacy', '/privacy'),
                Divider(height: 1, color: c.line),
                link('Refunds and cancellation', '/refund'),
                Divider(height: 1, color: c.line),
                link('Contact us', '/contact'),
              ],
            ),
          ),
        ],
      ),
    );
  }
}
