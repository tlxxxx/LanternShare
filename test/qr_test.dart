import 'dart:io';
import 'package:flutter_test/flutter_test.dart';
import 'package:lantern_share/engine.dart';

void main() {
  test('通过桌面应用显示的二维码图片恢复地址、模式和设备 ID', () {
    final qr = Platform.environment['LANTERN_QR_TEST'];
    if (qr == null) {
      markTestSkipped('未指定本地桌面测试图');
      return;
    }
    final payload = Uri.parse(decodePairingImage(File(qr).readAsBytesSync()));
    expect(payload.scheme, 'lantern');
    expect(payload.host, 'pair');
    expect(payload.pathSegments.single.length, 16);
    expect(payload.queryParameters['mode'], 'lan');
    expect(payload.queryParameters['addr'], contains(':'));
  });
}
