import { useState, useEffect } from 'react';
import {
  App,
  Button,
  Descriptions,
  Drawer,
  Empty,
  Flex,
  Input,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import {
  CloudDownloadOutlined,
  DownloadOutlined,
  HistoryOutlined,
  SyncOutlined,
  UploadOutlined,
} from '@ant-design/icons';
import { api, downloadFile, json, online, type Workspace } from '../api';
import { deliver } from './PluginDelivery';

type Info = {
  revision: number;
  source: {
    url: string;
    ref: string;
    format: string;
    auto: boolean;
    sha: string;
    latest: string;
    partial: boolean;
    checked: string;
  };
  history: { revision: number; label: string; at: string }[];
};
type Preview = {
  token: string;
  latest: string;
  changes: { key: string; kind: string; name: string; local: string; incoming: string }[];
};
type Props = {
  id: string;
  sync: boolean;
  editor: boolean;
  data: Workspace;
  close: () => void;
  refresh: () => Promise<void>;
  upload: () => void;
};

export default function PluginDetails({ id, sync, editor, data, close, refresh, upload }: Props) {
  const { message } = App.useApp();
  const path = '/plugins/' + encodeURIComponent(id);
  const [info, setInfo] = useState<Info>();
  const [preview, setPreview] = useState<Preview>();
  const [choices, choose] = useState<Record<string, string>>({});
  const [url, setUrl] = useState('');
  const [ref, setRef] = useState('');
  const [format, setFormat] = useState('mfw');
  const [busy, setBusy] = useState(false);
  const [query, setQuery] = useState('');
  const draft = data.plugins.find((p) => p.id === id)?.draft;
  const versions = data.versions.filter((v) => v.pluginId === id);
  const devices = data.devices.filter((d) => d.installed?.[id]);
  const src = info?.source;
  const load = async () => setInfo(await api<Info>(path + '/upstream'));
  useEffect(() => {
    load().catch((e) => message.error(e.message));
  }, [id]);
  async function run(action: () => Promise<void>, reload = false) {
    if (busy) return;
    setBusy(true);
    try {
      await action();
      if (editor && reload) {
        window.location.reload();
        return;
      }
      await Promise.all([load(), refresh()]);
    } catch (e) {
      message.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  const post = (op: string, options: object = {}) =>
    api<Preview>(path + '/upstream', json('POST', { op, revision: info?.revision, ...options }));
  const check = async () => {
    setPreview(undefined);
    choose({});
    setQuery('');
    const result = await post('check');
    setPreview(result);
  };
  const change = (op: string, params: object = {}) =>
    run(
      async () => {
        await post(op, params);
        setPreview(undefined);
        if (op === 'apply' || op === 'version') message.success('已更新草稿，发布版本保持不变');
      },
      op === 'apply' || op === 'version',
    );
  const history = !!info?.history.length && (
    <>
      <Typography.Text strong>恢复快照</Typography.Text>
      {info.history.map((h) => (
        <Flex key={h.revision} align="center" justify="space-between" wrap gap={8}>
          <Space direction="vertical" size={0}>
            <span>
              {h.label} · #{h.revision}
            </span>
            <Typography.Text type="secondary">{new Date(h.at).toLocaleString()}</Typography.Text>
          </Space>
          <Popconfirm
            title="恢复此时的草稿、资源和上游绑定？"
            onConfirm={() =>
              run(async () => {
                await api(
                  path + '/workflow/restore',
                  json('POST', { revision: info.revision, target: h.revision, upstream: true }),
                );
                setPreview(undefined);
              }, true)
            }
          >
            <Button disabled={busy} icon={<HistoryOutlined />}>
              恢复
            </Button>
          </Popconfirm>
        </Flex>
      ))}
    </>
  );
  const selected = Object.values(choices).filter(Boolean).length;
  const changes = preview?.changes || [];
  const filtered = changes.filter((c) =>
    (c.kind + c.name + c.key).toLowerCase().includes(query.trim().toLowerCase()),
  );
  const upstream = (
    <Flex vertical gap={16}>
      {info && !info.revision ? (
        <Empty description="请先在版本管理中将插件转为节点草稿" />
      ) : src?.url ? (
        <>
          <Flex align="center" justify="space-between" gap={12} wrap>
            <Space direction="vertical" size={3}>
              <Typography.Link href={src.url} target="_blank" rel="noopener noreferrer">
                {src.url.replace('https://github.com/', '')}
              </Typography.Link>
              <Typography.Text type="secondary">
                {src.ref} · {src.sha.slice(0, 8) || '尚未同步'} {src.partial ? ' · 有待处理变更' : ''}
              </Typography.Text>
              {src.checked && (
                <Typography.Text type="secondary">
                  上次检查 {new Date(src.checked).toLocaleString()} · {src.latest.slice(0, 8)}
                </Typography.Text>
              )}
            </Space>
            <Button type="primary" loading={busy} icon={<SyncOutlined />} onClick={() => run(check)}>
              检查更新
            </Button>
          </Flex>
          <Flex align="center" gap={8}>
            <Switch
              size="small"
              checked={src.auto}
              disabled={busy}
              onChange={(auto) => change('schedule', { auto })}
            />
            每 6 小时检查
            <Popconfirm title="解除绑定并清除同步基线？草稿将保留。" onConfirm={() => change('unbind')}>
              <Button disabled={busy} type="link" style={{ marginInlineStart: 'auto' }}>
                解除绑定
              </Button>
            </Popconfirm>
          </Flex>
          {preview &&
            (changes.length === 0 ? (
              <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="没有待同步的变更" />
            ) : (
              <>
                <Flex gap={8} wrap align="center">
                  <Input.Search
                    style={{ flex: '1 1 150px' }}
                    allowClear
                    placeholder="筛选名称、路径或状态"
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                  />
                  <Button
                    onClick={() =>
                      choose({
                        ...choices,
                        ...Object.fromEntries(
                          filtered
                            .filter((c) => c.kind === '修改' || c.kind === '新增')
                            .map((c) => [c.key, 'remote']),
                        ),
                      })
                    }
                  >
                    选中新增和修改
                  </Button>
                  <Button type="text" onClick={() => choose({})}>
                    清空
                  </Button>
                </Flex>
                <Table
                  size="small"
                  dataSource={filtered}
                  rowKey="key"
                  pagination={{ pageSize: 8, showSizeChanger: false, hideOnSinglePage: true }}
                  showHeader={false}
                  expandable={{
                    expandedRowRender: (c) => (
                      <Flex vertical gap={8}>
                        <Typography.Text type="secondary">{c.key}</Typography.Text>
                        {[
                          ['本地', c.local],
                          ['合并后', c.incoming],
                        ].map(([name, value]) => (
                          <div key={name}>
                            <b>{name}</b>
                            <pre
                              style={{
                                maxHeight: 180,
                                whiteSpace: 'pre-wrap',
                                overflowWrap: 'anywhere',
                                overflow: 'auto',
                              }}
                            >
                              {value}
                            </pre>
                          </div>
                        ))}
                      </Flex>
                    ),
                  }}
                  columns={[
                    {
                      width: 64,
                      render: (_, c) => (
                        <Tag color={c.kind === '冲突' ? 'orange' : c.kind === '删除' ? 'red' : 'blue'}>
                          {c.kind}
                        </Tag>
                      ),
                    },
                    { dataIndex: 'name', ellipsis: true },
                    {
                      width: 120,
                      render: (_, c) => (
                        <Select
                          size="small"
                          style={{ width: '100%' }}
                          value={choices[c.key] || ''}
                          options={[
                            { value: '', label: '暂不处理' },
                            { value: 'remote', label: c.kind === '删除' ? '确认删除' : '采用上游' },
                            { value: 'local', label: '保留本地' },
                          ]}
                          onChange={(v) => choose({ ...choices, [c.key]: v })}
                        />
                      ),
                    },
                  ]}
                />
                <Flex justify="space-between" align="center">
                  <span>
                    {changes.length} 项变更 · 已选 {selected}
                  </span>
                  <Popconfirm
                    title="保存快照并同步到草稿？"
                    description="保留本地的项目将在上游再次修改时才提示。"
                    onConfirm={() => change('apply', { choices, token: preview.token })}
                  >
                    <Button type="primary" icon={<CloudDownloadOutlined />} disabled={!selected || busy}>
                      同步到草稿
                    </Button>
                  </Popconfirm>
                </Flex>
              </>
            ))}
        </>
      ) : (
        info && (
          <>
            <Typography.Text strong>绑定 GitHub 仓库</Typography.Text>
            <Input
              placeholder="https://github.com/owner/repo"
              value={url}
              onChange={(e) => setUrl(e.target.value)}
            />
            <Flex gap={8} wrap>
              <Select
                value={format}
                onChange={setFormat}
                options={[
                  { label: 'MaaFramework', value: 'mfw' },
                  { label: 'AutoHub 插件', value: 'autohub' },
                ]}
              />
              <Input
                placeholder="分支或标签，默认 main"
                style={{ flex: '1 1 160px' }}
                value={ref}
                onChange={(e) => setRef(e.target.value)}
              />
            </Flex>
            <Button
              type="primary"
              disabled={!url.trim()}
              loading={busy}
              onClick={() => change('bind', { url, ref, format })}
            >
              绑定仓库
            </Button>
          </>
        )
      )}
      {history}
    </Flex>
  );
  const tabs = [
    {
      key: 'overview',
      label: '概览',
      children: (
        <Descriptions
          column={1}
          items={Object.entries({
            '插件 ID': id,
            说明: draft?.description || '—',
            来源: src?.url || '未绑定',
            草稿版本: draft?.version || '—',
            最新发布: versions[0]?.version || '未发布',
            任务数: draft?.tasks?.length || 0,
            安装设备: devices.length,
          }).map(([label, children]) => ({ key: label, label, children }))}
        />
      ),
    },
    {
      key: 'versions',
      label: '版本管理',
      children: (
        <Flex vertical gap={16}>
          <Button icon={<UploadOutlined />} onClick={upload}>
            上传新版本
          </Button>
          {versions.map((v) => (
            <Flex key={v.version} justify="space-between" align="center" gap={8} wrap>
              <Space direction="vertical" size={0}>
                <b>v{v.version}</b>
                <Typography.Text type="secondary">{new Date(v.createdAt).toLocaleString()}</Typography.Text>
              </Space>
              <Space>
                <Button
                  icon={<DownloadOutlined />}
                  onClick={() =>
                    downloadFile(
                      path + '/versions/' + encodeURIComponent(v.version) + '/download',
                      id + '-' + v.version + '.zip',
                    ).catch((e) => message.error(e.message))
                  }
                >
                  下载
                </Button>
                <Popconfirm
                  title="将此版本恢复为节点草稿？"
                  onConfirm={() =>
                    info?.revision
                      ? change('version', { version: v.version })
                      : run(async () => {
                          await api(path + '/workflow/convert', json('POST', { version: v.version }));
                        })
                  }
                >
                  <Button disabled={busy || !info}>{info?.revision ? '恢复到草稿' : '转为节点草稿'}</Button>
                </Popconfirm>
              </Space>
            </Flex>
          ))}
          {history}
        </Flex>
      ),
    },
    { key: 'sync', label: '上游同步', children: upstream },
    {
      key: 'devices',
      label: '安装设备',
      children: (
        <Table
          size="small"
          rowKey="id"
          dataSource={devices}
          columns={[
            { title: '设备', render: (_, d) => d.name || d.id },
            { title: '版本', render: (_, d) => d.installed[id] },
            {
              title: '操作',
              render: (_, d) => (
                <Space>
                  {versions.length > 0 && versions[0].version !== d.installed[id] && (
                    <Button
                      disabled={busy || !online(d)}
                      onClick={() => run(() => deliver(d, id, versions[0].version))}
                    >
                      更新
                    </Button>
                  )}
                  <Popconfirm title="从此设备卸载插件？" onConfirm={() => run(() => deliver(d, id))}>
                    <Button danger disabled={busy || !online(d)}>
                      卸载
                    </Button>
                  </Popconfirm>
                </Space>
              ),
            },
          ]}
        />
      ),
    },
  ];
  return (
    <Drawer
      open
      width={600}
      title={editor ? '上游同步' : draft?.name || id}
      onClose={close}
      maskClosable={!busy}
      keyboard={!busy}
      closable={!busy}
    >
      {editor ? upstream : <Tabs defaultActiveKey={sync ? 'sync' : 'overview'} items={tabs} />}
    </Drawer>
  );
}
