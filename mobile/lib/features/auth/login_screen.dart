import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:google_sign_in/google_sign_in.dart';

import '../../core/google_auth.dart';
import '../../core/api.dart';
import '../../core/config.dart';
import '../../core/json.dart';
import '../../core/store.dart';
import '../../ui/theme.dart';
import '../../ui/widgets.dart';

/// Step 1: Google or a code sent to the phone. Step 2: the account PIN.
/// One account is logged in on one device at a time.
class LoginScreen extends StatefulWidget {
  const LoginScreen({super.key});
  @override
  State<LoginScreen> createState() => _LoginScreenState();
}

class _LoginScreenState extends State<LoginScreen> {
  final _phone = TextEditingController();
  final _code = TextEditingController();
  String _step = 'phone'; // phone | code
  String _sentTo = '', _hint = '';
  String? _googleClientId;
  bool _configLoaded = false;
  bool _phoneSignup = true; // false: phone login is only for existing accounts
  Map<String, dynamic>? _pinStep; // the server's answer to step 1
  bool _verifying = false; // the code is checked once (typing the 6th digit sends it too)


  @override
  void initState() {
    super.initState();
    unawaited(_loadConfig());
  }

  @override
  void dispose() {
    _phone.dispose();
    _code.dispose();
    super.dispose();
  }

  Future<void> _loadConfig() async {
    try {
      final r = await Api.instance.get('/auth/config');
      final id = asStr(r['googleClientId'], 200);
      if (mounted) {
        setState(() {
          _googleClientId = id.isEmpty ? null : id;
          _phoneSignup = r['phoneSignup'] != false;
        });
      }
    } on ApiException {
      // phone login still works
    } finally {
      if (mounted) setState(() => _configLoaded = true);
    }
  }

  Future<void> _google() async {
    final id = _googleClientId;
    if (id == null) return;
    try {
      final token = await GoogleAuth.idToken(id);
      if (token == null) {
        // closed the picker, or Google refused quietly (for example, the app's Android client isn't set up yet)
        if (mounted) showToast(context, "Google sign-in didn't finish. If no account list appeared, use your phone number below.");
        return;
      }
      final r = await Api.instance.post('/auth/google', {'credential': token});
      if (mounted) setState(() => _pinStep = r);
    } on GoogleSignInException catch (e) {
      if (mounted) showToast(context, "Google sign-in didn't work on this phone (${e.code.name}). Use your phone number below.");
    } on ApiException catch (e) {
      if (mounted) showToast(context, e.message);
    } on Object {
      if (mounted) showToast(context, "Google sign-in didn't work. Use your phone number below.");
    }
  }

  Future<void> _sendCode() async {
    final raw = _phone.text.replaceAll(RegExp(r'\D'), '');
    if (raw.length < 10) {
      showToast(context, 'Enter your 10-digit mobile number');
      return;
    }
    try {
      final r = await Api.instance.post('/auth/otp', {'phone': raw});
      if (!mounted) return;
      final sent = asStr(r['phone'], 20);
      final dev = asStr(r['devCode'], 6);
      setState(() {
        _sentTo = sent.isEmpty ? raw : sent;
        _hint = 'Code sent to $_sentTo.${dev.isNotEmpty ? ' Test mode code: $dev' : r['devAdmin'] == true ? ' Admin number: find the code in the server log.' : ''}';
        _step = 'code';
        _code.clear();
      });
    } on ApiException catch (e) {
      if (mounted) showToast(context, e.message);
    }
  }

  Future<void> _verify() async {
    if (_verifying) return;
    final code = _code.text.replaceAll(RegExp(r'\D'), '');
    if (code.length != 6) {
      showToast(context, 'Enter the 6-digit code');
      return;
    }
    setState(() => _verifying = true);
    try {
      final r = await Api.instance.post('/auth/verify', {'phone': _sentTo, 'code': code});
      if (mounted) setState(() => _pinStep = r);
    } on ApiException catch (e) {
      if (mounted) showToast(context, e.message);
    } finally {
      if (mounted) setState(() => _verifying = false);
    }
  }

