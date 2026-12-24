import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../core/media.dart';
import '../../features/accounts/accounts.dart';
import '../../features/captain/captain_apply.dart';
import '../../features/captain/captain_models.dart' show vehicleLabel;
import '../../features/support/support_screen.dart';
import '../../features/updates/app_update_host.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';
import '../models.dart';
import '../theme.dart';
import '../widgets.dart';
import 'rider_alarm.dart';
import 'rider_api.dart';
import 'rider_controller.dart';
import 'rider_earnings_screen.dart';
import 'rider_models.dart';

/// Opens the Food Rider dashboard (or Apply / Pending screen for non-riders).
void openFoodRider(BuildContext context) =>
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const FoodRiderScreen())));

/// Industrial-grade Food Rider screen: Online/Offline switch with real GPS + battery,
/// sequential 30 s offer card with countdown & haptic/sound alert, active delivery stepper
/// with Pickup/Delivery OTPs, Google Maps navigation, photo evidence, breaks and ledger earnings.
class FoodRiderScreen extends StatefulWidget {
  const FoodRiderScreen({super.key, this.api, this.controller, this.accounts, this.alarm, this.onLogout});
  final FoodRiderApi? api;
  final FoodRiderController? controller;
  final AccountsClient? accounts;
  final RiderOfferAlarm? alarm;
  final VoidCallback? onLogout;

  @override
  State<FoodRiderScreen> createState() => _FoodRiderScreenState();
}

