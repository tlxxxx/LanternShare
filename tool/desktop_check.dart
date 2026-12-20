// Local desktop smoke test, built in place of lib/main.dart for QA only.
import 'dart:async';
import 'dart:io';
import 'dart:ui' as ui;
import 'package:flutter/gestures.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter/widgets.dart';
import 'package:lantern_share/main.dart' show LanternApp;
import 'package:lantern_share/engine.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  final destination = Platform.environment['LANTERN_UI_REPORT'];
  if (destination == null ||
      !Platform.isWindows ||
      Platform.environment['LANTERN_PROFILE'] == null) {
    exit(2);
  }
  final folder = Directory(destination)..createSync(recursive: true);
  final log = File('${folder.path}/ui.log');
  log.writeAsStringSync('start\n');
  var errors = 0;
  void record(Object error, StackTrace? stack) {
    errors++;
    log.writeAsStringSync('$error\n$stack\n', mode: FileMode.append);
  }

  FlutterError.onError = (details) => record(details.exception, details.stack);
  ui.PlatformDispatcher.instance.onError = (exception, stack) {
    record(exception, stack);
    return true;
  };
  final root = GlobalKey();
  final e = Engine();
  runApp(
    RepaintBoundary(
      key: root,
      child: LanternApp(engine: e),
    ),
  );
  Future<void> snap(String screen) async {
    await Future<void>.delayed(const Duration(milliseconds: 670));
    await WidgetsBinding.instance.endOfFrame;
    final render =
        root.currentContext!.findRenderObject() as RenderRepaintBoundary;
    final image = await render.toImage(pixelRatio: 1);
    final data = await image.toByteData(format: ui.ImageByteFormat.png);
    await File(
      '${folder.path}/$screen.png',
    ).writeAsBytes(data!.buffer.asUint8List());
    image.dispose();
    log.writeAsStringSync('rendered $screen\n', mode: FileMode.append);
  }

  var pointer = 12;
  Future<void> tap(String label) async {
    Offset? at;
    void search(Element element) {
      final w = element.widget;
      if (w is Text && w.data == label) {
        final b = element.findRenderObject();
        if (b is RenderBox && b.attached && b.hasSize) {
          at = b.localToGlobal(b.size.center(Offset.zero));
        }
      }
      element.visitChildren(search);
    }

    search(root.currentContext! as Element);
    if (at == null) {
      throw StateError('missing control: $label');
    }
    final g = GestureBinding.instance;
    pointer++;
    g.handlePointerEvent(PointerDownEvent(position: at!, pointer: pointer));
    await Future<void>.delayed(const Duration(milliseconds: 85));
    g.handlePointerEvent(PointerUpEvent(position: at!, pointer: pointer));
  }

  try {
    for (var i = 0; i < 60 && e.id.isEmpty; i++) {
      await Future<void>.delayed(const Duration(milliseconds: 200));
    }
    if (e.id.isEmpty) {
      throw StateError(e.error);
    }
    if (!await e.save({'Name': '书房电脑', 'Tray': false})) {
      throw StateError('Cannot update config');
    }
    await snap('devices');
    for (final pair in [
      ('传输', 'tasks'),
      ('共享', 'shares'),
      ('设置', 'settings'),
    ]) {
      await tap(pair.$1);
      await snap(pair.$2);
    }
    await tap('设备');
    await Future<void>.delayed(const Duration(milliseconds: 460));
    await tap('我的二维码');
    await snap('qr');
  } catch (ex, st) {
    record(ex, st);
  }
  e.timer?.cancel();
  await e.process?.stdin.close();
  await e.process?.exitCode.timeout(
    const Duration(seconds: 6),
    onTimeout: () => -1,
  );
  log.writeAsStringSync('errors=$errors\n', mode: FileMode.append);
  exit(errors == 0 ? 0 : 1);
}
