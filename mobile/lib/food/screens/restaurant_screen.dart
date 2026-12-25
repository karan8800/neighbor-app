import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../ui/theme.dart';
import '../api.dart';
import '../models.dart';
import '../reels/food_share.dart';
import '../theme.dart';
import '../widgets.dart';
import 'cart_screen.dart';
import 'dish_screen.dart';

void openRestaurant(BuildContext context, String id) =>
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => FoodRestaurantScreen(id: id))));

/// One restaurant's menu.
class FoodRestaurantScreen extends StatefulWidget {
  const FoodRestaurantScreen({super.key, required this.id, this.api});
  final String id;
  final FoodApi? api;

  @override
  State<FoodRestaurantScreen> createState() => _FoodRestaurantScreenState();
}

class _FoodRestaurantScreenState extends State<FoodRestaurantScreen> {
  late final FoodApi _api = widget.api ?? FoodApi.instance;
  FoodMenu? _menu;
  String? _error;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    setState(() => _error = null);
    try {
      final m = await _api.restaurant(widget.id);
      if (mounted) setState(() => _menu = m);
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.status == 404 ? 'This restaurant is not taking orders on NeighborDoor right now.' : e.message);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final menu = _menu;
    return Scaffold(
      appBar: AppBar(
        titleSpacing: 0,
        actions: [
          if (menu != null)
            IconButton(
              tooltip: 'Share restaurant',
              onPressed: () => unawaited(
                FoodShare.shareRestaurant(context, id: menu.restaurant.id, name: menu.restaurant.name, api: _api),
              ),
              icon: const Icon(Icons.share_outlined),
            ),
        ],
        title: Padding(
          padding: const EdgeInsets.only(right: Sp.side),
          child: Row(
            children: [
              if (menu != null) ...[
                RestaurantLogo(logo: menu.restaurant.logo, name: menu.restaurant.name, size: 32),
                const SizedBox(width: Sp.x3),
              ],
              Expanded(
                child: Text(
                  menu?.restaurant.name ?? 'Restaurant',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
            ],
          ),
        ),
      ),
      bottomNavigationBar: SafeArea(top: false, child: CartBar(onOpen: () => openCart(context))),
      body: menu == null
          ? LoadState(error: _error, onRetry: _load)
          : RefreshIndicator(
              onRefresh: _load,
              child: ListView(
                padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x6),
                children: [
                  FoodCard(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Row(
                          children: [
                            Tag(menu.restaurant.isOpen ? 'Open' : 'Closed now', color: menu.restaurant.isOpen ? c.ok : c.danger),
                            if (menu.restaurant.ratingCount > 0) ...[
                              const SizedBox(width: Sp.x2),
                              Text('★ ${menu.restaurant.rating.toStringAsFixed(1)} (${menu.restaurant.ratingCount})', style: tt.bodySmall),
                            ],
                          ],
                        ),
                        const SizedBox(height: Sp.x2),
                        Text(menu.restaurant.address, style: tt.bodyMedium?.copyWith(color: c.muted)),
                        const SizedBox(height: 4),
                        Text(
                          [
                            'About ${menu.restaurant.prepMinutes} min to cook',
                            if (menu.restaurant.minOrderPaise > 0) 'Minimum order ${rupees(menu.restaurant.minOrderPaise)}',
                          ].join(' · '),
                          style: tt.bodySmall?.copyWith(color: c.muted),
                        ),
                      ],
                    ),
                  ),
                  if (menu.categories.isEmpty)
                    const FoodEmpty(icon: Icons.restaurant_menu_rounded, title: 'The menu is empty', body: 'This restaurant has not added its dishes yet.'),
                  for (final cat in menu.categories) ...[
                    const SizedBox(height: Sp.x5),
                    Text(cat.name, style: tt.titleLarge),
                    for (final (i, d) in cat.dishes.indexed) ...[
                      if (i > 0) const Divider(),
                      DishRow(d, onTap: () => openDish(context, d)),
                    ],
                  ],
                ],
              ),
            ),
    );
  }
}
