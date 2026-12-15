import { AndroidOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons';
import { Alert, Avatar, Button, Empty, Flex, Input, Modal, Select, Spin, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { api, online, type Device } from '../api';

type LauncherResult = { appTests?: boolean; apps: { name: string; package: string; icon?: string; test?: boolean; apk?: boolean; noLauncher?: boolean }[]; truncated?: boolean };

export default function LauncherPicker({ mode, devices, preferred, value, choose }: {
  mode: 'apk' | 'test' | 'launcher'; devices: Device[]; preferred?: string; value?: string; choose: (pkg: string, device: string) => void;
}) {
  const [device, setDevice] = useState<string>();
  const [query, setQuery] = useState('');
  const [result, setResult] = useState<LauncherResult>();
  const [error, setError] = useState('');
  const [refresh, setRefresh] = useState(0);
  const connected = devices.some(d => d.id === device && online(d));
  const busy = connected && !result && !error;
  function load(id?: string) {
    setDevice(id);
    setQuery('');
    setResult(undefined);
    setError('');
  }

  useEffect(() => {
    if (!device || !connected) return;
    const controller = new AbortController();
    setResult(undefined);
    setError('');
    api<LauncherResult>(`/devices/${encodeURIComponent(device)}/launcher-apps`, {
      method: 'POST', signal: controller.signal, cache: 'no-store',
    }).then(data => {
      if (!controller.signal.aborted) setResult(data);
    }).catch(e => {
      if (!controller.signal.aborted) setError(e.message);
    });
    return () => controller.abort();
  }, [device, connected, refresh]);

  const term = query.trim().toLowerCase();
  const apps = result?.apps.filter(app => mode === 'launcher' ? !app.noLauncher : app.test && (mode !== 'apk' || app.apk))
    .filter(app => (app.name + ' ' + app.package).toLowerCase().includes(term))
    .sort((a, b) => a.name.localeCompare(b.name, 'zh-CN'));
  const first = devices.find(d => d.id === preferred && online(d)) ?? devices.find(online);
  return <>
    <Button block style={{ marginTop: 8 }} icon={<AndroidOutlined />} disabled={!first}
      onClick={() => load(first?.id)}>{first ? '从设备选择应用' : '暂无在线设备，可手动输入'}</Button>
    {device && <Modal open title="从设备选择应用" width={540} footer={null} onCancel={() => load()}>
      <Flex vertical gap="small">
        <Flex gap="small">
          <Select aria-label="应用来源设备" style={{ flex: 1 }} value={device} onChange={load}
            options={devices.map(d => ({ value: d.id, label: d.name + (online(d) ? '' : '（离线）'), disabled: !online(d) }))} />
          <Button aria-label="刷新应用列表" icon={<ReloadOutlined />} disabled={!connected || busy} onClick={() => setRefresh(i => i + 1)} />
        </Flex>
        <Input allowClear prefix={<SearchOutlined />} placeholder="搜索应用名称或包名" value={query} onChange={e => setQuery(e.target.value)} />
        {!connected ? <Alert type="warning" title="设备已离线，请切换设备" /> :
          error ? <Alert type="error" showIcon title={error} /> :
          busy ? <Spin tip="读取设备应用中"><div style={{ height: 150 }} /></Spin> : <>
            <Typography.Text type="secondary">{apps?.length} 个{mode === 'launcher' ? '可启动应用' : mode === 'apk' ? '可安装 APK' : '已授权应用'}{result?.truncated && '（仅显示前 500 个）'}</Typography.Text>
            <div className="workflow-app-list">
              {!apps?.length && <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={term || mode === 'launcher' ? '没有匹配的应用，可手动输入包名' :
                !result?.appTests ? '请升级 Android AutoHub 并重新连接' : mode === 'apk' ?
                  '请在设备端「设置 → 测试应用」中导入 APK' : '请在设备端「设置 → 测试应用」中授权应用'} />}
              {apps?.map(app => <Button key={app.package} type="text" block aria-pressed={value === app.package}
                onClick={() => { choose(app.package, device); load(); }}>
                <Avatar shape="square" size={38} src={app.icon ? 'data:image/png;base64,' + app.icon : undefined} icon={<AndroidOutlined />} />
                <span><strong>{app.name}</strong>{mode !== 'launcher' && app.apk && ' · APK'}<br /><Typography.Text type="secondary">{app.package}</Typography.Text></span>
              </Button>)}
            </div>
          </>}
      </Flex>
    </Modal>}
  </>;
}
