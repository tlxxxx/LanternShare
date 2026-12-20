import 'package:flutter_test/flutter_test.dart';
import 'package:lantern_share/engine.dart';

void main() {
  test('格式化标识和用量', () {
    expect(pretty('ABCDEFGH23456789'), 'ABCD EFGH 2345 6789');
    expect(bytes(1500000), '1.5 MB');
    expect(basename(r'C:\files\文件.txt'), '文件.txt');
  });
}
