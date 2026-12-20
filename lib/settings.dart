part of 'main.dart';

String folderLabel(String path) {
  if (path == 'downloads') return '下载 / 灯传';
  if (path.startsWith('content:')) return basename(path);
  return path;
}

String mobileName(String key) =>
    const {'allow': '始终允许', 'deny': '禁止使用', 'ask': '每次询问'}[key] ?? '未知';

extension _PreferencePages on _HomeState {
  Future<void> chooseReceive() async {
    final dirs = await pick('folder', 'receive');
    if (dirs.isNotEmpty) {
      await e.save({'Folder': dirs.first});
    }
  }

  Future<void> services() async {
    String url = e.config['URL'],
        key = e.config['Key'],
        mode = e.config['Service'],
        error = '';
    bool auto = e.config['Auto'];
    bool show = url.isNotEmpty || mode == 'hosted';
    await panel(
      '互联网辅助服务',
      (ctx, refresh) => Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const Text('服务只交换配对和连接信息。文件名、目录和文件内容通过加密直连传输。', style: small),
          gap,
          const Text('手动选择 / 首选渠道', style: bold),
          gap,
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              ChoiceChip(
                selected: mode == 'public',
                label: const Text('免费公共服务'),
                onSelected: (_) => refresh(() => mode = 'public'),
              ),
              ChoiceChip(
                selected: mode == 'hosted',
                label: const Text('第三方托管'),
                onSelected: (_) => refresh(() {
                  mode = 'hosted';
                  show = true;
                }),
              ),
            ],
          ),
          gap,
          Text(
            mode == 'public'
                ? '使用 PeerServer Cloud，免开通云项目。公共编号可能冲突。'
                : '使用 Supabase，需先按说明初始化项目。优先使用免费额度。',
            style: small,
          ),
          toggle(
            '允许自动切换',
            '可同时联系两项服务。两家服务都可能看到来源 IP 与连接时间。',
            auto,
            (v) => refresh(() => auto = v),
          ),
          const Divider(),
          TextButton.icon(
            onPressed: () => refresh(() => show = !show),
            icon: Icon(show ? Icons.expand_less : Icons.expand_more),
            label: const Text('托管项目配置'),
          ),
          if (show) ...[
            TextFormField(
              initialValue: url,
              onChanged: (v) => url = v,
              decoration: const InputDecoration(
                labelText: 'Supabase 项目地址',
                hintText: 'https://项目编号.supabase.co',
              ),
            ),
            gap,
            TextFormField(
              initialValue: key,
              onChanged: (v) => key = v,
              autocorrect: false,
              obscureText: true,
              decoration: const InputDecoration(
                labelText: 'Publishable 或 anon 公开密钥',
              ),
            ),
            gap,
            const Text(
              '只填写可公开的客户端密钥。请勿输入 service_role 或 secret 密钥。',
              style: small,
            ),
          ],
          if (error.isNotEmpty)
            Text(error, style: const TextStyle(color: warn)),
          gap,
          FilledButton(
            onPressed: () async {
              if (mode == 'hosted' && url.trim().isEmpty) {
                refresh(() => error = '请先填写托管项目地址，或选择公共服务。');
                return;
              }
              if (await e.save({
                'URL': url,
                'Key': key,
                'Service': mode,
                'Auto': auto,
              })) {
                if (ctx.mounted) Navigator.pop(ctx);
              } else if (ctx.mounted) {
                refresh(() => error = '请检查项目地址与公开密钥。');
              }
            },
            child: const Text('保存连接设置'),
          ),
        ],
      ),
    );
  }

  Widget setting(IconData icon, String name, String value, VoidCallback tap) =>
      ListTile(
        contentPadding: EdgeInsets.zero,
        leading: Icon(icon, color: brand),
        title: Text(name, style: bold.copyWith(fontSize: 14)),
        subtitle: Text(
          value,
          style: small,
          maxLines: 3,
          overflow: TextOverflow.ellipsis,
        ),
        onTap: tap,
        trailing: const Icon(Icons.chevron_right_rounded, color: muted),
      );
  Future<void> sizeSetting(String field, String title) async {
    final n = await edit(
      '$title（MB）',
      e.config[field].toString(),
      number: true,
      hint: '0 表示关闭',
    );
    if (n == null) return;
    final count = int.tryParse(n);
    if (count == null) {
      say('请输入非负整数');
      return;
    }
    await e.save({field: count});
  }

  Widget settings() {
    final c = e.config;
    final usage = c['Up'] + c['Down'];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        box(
          Column(
            children: [
              setting(Icons.edit_outlined, '本机名称', c['Name'], rename),
              setting(
                Icons.folder_outlined,
                '默认接收位置',
                folderLabel(c['Folder']),
                chooseReceive,
              ),
              setting(
                Icons.hub_outlined,
                '互联网辅助服务',
                '${c['Service'] == 'public' ? '免费公共服务' : '第三方托管'} · ${c['Auto'] ? '自动切换' : '手动切换'}',
                services,
              ),
              if (Platform.isWindows)
                toggle(
                  '关闭窗口时最小化到托盘',
                  '可从系统托盘菜单完全退出并停止共享。',
                  c['Tray'],
                  (v) => e.save({'Tray': v}),
                ),
            ],
          ),
        ),
        if (Platform.isAndroid) ...[
          section('后台运行'),
          box(
            Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                for (final opt in [
                  ('front', '仅前台运行', '切到后台后停止连接。'),
                  ('transfer', '传输时后台运行', '仅在已有任务期间保持后台运行。'),
                  ('standby', '待机共享', '允许新请求，耗电较多。系统省电时可能离线。'),
                ])
                  ListTile(
                    contentPadding: EdgeInsets.zero,
                    onTap: () async {
                      if (opt.$1 != 'front') {
                        await native.invokeMethod('notifications');
                      }
                      await e.save({'Background': opt.$1});
                    },
                    leading: Icon(
                      c['Background'] == opt.$1
                          ? Icons.radio_button_checked
                          : Icons.radio_button_off,
                      color: brand,
                    ),
                    title: Text(opt.$2),
                    subtitle: Text(opt.$3, style: small),
                  ),
              ],
            ),
          ),
          section('手机流量', help: '仅影响互联网模式，收发文件和无人值守均适用。'),
          box(
            Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Wrap(
                  spacing: 7,
                  runSpacing: 5,
                  children: [
                    for (final val in ['allow', 'ask', 'deny'])
                      ChoiceChip(
                        selected: c['Mobile'] == val,
                        label: Text(mobileName(val)),
                        onSelected: (_) => e.save({'Mobile': val}),
                      ),
                  ],
                ),
                gap,
                setting(
                  Icons.notifications_none_rounded,
                  '大文件提醒',
                  c['AlertMB'] == 0 ? '关闭' : '${c['AlertMB']} MB',
                  () => sizeSetting('AlertMB', '大文件提醒'),
                ),
                setting(
                  Icons.data_usage_rounded,
                  '流量上限',
                  c['LimitMB'] == 0 ? '不限制' : '${c['LimitMB']} MB，达到后暂停',
                  () => sizeSetting('LimitMB', '流量上限'),
                ),
                const Divider(),
                gap,
                Text('已用 ${bytes(usage)}', style: bold.copyWith(fontSize: 20)),
                gap,
                if (c['LimitMB'] > 0)
                  LinearProgressIndicator(
                    value: (usage / (c['LimitMB'] * 1000000))
                        .clamp(0.0, 1.0)
                        .toDouble(),
                    minHeight: 6,
                  ),
                gap,
                Text('↑ 上传 ${bytes(c['Up'])}      ↓ 下载 ${bytes(c['Down'])}'),
                gap,
                const Text(
                  '自上次清零起累计。统计文件传输量，网络开销及运营商计费可能有差异。阈值输入 0 可关闭。',
                  style: small,
                ),
                TextButton(
                  onPressed: () async {
                    if (await confirm(
                      '清零用量？',
                      '同时重置上限计数，暂停的任务可手动继续。',
                      yes: '清零',
                    )) {
                      await e.act('clearMeter');
                    }
                  },
                  child: const Text('清零统计'),
                ),
              ],
            ),
          ),
        ],
        section('关于灯传'),
        box(
          Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(children: [logo(), const Spacer(), tag('0.1.1 · 测试版')]),
              gap,
              const Text(
                '局域网模式无需互联网。跨网模式需要双方在线，网络条件不允许直连时不会中继或上传文件。设备名称和备注不能替代身份验证。',
                style: small,
              ),
              TextButton(
                onPressed: () => showLicensePage(
                  context: context,
                  applicationName: '灯传',
                  applicationVersion: '0.1.1',
                ),
                child: const Text('开源许可'),
              ),
            ],
          ),
        ),
      ],
    );
  }
}
