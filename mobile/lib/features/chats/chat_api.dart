import 'package:flutter/material.dart';

import '../../core/api.dart';
import '../../core/json.dart';
import '../../core/models.dart';
import '../../core/store.dart';
import '../../ui/widgets.dart';

/// Milliseconds between two messages (the website's MSG_GAP).
const msgGapMs = 600;

/// When I last sent a message (for the gap between sends).
int lastMsgAt = 0;

/// What a conversation is about, in a few words (website `about()`).
String aboutPost(Post p) => switch (p.kind) {
      'bike' => 'Ride → ${p.toName}',
      'rent' => '${p.title} (rent)',
      _ => p.title,
    };

/// Sends a chat message in the thread between the poster of [postId] and [withId] (the neighbor).
/// Returns the message as the server stored it.
Future<ChatMessage?> sendChatMessage(String postId, String withId, String body, {String? att}) async {
  lastMsgAt = DateTime.now().millisecondsSinceEpoch;
  final r = await Api.instance.post('/posts/$postId/messages', {
    'with': withId,
    'body': body,
    if (att != null && att.isNotEmpty) 'att': att,
  });
  final raw = r['message'];
  // an open chat shows it at once (the same way as a message that arrives live)
  if (raw is Map) AppStore.instance.addLocalMessage(postId, withId, asMap(raw));
  AppStore.instance.scheduleRefresh();
  return ChatMessage.parse(raw);
}

/// Shows a toast.
typedef Say = void Function(String text);

/// A toast function that still works when [context] went away meanwhile (the card that started an
/// action is often rebuilt into something else by the time the server answers): [showToast]
/// doesn't need a live context.
Say toaster(BuildContext context) => (text) => showToast(context, text);

/// An automatic first message after an action (accept, pay...). A failure is shown with [say].
Future<void> sendAutoMessage(Say say, String postId, String withId, String body) async {
  try {
    await sendChatMessage(postId, withId, body);
  } on ApiException catch (e) {
    if (!e.isAuthLost) say(e.message);
  }
}

/// Runs a server change like [runAction]; its error is shown with [say]. Null when it failed.
Future<Map<String, dynamic>?> dealAction(Say say, Future<Map<String, dynamic>> Function() fn) async {
  try {
    final r = await fn();
    AppStore.instance.scheduleRefresh();
    return r;
  } on ApiException catch (e) {
    if (!e.isAuthLost) say(e.message);
    return null;
  }
}

/// True when [ev] (a live message event) belongs to the thread postId|helperId.
bool eventFor(Map<String, dynamic> ev, String postId, String helperId) =>
    ev['post'] == postId && ev['hid'] == helperId && asMap(ev['msg']).isNotEmpty;