  /// The phone's back button goes back one login step instead of closing the app.
  void _back() {
    if (_pinStep != null) {
      setState(() {
        _pinStep = null;
        _step = 'phone';
      });
    } else if (_step == 'code') {
      setState(() => _step = 'phone');
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStore.instance;
    return PopScope(
      canPop: _pinStep == null && _step == 'phone',
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop) _back();
      },
      child: _pinStep != null
          ? PinStep(
              step: _pinStep!,
              onBack: (msg) => setState(() {
                _pinStep = null;
                _step = 'phone';
                if (msg != null) s.logoutReason = msg;
              }),
            )
          : _form(context, s),
    );
  }

  Widget _form(BuildContext context, AppStore s) {
    final c = context.c;
    final reason = s.logoutReason;
    return Scaffold(
      body: SafeArea(
        child: ListView(padding: const EdgeInsets.fromLTRB(24, 32, 24, 24), children: [
          Row(children: [
            Icon(Icons.radio_button_checked_rounded, color: c.accent, size: 34),
            const SizedBox(width: 8),
            Text('NeighborDoor', style: context.tt.headlineMedium?.copyWith(fontWeight: FontWeight.w900, letterSpacing: -1)),
          ]),
          gap24,
          Text('Welcome to NeighborDoor', style: context.tt.headlineLarge?.copyWith(fontWeight: FontWeight.w900)),
          gap8,
          Text('Rides, home food, rentals and secondhand finds from people within ${AppConfig.radiusKm.round()} km.', style: TextStyle(color: c.muted, fontSize: 16)),
          gap24,
          if (reason != null) ...[Banner2(icon: Icons.lock_outline_rounded, child: Text(reason, style: const TextStyle(fontWeight: FontWeight.w700))), gap16],
          if (_step == 'phone') ...[
            if (_googleClientId != null) ...[
              _GoogleButton(onPressed: _google),
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 18),
                child: Row(children: [
                  const Expanded(child: Divider()),
                  Padding(padding: const EdgeInsets.symmetric(horizontal: 12), child: Text('or use your phone number', style: TextStyle(color: c.muted))),
                  const Expanded(child: Divider()),
                ]),
              ),
            ] else if (!_configLoaded)
              const Padding(padding: EdgeInsets.only(bottom: 16), child: LinearProgressIndicator(minHeight: 2)),
            TextField(
              controller: _phone,
              keyboardType: TextInputType.phone,
              autofillHints: const [AutofillHints.telephoneNumber],
              maxLength: 14,
              inputFormatters: [FilteringTextInputFormatter.allow(RegExp(r'[0-9+ ]'))],
              decoration: const InputDecoration(labelText: 'Mobile number', hintText: '98765 43210', prefixText: '+91  ', counterText: ''),
              onSubmitted: (_) => _sendCode(),
            ),
            if (!_phoneSignup)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Text(
                  'Phone login is for existing accounts. New here? Sign up with Google above.',
                  style: TextStyle(color: c.muted, fontSize: 13),
                ),
              ),
            gap16,
            AsyncButton(label: 'Send code', onPressed: _sendCode),
          ] else ...[
            Text(_hint, style: TextStyle(color: c.muted)),
            gap12,
            TextField(
              controller: _code,
              autofocus: true,
              keyboardType: TextInputType.number,
              autofillHints: const [AutofillHints.oneTimeCode],
              maxLength: 6,
              textAlign: TextAlign.center,
              style: const TextStyle(fontSize: 26, letterSpacing: 10, fontWeight: FontWeight.w700),
              inputFormatters: [FilteringTextInputFormatter.digitsOnly],
              decoration: const InputDecoration(labelText: '6-digit code', counterText: ''),
              onChanged: (v) {
                if (v.length == 6) unawaited(_verify());
              },
            ),
            if (_verifying) const Padding(padding: EdgeInsets.only(top: 8), child: LinearProgressIndicator(minHeight: 2)),
            gap16,
            AsyncButton(label: 'Continue', onPressed: _verifying ? null : _verify),
            gap8,
            TextButton(onPressed: () => setState(() => _step = 'phone'), child: const Text('Change number')),
          ],
          gap24,
          Text('Logging in here logs your account out of any other device.', textAlign: TextAlign.center, style: TextStyle(color: c.muted, fontSize: 13)),
          gap8,
          Wrap(alignment: WrapAlignment.center, crossAxisAlignment: WrapCrossAlignment.center, children: [
            Text('By continuing you agree to our ', style: TextStyle(color: c.muted, fontSize: 13)),
            InkWell(onTap: () => openLink(context, AppConfig.web('/terms')), child: Text('Terms', style: TextStyle(color: c.accent, fontWeight: FontWeight.w700, fontSize: 13))),
            Text(' and ', style: TextStyle(color: c.muted, fontSize: 13)),
            InkWell(onTap: () => openLink(context, AppConfig.web('/privacy')), child: Text('Privacy Policy', style: TextStyle(color: c.accent, fontWeight: FontWeight.w700, fontSize: 13))),
          ]),
        ]),
      ),
    );
  }
}