class _FoodRiderScreenState extends State<FoodRiderScreen> with WidgetsBindingObserver {
  late final FoodRiderController _ctrl = widget.controller ?? FoodRiderController(api: widget.api);
  late final bool _ownsCtrl = widget.controller == null;
  late final RiderOfferAlarm _alarm = widget.alarm ?? RiderOfferAlarm();
  late final bool _ownsAlarm = widget.alarm == null;
  late final AccountsClient _accounts = widget.accounts ?? AccountsClient.instance;
  Timer? _tick;
  bool _pendingApplication = false;
  bool _checkedAccounts = false;
  String _refreshedExpiredOffer = '';
  final _otp = TextEditingController();

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _ctrl.addListener(_onChanged);
    _ctrl.start();
    _tick = Timer.periodic(const Duration(seconds: 1), (_) {
      if (!mounted) return;
      final d = _ctrl.data;
      final offer = d?.offer;
      if (offer != null && offer.secondsLeftAt(DateTime.now()) == 0 && _refreshedExpiredOffer != offer.id) {
        _refreshedExpiredOffer = offer.id;
        _alarm.sync(offerId: null);
        unawaited(_ctrl.load()); // clear expired offer immediately instead of leaving a stale card
      }
      if (offer != null || d?.task?.status == 'at_door' || d?.rider.breakUntil != null) {
        setState(() {});
      }
    });
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _tick?.cancel();
    _ctrl.removeListener(_onChanged);
    if (_ownsAlarm) _alarm.dispose();
    if (_ownsCtrl) _ctrl.dispose();
    _otp.dispose();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    _ctrl.setForeground(state == AppLifecycleState.resumed);
  }

  void _syncAlarm() {
    final d = _ctrl.data;
    final offer = d?.offer;
    final activeId =
        _ctrl.access == RiderAccess.ready && d?.task == null && offer != null && offer.secondsLeftAt(DateTime.now()) > 0
        ? offer.id
        : null;
    _alarm.sync(offerId: activeId);
  }

  void _onChanged() {
    if (!mounted) return;
    _syncAlarm();
    if (_ctrl.access == RiderAccess.notRider && !_checkedAccounts) {
      _checkedAccounts = true;
      unawaited(_checkPending());
    }
    setState(() {});
  }

  Future<void> _checkPending() async {
    try {
      final d = await _accounts.accounts();
      final pending = d.start.any((x) => x.mode == 'captain' && x.pending);
      if (mounted) setState(() => _pendingApplication = pending);
    } on Object {
      // Keep the Apply button visible if accounts status cannot be loaded.
    }
  }

  Future<void> _run(Future<String?> Function() action, {String? okMessage}) async {
    final err = await action();
    if (!mounted) return;
    if (err != null) {
      showToast(context, err);
    } else if (okMessage != null) {
      showToast(context, okMessage);
    }
  }

  Future<void> _apply() async {
    final applied = await showCaptainApplySheet(context);
    if (applied && mounted) {
      setState(() => _pendingApplication = true);
    }
  }

  Future<void> _openMaps(double? lat, double? lng, String address) async {
    final Uri uri;
    if (lat != null && lng != null) {
      uri = Uri.https('www.google.com', '/maps/dir/', {'api': '1', 'destination': '$lat,$lng', 'travelmode': 'driving'});
    } else if (address.trim().isNotEmpty) {
      uri = Uri.https('www.google.com', '/maps/search/', {'api': '1', 'query': address.trim()});
    } else {
      return;
    }
    await openLink(context, uri, failText: "Couldn't open Google Maps.");
  }

  Future<void> _call(String phone) async {
    final clean = phone.replaceAll(RegExp(r'[^0-9+]'), '');
    if (clean.isEmpty) return;
    await openLink(context, Uri(scheme: 'tel', path: clean), failText: "Couldn't open the phone app.");
  }

  Future<void> _reportWithPhoto(FoodRiderTask task, String action, String title, String hint) async {
    final bytes = await Media.pickPhoto(context, title: title);
    if (bytes == null || !mounted) return;
    final note = await _askNote(title, hint);
    if (note == null || !mounted) return;
    try {
      final uploaded = await Media.uploadPhoto(bytes);
      if (!mounted) return;
      await _run(() => _ctrl.taskAction(task.id, action, photoId: uploaded.id, note: note), okMessage: 'Submitted.');
    } on Object {
      if (mounted) showToast(context, "Couldn't upload the photo. Please try again.");
    }
  }

  Future<void> _drop(FoodRiderTask task) async {
    final note = await _askNote('Drop this order?', 'Tell us briefly why (for example: bike puncture)');
    if (note == null || !mounted) return;
    await _run(() => _ctrl.taskAction(task.id, 'drop', note: note), okMessage: 'Order returned to dispatch.');
  }

  Future<String?> _askNote(String title, String hint) => showDialog<String>(
    context: context,
    builder: (_) => _NoteDialog(title: title, hint: hint),
  );

  @override
  Widget build(BuildContext context) {
    final d = _ctrl.data;
    return Scaffold(
      appBar: AppBar(
        title: Text(d?.rider.number.isNotEmpty == true ? 'Rider · ${d!.rider.number}' : 'NeighborDoor Rider'),
        actions: [
          if (_ctrl.access == RiderAccess.ready) ...[
            IconButton(
              tooltip: 'Rider earnings',
              icon: const Icon(Icons.account_balance_wallet_outlined),
              onPressed: () => unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => FoodRiderEarningsScreen(api: widget.api)))),
            ),
            IconButton(
              tooltip: 'Help',
              icon: const Icon(Icons.support_agent_rounded),
              onPressed: () => unawaited(openSupport(context)),
            ),
          ],
          if (AppUpdateHost.isAvailable(context))
            IconButton(
              tooltip: 'Check for update',
              icon: const Icon(Icons.system_update_rounded),
              onPressed: () => unawaited(AppUpdateHost.checkNow(context)),
            ),
          if (widget.onLogout != null)
            IconButton(
              tooltip: 'Log out',
              icon: const Icon(Icons.logout_rounded),
              onPressed: _ctrl.busy ? null : widget.onLogout,
            ),
        ],
      ),
      body: switch (_ctrl.access) {
        RiderAccess.loading => const Center(child: CircularProgressIndicator()),
        RiderAccess.notRider => _NotRiderView(pending: _pendingApplication, onApply: _apply, onRefresh: () => unawaited(_ctrl.load())),
        RiderAccess.suspended => FoodEmpty(
          icon: Icons.pause_circle_outline_rounded,
          title: 'Rider account paused',
          body: _ctrl.error.isEmpty ? 'Message Support if you think that is wrong.' : _ctrl.error,
          action: 'Open Help',
          onAction: () => unawaited(openSupport(context)),
        ),
        RiderAccess.error => FoodEmpty(
          icon: Icons.wifi_off_rounded,
          title: "Couldn't load Rider mode",
          body: _ctrl.error,
          action: 'Try again',
          onAction: () => unawaited(_ctrl.load()),
        ),
        RiderAccess.ready => _buildReady(context, d!),
      },
    );
  }

  Widget _buildReady(BuildContext context, FoodRiderHome home) {
    final now = DateTime.now();
    final task = home.task;
    final offer = home.offer;
    return RefreshIndicator(
      onRefresh: _ctrl.load,
      child: ListView(
        padding: const EdgeInsets.fromLTRB(Sp.side, Sp.x2, Sp.side, Sp.x8),
        children: [
          _StatusCard(
            rider: home.rider,
            busy: _ctrl.busy,
            lastBattery: _ctrl.lastBattery ?? home.rider.battery,
            locationError: _ctrl.lastLocationError,
            now: now,
            onToggle: (on) => unawaited(_run(() => _ctrl.setOnline(on))),
            onBreak: (mins) => unawaited(_run(() => _ctrl.setBreak(mins), okMessage: mins == 0 ? 'Break ended.' : 'Break set for $mins min.')),
          ),
          const SizedBox(height: Sp.x3),
          _TodayCard(deliveries: home.todayDeliveries, earnedPaise: home.todayEarnedPaise),
          const SizedBox(height: Sp.x3),
          if (offer != null && task == null) ...[
            _OfferCard(
              offer: offer,
              busy: _ctrl.busy,
              muted: _alarm.muted,
              now: now,
              onToggleMute: () {
                _alarm.toggleMute();
                setState(() {});
              },
              onAccept: () {
                _alarm.sync(offerId: null);
                unawaited(_run(() => _ctrl.answerOffer(offer.id, 'accept'), okMessage: 'Order assigned! Head to the restaurant.'));
              },
              onDecline: () {
                _alarm.sync(offerId: null);
                unawaited(_run(() => _ctrl.answerOffer(offer.id, 'decline')));
              },
            ),
            const SizedBox(height: Sp.x3),
          ],
          if (task != null)
            _TaskCard(
              task: task,
              busy: _ctrl.busy,
              now: now,
              otpController: _otp,
              onMaps: _openMaps,
              onCall: _call,
              onAtRestaurant: () => unawaited(_run(() => _ctrl.taskAction(task.id, 'at_restaurant'), okMessage: 'Restaurant notified.')),
              onSealProblem: () => unawaited(_reportWithPhoto(task, 'seal_problem', 'Seal problem photo', 'Describe the broken or missing seal')),
              onDrop: () => unawaited(_drop(task)),
              onArrived: () => unawaited(_run(() => _ctrl.taskAction(task.id, 'arrived'), okMessage: 'Customer notified.')),
              onCalled: () => unawaited(_run(() => _ctrl.taskAction(task.id, 'called'), okMessage: 'Call recorded.')),
              onDeliver: () {
                final code = _otp.text.trim();
                if (!RegExp(r'^\d{4}$').hasMatch(code)) {
                  showToast(context, 'Enter the 4-digit delivery code from the customer.');
                  return;
                }
                unawaited(
                  _run(() async {
                    final err = await _ctrl.taskAction(task.id, 'deliver', otp: code);
                    if (err == null) _otp.clear();
                    return err;
                  }, okMessage: 'Delivered! Earnings added.'),
                );
              },
              onNotFound: () => unawaited(_run(() => _ctrl.taskAction(task.id, 'not_found'), okMessage: 'Marked customer not found.')),
              onRefused: () => unawaited(_reportWithPhoto(task, 'refused', 'Refused bag photo', 'Why did the customer refuse the bag?')),
            )
          else if (offer == null)
            FoodCard(
              child: Row(
                children: [
                  Icon(home.rider.online ? Icons.radar_rounded : Icons.bedtime_outlined, color: home.rider.online ? context.c.accent : context.c.muted),
                  const SizedBox(width: Sp.x3),
                  Expanded(
                    child: Text(
                      home.rider.online
                          ? 'Listening for nearby orders within 5 km. Keep this screen open while waiting.'
                          : 'Switch Online when you are ready to accept deliveries.',
                      style: context.tt.bodyMedium?.copyWith(color: context.c.muted),
                    ),
                  ),
                ],
              ),
            ),
        ],
      ),
    );
  }
}

