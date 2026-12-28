import { PlayCircleOutlined, SaveOutlined } from '@ant-design/icons';
import { App, Button, Checkbox, Collapse, Drawer, Empty, Flex, Form, Input, InputNumber, Select, Space, Tag, Typography } from 'antd';
import React, { useEffect, useMemo, useState } from 'react';
import { api, json, online, type Action, type Device, type Manifest, type Run, type Task } from '../api';
import { deliver } from './PluginDelivery';
import { parseTaskRows } from './taskRows';

type PluginVersionItem = {
  pluginId: string;
  version: string;
  manifest: Manifest;
};

type GlobalSecretMeta = {
  name: string;
  description?: string;
  isSecret?: boolean;
};

const GROUP_LABELS: Record<string, string> = {
  daily: '日常',
  weekly: '周常',
  event: '活动',
  progression: '开荒',
  redeem: '商店',
  external: '游戏外',
  other: '其他',
};

function groupLabel(group?: string): string {
  const key = (group ?? '').trim();
  if (!key) return '未分组';
  return GROUP_LABELS[key] ? `${GROUP_LABELS[key]} (${key})` : key;
}

function parseVars(raw?: string): Record<string, string> | undefined {
  const out: Record<string, string> = {};
  for (const line of (raw ?? '').split(/\r?\n/)) {
    const idx = line.indexOf('=');
    if (idx <= 0) continue;
    const k = line.slice(0, idx).trim();
    const v = line.slice(idx + 1).trim();
    if (k) out[k] = v;
  }
  return Object.keys(out).length ? out : undefined;
}

