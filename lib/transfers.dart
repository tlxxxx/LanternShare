part of 'main.dart';

extension _TransferPages on _HomeState {
  Future<List<String>> pick(String method, [String? reason]) async {
    try {
      return await native.invokeListMethod<String>(method, reason) ?? [];
    } catch (ex) {
      say('无法打开系统选择器，请检查权限。');
      return [];
    }
  }

  Future<void> sendFiles(String id, [List<String>? dropped]) async {
    final files = dropped ?? await pick('files');
    if (files.isEmpty || !mounted) return;
    final details = await e.inspect(files);
    if (!mounted || details.isEmpty) return;
    final total = details.fold<int>(0, (n, f) => n + (f['Size'] as int));
    if (e.link(id)?['State'] != 'ready') {
      say('设备已断开，请重新连接。');
      return;
    }
    final destination = e.name(id);
    final paths = details.take(6).map((f) => f['Name']).join('\n');
    final network = e.lan
        ? '局域网'
        : e.data['Cell'] == true
        ? '互联网 · 使用手机流量'
        : '互联网 · 加密直连';
    final description =
        '接收设备　$destination\n$network\n\n$paths${files.length > 6 ? '\n…' : ''}\n\n共 ${files.length} 个文件 · ${bytes(total)}';
    if (await confirm('确认发送文件？', description, yes: '发送')) {
      if (await e.act('push', {'ID': id, 'Paths': files})) {
        go(1);
      }
    }
  }