class _NoteDialog extends StatefulWidget {
  const _NoteDialog({required this.title, required this.hint});
  final String title, hint;

  @override
  State<_NoteDialog> createState() => _NoteDialogState();
}

class _NoteDialogState extends State<_NoteDialog> {
  final _ctl = TextEditingController();

  @override
  void dispose() {
    _ctl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: Text(widget.title),
    content: TextField(
      controller: _ctl,
      autofocus: true,
      maxLength: 200,
      textCapitalization: TextCapitalization.sentences,
      decoration: InputDecoration(hintText: widget.hint),
    ),
    actions: [
      TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
      FilledButton(
        onPressed: () {
          final text = _ctl.text.trim();
          if (text.length < 3) return;
          Navigator.pop(context, text);
        },
        child: const Text('Submit'),
      ),
    ],
  );
}

class _NotRiderView extends StatelessWidget {
  const _NotRiderView({required this.pending, required this.onApply, required this.onRefresh});
  final bool pending;
  final VoidCallback onApply, onRefresh;

  @override
  Widget build(BuildContext context) {
    if (pending) {
      return Center(
        child: FoodEmpty(
          icon: Icons.hourglass_top_rounded,
          title: 'Application pending',
          body: 'The NeighborDoor team is checking your rider application. You will get access once approved.',
          action: 'Check status',
          onAction: onRefresh,
        ),
      );
    }
    return Center(
      child: FoodEmpty(
        icon: Icons.two_wheeler_outlined,
        title: 'Deliver & Earn',
        body: 'Deliver food orders in your area and earn every delivery fee plus 100% of customer tips.',
        action: 'Apply as rider',
        onAction: onApply,
      ),
    );
  }
}

