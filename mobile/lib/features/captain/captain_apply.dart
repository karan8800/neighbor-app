import 'package:flutter/material.dart';

import '../../ui/widgets.dart';
import 'captain_api.dart';
import 'captain_models.dart';

/// "Deliver & Earn": the captain application (POST /me/captain/apply). Resolves true once applied.
Future<bool> showCaptainApplySheet(BuildContext context, {CaptainClient? client}) async {
  final r = await showAppSheet<bool>(
    context,
    builder: (ctx) => _ApplySheet(client: client ?? CaptainClient.instance),
  );
  return r == true;
}

class _ApplySheet extends StatefulWidget {
  const _ApplySheet({required this.client});
  final CaptainClient client;
  @override
  State<_ApplySheet> createState() => _ApplySheetState();
}

class _ApplySheetState extends State<_ApplySheet> {
  String _vehicle = 'bike';
  final _note = TextEditingController();

  @override
  void dispose() {
    _note.dispose();
    super.dispose();
  }

  Future<void> _apply() async {
    final r = await runAction(
      context,
      () => widget.client.apply(_vehicle, _note.text.trim()),
      refresh: false,
      success: "Applied! We'll tell you when it's approved.",
    );
    if (r == null || !mounted) return;
    Navigator.pop(context, true);
  }

  @override
  Widget build(BuildContext context) => SheetBody(
    title: 'Deliver & Earn',
    subtitle: 'Deliver orders from nearby shops and earn per drop.',
    children: [
      ChoiceChips<String>(
        label: 'How will you deliver?',
        options: [for (final v in captainVehicles) v.value],
        value: _vehicle,
        labelOf: vehicleLabel,
        onChanged: (v) => setState(() => _vehicle = v),
      ),
      gap16,
      const FieldLabel('Anything we should know? (optional)'),
      gap8,
      TextField(
        controller: _note,
        maxLength: 200,
        maxLines: 2,
        textCapitalization: TextCapitalization.sentences,
        decoration: const InputDecoration(hintText: 'Evenings only, HSR Layout…'),
      ),
      gap8,
      const Hint(
        'The NeighborDoor team checks every application. Approved captains get a CPT number.',
        icon: Icons.verified_user_outlined,
      ),
      gap16,
      AsyncButton(label: 'Apply', icon: Icons.two_wheeler_outlined, onPressed: _apply),
    ],
  );
}
