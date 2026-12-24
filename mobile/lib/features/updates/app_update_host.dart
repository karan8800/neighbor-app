import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';

import '../../core/config.dart';
import 'app_update_controller.dart';
import 'app_update_io.dart';
import 'app_update_model.dart';

/// Sits above the Navigator so login, onboarding, and pushed pages share one updater.
class AppUpdateHost extends StatefulWidget {
  const AppUpdateHost({
    required this.child,
    this.controller,
    this.metadataPath = '/v1/app-update',
    this.packageName = updatePackageName,
    super.key,
  });
  final Widget child;
  final AppUpdateController? controller;
  final String metadataPath;
  final String packageName;

  static bool isAvailable(BuildContext context) =>
      context.getInheritedWidgetOfExactType<_UpdateScope>() != null;

  static Future<void> checkNow(BuildContext context) async {
    final controller = context
        .getInheritedWidgetOfExactType<_UpdateScope>()
        ?.controller;
    if (controller == null) return;
    await controller.start();
    await controller.check(force: true, manual: true);
  }

  @override
  State<AppUpdateHost> createState() => _AppUpdateHostState();
}

class _AppUpdateHostState extends State<AppUpdateHost>
    with WidgetsBindingObserver {
  AppUpdateController? _controller;
  bool _ownsController = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _controller = widget.controller;
    if (_controller == null && !kIsWeb && Platform.isAndroid) {
      _ownsController = true;
      _controller = AppUpdateController(
        transport: HttpAppUpdateTransport(
          base: Uri.tryParse(AppConfig.apiBase) ?? Uri(),
          metadataPath: widget.metadataPath,
          packageName: widget.packageName,
        ),
        installer: AndroidAppUpdateInstaller(),
        preferences: FileAppUpdatePreferences(),
      );
    }
    _controller?.addListener(_changed);
    final controller = _controller;
    if (controller != null) unawaited(controller.start());
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    final controller = _controller;
    if (state == AppLifecycleState.resumed && controller != null) {
      unawaited(controller.onResume());
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _controller?.removeListener(_changed);
    if (_ownsController) _controller?.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final controller = _controller;
    if (controller == null) return widget.child;
    final keyboardOpen = MediaQuery.viewInsetsOf(context).bottom > 0;
    return _UpdateScope(
      controller: controller,
      child: Column(
        children: [
          Expanded(child: widget.child),
          if (controller.visible && !keyboardOpen)
            Flexible(
              flex: 0,
              child: ConstrainedBox(
                constraints: BoxConstraints(
                  maxHeight: MediaQuery.sizeOf(context).height * .45,
                ),
                child: AppUpdateBanner(controller: controller),
              ),
            ),
        ],
      ),
    );
  }
}

class _UpdateScope extends InheritedWidget {
  const _UpdateScope({required this.controller, required super.child});
  final AppUpdateController controller;
  @override
  bool updateShouldNotify(_UpdateScope oldWidget) =>
      controller != oldWidget.controller;
}

class AppUpdateBanner extends StatelessWidget {
  const AppUpdateBanner({required this.controller, super.key});
  final AppUpdateController controller;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final release = controller.release;
    final phase = controller.phase;
    final downloading = phase == AppUpdatePhase.downloading;
    final verifying = phase == AppUpdatePhase.verifying;
    final information = phase == AppUpdatePhase.information;
    final title = information
        ? 'App updates'
        : 'NeighborDoor ${release?.versionName ?? ''} is available';
    return Material(
      color: theme.colorScheme.surfaceContainerHigh,
      elevation: 8,
      child: SafeArea(
        top: false,
        child: SingleChildScrollView(
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              Semantics(
                header: true,
                child: Text(title, style: theme.textTheme.titleSmall),
              ),
              const SizedBox(height: 4),
              Text(
                controller.message ??
                    'Download the latest improvements. Android will ask you to confirm installation.',
                style: theme.textTheme.bodySmall,
              ),
              if (downloading || verifying) ...[
                const SizedBox(height: 10),
                LinearProgressIndicator(
                  value: verifying || controller.downloadedBytes == 0
                      ? null
                      : controller.progress,
                ),
                if (downloading && controller.downloadedBytes > 0)
                  Text(
                    '${(controller.progress * 100).floor()}% downloaded',
                    style: theme.textTheme.bodySmall,
                  ),
              ],
              const SizedBox(height: 4),
              Wrap(
                alignment: WrapAlignment.end,
                spacing: 8,
                runSpacing: 4,
                children: [
                  if (downloading)
                    TextButton(
                      onPressed: controller.cancelDownload,
                      child: const Text('Cancel'),
                    )
                  else if (!verifying) ...[
                    TextButton(
                      onPressed: controller.busy ? null : controller.later,
                      child: Text(information ? 'Dismiss' : 'Later'),
                    ),
                    if (!information)
                      FilledButton(
                        onPressed: controller.busy || controller.checking
                            ? null
                            : () => unawaited(
                                phase == AppUpdatePhase.permission
                                    ? controller.enableInstalls()
                                    : controller.updateNow(),
                              ),
                        child: Text(switch (phase) {
                          AppUpdatePhase.permission => 'Enable installs',
                          AppUpdatePhase.ready ||
                          AppUpdatePhase.installerOpened => 'Install update',
                          AppUpdatePhase.error => 'Retry',
                          _ => 'Update Now',
                        }),
                      ),
                  ],
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }
}