class _GoogleButton extends StatelessWidget {
  const _GoogleButton({required this.onPressed});
  final Future<void> Function() onPressed;
  @override
  Widget build(BuildContext context) {
    final dark = Theme.of(context).brightness == Brightness.dark;
    return AsyncButton(
      label: 'Continue with Google',
      icon: Icons.g_mobiledata_rounded,
      color: dark ? const Color(0xFF131314) : Colors.white,
      onPressed: onPressed,
    );
  }
}

/// Step 2 of every login: create the PIN (new accounts) or enter it. "Forgot PIN" emails a code.
class PinStep extends StatefulWidget {
  const PinStep({super.key, required this.step, required this.onBack});
  final Map<String, dynamic> step;
  final void Function(String? message) onBack;
  @override
  State<PinStep> createState() => _PinStepState();
}

class _PinStepState extends State<PinStep> {
  static const _rule = '4 to 8 digits. Not easy ones like 1234 or 1111.';
  final _p1 = TextEditingController(), _p2 = TextEditingController(), _mail = TextEditingController();
  late String _mode = widget.step['step'] == 'set_pin' ? 'set' : 'enter'; // set | enter | code | reset
  String? _note;

  String get _ticket => asStr(widget.step['ticket'], 100);
  bool get _canEmail => widget.step['canEmail'] == true;
  String get _email => asStr(widget.step['email'], 80);

  @override
  void initState() {
    super.initState();
    final locked = asInt(widget.step['lockedFor']);
    if (locked > 0) _note = 'Too many wrong PINs. Try again in ${(locked / 60).ceil()} min${_canEmail ? ', or tap “Forgot PIN”' : ''}.';
  }

  @override
  void dispose() {
    _p1.dispose();
    _p2.dispose();
    _mail.dispose();
    super.dispose();
  }

  bool _expired(ApiException e) {
    if (e.code != 'login_expired') return false;
    widget.onBack(e.message);
    return true;
  }

  Future<void> _sendCode() async {
    if (!_canEmail) {
      setState(() => _note = "This account has no email for resetting the PIN. Write to ${AppConfig.helpEmail} from your registered number and we'll reset it.");
      return;
    }
    try {
      await Api.instance.post('/auth/pin/forgot', {'ticket': _ticket});
      if (!mounted) return;
      setState(() {
        _mode = 'code';
        _note = null;
        _mail.clear();
      });
    } on ApiException catch (e) {
      if (!_expired(e) && mounted) showToast(context, e.message);
    }
  }

  Future<void> _submit() async {
    try {
      if (_mode == 'code') {
        final code = _mail.text.replaceAll(RegExp(r'\D'), '');
        if (code.length != 6) {
          showToast(context, 'Enter the 6-digit code');
          return;
        }
        await Api.instance.post('/auth/pin/forgot/verify', {'ticket': _ticket, 'code': code});
        if (!mounted) return;
        setState(() {
          _mode = 'reset';
          _note = null;
          _p1.clear();
          _p2.clear();
        });
        return;
      }
      final p1 = _p1.text.replaceAll(RegExp(r'\D'), '');
      if (p1.length < 4) {
        showToast(context, 'The PIN has 4 to 8 digits');
        return;
      }
      if (_mode != 'enter' && p1 != _p2.text.replaceAll(RegExp(r'\D'), '')) {
        showToast(context, "The two PINs don't match");
        return;
      }
      final r = await Api.instance.post('/auth/pin', {'ticket': _ticket, 'pin': p1});
      final token = asStr(r['token'], 100);
      if (token.isEmpty) throw ApiException('unknown', "Login didn't finish. Try again.");
      if (_mode != 'enter' && mounted) showToast(context, 'PIN saved. Use it every time you log in.');
      await AppStore.instance.signedIn(token);
    } on ApiException catch (e) {
      if (_expired(e)) return;
      _p1.clear();
      if (!mounted) return;
      if (e.code == 'pin_locked') {
        setState(() => _note = e.message);
      } else {
        showToast(context, e.message);
      }
    }
  }