export default function PluginRunDrawer({
  open,
  onClose,
  versions,
  devices,
  existingTasks,
  initialPluginId,
  initialDeviceId,
  onRunStarted,
  onTasksSaved,
}: {
  open: boolean;
  onClose: () => void;
  versions: PluginVersionItem[];
  devices: Device[];
  existingTasks: Task[];
  initialPluginId?: string;
  initialDeviceId?: string;
  onRunStarted: (run: Run) => void;
  onTasksSaved: () => Promise<void>;
}) {
  const { message } = App.useApp();
  const [pluginId, setPluginId] = useState<string>('');
  const [deviceId, setDeviceId] = useState<string>('');
  const [selectedActionIds, setSelectedActionIds] = useState<string[]>([]);
  const [search, setSearch] = useState('');
  const [count, setCount] = useState<number>(1);
  const [varsText, setVarsText] = useState('');
  const [rowsText, setRowsText] = useState('');
  const [secrets, setSecrets] = useState<GlobalSecretMeta[]>([]);
  const [busy, setBusy] = useState<'run' | 'save' | null>(null);

  const selectedVersion = useMemo(
    () => versions.find((v) => v.pluginId === pluginId) ?? versions[0],
    [versions, pluginId],
  );

  // Initialize plugin, device, and default checked tasks when drawer opens.
  useEffect(() => {
    if (!open) return;
    const targetPlugin = (initialPluginId && versions.some((v) => v.pluginId === initialPluginId))
      ? initialPluginId
      : (versions[0]?.pluginId ?? '');
    setPluginId(targetPlugin);

    const onlineDevice = devices.find((d) => online(d));
    const targetDevice = (initialDeviceId && devices.some((d) => d.id === initialDeviceId))
      ? initialDeviceId
      : (onlineDevice?.id ?? devices[0]?.id ?? '');
    setDeviceId(targetDevice);
    setSearch('');
    setCount(1);
    setVarsText('');
    setRowsText('');

    void api<GlobalSecretMeta[]>('/secrets').then((list) => {
      if (Array.isArray(list)) setSecrets(list);
    }).catch(() => {});
  }, [open, initialPluginId, initialDeviceId, versions, devices]);

  // Reset selected actions when plugin changes.
  useEffect(() => {
    if (!open || !selectedVersion) return;
    const actions = selectedVersion.manifest.tasks ?? [];
    const hasDefaults = actions.some((a) => a.defaultCheck === true);
    if (hasDefaults) {
      setSelectedActionIds(actions.filter((a) => a.defaultCheck === true).map((a) => a.id));
    } else if (actions.length <= 5) {
      setSelectedActionIds(actions.map((a) => a.id));
    } else {
      setSelectedActionIds([]);
    }
  }, [open, selectedVersion?.pluginId, selectedVersion?.version]);

  const actions = selectedVersion?.manifest.tasks ?? [];

  const filteredActions = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return actions;
    return actions.filter(
      (a) =>
        a.name.toLowerCase().includes(q) ||
        a.id.toLowerCase().includes(q) ||
        (a.group ?? '').toLowerCase().includes(q),
    );
  }, [actions, search]);

  const groupedActions = useMemo(() => {
    const map = new Map<string, Action[]>();
    for (const action of filteredActions) {
      const g = (action.group ?? '').trim() || '';
      let list = map.get(g);
      if (!list) {
        list = [];
        map.set(g, list);
      }
      list.push(action);
    }
    return Array.from(map.entries());
  }, [filteredActions]);

  const existingSet = useMemo(() => {
    const set = new Set<string>();
    for (const t of existingTasks) {
      if (t.deviceId === deviceId && t.pluginId === selectedVersion?.pluginId) {
        set.add(t.actionId);
      }
    }
    return set;
  }, [existingTasks, deviceId, selectedVersion?.pluginId]);

  const selectedSet = useMemo(() => new Set(selectedActionIds), [selectedActionIds]);

  const toggleAction = (id: string, checked: boolean) => {
    setSelectedActionIds((prev) => {
      if (checked) return prev.includes(id) ? prev : [...prev, id];
      return prev.filter((item) => item !== id);
    });
  };

  const toggleGroup = (items: Action[], checked: boolean) => {
    const ids = new Set(items.map((a) => a.id));
    setSelectedActionIds((prev) => {
      if (checked) {
        const next = [...prev];
        for (const a of items) {
          if (!next.includes(a.id)) next.push(a.id);
        }
        return next;
      }
      return prev.filter((id) => !ids.has(id));
    });
  };

  const orderedSelectedActions = useMemo(
    () => actions.filter((a) => selectedSet.has(a.id)),
    [actions, selectedSet],
  );

  const selectedDevice = devices.find((d) => d.id === deviceId);
  const deviceOnline = selectedDevice ? online(selectedDevice) : false;

  const buildConfig = () => {
    const rows = parseTaskRows(rowsText);
    const vars = parseVars(varsText);
    return { count: Math.max(1, Math.min(5, count || 1)), rows, vars };
  };

  const handleRunDirect = async () => {
    if (!selectedVersion || !deviceId || orderedSelectedActions.length === 0) return;
    if (!deviceOnline) {
      message.warning('目标设备当前离线，请先连接设备');
      return;
    }
    let configuration: ReturnType<typeof buildConfig>;
    try {
      configuration = buildConfig();
    } catch (err) {
      message.error((err as Error).message || '参数格式无效');
      return;
    }
    setBusy('run');
    try {
      if (selectedDevice && !selectedDevice.installed?.[selectedVersion.pluginId]) {
        message.loading({ content: `正在向「${selectedDevice.name}」安装插件…`, key: 'plugin-run-install', duration: 0 });
        try {
          await deliver(selectedDevice, selectedVersion.pluginId, selectedVersion.version);
        } finally {
          message.destroy('plugin-run-install');
        }
      }
      const started = await api<Run>(
        '/runs',
        json('POST', {
          deviceId,
          enqueue: true,
          directItems: orderedSelectedActions.map((a) => ({
            pluginId: selectedVersion.pluginId,
            actionId: a.id,
            name: a.name,
            configuration,
          })),
        }),
      );
      message.success(`已下发 ${orderedSelectedActions.length} 项插件任务到「${selectedDevice?.name ?? deviceId}」`);
      onClose();
      onRunStarted(started);
    } catch (err) {
      message.error((err as Error).message || '执行失败');
    } finally {
      setBusy(null);
    }
  };

  const handleSaveAsTasks = async () => {
    if (!selectedVersion || !deviceId || orderedSelectedActions.length === 0) return;
    let configuration: ReturnType<typeof buildConfig>;
    try {
      configuration = buildConfig();
    } catch (err) {
      message.error((err as Error).message || '参数格式无效');
      return;
    }
    setBusy('save');
    try {
      if (selectedDevice && !selectedDevice.installed?.[selectedVersion.pluginId]) {
        if (!deviceOnline) {
          message.warning('目标设备离线且尚未安装该插件，请先上线后再保存');
          return;
        }
        message.loading({ content: `正在向「${selectedDevice.name}」安装插件…`, key: 'plugin-save-install', duration: 0 });
        try {
          await deliver(selectedDevice, selectedVersion.pluginId, selectedVersion.version);
        } finally {
          message.destroy('plugin-save-install');
        }
      }
      const res = await api<{ createdCount: number; skipped: number }>(
        '/tasks/batch',
        json('POST', {
          deviceId,
          items: orderedSelectedActions.map((a) => ({
            pluginId: selectedVersion.pluginId,
            actionId: a.id,
            name: a.name,
            configuration,
            enabled: true,
          })),
        }),
      );
      await onTasksSaved();
      if (res.skipped > 0) {
        message.success(`已保存 ${res.createdCount} 项到设备任务（跳过 ${res.skipped} 项已存在）`);
      } else {
        message.success(`已保存 ${res.createdCount} 项到「${selectedDevice?.name ?? deviceId}」的任务列表`);
      }
      onClose();
    } catch (err) {
      message.error((err as Error).message || '保存失败');
    } finally {
      setBusy(null);
    }
  };

  const hasAnyDefaultCheck = actions.some((a) => a.defaultCheck === true);

  return (
    <Drawer
      title={selectedVersion ? `运行插件 · ${selectedVersion.manifest.name}` : '运行插件'}
      open={open}
      onClose={onClose}
      size="large"
      destroyOnHidden
      footer={
        <Flex justify="space-between" align="center" wrap gap={8}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            已选 {orderedSelectedActions.length} / {actions.length} 项任务
          </Typography.Text>
          <Space>
            <Button onClick={onClose} disabled={!!busy}>取消</Button>
            <Button
              icon={<SaveOutlined />}
              loading={busy === 'save'}
              disabled={!!busy || !deviceId || orderedSelectedActions.length === 0}
              onClick={() => void handleSaveAsTasks()}
            >
              保存为设备任务
            </Button>
            <Button
              type="primary"
              icon={<PlayCircleOutlined />}
              loading={busy === 'run'}
              disabled={!!busy || !deviceId || !deviceOnline || orderedSelectedActions.length === 0}
              onClick={() => void handleRunDirect()}
            >
              立即执行{orderedSelectedActions.length ? `（${orderedSelectedActions.length}）` : ''}
            </Button>
          </Space>
        </Flex>
      }
    >
      <Flex vertical gap={12}>
        <Form layout="vertical" component="div">
          <Flex gap={12} wrap>
            <Form.Item label="插件" style={{ flex: 1, minWidth: 200, marginBottom: 8 }}>
              <Select
                showSearch
                optionFilterProp="label"
                value={selectedVersion?.pluginId}
                onChange={(val) => setPluginId(val)}
                options={versions.map((v) => ({
                  value: v.pluginId,
                  label: `${v.manifest.name} (${v.version}) · ${v.manifest.tasks.length} 项任务`,
                }))}
              />
            </Form.Item>
            <Form.Item label="目标设备" style={{ flex: 1, minWidth: 200, marginBottom: 8 }}>
              <Select
                showSearch
                optionFilterProp="label"
                placeholder="选择执行设备"
                value={deviceId || undefined}
                onChange={(val) => setDeviceId(val)}
                options={devices.map((d) => ({
                  value: d.id,
                  label: `${d.name}${online(d) ? '（在线）' : '（离线）'}`,
                }))}
              />
            </Form.Item>
          </Flex>
        </Form>

        <Flex align="center" justify="space-between" wrap gap={8}>
          <Input.Search
            allowClear
            size="small"
            style={{ flex: 1, minWidth: 180 }}
            placeholder="搜索插件任务或分组…"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          <Space size={4} wrap>
            <Button size="small" onClick={() => setSelectedActionIds(actions.map((a) => a.id))}>全选</Button>
            {hasAnyDefaultCheck && (
              <Button
                size="small"
                onClick={() => setSelectedActionIds(actions.filter((a) => a.defaultCheck === true).map((a) => a.id))}
              >
                推荐默认
              </Button>
            )}
            <Button size="small" onClick={() => setSelectedActionIds([])}>清空</Button>
          </Space>
        </Flex>

        {groupedActions.length === 0 ? (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无可选任务" />
        ) : (
          <div style={{ maxHeight: '42vh', overflowY: 'auto', border: '1px solid var(--ant-color-border-secondary, #f0f0f0)', borderRadius: 8, padding: 10 }}>
            <Flex vertical gap={12}>
              {groupedActions.map(([group, items]) => {
                const checkedCount = items.filter((a) => selectedSet.has(a.id)).length;
                const allChecked = checkedCount === items.length && items.length > 0;
                const indeterminate = checkedCount > 0 && checkedCount < items.length;
                return (
                  <div key={group || '__default'}>
                    {(groupedActions.length > 1 || group !== '') && (
                      <Flex align="center" justify="space-between" style={{ marginBottom: 6 }}>
                        <Checkbox
                          checked={allChecked}
                          indeterminate={indeterminate}
                          onChange={(e) => toggleGroup(items, e.target.checked)}
                        >
                          <Typography.Text strong>{groupLabel(group)}</Typography.Text>
                          <Typography.Text type="secondary" style={{ marginLeft: 6, fontSize: 12 }}>
                            {checkedCount}/{items.length}
                          </Typography.Text>
                        </Checkbox>
                      </Flex>
                    )}
                    <Flex wrap gap={8} style={{ paddingLeft: groupedActions.length > 1 || group !== '' ? 20 : 0 }}>
                      {items.map((action) => (
                        <Checkbox
                          key={action.id}
                          checked={selectedSet.has(action.id)}
                          onChange={(e) => toggleAction(action.id, e.target.checked)}
                          style={{ marginInlineStart: 0 }}
                        >
                          <span>{action.name}</span>
                          {existingSet.has(action.id) && (
                            <Tag style={{ marginLeft: 4, fontSize: 11, lineHeight: '16px' }}>已保存</Tag>
                          )}
                        </Checkbox>
                      ))}
                    </Flex>
                  </div>
                );
              })}
            </Flex>
          </div>
        )}

        <Collapse
          size="small"
          items={[
            {
              key: 'params',
              label: '前置凭证与运行参数（可选）',
              children: (
                <Form layout="vertical" component="div">
                  {secrets.length > 0 && (
                    <Form.Item label="已配置的全局凭证（运行时自动注入）" style={{ marginBottom: 10 }}>
                      <Flex wrap gap={4}>
                        {secrets.map((s) => (
                          <Tag key={s.name} color="blue" title={s.description || ''}>
                            {`{{secret.${s.name}}}`}
                          </Tag>
                        ))}
                      </Flex>
                    </Form.Item>
                  )}
                  <Form.Item label="本次运行变量（每行 key=value，如账号/二级密码/开关）" style={{ marginBottom: 10 }}>
                    <Input.TextArea
                      rows={3}
                      value={varsText}
                      onChange={(e) => setVarsText(e.target.value)}
                      placeholder={'account=13800001111\npassword=******'}
                    />
                  </Form.Item>
                  <Flex gap={12} wrap>
                    <Form.Item label="每项执行次数" style={{ width: 140, marginBottom: 0 }}>
                      <InputNumber
                        min={1}
                        max={5}
                        precision={0}
                        style={{ width: '100%' }}
                        value={count}
                        onChange={(v) => setCount(v ?? 1)}
                      />
                    </Form.Item>
                    <Form.Item label="分行执行参数（可选，每行一个 JSON 对象）" style={{ flex: 1, minWidth: 200, marginBottom: 0 }}>
                      <Input.TextArea
                        rows={2}
                        value={rowsText}
                        onChange={(e) => setRowsText(e.target.value)}
                        placeholder={'{"account":"A"}\n{"account":"B"}'}
                      />
                    </Form.Item>
                  </Flex>
                </Form>
              ),
            },
          ]}
        />
      </Flex>
    </Drawer>
  );
}
