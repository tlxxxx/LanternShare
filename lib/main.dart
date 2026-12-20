import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'package:flutter/foundation.dart'
    show LicenseEntryWithLineBreaks, LicenseRegistry;
import 'package:flutter/services.dart';
import 'package:flutter_localizations/flutter_localizations.dart'
    show GlobalWidgetsLocalizations;
import 'package:cupertino_ui/cupertino_ui.dart'
    show GlobalCupertinoLocalizations;
import 'package:material_ui/material_ui.dart';
import 'package:qr_flutter/qr_flutter.dart';
import 'engine.dart';
part 'devices.dart';
part 'transfers.dart';
part 'settings.dart';

const ink = Color(0xff142a38),
    muted = Color(0xff556b77),
    brand = Color(0xff006e65),
    tint = Color(0xffdcf4ed),
    bg = Color(0xfff2f6f7),
    stroke = Color(0xffdae4e7),
    warn = Color(0xffa73e29);
const bold = TextStyle(fontWeight: FontWeight.w700, color: ink);
const small = TextStyle(fontSize: 13, color: muted, height: 1.5);
const gap = SizedBox(height: 12), space = SizedBox(width: 10);
const names = ['设备', '传输', '共享', '设置'];
const icons = [
  Icons.devices_rounded,
  Icons.swap_vert_rounded,
  Icons.folder_shared_outlined,
  Icons.settings_outlined,
];

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  LicenseRegistry.addLicense(() async* {
    final notices = await rootBundle.loadString('assets/native_licenses.json');
    for (final entry in jsonDecode(notices) as List) {
      yield LicenseEntryWithLineBreaks([
        entry['package'] as String,
      ], entry['text'] as String);
    }
  });
  runApp(const LanternApp());
}

class LanternApp extends StatelessWidget {
  const LanternApp({super.key, this.engine});
  final Engine? engine;
  @override
  Widget build(BuildContext context) {
    final base = ThemeData(
      colorScheme: ColorScheme.fromSeed(
        seedColor: brand,
        primary: brand,
        surface: Colors.white,
      ),
      scaffoldBackgroundColor: bg,
      useMaterial3: true,
      fontFamily: Platform.isWindows ? 'Microsoft YaHei UI' : null,
    );
    return MaterialApp(
      title: '灯传',
      debugShowCheckedModeBanner: false,
      locale: const Locale('zh', 'CN'),
      supportedLocales: const [Locale('zh', 'CN')],
      localizationsDelegates: const [
        GlobalWidgetsLocalizations.delegate,
        GlobalMaterialLocalizations.delegate,
        GlobalCupertinoLocalizations.delegate,
      ],
      theme: base.copyWith(
        textTheme: base.textTheme.apply(bodyColor: ink, displayColor: ink),
        inputDecorationTheme: InputDecorationTheme(
          filled: true,
          fillColor: bg,
          contentPadding: const EdgeInsets.symmetric(
            vertical: 15,
            horizontal: 15,
          ),
          border: OutlineInputBorder(
            borderRadius: BorderRadius.circular(12),
            borderSide: BorderSide.none,
          ),
        ),
        dividerColor: stroke,
        filledButtonTheme: FilledButtonThemeData(
          style: FilledButton.styleFrom(
            minimumSize: const Size(32, 44),
            padding: const EdgeInsets.symmetric(horizontal: 17),
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(12),
            ),
          ),
        ),
        outlinedButtonTheme: OutlinedButtonThemeData(
          style: OutlinedButton.styleFrom(
            minimumSize: const Size(32, 44),
            padding: const EdgeInsets.symmetric(horizontal: 14),
            side: const BorderSide(color: stroke),
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(12),
            ),
          ),
        ),
      ),
      home: Home(engine: engine),
    );
  }
}

class Home extends StatefulWidget {
  const Home({super.key, this.engine});
  final Engine? engine;
  @override
  State<Home> createState() => _HomeState();
}

class _HomeState extends State<Home> {
  late final Engine e;
  int page = 0;
  String? selected;
  bool serviceExpanded = false;
  bool get wide => MediaQuery.sizeOf(context).width >= 850;
  @override
  void initState() {
    super.initState();
    e = widget.engine ?? Engine();
    e.message = say;
    e.filesDropped = (files) {
      if (selected != null && e.link(selected!)?['State'] == 'ready') {
        sendFiles(selected!, files);
      } else {
        say('请先选中已连接的设备，再拖入文件');
      }
    };
    unawaited(e.start());
  }

  @override
  void dispose() {
    e.dispose();
    super.dispose();
  }

  void update(VoidCallback f) {
    if (mounted) setState(f);
  }

  void say(String s) {
    if (mounted && s.isNotEmpty) {
      final m = ScaffoldMessenger.of(context);
      m.clearSnackBars();
      m.showSnackBar(
        SnackBar(
          content: Text(s),
          behavior: SnackBarBehavior.floating,
          duration: const Duration(seconds: 3),
        ),
      );
    }
  }

  void go(int i) {
    update(() {
      page = i;
    });
  }