  Future<void> browse(String id) async {
    if (!await e.act('browse', {'ID': id})) return;
    await panel('${e.name(id)} 的共享', (ctx, refresh) {
      final l = e.link(id);
      if (l == null || l['State'] != 'ready') {
        return const Text('设备已断开，请重新连接。');
      }
      final list = (l['List'] as List?) ?? [];
      final nav = (l['Nav'] as List?) ?? [];
      return Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              if (nav.isNotEmpty)
                IconButton(
                  tooltip: '上一级',
                  onPressed: () => e.act('browse', {
                    'ID': id,
                    'Action': 'back',
                    'Entry': nav.length <= 1 ? '' : nav[nav.length - 2]['ID'],
                  }),
                  icon: const Icon(Icons.arrow_back_rounded),
                ),
              label(nav.isNotEmpty ? nav.last['Name'] : '可访问的文件夹', '仅浏览和下载'),
              IconButton(
                tooltip: '刷新根目录',
                onPressed: () => e.act('browse', {'ID': id}),
                icon: const Icon(Icons.refresh_rounded),
              ),
            ],
          ),
          gap,
          if (l['Loading'] == true)
            const LinearProgressIndicator()
          else if (list.isEmpty)
            empty(
              Icons.folder_off_outlined,
              l['Reason'] == '' ? '没有可见内容' : l['Reason'],
              '只有对方授权的文件夹会显示在这里。',
            ),
          for (final f in list)
            ListTile(
              contentPadding: EdgeInsets.zero,
              leading: badgeIcon(
                f['Dir']
                    ? Icons.folder_rounded
                    : Icons.insert_drive_file_outlined,
                active: f['Dir'],
              ),
              title: Text(
                f['Name'],
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
              ),
              subtitle: f['Dir'] ? null : Text(bytes(f['Size'])),
              trailing: Icon(
                f['Dir'] ? Icons.chevron_right : Icons.download_rounded,
              ),
              onTap: () async {
                if (f['Dir']) {
                  await e.act('browse', {
                    'ID': id,
                    'Entry': f['ID'],
                    'Name': f['Name'],
                  });
                } else if (await confirm(
                  '下载到本机？',
                  '${f['Name']}\n${bytes(f['Size'])} · ${folderLabel(e.config['Folder'])}',
                  yes: '下载',
                )) {
                  if (await e.act('fetch', {'ID': id, 'Entry': f['ID']}) &&
                      ctx.mounted) {
                    Navigator.pop(ctx);
                    go(1);
                  }
                }
              },
            ),
        ],
      );
    });
    if (mounted) await e.act('closeBrowse', {'ID': id});
  }

  Widget transfers() {
    final tasks = e.rows('Tasks');
    final active = tasks
        .where((t) => !['done', 'cancelled'].contains(t['State']))
        .toList();
    final past = tasks
        .where((t) => ['done', 'cancelled'].contains(t['State']))
        .toList();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        box(
          Row(
            children: [
              badgeIcon(Icons.folder_outlined, active: true),
              space,
              label('接收位置', folderLabel(e.config['Folder'])),
              TextButton(onPressed: chooseReceive, child: const Text('更改')),
            ],
          ),
        ),
        if (tasks.isEmpty) ...[
          gap,
          empty(
            Icons.swap_vert_rounded,
            '暂时没有传输任务',
            '连接一台设备后，可以发送文件或读取已开放的文件夹。',
          ),
          gap,
          OutlinedButton(onPressed: () => go(0), child: const Text('前往设备')),
        ],
        if (active.isNotEmpty) ...[
          section('进行中与待处理 · ${active.length}'),
          for (final t in active) ...[task(t), gap],
        ],
        if (past.isNotEmpty) ...[
          section(
            '传输记录',
            action: TextButton(
              onPressed: () async {
                if (await confirm('清除传输记录？', '已保存的文件不会被删除。', yes: '清除')) {
                  for (final t in past) {
                    await e.act('task', {'ID': t['ID'], 'Action': 'remove'});
                  }
                }
              },
              child: const Text('清除记录'),
            ),
          ),
          for (final t in past) ...[task(t), gap],
        ],
      ],
    );
  }

  Widget task(J t) {
    final stage = t['State'] as String;
    final done = stage == 'done',
        cancelled = stage == 'cancelled',
        send = t['Send'] == true;
    final double progress = done
        ? 1
        : t['Size'] > 0
        ? (t['Done'] / t['Size']).clamp(0.0, 1.0).toDouble()
        : 0;
    final status =
        const {
          'moving': '传输中',
          'saving': '正在保存',
          'checking': '校验中',
          'paused': '已暂停',
          'waiting': '等待对方',
          'cancelled': '已取消',
          'done': '已完成',
          'accept': '待接收',
          'mobile': '等待确认流量',
        }[stage] ??
        stage;
    final savedName = (t['SavedName'] as String?) ?? '';
    final renamed =
        done && !send && savedName.isNotEmpty && savedName != t['Name'];
    final details =
        '${send ? '发送至' : '来自'} ${e.name(t['Peer'])} · ${bytes(t['Size'])}';
    Future<void> action(String verb) async {
      await e.act('task', {'Action': verb, 'ID': t['ID']});
    }

    return box(
      Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              badgeIcon(
                send ? Icons.north_east_rounded : Icons.south_west_rounded,
                active: !cancelled,
              ),
              space,
              label(renamed ? savedName : t['Name'], details),
              tag(
                status,
                alert: ['paused', 'mobile', 'cancelled'].contains(stage),
              ),
            ],
          ),
          if (renamed) Text('原文件名 ${t['Name']}', style: small),
          if (['moving', 'paused', 'checking', 'saving'].contains(stage)) ...[
            gap,
            LinearProgressIndicator(
              value: progress,
              backgroundColor: bg,
              minHeight: 6,
              borderRadius: BorderRadius.circular(4),
            ),
            const SizedBox(height: 7),
            Text(
              '${(progress * 100).toStringAsFixed(1)}% · ${bytes(t['Done'])} / ${bytes(t['Size'])}${t['Speed'] > 0 ? ' · ${bytes(t['Speed'])}/s' : ''}',
              style: small,
            ),
          ],
          if (t['Reason'] != '' || done || cancelled) ...[
            gap,
            Text(
              '${t['Reason']}${done || cancelled ? ' · ${timeLabel(t['At'])}' : ''}',
              style: small,
            ),
          ],
          if (stage == 'accept')
            Text('保存到 ${folderLabel(e.config['Folder'])}', style: small),
          if (!cancelled && stage != 'saving' && !(done && send)) ...[
            gap,
            Wrap(
              spacing: 8,
              runSpacing: 7,
              children: [
                if (stage == 'accept')
                  FilledButton(
                    onPressed: () => action('accept'),
                    child: const Text('接收'),
                  ),
                if (stage == 'mobile')
                  FilledButton(
                    onPressed: () => action('cell'),
                    child: const Text('本次允许流量'),
                  ),
                if (stage == 'paused')
                  FilledButton(
                    onPressed: () => action('resume'),
                    child: const Text('继续'),
                  ),
                if (stage == 'moving')
                  OutlinedButton(
                    onPressed: () => action('pause'),
                    child: const Text('暂停'),
                  ),
                if (!done)
                  TextButton(
                    onPressed: () async {
                      if (stage == 'accept' ||
                          await confirm(
                            '取消传输？',
                            '未完成的接收进度将被清除。',
                            yes: '取消传输',
                            danger: true,
                          )) {
                        await action('cancel');
                      }
                    },
                    child: Text(
                      stage == 'accept' ? '拒绝' : '取消任务',
                      style: const TextStyle(color: warn),
                    ),
                  ),
                if (done && !send)
                  OutlinedButton.icon(
                    icon: const Icon(Icons.folder_open_outlined, size: 17),
                    label: Text(Platform.isWindows ? '打开所在文件夹' : '查看文件'),
                    onPressed: () async {
                      try {
                        await native.invokeMethod('openDownloads', t['Saved']);
                      } catch (_) {
                        say('请使用系统文件管理器查看');
                      }
                    },
                  ),
              ],
            ),
          ],
        ],
      ),
      pad: 15,
    );
  }

  Future<void> shareFlow([String? id]) async {
    final peers = e
        .rows('Devices')
        .where(
          (d) => d['Paired'] == true || e.link(d['ID'])?['State'] == 'ready',
        )
        .toList();
    if (peers.isEmpty) {
      say('请先连接设备，再为它选择开放文件夹');
      return;
    }
    String who = id ?? peers.first['ID'];
    String path = '';
    int period = 0;
    await panel('开放文件夹', (ctx, refresh) {
      final fixed =
          e.device(who)?['Paired'] == true && e.link(who)?['Temporary'] != true;
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const Text('只向指定设备开放。该设备可浏览和下载文件夹内的文件，不能修改或删除。', style: small),
          gap,
          DropdownButtonFormField<String>(
            initialValue: who,
            isExpanded: true,
            decoration: const InputDecoration(labelText: '授权设备'),
            items: [
              for (final d in peers)
                DropdownMenuItem(
                  value: d['ID'] as String,
                  child: Text(
                    '${e.name(d['ID'])} · ${d['ID'].substring(0, 4)}',
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
            ],
            onChanged: (v) => refresh(() {
              who = v!;
              period = 0;
            }),
          ),
          gap,
          OutlinedButton.icon(
            onPressed: () async {
              final dirs = await pick('folder', 'share');
              if (dirs.isNotEmpty && ctx.mounted) {
                refresh(() => path = dirs.first);
              }
            },
            icon: const Icon(Icons.create_new_folder_outlined),
            label: Text(path.isEmpty ? '选择要开放的文件夹' : '更换文件夹'),
          ),
          if (path.isNotEmpty) ...[gap, Text(folderLabel(path), style: bold)],
          gap,
          Wrap(
            spacing: 6,
            runSpacing: 5,
            children: [
              for (final duration in [0, 60, -1])
                ChoiceChip(
                  selected: duration == 0
                      ? period == 0
                      : duration < 0
                      ? period < 0
                      : period > 0,
                  label: Text(
                    duration == 0
                        ? '仅本次'
                        : duration < 0
                        ? '长期'
                        : '限时',
                  ),
                  onSelected: fixed || duration == 0
                      ? (_) => refresh(() => period = duration)
                      : null,
                ),
            ],
          ),
          if (period > 0) ...[
            gap,
            OutlinedButton(
              onPressed: () async {
                final n = await edit('限时分钟数', period.toString(), number: true);
                final value = int.tryParse(n ?? '') ?? 0;
                if (value > 0 && value <= 525600 && ctx.mounted) {
                  refresh(() => period = value);
                }
              },
              child: Text('时长 · $period 分钟'),
            ),
          ],
          gap,
          Text(
            !fixed
                ? '临时设备仅支持本次连接授权。'
                : period < 0
                ? '授权将持续到你手动撤销或解除配对。'
                : period == 0
                ? '断开本次连接后自动失效。'
                : '到期后停止读取，重连不会延长。',
            style: small,
          ),
          gap,
          FilledButton(
            onPressed: path.isEmpty
                ? null
                : () async {
                    if (await e.act('share', {
                          'ID': who,
                          'Path': path,
                          'Minutes': period,
                        }) &&
                        ctx.mounted) {
                      Navigator.pop(ctx);
                      go(2);
                    }
                  },
            child: const Text('确认只读开放'),
          ),
        ],
      );
    });
  }

  Widget shares() {
    final list = e.rows('Shares');
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        box(
          Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  badgeIcon(Icons.shield_outlined, active: true),
                  space,
                  label('我的共享', '只允许浏览和下载，未开放的文件夹不可见。'),
                ],
              ),
              gap,
              FilledButton.icon(
                onPressed: () => shareFlow(),
                icon: const Icon(Icons.add_rounded),
                label: const Text('开放文件夹'),
              ),
            ],
          ),
        ),
        section('已开放的文件夹 · ${list.length}'),
        if (list.isEmpty)
          empty(Icons.lock_outline_rounded, '当前未开放任何文件夹', '主动发送文件不会给对方浏览权限。'),
        for (final s in list) ...[
          box(
            Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    badgeIcon(Icons.folder_rounded),
                    space,
                    label(s['Name'], '开放给 ${e.name(s['Peer'])}'),
                  ],
                ),
                gap,
                Text(folderLabel(s['Path']), style: small),
                gap,
                Wrap(
                  spacing: 12,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    tag(
                      s['Session'] != ''
                          ? '仅本次'
                          : s['Until'] > 0
                          ? '${timeLabel(s['Until'])} 到期'
                          : '长期有效',
                    ),
                    TextButton(
                      onPressed: () async {
                        if (await confirm(
                          '撤销共享？',
                          '对方将无法继续读取。已经下载的副本仍会保留。',
                          yes: '撤销',
                          danger: true,
                        )) {
                          await e.act('revoke', {'ID': s['ID']});
                        }
                      },
                      child: const Text('撤销授权', style: TextStyle(color: warn)),
                    ),
                  ],
                ),
              ],
            ),
          ),
          gap,
        ],
        section('设备权限', help: '免确认连接、读取和自动收件分别设置。'),
        for (final d in e.rows('Devices').where((d) => d['Paired'] == true))
          ListTile(
            leading: const Icon(Icons.phonelink_rounded),
            contentPadding: EdgeInsets.zero,
            title: Text(e.name(d['ID'])),
            subtitle: Text(pretty(d['ID']), style: small),
            trailing: const Icon(Icons.tune_rounded),
            onTap: () => deviceOptions(d['ID']),
          ),
      ],
    );
  }

  Future<void> deviceOptions(String id) async {
    final d = e.device(id);
    if (d == null) return;
    Future<void> change(J mod) async {
      final cur = e.device(id);
      if (cur == null) return;
      await e.act('device', {
        'ID': id,
        'Note': cur['Note'],
        'Read': cur['Read'],
        'Direct': cur['Direct'],
        'Auto': cur['Auto'],
        ...mod,
      });
    }

    await panel('设备与权限', (ctx, refresh) {
      final device = e.device(id);
      if (device == null) return const Text('已从列表移除');
      final paired = device['Paired'] == true;
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              badgeIcon(Icons.devices_other_rounded),
              space,
              label(device['Name'], pretty(id)),
            ],
          ),
          gap,
          ListTile(
            contentPadding: EdgeInsets.zero,
            onTap: () async {
              final name = await edit(
                '本机备注名',
                device['Note'],
                hint: '留空使用设备原名',
              );
              if (name != null) {
                await change({'Note': name});
              }
            },
            title: const Text('备注名'),
            subtitle: Text(device['Note'] == '' ? '未设置' : device['Note']),
            trailing: const Icon(Icons.edit_outlined),
          ),
          if (paired) ...[
            const Divider(),
            toggle(
              '免确认连接',
              '允许此设备直接建立连接',
              device['Direct'],
              (v) => change({'Direct': v}),
            ),
            toggle(
              '免确认读取',
              '只读访问仍在授权期内的文件夹',
              device['Read'],
              (v) => change({'Read': v}),
            ),
            toggle(
              '自动接收文件',
              '自动保存，不会自动打开',
              device['Auto'],
              (v) => change({'Auto': v}),
            ),
          ] else
            const Text('临时连接不保存免确认权限。', style: small),
          gap,
          OutlinedButton(
            onPressed: () {
              Navigator.pop(ctx);
              shareFlow(id);
            },
            child: const Text('为这台设备开放文件夹'),
          ),
          gap,
          if (device['Hidden'] != true)
            TextButton(
              onPressed: () async {
                if (paired &&
                    !await confirm(
                      '移除最近记录？',
                      '配对与授权会保留，可在“共享”中管理。在线或在附近的设备仍会显示。',
                      yes: '移除',
                    )) {
                  return;
                }
                await e.act('hide', {'ID': id});
                if (ctx.mounted) Navigator.pop(ctx);
              },
              child: const Text('从最近列表移除'),
            ),
          if (paired)
            TextButton(
              onPressed: () async {
                if (await confirm(
                  '解除配对？',
                  '将断开连接、撤销对应授权，并取消未完成的任务。',
                  yes: '解除配对',
                  danger: true,
                )) {
                  await e.act('forget', {'ID': id});
                  if (ctx.mounted) Navigator.pop(ctx);
                }
              },
              child: const Text('解除配对', style: TextStyle(color: warn)),
            ),
        ],
      );
    });
  }
}
