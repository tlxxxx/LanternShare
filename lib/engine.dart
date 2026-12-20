import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:image/image.dart' as img;
import 'package:zxing2/qrcode.dart';

typedef J = Map<String, dynamic>;
const native = MethodChannel('lantern/native');
String decodePairingImage(Uint8List data) {
  final photo = img.decodeImage(data);
  if (photo == null || photo.width * photo.height > 32000000) {
    throw const FormatException('请使用清晰的二维码图片');
  }
  final grey = RGBLuminanceSource(
    photo.width,
    photo.height,
    photo
        .convert(numChannels: 4)
        .getBytes(order: img.ChannelOrder.rgba)
        .buffer
        .asInt32List(),
  );
  return QRCodeReader().decode(BinaryBitmap(HybridBinarizer(grey))).text;
}

Future<String?> scanQr() async {
  if (Platform.isAndroid) return native.invokeMethod<String>('scan');
  final file = await native.invokeListMethod<String>('scan');
  if (file == null || file.isEmpty) return null;
  final f = File(file.first);
  if (await f.length() > 16000000) throw const FormatException('图片过大');
  return compute(decodePairingImage, await f.readAsBytes());
}

String bytes(num size) {
  final units = ['B', 'KB', 'MB', 'GB', 'TB'];
  double n = size.toDouble();
  int unit = 0;
  while (n >= 1000 && unit < units.length - 1) {
    n /= 1000;
    unit++;
  }
  return '${n.toStringAsFixed(unit == 0 || n >= 100 ? 0 : 1)} ${units[unit]}';
}

String pretty(String id) => id.length == 16
    ? RegExp('.{4}').allMatches(id).map((m) => m[0]).join(' ')
    : id;
String basename(String path) {
  final last = path.split(RegExp(r'[/\\]')).last;
  try {
    return Uri.decodeComponent(last).split('/').last;
  } catch (_) {
    return last;
  }
}

String timeLabel(int ms) {
  final d = DateTime.fromMillisecondsSinceEpoch(ms);
  String pad(int n) => n.toString().padLeft(2, '0');
  return '${d.month}月${d.day}日 ${pad(d.hour)}:${pad(d.minute)}';
}

class Engine extends ChangeNotifier {
  Process? process;
  StreamIterator<String>? input;
  J data = {};
  String error = '';
  String lastActionError = '';
  String? _lastSnapshot;
  Future<void> _tail = Future.value();
  Timer? timer;
  int seq = 0, lastWaiting = 0;
  bool polling = false, closed = false;
  void Function(String)? message;
  void Function(List<String>)? filesDropped;
  J get config => (data['Config'] ?? <String, dynamic>{}) as J;
  String get id => data['ID'] ?? '';
  bool get lan => config['Mode'] == 'lan';
  List<J> rows(String key) => ((data[key] as List?) ?? []).cast<J>();
  J? find(String key, String id) =>
      rows(key).where((d) => d['ID'] == id).firstOrNull;
  J? link(String id) => find('Links', id);
  J? device(String id) => find('Devices', id);
  String name(String id) {
    final d = device(id);
    if ((d?['Note'] ?? '').toString().isNotEmpty) return d!['Note'];
    return d?['Name'] ?? link(id)?['Name'] ?? find('Nearby', id)?['Name'] ?? id;
  }

  Future<void> start() async {
    try {
      native.setMethodCallHandler((call) async {
        if (call.method == 'drop') {
          filesDropped?.call(List<String>.from(call.arguments as List));
        }
      });
      if (Platform.isWindows) {
        process = await Process.start(
          '${File(Platform.resolvedExecutable).parent.path}\\lantern-core.exe',
          [],
          runInShell: false,
        );
        input = StreamIterator(
          process!.stdout
              .transform(utf8.decoder)
              .transform(const LineSplitter()),
        );
        process!.stderr.listen((_) {});
      }
      await refresh();
      if (id.isNotEmpty) {
        await native.invokeMethod('tray', config['Tray']);
      }
      timer = Timer.periodic(const Duration(milliseconds: 520), (_) {
        refresh();
      });
    } catch (ex) {
      error = '引擎启动失败，请检查文件是否齐全。$ex';
      notifyListeners();
    }
  }

  Future<J> _call(J body) {
    final c = Completer<J>();
    _tail = _tail.then((_) async {
      try {
        final raw = jsonEncode(body);
        String value;
        if (Platform.isWindows) {
          process!.stdin.add(utf8.encode('$raw\n'));
          await process!.stdin.flush();
          if (!await input!.moveNext()) {
            throw const FormatException('传输核心已退出，请重启灯传');
          }
          value = input!.current;
        } else {
          value = await native.invokeMethod<String>('call', raw) ?? '{}';
        }
        if (body['Op'] == 'state' &&
            value == _lastSnapshot &&
            data.isNotEmpty) {
          c.complete({'data': data, 'unchanged': true});
          return;
        }
        final result = jsonDecode(value) as J;
        if (result.containsKey('error')) throw FormatException(result['error']);
        if (body['Op'] == 'state') _lastSnapshot = value;
        c.complete(result);
      } catch (ex) {
        c.completeError(ex);
      }
    });
    return c.future;
  }

  Future<void> refresh() async {
    if (closed || polling) return;
    polling = true;
    var changed = true;
    try {
      final reply = await _call({'Op': 'state'});
      if (closed) return;
      changed =
          reply['unchanged'] != true || error.isNotEmpty || data['Code'] != '';
      data = reply['data'];
      error = '';
      if (data['Seq'] != seq) {
        seq = data['Seq'];
        if (seq > 0) message?.call(data['Notice']);
      }
      final waiting = data['Waiting'] as int;
      if (waiting > lastWaiting && Platform.isWindows) {
        unawaited(native.invokeMethod('alert'));
      }
      lastWaiting = waiting;
    } catch (ex) {
      if (error.isEmpty) {
        error = ex is FormatException ? ex.message : ex.toString();
      }
    } finally {
      polling = false;
      if (!closed && changed) notifyListeners();
    }
  }

  Future<List<J>> inspect(List<String> paths) async {
    try {
      final reply = await _call({'Op': 'inspect', 'Paths': paths});
      return (reply['data'] as List).cast<J>();
    } catch (ex) {
      message?.call(ex is FormatException ? ex.message : '无法读取所选文件，请重新选择。');
      return [];
    }
  }

  Future<bool> act(String op, [J args = const {}]) async {
    try {
      lastActionError = '';
      await _call({'Op': op, ...args});
      if (polling) await _tail;
      await refresh();
      return true;
    } catch (ex) {
      lastActionError = ex is FormatException ? ex.message : ex.toString();
      message?.call(lastActionError);
      return false;
    }
  }

  Future<bool> save(J updates) async {
    final ok = await act('config', {
      'Config': {...config, ...updates},
    });
    if (ok && updates.containsKey('Tray')) {
      await native.invokeMethod('tray', updates['Tray']);
    }
    return ok;
  }

  @override
  void dispose() {
    closed = true;
    timer?.cancel();
    native.setMethodCallHandler(null);
    process?.stdin.close();
    super.dispose();
  }
}