class _StatusCard extends StatelessWidget {
  const _StatusCard({
    required this.rider,
    required this.busy,
    required this.lastBattery,
    required this.locationError,
    required this.now,
    required this.onToggle,
    required this.onBreak,
  });

  final FoodRiderProfile rider;
  final bool busy;
  final int? lastBattery;
  final String locationError;
  final DateTime now;
  final ValueChanged<bool> onToggle;
  final ValueChanged<int> onBreak;

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final isOnBreak = rider.onBreakAt(now);
    final paused = rider.offersPausedAt(now);
    return FoodCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(rider.online ? 'You are Online' : 'You are Offline', style: tt.titleMedium?.copyWith(color: rider.online ? c.ok : c.ink)),
                    Text(
                      [vehicleLabel(rider.vehicle), if (lastBattery != null) 'Battery $lastBattery%'].where((s) => s.isNotEmpty).join(' · '),
                      style: tt.bodySmall?.copyWith(color: c.muted),
                    ),
                  ],
                ),
              ),
              Switch(value: rider.online, onChanged: busy ? null : onToggle),
            ],
          ),
          if (locationError.isNotEmpty) ...[
            const SizedBox(height: Sp.x2),
            Text(locationError, style: tt.bodySmall?.copyWith(color: c.danger)),
          ],
          if (paused) ...[
            const SizedBox(height: Sp.x2),
            Text('New offers are paused temporarily after repeated drops.', style: tt.bodySmall?.copyWith(color: c.warn)),
          ],
          if (rider.online) ...[
            const SizedBox(height: Sp.x2),
            Wrap(
              spacing: Sp.x2,
              runSpacing: Sp.x2,
              children: [
                if (isOnBreak)
                  ActionChip(label: const Text('End break'), onPressed: busy ? null : () => onBreak(0))
                else ...[
                  ActionChip(label: const Text('Break 15 min'), onPressed: busy ? null : () => onBreak(15)),
                  ActionChip(label: const Text('Break 30 min'), onPressed: busy ? null : () => onBreak(30)),
                ],
              ],
            ),
          ],
        ],
      ),
    );
  }
}

