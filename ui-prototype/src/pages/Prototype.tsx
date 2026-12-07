import { App, Button, ConfigProvider, Grid, Segmented, Select, Space, Tag, theme } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { ApartmentOutlined, AppstoreOutlined, DashboardOutlined, DesktopOutlined, FileTextOutlined, MobileOutlined, MoonOutlined, ReloadOutlined, SunOutlined, UnorderedListOutlined } from '@ant-design/icons';
import { ProLayout } from '@ant-design/pro-components';
import { Link, history, useLocation } from '@umijs/max';
import { useEffect, useRef, useState } from 'react';
import defaultSettings from '../../config/defaultSettings';
import { resetDemo, scenarios, setScenario, toggleTheme, useDemo, type Demo, type Scenario } from '../demo';
import { Android } from '../Android';
import { Web, type WebPage } from '../Web';

const routes = [
  { path: '/', name: '运行总览', icon: <DashboardOutlined /> },
  { path: '/devices', name: '设备管理', icon: <ApartmentOutlined /> },
  { path: '/plugins', name: '插件中心', icon: <AppstoreOutlined /> },
  { path: '/tasks', name: '任务管理', icon: <UnorderedListOutlined /> },
  { path: '/logs', name: '执行记录', icon: <FileTextOutlined /> },
];

function Controls({ android, demo, onSwitch, onReset }: { android: boolean; demo: Demo; onSwitch: (showAndroid: boolean) => void; onReset: () => void }) {
  return <Space size={8} wrap>
    <Tag>原型</Tag>
    <Segmented aria-label="预览端" size="small" value={android ? 'android' : 'web'} onChange={(value) => onSwitch(value === 'android')}
      options={[{ label: 'Web 管理台', value: 'web', icon: <DesktopOutlined /> }, { label: 'Android', value: 'android', icon: <MobileOutlined /> }]} />
    <Select aria-label="演示场景" size="small" value={demo.scenario} onChange={setScenario}
      options={Object.entries(scenarios).map(([value, label]) => ({ value: value as Scenario, label }))} />
    <Button aria-label="重置演示" title="重置演示" size="small" type="text" icon={<ReloadOutlined />} onClick={onReset} />
    <Button aria-label={demo.dark ? '切换浅色主题' : '切换深色主题'} title={demo.dark ? '切换浅色主题' : '切换深色主题'} size="small" type="text"
      icon={demo.dark ? <SunOutlined /> : <MoonOutlined />} onClick={toggleTheme} />
  </Space>;
}

function Notice({ text }: { text: string }) {
  const { message } = App.useApp();
  useEffect(() => {
    if (text) void message.info({ key: 'demo-notice', content: text });
  }, [message, text]);
  return null;
}

export default function Prototype() {
  const demo = useDemo();
  const { pathname } = useLocation();
  const android = pathname === '/android';
  const lastWeb = useRef('/');
  const webPage = (routes.find((route) => route.path === pathname)?.path.slice(1) || 'overview') as WebPage;
  const [resetKey, setResetKey] = useState(0);
  const screens = Grid.useBreakpoint();
  const isCompact = screens.md === false;

  useEffect(() => {
    if (!android) lastWeb.current = pathname;
  }, [android, pathname]);

  const controls = <Controls android={android} demo={demo}
    onSwitch={(showAndroid) => { if (android !== showAndroid) history.push(showAndroid ? '/android' : lastWeb.current); }}
    onReset={() => { resetDemo(); lastWeb.current = '/'; setResetKey((key) => key + 1); history.push('/'); }} />;

  return <ConfigProvider locale={zhCN} theme={{ algorithm: demo.dark ? theme.darkAlgorithm : theme.defaultAlgorithm }}>
    <App>
      <Notice text={demo.notice} />
      <ProLayout {...defaultSettings} title="AutoHub" logo={<AppstoreOutlined />} locale="zh-CN" navTheme={demo.dark ? 'realDark' : 'light'}
        location={{ pathname }} route={{ path: '/', routes }} menuRender={android ? false : undefined}
        menuItemRender={(item, dom) => item.path ? <Link to={item.path} aria-label={item.name}>{dom}</Link> : dom}
        contentStyle={android && isCompact ? { paddingInline: 12 } : undefined}
        actionsRender={isCompact ? false : () => [<div key="controls">{controls}</div>]}
        avatarProps={false}>
        {isCompact && <div style={{ marginBottom: 16 }}>{controls}</div>}
        {android ? <Android key={resetKey} demo={demo} /> : <Web key={`${webPage}-${resetKey}`} page={webPage} demo={demo} />}
      </ProLayout>
    </App>
  </ConfigProvider>;
}