  Future<bool> confirm(
    String title,
    String description, {
    String yes = '确定',
    bool danger = false,
  }) async {
    return (await showDialog<bool>(
          context: context,
          builder: (ctx) => AlertDialog(
            title: Text(title),
            content: Text(description),
            scrollable: true,
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(ctx, false),
                child: const Text('取消'),
              ),
              FilledButton(
                style: danger
                    ? FilledButton.styleFrom(backgroundColor: warn)
                    : null,
                onPressed: () => Navigator.pop(ctx, true),
                child: Text(yes),
              ),
            ],
          ),
        )) ??
        false;
  }

  Future<void> panel(
    String title,
    Widget Function(BuildContext, StateSetter) content,
  ) async {
    await showDialog<void>(
      context: context,
      builder: (ctx) => Dialog(
        insetPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 24),
        backgroundColor: Colors.white,
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(22)),
        child: ConstrainedBox(
          constraints: BoxConstraints(
            maxWidth: 540,
            maxHeight: MediaQuery.sizeOf(ctx).height * .88,
          ),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(20, 12, 8, 8),
                child: Row(
                  children: [
                    Expanded(
                      child: Text(title, style: bold.copyWith(fontSize: 19)),
                    ),
                    IconButton(
                      tooltip: '关闭',
                      onPressed: () => Navigator.pop(ctx),
                      icon: const Icon(Icons.close_rounded),
                    ),
                  ],
                ),
              ),
              const Divider(height: 1, color: stroke),
              Flexible(
                child: SingleChildScrollView(
                  padding: const EdgeInsets.all(18),
                  child: StatefulBuilder(
                    builder: (context, refresh) => ListenableBuilder(
                      listenable: e,
                      builder: (context, _) => content(ctx, refresh),
                    ),
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Future<String?> edit(
    String title,
    String value, {
    String hint = '',
    bool number = false,
  }) async {
    String v = value;
    return showDialog<String>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text(title),
        content: SizedBox(
          width: 380,
          child: TextFormField(
            initialValue: value,
            autofocus: true,
            maxLength: number ? 9 : 40,
            onChanged: (s) => v = s,
            keyboardType: number ? TextInputType.number : TextInputType.text,
            inputFormatters: number
                ? [FilteringTextInputFormatter.digitsOnly]
                : null,
            decoration: InputDecoration(hintText: hint),
            onFieldSubmitted: (s) => Navigator.pop(ctx, s.trim()),
          ),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: const Text('取消'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, v.trim()),
            child: const Text('保存'),
          ),
        ],
      ),
    );
  }

  Widget box(Widget child, {double pad = 18, Color color = Colors.white}) =>
      Container(
        width: double.infinity,
        padding: EdgeInsets.all(pad),
        decoration: BoxDecoration(
          color: color,
          borderRadius: BorderRadius.circular(18),
          border: Border.all(color: stroke),
        ),
        child: Material(type: MaterialType.transparency, child: child),
      );
  Widget section(String title, {String? help, Widget? action}) => Padding(
    padding: const EdgeInsets.only(top: 18, bottom: 10),
    child: Row(
      children: [
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(title, style: bold.copyWith(fontSize: 16)),
              if (help != null) Text(help, style: small),
            ],
          ),
        ),
        ?action,
      ],
    ),
  );
  Widget tag(String label, {bool dark = false, bool alert = false}) =>
      Container(
        padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 4),
        decoration: BoxDecoration(
          color: dark
              ? Colors.white.withValues(alpha: .13)
              : alert
              ? const Color(0xffffeee5)
              : tint,
          borderRadius: BorderRadius.circular(8),
        ),
        child: Text(
          label,
          style: TextStyle(
            fontSize: 12,
            fontWeight: FontWeight.w600,
            color: dark
                ? Colors.white
                : alert
                ? warn
                : brand,
          ),
        ),
      );
  Widget badgeIcon(IconData icon, {bool active = false}) => Container(
    width: 44,
    height: 44,
    decoration: BoxDecoration(
      color: active ? tint : bg,
      borderRadius: BorderRadius.circular(14),
    ),
    alignment: Alignment.center,
    child: Icon(icon, color: active ? brand : muted, size: 23),
  );
  Widget empty(IconData icon, String title, String sub) => box(
    Column(
      children: [
        const SizedBox(height: 12),
        badgeIcon(icon, active: true),
        gap,
        Text(title, style: bold, textAlign: TextAlign.center),
        const SizedBox(height: 4),
        Text(sub, style: small, textAlign: TextAlign.center),
        gap,
      ],
    ),
  );
  Widget label(String title, String details) => Expanded(
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(title, style: bold, maxLines: 2, overflow: TextOverflow.ellipsis),
        if (details.isNotEmpty)
          Text(
            details,
            style: small,
            maxLines: 3,
            overflow: TextOverflow.ellipsis,
          ),
      ],
    ),
  );
  Widget toggle(String title, String sub, bool value, ValueChanged<bool>? fn) =>
      SwitchListTile(
        value: value,
        onChanged: fn,
        contentPadding: EdgeInsets.zero,
        title: Text(title, style: bold.copyWith(fontSize: 14)),
        subtitle: sub.isEmpty ? null : Text(sub, style: small),
        activeThumbColor: brand,
      );
  Widget logo() => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      Image.asset(
        'assets/mark.png',
        width: 38,
        height: 38,
        filterQuality: FilterQuality.medium,
      ),
      space,
      Text('灯传', style: bold.copyWith(fontSize: 21, letterSpacing: 1)),
    ],
  );
  Widget navIcon(int i) {
    final count = i == 0
        ? e
              .rows('Links')
              .where(
                (l) =>
                    l['Request'] == true ||
                    l['State'] == 'check' && !l['Local'],
              )
              .length
        : i == 1
        ? e
              .rows('Tasks')
              .where((t) => ['accept', 'mobile', 'moving'].contains(t['State']))
              .length
        : 0;
    return Badge.count(
      count: count,
      isLabelVisible: count > 0,
      child: Icon(icons[i]),
    );
  }

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: e,
    builder: (context, _) {
      if (e.id.isEmpty) {
        return Scaffold(
          body: Center(
            child: Padding(
              padding: const EdgeInsets.all(24),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  logo(),
                  gap,
                  if (e.error.isEmpty)
                    const CircularProgressIndicator()
                  else
                    Text(e.error),
                ],
              ),
            ),
          ),
        );
      }
      final navigation = wide
          ? Container(
              width: 188,
              color: Colors.white,
              padding: const EdgeInsets.fromLTRB(14, 28, 14, 24),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Padding(
                    padding: const EdgeInsets.only(left: 10),
                    child: logo(),
                  ),
                  const SizedBox(height: 36),
                  Expanded(
                    child: ListView(
                      padding: EdgeInsets.zero,
                      children: [
                        for (int i = 0; i < 4; i++)
                          Padding(
                            padding: const EdgeInsets.only(bottom: 6),
                            child: Material(
                              color: i == page ? tint : Colors.white,
                              borderRadius: BorderRadius.circular(13),
                              clipBehavior: Clip.antiAlias,
                              child: ListTile(
                                onTap: () => go(i),
                                selectedTileColor: tint,
                                selectedColor: brand,
                                shape: RoundedRectangleBorder(
                                  borderRadius: BorderRadius.circular(13),
                                ),
                                selected: i == page,
                                leading: navIcon(i),
                                title: Text(
                                  names[i],
                                  style: TextStyle(
                                    fontWeight: i == page
                                        ? FontWeight.w700
                                        : FontWeight.w500,
                                  ),
                                ),
                              ),
                            ),
                          ),
                      ],
                    ),
                  ),
                  const Padding(
                    padding: EdgeInsets.all(10),
                    child: Row(
                      children: [
                        Icon(
                          Icons.lock_outline_rounded,
                          color: brand,
                          size: 17,
                        ),
                        SizedBox(width: 6),
                        Text('文件加密直传', style: small),
                      ],
                    ),
                  ),
                ],
              ),
            )
          : null;
      return Scaffold(
        bottomNavigationBar: wide
            ? null
            : NavigationBar(
                height: 68,
                selectedIndex: page,
                onDestinationSelected: go,
                indicatorColor: tint,
                backgroundColor: Colors.white,
                destinations: [
                  for (int i = 0; i < 4; i++)
                    NavigationDestination(icon: navIcon(i), label: names[i]),
                ],
              ),
        body: SafeArea(
          child: Row(
            children: [
              ?navigation,
              Expanded(
                child: Align(
                  alignment: Alignment.topCenter,
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(maxWidth: 1180),
                    child: ListView(
                      key: PageStorageKey('page$page'),
                      padding: EdgeInsets.fromLTRB(
                        wide ? 30 : 16,
                        wide ? 26 : 16,
                        wide ? 30 : 16,
                        28,
                      ),
                      children: [
                        Row(
                          children: [
                            if (!wide && page == 0)
                              logo()
                            else
                              Text(
                                names[page],
                                style: bold.copyWith(fontSize: 25),
                              ),
                            const Spacer(),
                            if (page == 0)
                              FilledButton.icon(
                                onPressed: connectDialog,
                                icon: const Icon(Icons.add_rounded, size: 21),
                                label: const Text('连接设备'),
                              )
                            else
                              tag(
                                e.lan
                                    ? '局域网'
                                    : e.data['Cell'] == true
                                    ? '互联网 · 流量'
                                    : '互联网',
                              ),
                          ],
                        ),
                        gap,
                        if (e.error.isNotEmpty)
                          Text(e.error, style: const TextStyle(color: warn)),
                        if (page != 0 &&
                            e
                                .rows('Links')
                                .any(
                                  (l) =>
                                      l['Request'] == true ||
                                      l['State'] == 'check' && !l['Local'],
                                ))
                          TextButton(
                            onPressed: () => go(0),
                            child: const Text('有新的连接或读取请求，点此处理'),
                          ),
                        if (page == 0)
                          devices()
                        else if (page == 1)
                          transfers()
                        else if (page == 2)
                          shares()
                        else
                          settings(),
                      ],
                    ),
                  ),
                ),
              ),
            ],
          ),
        ),
      );
    },
  );
}