  Widget _pinField(TextEditingController ctl, String label, {bool autofocus = false}) => TextField(
        controller: ctl,
        autofocus: autofocus,
        obscureText: true,
        keyboardType: TextInputType.number,
        maxLength: 8,
        textAlign: TextAlign.center,
        style: const TextStyle(fontSize: 26, letterSpacing: 10, fontWeight: FontWeight.w700),
        inputFormatters: [FilteringTextInputFormatter.digitsOnly],
        decoration: InputDecoration(labelText: label, counterText: ''),
        onSubmitted: (_) => _submit(),
      );

  @override
  Widget build(BuildContext context) {
    final c = context.c;
    final set = _mode == 'set' || _mode == 'reset';
    final (title, sub) = switch (_mode) {
      'set' => ('Create your PIN', 'One more step keeps your account safe'),
      'reset' => ('Set a new PIN', 'Your email is confirmed'),
      'code' => ('Forgot PIN', 'Code sent to $_email'),
      _ => ('Enter your PIN', 'Only you know it'),
    };
    return Scaffold(
      appBar: AppBar(leading: IconButton(icon: const Icon(Icons.arrow_back_rounded), onPressed: () => widget.onBack(null))),
      body: SafeArea(
        child: ListView(padding: const EdgeInsets.fromLTRB(24, 8, 24, 24), children: [
          Container(
            width: 64,
            height: 64,
            decoration: BoxDecoration(color: c.accent.withValues(alpha: .14), borderRadius: BorderRadius.circular(20)),
            child: Icon(Icons.lock_rounded, color: c.accent, size: 34),
          ),
          gap16,
          Text(title, style: context.tt.headlineSmall),
          Text(sub, style: TextStyle(color: c.muted, fontSize: 16)),
          gap24,
          if (_note != null) ...[Banner2(icon: Icons.info_outline_rounded, child: Text(_note!)), gap16],
          if (_mode == 'code') ...[
            TextField(
              controller: _mail,
              autofocus: true,
              keyboardType: TextInputType.number,
              maxLength: 6,
              textAlign: TextAlign.center,
              style: const TextStyle(fontSize: 26, letterSpacing: 10, fontWeight: FontWeight.w700),
              inputFormatters: [FilteringTextInputFormatter.digitsOnly],
              decoration: const InputDecoration(labelText: '6-digit code from your email', counterText: ''),
            ),
            gap8,
            const Hint('Check your inbox (and Spam). The code works for 10 minutes.'),
          ] else if (set) ...[
            _pinField(_p1, 'New PIN', autofocus: true),
            gap12,
            _pinField(_p2, 'Type it again'),
            gap8,
            const Hint("$_rule You'll enter it every time you log in, so don't share it with anyone."),
          ] else
            _pinField(_p1, 'Your PIN', autofocus: true),
          gap24,
          AsyncButton(label: _mode == 'code' ? 'Check code' : (set ? 'Save PIN and log in' : 'Log in'), onPressed: _submit),
          gap12,
          // a Wrap: "Send the code again" + "Use another account" don't fit one line on a 360 dp phone
          Wrap(alignment: WrapAlignment.spaceBetween, children: [
            if (_mode == 'enter') TextButton(onPressed: _sendCode, child: const Text('Forgot PIN?')),
            if (_mode == 'code') TextButton(onPressed: _sendCode, child: const Text('Send the code again')),
            TextButton(onPressed: () => widget.onBack(null), child: const Text('Use another account')),
          ]),
        ]),
      ),
    );
  }
}
