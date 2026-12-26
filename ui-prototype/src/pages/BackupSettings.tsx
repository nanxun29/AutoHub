import { Alert, App, Button, Card, Checkbox, Flex, List, Modal, Space, Typography, Upload } from 'antd';
import { DownloadOutlined, UploadOutlined } from '@ant-design/icons';
import { useState } from 'react';
import { api, json } from '../api';

const labels = { receivers: '通知渠道', aiConfigs: 'AI 模型', schedules: '定时计划' };
type Group = keyof typeof labels;
type Row = { id?: string; name?: string; secret?: string; apiKey?: string };
type Config = Record<Group, Row[]> & { version: number };
type Result = { importedReceivers: number; importedAiConfigs: number; importedSchedules: number; skipped?: string[] };
const groups = Object.keys(labels) as Group[];

function parse(raw: string): Config {
  const data = JSON.parse(raw);
  if (data?.version !== 1) throw new Error('不支持此备份版本');
  for (const key of groups) {
    data[key] ??= [];
    if (!Array.isArray(data[key]) || data[key].some((r: Row) =>
      !r || typeof r !== 'object' || Array.isArray(r) ||
      (r.name != null && typeof r.name !== 'string') || (r.id != null && typeof r.id !== 'string'))) {
      throw new Error(labels[key] + '格式无效');
    }
  }
  return data;
}

export default function BackupSettings() {
  const { message, modal } = App.useApp();
  const [preview, setPreview] = useState<{ incoming: Config; current: Config }>();
  const [selected, select] = useState<Group[]>([]);
  const [busy, setBusy] = useState(false);
  const [secrets, setSecrets] = useState(false);
  const [restoreSecrets, setRestoreSecrets] = useState(false);
  const [report, setReport] = useState<Result>();
  const [error, setError] = useState('');
  const close = () => { setPreview(undefined); setError(''); setRestoreSecrets(false); };
  async function inspect(file: File) {
    setBusy(true);
    try {
      if (file.size > 2 * 1024 * 1024) throw new Error('配置备份不能超过 2 MB');
      const incoming = parse(await file.text());
      const available = groups.filter(key => incoming[key].length);
      if (!available.length) throw new Error('文件中没有可恢复的配置');
      const current = await api<Config>('/backup/export');
      select(available);
      setPreview({incoming, current});
      setReport(undefined);
    } catch (e) { void message.error((e as Error).message); }
    finally { setBusy(false); }
  }
  async function restore() {
    if (!preview) return;
    setBusy(true);
    try {
      const payload = Object.fromEntries(selected.map(key => [key, preview.incoming[key].map(row =>
        restoreSecrets ? row : Object.fromEntries(Object.entries(row).filter(([name]) => !/^(apiKey|secret)$/i.test(name))))]));
      setReport(await api<Result>('/backup/import', json('POST', payload)));
      close();
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  const rows = preview ? selected.flatMap(key => {
    const byID = new Map((preview.current[key] ?? []).map(row => [row.id, row]));
    return preview.incoming[key].map(row => ({key, row, old: row.id && byID.get(row.id.trim())}));
  }) : [];
  const sensitive = rows.some(({row}) => row.secret || row.apiKey);
  const download = () => window.open('/api/v1/backup/export' + (secrets ? '?includeSecrets=1' : ''), '_blank', 'noopener');
  return <Card title="配置备份与恢复">
    <Flex vertical gap="middle">
      <Typography.Text>包含通知渠道、AI 模型和定时计划。如需同时备份插件和运行记录，请使用项目备份。</Typography.Text>
      <Checkbox checked={secrets} onChange={e => setSecrets(e.target.checked)}>导出时包含密钥</Checkbox>
      <Space wrap>
        <Button icon={<DownloadOutlined />} onClick={() => {
          if (secrets) modal.confirm({title:'导出包含明文密钥的文件？',content:'请妥善保管文件，避免发送给他人。',okText:'导出',onOk:()=>{download();}});
          else download();
        }}>导出配置</Button>
        <Upload showUploadList={false} accept=".json" disabled={busy} beforeUpload={file => {void inspect(file);return Upload.LIST_IGNORE;}}>
          <Button loading={busy} icon={<UploadOutlined />}>选择备份文件</Button>
        </Upload>
      </Space>
      {report && <Alert showIcon type={report.skipped?.length ? 'warning' : 'success'}
        title={'已恢复通知渠道 ' + report.importedReceivers + ' 个、AI 模型 ' + report.importedAiConfigs + ' 个、定时计划 ' + report.importedSchedules + ' 条'}
        description={report.skipped?.join('，')} />}
    </Flex>
    <Modal open={!!preview} title="确认恢复范围" onCancel={close} closable={!busy} maskClosable={false}
      cancelButtonProps={{disabled:busy}} keyboard={!busy} confirmLoading={busy}
      okText={'恢复 ' + rows.length + ' 项'} okButtonProps={{disabled:!rows.length,danger:true}} onOk={restore}>
      <Flex vertical gap="middle">
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          相同 ID 的配置将被覆盖，启用的定时计划会重新参与调度。
        </Typography.Text>
        <Checkbox.Group value={selected} onChange={keys => select(keys as Group[])}
          options={groups.map(key => ({value:key,label:labels[key],disabled:!preview?.incoming[key].length}))} />
        {sensitive && <Checkbox checked={restoreSecrets} onChange={e=>setRestoreSecrets(e.target.checked)}>使用备份中的密钥覆盖现有密钥</Checkbox>}
        <List size="small" style={{maxHeight:'40vh',overflow:'auto'}} dataSource={rows}
          renderItem={({key,row,old}) => <List.Item>{labels[key]} · {old ? '覆盖 ' + old.name + ' → ' : '新增 '}{row.name || '未命名'}</List.Item>} />
        {error && <Alert type="error" title={error} />}
      </Flex>
    </Modal>
  </Card>;
}
