import { Alert, Button, Checkbox, Flex, Popconfirm, Select, Space, Tag, Typography } from 'antd';
import { useState } from 'react';
import { api, json, online, type Device, type Workspace } from '../api';



export function latestVersions(data: Workspace) {
  // Workspace versions are ordered by descending publication time.
  return data.versions.filter((v, index, all) => all.findIndex(item => item.pluginId === v.pluginId) === index);
}

export async function deliver(device: Device, plugin: string, version?: string) {
  if (!online(device)) throw new Error('设备离线');
  const root = '/devices/' + encodeURIComponent(device.id);
  const cmd = await api<{commandId?:string} | undefined>(version ? root + '/install' : root + '/plugins/' + encodeURIComponent(plugin),
    version ? json('POST', { pluginId: plugin, version }) : { method: 'DELETE' });
  const deadline = Date.now() + 60000;
  while (Date.now() < deadline) {
    await new Promise(resolve => setTimeout(resolve, 1300));
    const reply = await api<{ installed: Device['installed']; online: boolean;result?:string;detail?:string }>(root + '/plugins' + (cmd?.commandId ? '?commandId='+encodeURIComponent(cmd.commandId) : ''), { cache: 'no-store' });
    if (reply.result==='failed') throw new Error(reply.detail || '设备操作失败');
    if ((!cmd?.commandId || reply.result) && reply.installed[plugin] === version) return;
    if (!reply.online) throw new Error('设备已离线，无法确认结果');
  }
  throw new Error('未收到设备确认，请检查手机提示和本地计划');
}

export function PluginDelivery({ data, plugin, device, refresh }: {
  data: Workspace; plugin?: string; device?: Device; refresh: () => Promise<void>;
}) {
  const [ids, setIds] = useState<string[]>([]);
  const [chosenVersion, setChosenVersion] = useState<string | undefined>(undefined);
  const [results, setResults] = useState<Record<string, { busy?: boolean; error?: boolean; text: string }>>({});
  const latest = latestVersions(data);
  const allVersions = data.versions.filter(v => v.pluginId === plugin);
  const published = allVersions.find(v => v.version === chosenVersion) ?? latest.find(v => v.pluginId === plugin);
  const key = (target: Device, id: string) => target.id + ':' + id;
  async function change(target: Device, id: string, version?: string) {
    const k = key(target, id);
    const set = (value: typeof results[string]) => setResults(prev => ({ ...prev, [k]: value }));
    set({ busy: true, text: version ? '等待安装确认' : '等待卸载确认' });
    try {
      await deliver(target, id, version);
      set({ text: version ? '已安装 ' + version : '已卸载' });
      await refresh();
    } catch (error) {
      set({ error: true, text: (error as Error).message });
    }
  }
  function status(target: Device, id: string) {
    const result = results[key(target, id)];
    return result && <Typography.Text type={result.error ? 'danger' : result.busy ? 'secondary' : 'success'}>{result.text}</Typography.Text>;
  }
  if (device) {
    const keys = Array.from(new Set([...Object.keys(device.installed), ...latest.map(v => v.pluginId)]));
    return <Flex vertical gap="middle">
      <Typography.Title level={5}>{device.name}</Typography.Title>
      {!online(device) && <Alert type="warning" title="设备离线，暂时无法管理插件" />}
      {!keys.length && <Alert type="info" title="暂无可安装插件" />}
      {keys.map(id => {
        const local = device.installed[id];
        const release = latest.find(v => v.pluginId === id);
        const disabled = !online(device) || results[key(device, id)]?.busy;
        return <Flex vertical key={id} gap={6} style={{ borderBottom: '1px solid #8883', paddingBottom: 12 }}>
          <Typography.Text strong>{release?.manifest.name ?? id}</Typography.Text>
          <Typography.Text type="secondary">设备 {local ?? '未安装'}　最新 {release?.version ?? '未发布'}</Typography.Text>
          <Space>
            {release && local !== release.version && <Button size="small" disabled={disabled}
              onClick={() => void change(device, id, release.version)}>{local ? '更新' : '安装'}</Button>}
            {local && <Popconfirm title="从此设备卸载插件？" description="保留全局插件和其他设备的安装。" disabled={disabled}
              onConfirm={() => change(device, id)}><Button size="small" disabled={disabled} danger>卸载</Button></Popconfirm>}
          </Space>
          {status(device, id)}
        </Flex>;
      })}
    </Flex>;
  }
  if (!published || !plugin) return <Alert type="info" title="请先发布插件" />;
  const eligible = data.devices.filter(d => online(d) && d.installed[plugin] !== published.version && !results[key(d, plugin)]?.busy);
  const selected = eligible.filter(d => ids.includes(d.id));
  return <Flex vertical gap="middle">
    <Flex align="center" justify="space-between" wrap gap={8}>
      <Space wrap>
        <Typography.Title level={5} style={{ margin: 0 }}>{published.manifest.name}</Typography.Title>
        <Select size="small" style={{ width: 120 }} value={published.version} onChange={(v) => { setChosenVersion(v); setIds([]); }}
          options={allVersions.map((v, idx) => ({ value: v.version, label: idx === 0 ? `${v.version} (最新)` : v.version }))} />
      </Space>
      <Button size="small" onClick={() => window.open(`/api/v1/plugins/${encodeURIComponent(plugin)}/versions/${encodeURIComponent(published.version)}/download`, '_blank')}>下载 ZIP</Button>
    </Flex>
    <Typography.Text type="secondary">仅分发到勾选的设备。选择历史版本可用于一键回滚。</Typography.Text>
    <Select mode="multiple" aria-label="分发设备" placeholder="选择一台或多台设备" value={ids} onChange={setIds}
      options={data.devices.map(d => ({ label: d.name, value: d.id, disabled: !eligible.includes(d) }))} />
    <Checkbox disabled={!eligible.length} checked={!!eligible.length && selected.length === eligible.length}
      onChange={e => setIds(e.target.checked ? eligible.map(d => d.id) : [])}>全选可分发设备</Checkbox>
    {data.devices.map(d => <Flex vertical gap={3} key={d.id}>
      <Flex justify="space-between"><span>{d.name}{online(d) ? '' : ' · 离线'}</span>
        <Tag>{d.installed[plugin] === published.version ? '已是最新' : d.installed[plugin] ?? '未安装'}</Tag></Flex>
      {status(d, plugin)}
    </Flex>)}
    <Button type="primary" disabled={!selected.length} onClick={() => {
      const batchIds = selected.map(d => d.id);
      setIds([]);
      void api<{ queued: number; skipped?: string[] }>('/devices/batch-install', json('POST', {
        deviceIds: batchIds, pluginId: plugin, version: published.version,
      })).then(async (res) => {
        for (const d of selected) {
          const skip = res.skipped?.find((s) => s.startsWith(d.name + ':'));
          setResults((prev) => ({
            ...prev,
            [key(d, plugin)]: skip ? { error: true, text: skip.slice(d.name.length + 1) } : { text: `已下发 ${published.version}，等待设备安装` },
          }));
        }
        await refresh();
      }).catch((err) => {
        for (const d of selected) {
          setResults((prev) => ({ ...prev, [key(d, plugin)]: { error: true, text: (err as Error).message } }));
        }
      });
    }}>批量下发到 {selected.length} 台设备</Button>
  </Flex>;
}
