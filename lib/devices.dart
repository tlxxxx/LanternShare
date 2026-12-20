part of 'main.dart';

extension _DevicePages on _HomeState {
  Future<void> switchMode(String mode) async {
    if (e.config['Mode'] == mode) return;
    if (e.rows('Links').isNotEmpty &&
        !await confirm('切换网络模式？', '现有连接会断开，仅本次的授权会失效。传输进度将保留。', yes: '切换')) {
      return;
    }
    if (await e.save({'Mode': mode})) {
      update(() {
        selected = null;
      });
    }
  }

  Widget identity() {
    final id = e.id;
    return Container(
      padding: EdgeInsets.all(wide ? 24 : 18),
      decoration: BoxDecoration(
        color: const Color(0xff0d4950),
        borderRadius: BorderRadius.circular(22),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              const Icon(
                Icons.fingerprint_rounded,
                size: 19,
                color: Color(0xffa6e9d7),
              ),
              const SizedBox(width: 6),
              const Text(
                '本机身份',
                style: TextStyle(color: Color(0xffc2ebe2), fontSize: 13),
              ),
              const Spacer(),
              tag(Platform.isWindows ? 'Windows' : 'Android', dark: true),
            ],
          ),
          const SizedBox(height: 14),
          Row(
            children: [
              Expanded(
                child: Text(
                  e.config['Name'],
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: bold.copyWith(fontSize: 22, color: Colors.white),
                ),
              ),
              IconButton(
                tooltip: '修改本机名称',
                onPressed: rename,
                icon: const Icon(
                  Icons.edit_outlined,
                  color: Colors.white,
                  size: 19,
                ),
              ),
            ],
          ),
          Row(
            children: [
              Flexible(
                child: SelectableText(
                  pretty(id),
                  style: const TextStyle(
                    fontSize: 15,
                    fontFamily: 'Consolas',
                    letterSpacing: 1,
                    color: Colors.white,
                  ),
                ),
              ),
              IconButton(
                tooltip: '复制设备 ID',
                onPressed: () {
                  Clipboard.setData(ClipboardData(text: id));
                  say('已复制设备 ID');
                },
                icon: const Icon(
                  Icons.copy_rounded,
                  color: Colors.white70,
                  size: 17,
                ),
              ),
            ],
          ),
          const SizedBox(height: 10),
          Wrap(
            spacing: 10,
            runSpacing: 8,
            children: [
              for (final item in [
                ('我的二维码', Icons.qr_code_2_rounded, showQr),
                ('临时连接码', Icons.pin_outlined, invite),
              ])
                TextButton.icon(
                  style: TextButton.styleFrom(
                    backgroundColor: Colors.white.withValues(alpha: .14),
                    foregroundColor: Colors.white,
                    minimumSize: const Size(96, 44),
                    padding: const EdgeInsets.symmetric(horizontal: 13),
                    shape: RoundedRectangleBorder(
                      borderRadius: BorderRadius.circular(11),
                    ),
                  ),
                  onPressed: item.$3,
                  icon: Icon(item.$2, size: 18),
                  label: Text(item.$1),
                ),
            ],
          ),
        ],
      ),
    );
  }

  Future<void> rename() async {
    final name = await edit('本机名称', e.config['Name']);
    if (name != null && name.isNotEmpty) {
      await e.save({'Name': name});
    }
  }

  Future<void> showQr() async {
    await panel('我的二维码', (ctx, refresh) {
      final payload = Uri(
        scheme: 'lantern',
        host: 'pair',
        path: '/${e.id}',
        queryParameters: {
          'mode': e.config['Mode'],
          'addr': e.data['Address'] ?? '',
        },
      ).toString();
      return Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(e.config['Name'], style: bold),
          gap,
          SizedBox.square(
            dimension: 218,
            child: QrImageView(
              data: payload,
              backgroundColor: Colors.white,
              padding: const EdgeInsets.all(10),
            ),
          ),
          gap,
          SelectableText(pretty(e.id), style: bold),
          gap,
          Text(
            e.lan ? '双方选择局域网模式，使用另一台设备扫码。' : '双方选择互联网模式，并启用至少一项相同的辅助服务。',
            style: small,
            textAlign: TextAlign.center,
          ),
          if (e.lan && e.data['Address'] != '')
            SelectableText('本地地址  ${e.data['Address']}', style: small),
        ],
      );
    });
  }

  Future<void> invite() async {
    if (e.data['Code'] == '' && !await e.act('code')) return;
    await panel('临时连接码', (ctx, refresh) {
      final code = e.data['Code'] as String;
      if (code.isEmpty &&
          e
              .rows('Links')
              .any(
                (l) =>
                    l['State'] == 'check' &&
                    l['Temporary'] == true &&
                    l['Initiator'] == false,
              )) {
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (ctx.mounted && ModalRoute.of(ctx)?.isCurrent == true) {
            Navigator.pop(ctx);
            go(0);
          }
        });
        return const Text('对方已连接，请核对安全码。');
      }
      final left =
          ((e.data['Expires'] - DateTime.now().millisecondsSinceEpoch) / 1000)
              .ceil();
      return Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          const Text('对方输入此码即可发起临时连接。连接前仍需双方确认。', style: small),
          gap,
          if (code.isNotEmpty) ...[
            SelectableText(
              '${code.substring(0, 4)}  ${code.substring(4)}',
              style: bold.copyWith(
                fontSize: 32,
                color: brand,
                letterSpacing: 2,
              ),
            ),
            gap,
            Text('${left.clamp(0, 300)} 秒后失效 · 仅可使用一次', style: small),
            if (!e.lan)
              for (final entry in (e.data['Online'] as Map).entries.where(
                (v) => v.key.toString().contains('-code'),
              ))
                Text(
                  '${entry.key.toString().startsWith("public") ? "公共" : "托管"}服务 · ${entry.value}',
                  style: small,
                ),
            gap,
            Wrap(
              spacing: 8,
              children: [
                OutlinedButton(
                  onPressed: () {
                    e.act('clearCode');
                    Navigator.pop(ctx);
                  },
                  child: const Text('立即失效'),
                ),
                FilledButton(
                  onPressed: () {
                    Clipboard.setData(ClipboardData(text: code));
                    Navigator.pop(ctx);
                    say('已复制临时码');
                  },
                  child: const Text('复制临时码'),
                ),
              ],
            ),
          ] else
            FilledButton(
              onPressed: () => e.act('code'),
              child: const Text('重新生成'),
            ),
        ],
      );
    });
  }

  Future<void> connectDialog([String? knownID]) async {
    String id = knownID ?? '', address = '', err = '';
    await panel('连接设备', (ctx, refresh) {
      Future<void> submit(String text) async {
        final value = text.trim();
        var target = value;
        var localAddress = address.trim();
        final uri = Uri.tryParse(value);
        if (uri?.scheme == 'lantern' &&
            uri?.host == 'pair' &&
            uri!.pathSegments.length == 1) {
          target = uri.pathSegments.first;
          if (uri.queryParameters['mode'] != e.config['Mode']) {
            refresh(() => err = '请先将两端的网络模式切换为一致。');
            return;
          }
          localAddress = uri.queryParameters['addr'] ?? '';
        }
        if (target.isEmpty) {
          refresh(() => err = '请填写设备 ID 或临时连接码');
          return;
        }
        final normalized = target.toUpperCase().replaceAll(RegExp(r'[ -]'), '');
        if (knownID != null && normalized != knownID) {
          refresh(() => err = '二维码与所选设备不符，请检查设备 ID。');
          return;
        }
        if (await e.act('connect', {
          'ID': normalized,
          'Address': localAddress,
        })) {
          if (ctx.mounted) {
            Navigator.pop(ctx);
          }
          update(() {
            page = 0;
            selected = normalized;
          });
        } else if (ctx.mounted) {
          refresh(
            () => err = e.lastActionError.isNotEmpty
                ? e.lastActionError
                : '未能发起连接，请检查编号、网络模式及服务状态。',
          );
        }
      }

      return Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            knownID != null
                ? '暂未发现「${e.name(knownID)}」。可扫码或输入对方当前的本地地址。'
                : e.lan
                ? '查找同一局域网内的设备'
                : '通过已选的互联网辅助服务查找设备',
            style: small,
          ),
          gap,
          TextFormField(
            autofocus: knownID == null,
            initialValue: knownID,
            readOnly: knownID != null,
            textCapitalization: TextCapitalization.characters,
            onChanged: (v) => id = v,
            onFieldSubmitted: submit,
            decoration: const InputDecoration(
              labelText: '设备 ID 或临时连接码',
              hintText: '16 位 ID 或 8 位临时码',
            ),
          ),
          if (e.lan) ...[
            gap,
            TextFormField(
              autofocus: knownID != null,
              onChanged: (v) => address = v,
              onFieldSubmitted: (_) => submit(id),
              decoration: const InputDecoration(
                labelText: '本地地址（可选）',
                hintText: '从对方“我的二维码”中查看',
              ),
            ),
          ],
          if (err.isNotEmpty) Text(err, style: const TextStyle(color: warn)),
          gap,
          FilledButton.icon(
            onPressed: () => submit(id),
            icon: const Icon(Icons.link),
            label: const Text('发起连接'),
          ),
          gap,
          OutlinedButton.icon(
            onPressed: () async {
              try {
                final code = await scanQr();
                if (code != null && ctx.mounted) {
                  await submit(code);
                }
              } catch (_) {
                if (ctx.mounted) refresh(() => err = '未识别出二维码，请重试或手动输入。');
              }
            },
            icon: const Icon(Icons.qr_code_scanner),
            label: Text(Platform.isWindows ? '从图片识别二维码' : '扫描二维码'),
          ),
          gap,
          const Text('设备名称可以重复。首次连接时请核对双方显示的安全码。', style: small),
        ],
      );
    });
  }

  Widget network() {
    final online = e.data['Online'] as Map;
    return box(
      Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              for (final mode in ['lan', 'wan'])
                Expanded(
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 2),
                    child: TextButton.icon(
                      style: TextButton.styleFrom(
                        backgroundColor: mode == e.config['Mode'] ? tint : bg,
                        foregroundColor: mode == e.config['Mode']
                            ? brand
                            : muted,
                        minimumSize: const Size(32, 44),
                        shape: RoundedRectangleBorder(
                          borderRadius: BorderRadius.circular(11),
                        ),
                      ),
                      icon: Icon(
                        mode == 'lan'
                            ? Icons.wifi_rounded
                            : Icons.public_rounded,
                        size: 19,
                      ),
                      onPressed: () => switchMode(mode),
                      label: Text(mode == 'lan' ? '局域网' : '互联网'),
                    ),
                  ),
                ),
            ],
          ),
          gap,
          if (e.lan)
            Text(online['lan'] ?? '等待可用的本地网络', style: small)
          else ...[
            for (final key in ['public', 'hosted'])
              if (online[key] != null)
                Row(
                  children: [
                    Expanded(
                      child: Text(
                        key == 'public' ? '免费公共服务' : '第三方托管服务',
                        style: small,
                      ),
                    ),
                    Flexible(
                      child: Text(
                        online[key],
                        style: small.copyWith(
                          color: online[key] == '已连接' ? brand : warn,
                        ),
                      ),
                    ),
                  ],
                ),
            TextButton.icon(
              onPressed: services,
              icon: const Icon(Icons.tune_rounded, size: 17),
              label: Text(e.config['Auto'] ? '自动切换已开启' : '选择辅助服务'),
            ),
            if (e.data['Cell'] == true)
              Text(
                '手机流量 · ${mobileName(e.config['Mobile'])}',
                style: small.copyWith(color: warn),
              ),
          ],
        ],
      ),
      pad: 13,
    );
  }

  Widget requests() {
    final links = e.rows('Links');
    return Column(
      children: [
        for (final l in links)
          if (l['State'] == 'check' || l['Request'] == true) ...[
            box(
              Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    l['Request']
                        ? '${e.name(l['ID'])} 请求读取已授权文件夹'
                        : '${l['Name']} · ${l['Temporary'] ? '临时连接' : '确认配对'}',
                    style: bold,
                  ),
                  if (l['State'] == 'check') ...[
                    Text(pretty(l['ID']), style: small),
                    gap,
                    Text(
                      '安全码  ${l['Check']}',
                      style: bold.copyWith(
                        fontSize: 23,
                        color: brand,
                        letterSpacing: 1,
                      ),
                    ),
                    Text(
                      l['Local'] ? '已确认，等待对方同意' : '请确认两台设备的安全码完全一致。',
                      style: small,
                    ),
                  ],
                  gap,
                  Wrap(
                    spacing: 10,
                    runSpacing: 8,
                    children: [
                      if (!l['Local'] || l['Request'])
                        FilledButton(
                          onPressed: () => e.act(
                            l['Request'] ? 'read' : 'accept',
                            {'ID': l['ID'], 'Action': 'yes'},
                          ),
                          child: Text(l['Request'] ? '本次允许' : '确认一致'),
                        ),
                      OutlinedButton(
                        onPressed: () => e.act(l['Request'] ? 'read' : 'drop', {
                          'ID': l['ID'],
                          'Action': 'no',
                        }),
                        child: Text(l['Local'] && !l['Request'] ? '取消' : '拒绝'),
                      ),
                    ],
                  ),
                ],
              ),
              color: const Color(0xfff1fbf7),
            ),
            gap,
          ],
        if (e
            .rows('Tasks')
            .any((t) => ['accept', 'mobile'].contains(t['State']))) ...[
          box(
            Row(
              children: [
                const Icon(Icons.move_to_inbox_outlined, color: brand),
                space,
                label('有传输正在等你确认', '查看文件信息和网络用量'),
                FilledButton(onPressed: () => go(1), child: const Text('查看')),
              ],
            ),
            pad: 13,
          ),
          gap,
        ],
      ],
    );
  }

  Widget devices() {
    final ids = <String>{
      for (final l in e.rows('Links')) l['ID'],
      for (final n in e.rows('Nearby')) n['ID'],
      for (final d in e.rows('Devices'))
        if (d['Hidden'] != true) d['ID'],
    }.toList();
    final main = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        requests(),
        section(
          '附近与最近设备',
          action: tag(
            '${e.rows('Links').where((l) => l['State'] == 'ready').length} 已连接',
          ),
        ),
        if (ids.isEmpty)
          empty(
            Icons.radar_rounded,
            e.lan ? '等待附近设备' : '还没有最近连接',
            e.lan
                ? '在另一台设备打开灯传，连接相同的 Wi-Fi。\n找不到设备时，可以扫码或输入本地地址。'
                : '点击“连接设备”，输入对方的设备 ID 或临时码。',
          ),
        for (final id in ids) ...[peerTile(id), gap],
        if (ids.isEmpty) ...[
          gap,
          box(
            Row(
              children: [
                badgeIcon(Icons.folder_off_outlined),
                space,
                label('默认不开放文件夹', '只有经你授权的设备才能读取指定文件夹。'),
              ],
            ),
            pad: 14,
          ),
        ],
      ],
    );
    if (wide) {
      return Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: MediaQuery.sizeOf(context).width >= 1070 ? 342 : 282,
            child: Column(children: [identity(), gap, network()]),
          ),
          const SizedBox(width: 22),
          Expanded(child: main),
        ],
      );
    }
    return Column(children: [identity(), gap, network(), gap, main]);
  }

  Widget peerTile(String id) {
    final link = e.link(id), device = e.device(id), near = e.find('Nearby', id);
    final ready = link?['State'] == 'ready';
    final state = ready
        ? '加密直连'
        : link != null
        ? (link['State'] == 'connecting' ? '连接中' : '待确认')
        : near != null
        ? '附近可用'
        : device?['Paired'] == true
        ? '已配对'
        : '临时记录';
    final temporary = link?['Temporary'] == true;
    final detail = ready
        ? '${link!['Service'] == 'lan'
              ? '局域网'
              : link['Service'] == 'public'
              ? '公共服务'
              : '托管服务'} · ${temporary ? '仅本次' : '已验证'}'
        : near?['Address'] ??
              (device != null ? timeLabel(device['Last']) : pretty(id));
    final chosen = selected == id;
    return box(
      Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              badgeIcon(
                ready ? Icons.phonelink_rounded : Icons.devices_other_rounded,
                active: ready,
              ),
              space,
              label(e.name(id), detail),
              tag(state, alert: link != null && !ready),
              if (device != null)
                IconButton(
                  tooltip: '备注与权限',
                  onPressed: () => deviceOptions(id),
                  icon: const Icon(Icons.more_horiz_rounded),
                ),
            ],
          ),
          gap,
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              if (ready) ...[
                FilledButton.icon(
                  onPressed: () {
                    update(() => selected = id);
                    sendFiles(id);
                  },
                  icon: const Icon(Icons.upload_file_outlined, size: 18),
                  label: const Text('发文件'),
                ),
                OutlinedButton.icon(
                  onPressed: () => browse(id),
                  icon: const Icon(Icons.folder_open_outlined, size: 18),
                  label: const Text('对方共享'),
                ),
                if (Platform.isWindows)
                  TextButton(
                    onPressed: () => update(() => selected = id),
                    child: Text(chosen ? '已选作拖放目标' : '设为拖放目标'),
                  ),
              ] else if (link == null)
                FilledButton(
                  onPressed: device != null && !device['Paired']
                      ? connectDialog
                      : () async {
                          if (device?['Paired'] == true &&
                              near == null &&
                              e.lan) {
                            await connectDialog(id);
                            return;
                          }
                          if (await e.act('connect', {'ID': id})) {
                            update(() => selected = id);
                          }
                        },
                  child: Text(
                    device != null && !device['Paired'] ? '输入新码' : '连接',
                  ),
                ),
              if (link != null)
                TextButton(
                  onPressed: () async {
                    if (!ready ||
                        await confirm(
                          '断开连接？',
                          '仅本次的授权会终止，传输进度将保留。',
                          yes: '断开',
                        )) {
                      await e.act('drop', {'ID': id});
                    }
                  },
                  child: Text(ready ? '断开' : '取消连接'),
                ),
            ],
          ),
        ],
      ),
      pad: 15,
    );
  }
}
