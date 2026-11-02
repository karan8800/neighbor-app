import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/config.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../support/support_screen.dart';
import 'account_bits.dart';

/// Help & contact: our email, common questions, Terms and Privacy.
Future<void> showHelpSheet(BuildContext context) => showAppSheet<void>(context, builder: (ctx) => const _HelpSheet());

class _HelpSheet extends StatelessWidget {
  const _HelpSheet();

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final me = s.me;
    final fee = s.config.adminUpi.isNotEmpty ? '${pctText(s.config.feeNow)}%' : 'a small part';
    final faq = [
      (
        'How do I pay?',
        'After the neighbor accepts, pay by UPI (open your UPI app) or in cash. Then tap "I\'ve paid". The person who receives the money taps "Payment received". Food, rental and marketplace orders are then completed. Rides stay booked after payment; the passenger taps "Mark done" after the trip.'
      ),
      (
        'What is the app fee?',
        'When you earn money on NeighborDoor through an online (UPI) payment, $fee of it is the app fee. Pay it from the order card or from Order history. Cash orders have no app fee.'
      ),
      ("Why can't I chat anymore?", 'Chat closes when the order is completed, or when the request went to someone else. Your old messages stay readable.'),
      ('Is my location shared?', 'Only your area, rounded to about 100 m. Your exact delivery spot is shared only with the person you choose, after you accept them.'),
      (
        'Something went wrong with an order',
        'Open Order history, tap the order and use "Report a problem with this order". Never share your UPI PIN or OTP with anyone.'
      ),
    ];
    final mail = mailtoUri(AppConfig.helpEmail, subject: 'NeighborDoor help', body: 'My number: ${me.phone.isNotEmpty ? me.phone : me.email}\n\nMy question:\n');
    Widget link(String label, String path) => TextButton(onPressed: () => openLink(context, AppConfig.web(path)), child: Text(label));

    return SheetBody(title: 'Help & contact', subtitle: "We're here to help", children: [
      FilledButton.icon(
        style: FilledButton.styleFrom(minimumSize: const Size(64, 48)),
        onPressed: () {
          final nav = Navigator.of(context);
          nav.pop();
          unawaited(openSupport(nav.context));
        },
        icon: const Icon(Icons.support_agent_rounded),
        label: const Text('Chat with support'),
      ),
      gap24,
      Text('Contact us', style: context.tt.titleMedium),
      gap8,
      const CopyRow(AppConfig.helpEmail, label: 'Email'),
      gap8,
      FilledButton.icon(
        onPressed: () => openLink(context, mail, failText: 'No email app found. Copy the email address above.'),
        icon: const Icon(Icons.mail_outline_rounded),
        label: const Text('Write an email'),
      ),
      gap8,
      const Hint('Tell us your phone number and the order number (from Order history) so we can help faster.'),
      gap24,
      Text('Common questions', style: context.tt.titleMedium),
      gap8,
      for (final q in faq)
        Theme(
          data: Theme.of(context).copyWith(dividerColor: Colors.transparent),
          child: ExpansionTile(
            tilePadding: EdgeInsets.zero,
            childrenPadding: const EdgeInsets.only(bottom: 12),
            expandedCrossAxisAlignment: CrossAxisAlignment.start,
            title: Text(q.$1, style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 15)),
            children: [Text(q.$2, style: TextStyle(color: c.muted))],
          ),
        ),
      gap8,
      OutlinedButton.icon(
        onPressed: () {
          final nav = Navigator.of(context);
          nav.pop();
          unawaited(openHistory(nav.context));
        },
        icon: const Icon(Icons.receipt_long_outlined, size: 18),
        label: const Text('Order history'),
      ),
      gap12,
      Row(mainAxisAlignment: MainAxisAlignment.center, children: [
        link('Terms of Use', '/terms'),
        Text('·', style: TextStyle(color: c.muted)),
        link('Privacy Policy', '/privacy'),
      ]),
    ]);
  }
}
