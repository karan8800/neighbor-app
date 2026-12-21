import 'package:flutter/material.dart';

import '../../ui/theme.dart';
import '../theme.dart';
import '../widgets.dart';

/// The Deals tab until deals open: food at a lower price from restaurants nearby.
class FoodDealsScreen extends StatelessWidget {
  const FoodDealsScreen({super.key, required this.onExplore});
  final VoidCallback onExplore;

  @override
  Widget build(BuildContext context) => SafeArea(
    bottom: false,
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x4, Sp.side, 0),
          child: Text('Deals', style: context.tt.headlineMedium),
        ),
        Expanded(
          child: Center(
            child: FoodEmpty(
              icon: Icons.local_offer_outlined,
              title: 'Deals are coming soon',
              body:
                  'Fresh food at a lower price from restaurants near you, like dishes they want to sell before closing.',
              action: 'Explore food',
              onAction: onExplore,
            ),
          ),
        ),
      ],
    ),
  );
}
