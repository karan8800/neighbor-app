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
import 'restaurant_screen.dart';

void openDish(BuildContext context, FoodDish dish) =>
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => FoodDishScreen(dish: dish))));

/// One dish: photos, what you get (portion), price and ADD TO CART.
class FoodDishScreen extends StatefulWidget {
  const FoodDishScreen({super.key, required this.dish, this.api});

  /// What the list already knew; the full dish (description, all photos) is fetched on top.
  final FoodDish dish;
  final FoodApi? api;

  @override
  State<FoodDishScreen> createState() => _FoodDishScreenState();
}

class _FoodDishScreenState extends State<FoodDishScreen> {
  late final FoodApi _api = widget.api ?? FoodApi.instance;
  late FoodDish _dish = widget.dish;
  final _pages = PageController();
  int _page = 0;
  bool _gone = false;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void dispose() {
    _pages.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final d = await _api.dish(widget.dish.id);
      if (mounted) setState(() => _dish = d);
    } on ApiException catch (e) {
      if (mounted && e.status == 404) setState(() => _gone = true);
      // any other failure: the card's own data stays on screen
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final d = _dish;
    final photos = d.photos.isEmpty ? const [''] : d.photos;
    return Scaffold(
      appBar: AppBar(
        actions: [
          if (!_gone)
            IconButton(
              tooltip: 'Share dish',
              onPressed: () => unawaited(FoodShare.shareDish(context, d, api: _api)),
              icon: const Icon(Icons.share_outlined),
            ),
        ],
      ),
      bottomNavigationBar: SafeArea(top: false, child: CartBar(onOpen: () => openCart(context))),
      body: _gone
          ? const FoodEmpty(icon: Icons.no_food_outlined, title: 'This dish is no longer on the menu')
          : ListView(
              padding: const EdgeInsets.fromLTRB(Sp.side, 0, Sp.side, Sp.x6),
              children: [
                AspectRatio(
                  aspectRatio: 1,
                  child: PageView.builder(
                    controller: _pages,
                    itemCount: photos.length,
                    onPageChanged: (i) => setState(() => _page = i),
                    itemBuilder: (_, i) => DishImage(photos[i], radius: Rd.l),
                  ),
                ),
                if (photos.length > 1) ...[
                  const SizedBox(height: Sp.x2),
                  Row(
                    mainAxisAlignment: MainAxisAlignment.center,
                    children: [
                      for (var i = 0; i < photos.length; i++)
                        AnimatedContainer(
                          duration: const Duration(milliseconds: 200),
                          margin: const EdgeInsets.symmetric(horizontal: 3),
                          width: i == _page ? 14 : 6,
                          height: 6,
                          decoration: BoxDecoration(color: i == _page ? c.accent : c.line, borderRadius: BorderRadius.circular(Rd.pill)),
                        ),
                    ],
                  ),
                ],
                const SizedBox(height: Sp.x4),
                Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Padding(padding: const EdgeInsets.only(top: 8), child: VegMark(d.isVeg)),
                    const SizedBox(width: Sp.x2),
                    Expanded(child: Text(d.name, style: tt.headlineSmall)),
                  ],
                ),
                if (d.restaurantName.isNotEmpty)
                  Align(
                    alignment: Alignment.centerLeft,
                    child: TextButton(
                      style: TextButton.styleFrom(padding: EdgeInsets.zero, minimumSize: const Size(0, 36), tapTargetSize: MaterialTapTargetSize.shrinkWrap),
                      onPressed: d.restaurantId.isEmpty ? null : () => openRestaurant(context, d.restaurantId),
                      child: Text('${d.restaurantName} ›'),
                    ),
                  ),
                if (d.description.isNotEmpty) Text(d.description, style: tt.bodyLarge?.copyWith(color: c.muted)),
                const SizedBox(height: Sp.x3),
                FoodCard(
                  padding: const EdgeInsets.symmetric(horizontal: Sp.x4, vertical: Sp.x3),
                  child: Row(
                    children: [
                      Icon(Icons.scale_outlined, color: c.muted, size: 20),
                      const SizedBox(width: Sp.x3),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text('How much you get', style: tt.bodySmall?.copyWith(color: c.muted)),
                            Text(d.portion, style: tt.titleSmall),
                          ],
                        ),
                      ),
                    ],
                  ),
                ),
                const SizedBox(height: Sp.x4),
                Row(
                  children: [
                    Expanded(child: Text(rupees(d.pricePaise), style: tt.headlineSmall)),
                    AddButton(d, large: true),
                  ],
                ),
              ],
            ),
    );
  }
}
