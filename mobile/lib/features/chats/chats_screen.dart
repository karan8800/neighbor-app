import 'package:flutter/material.dart';

import '../../core/format.dart';
import '../../core/models.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import 'chat_api.dart';
import 'chat_screen.dart';

/// The Chats tab: every conversation I'm in, newest first.
class ChatsScreen extends StatelessWidget {
  const ChatsScreen({super.key});

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final convs = s.conversations();
    return RefreshIndicator(
      onRefresh: s.refresh,
      child: Ticker(
        period: const Duration(seconds: 60),
        builder: (context) => ListView.builder(
          physics: const AlwaysScrollableScrollPhysics(),
          padding: const EdgeInsets.only(bottom: 24),
          itemCount: 1 + (convs.isEmpty ? 1 : convs.length),
          itemBuilder: (context, i) {
            if (i == 0) {
              return const SectionHeader(kind: 'chat', title: 'Chats', subtitle: 'Talk to your neighbors. Friendships start here.');
            }
            if (convs.isEmpty) {
              return const EmptyState(
                icon: Icons.chat_bubble_outline_rounded,
                title: 'No conversations yet',
                body: "Tap Chat on a neighbor's request, or post your own. Anyone who messages you will show up here.",
              );
            }
            final cv = convs[i - 1];
            return _ConvRow(post: cv.post, helper: cv.helper, last: cv.last, unread: cv.unread);
          },
        ),
      ),
    );
  }
}

class _ConvRow extends StatelessWidget {
  const _ConvRow({required this.post, required this.helper, required this.last, required this.unread});
  final Post post;
  final String helper;
  final ThreadSummary last;
  final bool unread;

  @override
  Widget build(BuildContext context) {
    final s = context.store;
    final c = context.c;
    final other = post.by == s.me.id ? helper : post.by;
    final mineLast = last.by == s.me.id;
    return Padding(
      padding: const EdgeInsets.fromLTRB(12, 0, 12, 8),
      child: Card(
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: () => openChat(context, postId: post.id, helperId: helper),
          child: Padding(
            padding: const EdgeInsets.fromLTRB(14, 12, 14, 12),
            child: Row(children: [
              Avatar(other, size: 46),
              const SizedBox(width: 12),
              Expanded(
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text('${kindInfo[post.kind]?.short ?? ''} · ${aboutPost(post)}',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(color: c.kind(post.kind), fontWeight: FontWeight.w700, fontSize: 12.5)),
                  const SizedBox(height: 2),
                  Row(children: [
                    Expanded(
                      child: Text(s.nameOf(other),
                          maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w800, fontSize: 16)),
                    ),
                    const SizedBox(width: 8),
                    Text(ago(last.at, s.nowMs), style: TextStyle(color: c.muted, fontSize: 12.5, fontFeatures: const [FontFeature.tabularFigures()])),
                  ]),
                  const SizedBox(height: 2),
                  Text('${mineLast ? 'You: ' : ''}${last.text}',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(color: unread ? c.ink : c.muted, fontWeight: unread ? FontWeight.w700 : FontWeight.w400)),
                ]),
              ),
              if (unread) ...[
                const SizedBox(width: 10),
                Semantics(
                  label: 'New message',
                  child: Container(width: 11, height: 11, decoration: BoxDecoration(color: c.accent, shape: BoxShape.circle)),
                ),
              ],
            ]),
          ),
        ),
      ),
    );
  }
}
