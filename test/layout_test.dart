import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:lantern_share/main.dart';
import 'package:lantern_share/engine.dart';

class DemoEngine extends Engine {
  DemoEngine({bool connected = true}) {
    const peer = 'ABCDEFGHIJKLMN23';
    data = {
      'ID': 'YXWVUTSRQPONMLKJ',
      'Address': '192.168.10.100:55494',
      'Config': <String, dynamic>{
        'Name': '灯传模拟设备，较长名称应当自然换行显示',
        'Folder': 'C:/Demo/Download',
        'Mode': 'lan',
        'Service': 'public',
        'URL': '',
        'Key': '',
        'Auto': false,
        'Tray': true,
        'Up': 10,
        'Down': 4096,
        'Mobile': 'allow',
        'AlertMB': 100,
        'LimitMB': 500,
        'Background': 'transfer',
      },
      'Online': {'lan': '正在发现设备'},
      'Nearby': [],
      'Cell': false,
      'Code': '',
      'Expires': 0,
      'Links': connected
          ? [
              <String, dynamic>{
                'ID': peer,
                'Name': '示例机',
                'Service': 'lan',
                'State': 'ready',
                'Temporary': false,
                'Request': false,
                'Path': 'host · host',
                'Check': '123456',
                'Local': true,
                'Remote': true,
              },
            ]
          : [],
      'Devices': [
        <String, dynamic>{
          'ID': peer,
          'Note': '工作电脑',
          'Name': '示例机',
          'Paired': true,
          'Read': false,
          'Auto': false,
          'Direct': false,
          'Hidden': false,
          'Last': 1710000000000,
        },
      ],
      'Tasks': connected
          ? [
              for (final stage in [
                'accept',
                'moving',
                'paused',
                'mobile',
                'done',
                'cancelled',
              ])
                <String, dynamic>{
                  'ID': 'task$stage',
                  'Peer': peer,
                  'State': stage,
                  'SavedName': stage == 'done' ? '保留的同名文件 (1).txt' : '',
                  'Name': '中文 空格长文件名称测试-1234567890.png',
                  'At': 1710000000000,
                  'Size': 5000000000,
                  'Done': 12000000,
                  'Speed': 2000000,
                  'Reason': '',
                  'Send': false,
                  'Saved': 'C:/Demo/Download/saved.png',
                },
            ]
          : [],
      'Shares': connected
          ? [
              <String, dynamic>{
                'ID': 'example-share',
                'Peer': peer,
                'Name': '只读资料',
                'Path': 'D:/共享/只读资料',
                'Session': '',
                'Until': 0,
              },
            ]
          : [],
    };
  }
  final calls = <String>[];
  J lastArgs = {};
  @override
  Future<void> start() async {}
  @override
  Future<bool> act(String op, [J args = const {}]) async {
    calls.add(op);
    lastArgs = args;
    if (op == 'config') {
      data['Config'] = args['Config'];
    }
    if (op == 'code') {
      data['Code'] = '12345678';
      data['Expires'] = DateTime.now().millisecondsSinceEpoch + 300000;
    }
    notifyListeners();
    return true;
  }
}

void main() {
  for (final size in [
    const Size(320, 640),
    const Size(360, 780),
    const Size(855, 600),
    const Size(1120, 755),
  ]) {
    testWidgets('导航与授权布局 ${size.width}', (tester) async {
      tester.view.physicalSize = size;
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.resetPhysicalSize);
      addTearDown(tester.view.resetDevicePixelRatio);
      final e = DemoEngine();
      await tester.pumpWidget(LanternApp(engine: e));
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
      expect(find.text('工作电脑'), findsOneWidget);
      for (final page in ['传输', '共享', '设置', '设备']) {
        await tester.tap(find.text(page).first);
        await tester.pumpAndSettle();
        expect(tester.takeException(), isNull, reason: page);
        if (page == '共享') {
          expect(find.text('撤销授权'), findsOneWidget);
        }
        if (page == '设置') {
          expect(find.text('互联网辅助服务'), findsOneWidget);
        }
      }
      expect(e.calls, isEmpty);
    });
  }
  testWidgets('切换模式与连接不创建文件授权', (tester) async {
    final e = DemoEngine(connected: false);
    await tester.pumpWidget(LanternApp(engine: e));
    await tester.pumpAndSettle();
    await tester.tap(find.text('互联网'));
    await tester.pumpAndSettle();
    expect(e.config['Mode'], 'wan');
    await tester.tap(find.text('连接设备'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextFormField).first, '12345678');
    await tester.tap(find.text('发起连接'));
    await tester.pumpAndSettle();
    expect(e.calls, ['config', 'connect']);
    expect(e.rows('Shares'), isEmpty);
  });
  testWidgets('安全码确认前没有发文件入口', (tester) async {
    final e = DemoEngine();
    e.rows('Links').first.addAll({'State': 'check', 'Local': false});
    await tester.pumpWidget(LanternApp(engine: e));
    await tester.pumpAndSettle();
    expect(find.text('发文件'), findsNothing);
    expect(find.text('确认一致'), findsOneWidget);
    expect(find.text('拒绝'), findsOneWidget);
    expect(e.calls, isEmpty);
  });
  testWidgets('未发现的配对设备可补本地地址，不必重新输入编号', (tester) async {
    final e = DemoEngine(connected: false);
    await tester.pumpWidget(LanternApp(engine: e));
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.text('连接'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('连接'));
    await tester.pumpAndSettle();
    final input = tester.widget<TextField>(find.byType(TextField).first);
    expect(input.readOnly, isTrue);
    expect(input.controller!.text, 'ABCDEFGHIJKLMN23');
    await tester.enterText(
      find.byType(TextFormField).last,
      '192.168.1.56:23045',
    );
    await tester.tap(find.text('发起连接'));
    await tester.pumpAndSettle();
    expect(e.calls, ['connect']);
    expect(e.lastArgs, {
      'ID': 'ABCDEFGHIJKLMN23',
      'Address': '192.168.1.56:23045',
    });
  });
}