class _TodayCard extends StatelessWidget {
  const _TodayCard({required this.deliveries, required this.earnedPaise});
  final int deliveries, earnedPaise;

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    return FoodCard(
      child: Row(
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('Today deliveries', style: tt.bodySmall?.copyWith(color: c.muted)),
                Text('$deliveries', style: tt.headlineSmall),
              ],
            ),
          ),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('Today earnings', style: tt.bodySmall?.copyWith(color: c.muted)),
                Text(rupees(earnedPaise), style: tt.headlineSmall?.copyWith(color: c.ok)),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _OfferCard extends StatelessWidget {
  const _OfferCard({
    required this.offer,
    required this.busy,
    required this.muted,
    required this.now,
    required this.onToggleMute,
    required this.onAccept,
    required this.onDecline,
  });

  final FoodRiderOffer offer;
  final bool busy, muted;
  final DateTime now;
  final VoidCallback onToggleMute, onAccept, onDecline;

  @override
  Widget build(BuildContext context) {
    final c = context.c, tt = context.tt;
    final left = offer.secondsLeftAt(now);
    return Material(
      color: c.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(Rd.l),
        side: BorderSide(color: c.accent, width: 2),
      ),
      child: Padding(
        padding: const EdgeInsets.all(Sp.x4),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Expanded(child: Text('New delivery offer', style: tt.titleMedium)),
                IconButton(
                  visualDensity: VisualDensity.compact,
                  tooltip: muted ? 'Unmute alarm' : 'Mute alarm',
                  icon: Icon(muted ? Icons.volume_off_rounded : Icons.volume_up_rounded, size: 20, color: muted ? c.muted : c.accent),
                  onPressed: onToggleMute,
                ),
                Text('${left}s', style: tt.titleSmall?.copyWith(color: left <= 8 ? c.danger : c.accent)),
              ],
            ),
            if (offer.orderStatus.isNotEmpty) ...[
              const SizedBox(height: Sp.x2),
              Align(
                alignment: Alignment.centerLeft,
                child: Container(
                  padding: const EdgeInsets.symmetric(horizontal: Sp.x2, vertical: 3),
                  decoration: BoxDecoration(
                    color: (offer.isReady ? c.ok : c.warn).withValues(alpha: .14),
                    borderRadius: BorderRadius.circular(Rd.pill),
                  ),
                  child: Text(
                    offer.isReady ? 'Ready for pickup' : _offerEtaLabel(offer.promisedAt),
                    style: tt.labelSmall?.copyWith(color: offer.isReady ? c.ok : c.warn, fontWeight: FontWeight.w700),
                  ),
                ),
              ),
            ],
            const SizedBox(height: Sp.x2),
            LinearProgressIndicator(value: (left / 30).clamp(0.0, 1.0)),
            const SizedBox(height: Sp.x3),
            Text(rupees(offer.payPaise), style: tt.headlineMedium?.copyWith(color: c.ok)),
            Text(
              'Fee ${rupees(offer.feePaise)}${offer.tipPaise > 0 ? ' + Tip ${rupees(offer.tipPaise)}' : ''}',
              style: tt.bodySmall?.copyWith(color: c.muted),
            ),
            const SizedBox(height: Sp.x3),
            Text(offer.restaurantName, style: tt.titleSmall),
            if (offer.restaurantAddress.isNotEmpty) Text(offer.restaurantAddress, style: tt.bodySmall?.copyWith(color: c.muted)),
            const SizedBox(height: Sp.x2),
            Text(
              '${metres(offer.toRestaurantM)} to pickup · ${metres(offer.distanceM)} to ${offer.dropArea.isEmpty ? 'customer' : offer.dropArea}',
              style: tt.bodySmall?.copyWith(color: c.muted),
            ),
            const SizedBox(height: Sp.x4),
            Row(
              children: [
                Expanded(
                  child: OutlinedButton(onPressed: busy ? null : onDecline, child: const Text('Decline')),
                ),
                const SizedBox(width: Sp.x3),
                Expanded(
                  child: FilledButton(
                    style: FilledButton.styleFrom(backgroundColor: context.fc.cta, foregroundColor: context.fc.onCta),
                    onPressed: busy || left == 0 ? null : onAccept,
                    child: const Text('Accept'),
                  ),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }

  String _offerEtaLabel(DateTime? promised) {
    if (promised == null) return 'Cooking now';
    final h = promised.hour % 12 == 0 ? 12 : promised.hour % 12;
    final m = promised.minute.toString().padLeft(2, '0');
    final ap = promised.hour >= 12 ? 'pm' : 'am';
    return 'Cooking · ready ~$h:$m $ap';
  }
}

class _TaskCard extends StatelessWidget {
  const _TaskCard({
    required this.task,
    required this.busy,
    required this.now,
    required this.otpController,
    required this.onMaps,
    required this.onCall,
    required this.onAtRestaurant,
    required this.onSealProblem,
    required this.onDrop,
    required this.onArrived,
    required this.onCalled,
    required this.onDeliver,
    required this.onNotFound,
    required this.onRefused,
  });

  final FoodRiderTask task;
  final bool busy;
  final DateTime now;
  final TextEditingController otpController;
  final Future<void> Function(double?, double?, String) onMaps;
  final Future<void> Function(String) onCall;
  final VoidCallback onAtRestaurant, onSealProblem, onDrop, onArrived, onCalled, onDeliver, onNotFound, onRefused;

  @override
  Widget build(BuildContext context) {
    final c = context.c, fc = context.fc, tt = context.tt;
    final notFoundLeft = task.notFoundAt == null ? 0 : task.notFoundAt!.difference(now).inSeconds;
    return FoodCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Expanded(child: Text('${task.ref} · ${riderTaskStatusLabel(task.status)}', style: tt.titleMedium)),
              Text(rupees(task.totalPayPaise), style: tt.titleSmall?.copyWith(color: c.ok)),
            ],
          ),
          const SizedBox(height: Sp.x3),
          if (!task.pickedUp) ...[
            Text('Pickup from ${task.restaurantName}', style: tt.titleSmall),
            if (task.restaurantAddress.isNotEmpty) Text(task.restaurantAddress, style: tt.bodySmall?.copyWith(color: c.muted)),
            const SizedBox(height: Sp.x2),
            Wrap(
              spacing: Sp.x2,
              runSpacing: Sp.x2,
              children: [
                OutlinedButton.icon(
                  onPressed: () => unawaited(onMaps(task.restaurantLat, task.restaurantLng, task.restaurantAddress)),
                  icon: const Icon(Icons.directions_outlined, size: 18),
                  label: const Text('Navigate'),
                ),
                if (task.restaurantPhone.isNotEmpty)
                  OutlinedButton.icon(
                    onPressed: () => unawaited(onCall(task.restaurantPhone)),
                    icon: const Icon(Icons.call_outlined, size: 18),
                    label: const Text('Call kitchen'),
                  ),
              ],
            ),
            if (task.pickupOtp.isNotEmpty) ...[
              const SizedBox(height: Sp.x3),
              Container(
                padding: const EdgeInsets.all(Sp.x3),
                decoration: BoxDecoration(color: fc.tint, borderRadius: BorderRadius.circular(Rd.m)),
                child: Column(
                  children: [
                    Text('Tell this Pickup OTP to the restaurant', style: tt.bodySmall?.copyWith(color: fc.onTint)),
                    const SizedBox(height: 4),
                    Text(task.pickupOtp, style: tt.headlineMedium?.copyWith(color: fc.onTint, letterSpacing: 6)),
                  ],
                ),
              ),
            ],
            const SizedBox(height: Sp.x3),
            if (task.status == 'assigned')
              CtaButton(label: 'I reached restaurant', onPressed: busy ? null : () async => onAtRestaurant())
            else
              Text('Waiting for the restaurant to pack, seal and enter your Pickup OTP.', style: tt.bodySmall?.copyWith(color: c.muted)),
            const SizedBox(height: Sp.x2),
            Wrap(
              spacing: Sp.x2,
              runSpacing: Sp.x2,
              children: [
                if (task.status == 'at_restaurant' && task.orderStatus == 'ready')
                  TextButton(onPressed: busy ? null : onSealProblem, child: const Text('Seal problem')),
                TextButton(style: TextButton.styleFrom(foregroundColor: c.danger), onPressed: busy ? null : onDrop, child: const Text('Drop order')),
              ],
            ),
          ] else ...[
            Text('Deliver to ${task.customerName.isEmpty ? 'Customer' : task.customerName}', style: tt.titleSmall),
            Text(
              [task.dropFlat, task.dropLandmark, task.dropArea].where((s) => s.isNotEmpty).join(', '),
              style: tt.bodyMedium,
            ),
            if (task.note.isNotEmpty) ...[
              const SizedBox(height: 4),
              Text('Note: ${task.note}', style: tt.bodySmall?.copyWith(color: c.muted)),
            ],
            const SizedBox(height: Sp.x2),
            Wrap(
              spacing: Sp.x2,
              runSpacing: Sp.x2,
              children: [
                OutlinedButton.icon(
                  onPressed: () => unawaited(onMaps(task.dropLat, task.dropLng, task.dropArea)),
                  icon: const Icon(Icons.directions_outlined, size: 18),
                  label: const Text('Navigate'),
                ),
                if (task.customerPhone.isNotEmpty)
                  OutlinedButton.icon(
                    onPressed: () => unawaited(onCall(task.customerPhone)),
                    icon: const Icon(Icons.call_outlined, size: 18),
                    label: const Text('Call customer'),
                  ),
              ],
            ),
            const SizedBox(height: Sp.x3),
            if (task.status == 'picked_up') ...[
              OutlinedButton(onPressed: busy ? null : onArrived, child: const Text('I reached the door')),
              const SizedBox(height: Sp.x3),
            ],
            TextField(
              controller: otpController,
              keyboardType: TextInputType.number,
              maxLength: 4,
              inputFormatters: [FilteringTextInputFormatter.digitsOnly],
              style: tt.titleLarge?.copyWith(letterSpacing: 6),
              decoration: const InputDecoration(labelText: '4-digit Delivery OTP from customer', counterText: ''),
            ),
            const SizedBox(height: Sp.x2),
            CtaButton(label: 'Complete delivery', onPressed: busy ? null : () async => onDeliver()),
            if (task.status == 'at_door') ...[
              const SizedBox(height: Sp.x2),
              Wrap(
                spacing: Sp.x2,
                runSpacing: Sp.x2,
                children: [
                  TextButton(onPressed: busy ? null : onCalled, child: Text('I called (${task.callTries}/2)')),
                  TextButton(
                    onPressed: busy || task.callTries < 2 || notFoundLeft > 0 ? null : onNotFound,
                    child: Text(notFoundLeft > 0 ? 'Not found (${(notFoundLeft / 60).ceil()}m)' : 'Customer not found'),
                  ),
                  TextButton(style: TextButton.styleFrom(foregroundColor: c.danger), onPressed: busy ? null : onRefused, child: const Text('Bag refused')),
                ],
              ),
            ],
          ],
        ],
      ),
    );
  }
}
