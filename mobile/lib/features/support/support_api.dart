import '../../core/api.dart';
import '../../core/json.dart';

// Customer support chat (Help → Chat with support). The server (support.go) owns every rule: one
// active ticket per customer, reopening, topics, calls and rate limits. These helpers only parse its
// answers and decide what the screen shows, the same way as the website.

/// Topics a new ticket can be about: (value sent to the server, label on the chip).
const supportTopics = <(String, String)>[
  ('payment', 'Payment'),
  ('order', 'Order'),
  ('ride', 'Ride'),
  ('account', 'Account'),
  ('safety', 'Safety'),
  ('other', 'Something else'),
];

/// The topic picked when nothing else is chosen.
const supportTopicDefault = 'other';

/// The longest message the server accepts.
const supportBodyMax = 1000;

const _statuses = ['open', 'waiting', 'resolved'];
final _ticketRe = RegExp(r'^T-\d{1,15}$');

class SupportTicket {
  const SupportTicket({required this.id, this.topic = supportTopicDefault, this.status = 'open', this.post = '', this.callRequested = false, this.createdAt = 0, this.updatedAt = 0});

  /// Like "T-100001".
  final String id;
  final String topic, status, post;
  final bool callRequested;
  final int createdAt, updatedAt;

  /// open or waiting: the customer can still ask for a call on it.
  bool get active => status == 'open' || status == 'waiting';

  /// Null when the server sent no usable ticket.
  static SupportTicket? parse(Object? v) {
    final m = asMap(v);
    final id = asStr(m['id'], 20).trim();
    if (!_ticketRe.hasMatch(id)) return null;
    final topic = asStr(m['topic'], 20);
    return SupportTicket(
      id: id,
      topic: supportTopics.any((t) => t.$1 == topic) ? topic : supportTopicDefault,
      status: pickOf<String>(m['status'], _statuses, 'open'),
      post: asId(m['post']) ?? '',
      callRequested: asBool(m['callRequested']),
      createdAt: asInt(m['createdAt']),
      updatedAt: asInt(m['updatedAt']),
    );
  }
}

class SupportMessage {
  const SupportMessage({required this.id, required this.fromAgent, required this.body, required this.at, this.name = ''});
  final int id;
  final bool fromAgent;
  final String body;
  final int at;

  /// For agent messages: "Asha · NeighborDoor Care".
  final String name;

  static SupportMessage? parse(Object? v) {
    final m = asMap(v);
    final body = asStr(m['body'], supportBodyMax);
    if (body.trim().isEmpty) return null;
    final fromAgent = asBool(m['fromAgent']);
    final name = asStr(m['name'], 80).trim();
    return SupportMessage(
      id: asInt(m['id']),
      fromAgent: fromAgent,
      body: body,
      at: asInt(m['at']),
      name: fromAgent ? (name.isEmpty ? 'NeighborDoor Care' : name) : '',
    );
  }
}

/// The customer's latest ticket and its messages (GET /v1/support).
class SupportThread {
  const SupportThread({this.ticket, this.messages = const []});
  final SupportTicket? ticket;
  final List<SupportMessage> messages;

  static const empty = SupportThread();

  factory SupportThread.parse(Map<String, dynamic> r) {
    final ticket = SupportTicket.parse(r['ticket']);
    if (ticket == null) return empty;
    return SupportThread(ticket: ticket, messages: [for (final v in asList(r['messages'])) ?SupportMessage.parse(v)]);
  }

  /// The next message starts a ticket (none yet, or the latest one is resolved): show the topics.
  bool get startsNew => ticket == null || ticket!.status == 'resolved';

  bool get resolved => ticket?.status == 'resolved';
}

/// What the customer sees for a ticket status.
String supportStatusLabel(String status) => switch (status) {
      'waiting' => 'We replied',
      'resolved' => 'Resolved',
      _ => "We'll reply soon",
    };

/// The line under "NeighborDoor Care".
String supportSubtitle(SupportTicket? t) => t == null ? 'We usually reply within a few hours' : 'Ticket ${t.id} · ${supportStatusLabel(t.status)}';

/// "Request a call" shows only on an active ticket without a pending call, for accounts with a phone.
bool canRequestCall(SupportThread thread, {required bool hasPhone}) {
  final t = thread.ticket;
  return hasPhone && t != null && t.active && !t.callRequested;
}

/// "We'll call you soon" shows while a call is pending on the active ticket.
bool callPending(SupportThread thread) {
  final t = thread.ticket;
  return t != null && t.active && t.callRequested;
}

/// The server calls behind the support screen (replaceable in tests).
class SupportClient {
  const SupportClient();

  Future<SupportThread> load() async => SupportThread.parse(await Api.instance.get('/support'));

  /// [topic] goes only with the message that starts a ticket.
  Future<SupportThread> send(String body, {String? topic}) async =>
      SupportThread.parse(await Api.instance.post('/support/messages', {'body': body, 'topic': ?topic}));

  Future<SupportThread> requestCall() async => SupportThread.parse(await Api.instance.post('/support/call', const {}));
}
