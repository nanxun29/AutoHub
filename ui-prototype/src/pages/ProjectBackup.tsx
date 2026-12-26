import React, { useState } from 'react';
import { Alert, App, Button, Card, Checkbox, Flex, Modal, Space, Table, Typography, Upload } from 'antd';
import { DownloadOutlined, UploadOutlined } from '@ant-design/icons';
import { api, displayTime } from '../api';

const names = {
  plugins:'插件、版本、草稿和资源', memory:'项目记忆', config:'AI 模型和通知渠道',
  devices:'设备配对凭证', tasks:'设备任务', schedules:'定时计划', history:'已结束的执行记录和日志', media:'失败截图',
};
type Group = keyof typeof names;
const groups = Object.keys(names) as Group[];
const tableNames: Record<string,string> = {
  plugins:'插件', versions:'已发布版本', workflow_drafts:'草稿', workflow_images:'模板图片', workflow_models:'识别模型',
  workflow_history:'历史修订', workflow_blobs:'历史资源', workflow_history_assets:'历史资源引用',
  project_memories:'项目记忆', ai_configs:'AI 模型', notification_receivers:'通知渠道', devices:'设备绑定',
  tasks:'设备任务', schedules:'定时计划', runs:'执行记录', run_events:'执行日志', run_failure_images:'失败截图',
};
type Inspection = { groups:Partial<Record<Group,boolean>>; createdAt:string; secrets:boolean };
type Plan = { stamp:string; applied:boolean; counts:Record<string,{rows:number;added:number}> };
const path = '/backup/project';
function query(selected:Group[],secrets:boolean) {
  return '?groups='+selected.join(',')+'&secrets='+(secrets?'1':'0');
}
function Choices({ selected, available, change, sensitive, toggle, allowSecrets, disabled }: {
  selected:Group[]; available:Group[]; change:(v:Group[])=>void; sensitive:boolean;
  toggle:(v:boolean)=>void; allowSecrets:boolean; disabled:boolean;
}) {
  return <Flex vertical gap={12}>
    <Checkbox.Group value={selected} disabled={disabled} onChange={change}
      options={available.map(key=>({label:names[key],value:key,disabled:disabled || (key==='devices'&&!sensitive)}))} />
    {allowSecrets && <Checkbox disabled={disabled} checked={sensitive} onChange={e=>{
      toggle(e.target.checked);
      if (!e.target.checked) change(selected.filter(k=>k!=='devices'));
    }}>包含 API 密钥、通知凭据及所选设备的配对凭证</Checkbox>}
  </Flex>;
}

export default function ProjectBackup() {
  const { modal } = App.useApp();
  const [exportGroups, setExportGroups] = useState<Group[]>(groups.filter(k=>k!=='media'&&k!=='devices'));
  const [sensitive, setSensitive] = useState(false);
  const [incoming, setIncoming] = useState<{ file:File; info:Inspection }>();
  const [restoreGroups, setRestoreGroups] = useState<Group[]>([]);
  const [restoreSecrets, setRestoreSecrets] = useState(false);
  const [plan, setPlan] = useState<Plan>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  function download() {
    const open = () => { window.open('/api/v1'+path+query(exportGroups,sensitive),'_blank','noopener'); };
    if (!sensitive) { open(); return; }
    modal.confirm({title:'导出包含明文敏感信息的备份？',content:'请将文件保存在受信任的位置。',okText:'导出',onOk:open});
  }
  async function inspect(file:File) {
    setBusy(true); setError(''); setPlan(undefined); setRestoreSecrets(false);
    try {
      if (file.size>2*1024**3) throw new Error('备份大于 2 GiB，请分组导出');
      const info = await api<Inspection>(path+'?inspect=1',{method:'POST',body:file});
      setIncoming({file,info});
      setRestoreGroups(groups.filter(k=>info.groups[k]&&k!=='devices'&&k!=='media'));
    } catch(e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  async function restore(confirm = '') {
    if (!incoming) return;
    setBusy(true);setError('');
    try {
      const value = await api<Plan>(path+query(restoreGroups,restoreSecrets)+'&confirm='+confirm,{method:'POST',body:incoming.file});
      setPlan(value);
    } catch(e) { setPlan(undefined);setError((e as Error).message); }
    finally { setBusy(false); }
  }
  const warning = error && <Alert type="error" showIcon title={error} />;
  return <Card title="项目备份与恢复">
    <Flex vertical gap={16}>
      <Typography.Text type="secondary">备份可在使用相同签名密钥的服务端恢复。请另行保管服务端签名密钥。即使不导出密钥，流程、参数、日志和截图仍可能含有敏感内容。</Typography.Text>
      <Choices selected={exportGroups} available={groups} change={setExportGroups} sensitive={sensitive} toggle={setSensitive} allowSecrets disabled={busy} />
      <Space wrap>
        <Button icon={<DownloadOutlined />} onClick={download} disabled={!exportGroups.length || busy}>导出项目 ZIP</Button>
        <Upload accept=".zip" showUploadList={false} disabled={busy} beforeUpload={file=>{void inspect(file);return Upload.LIST_IGNORE;}}>
          <Button loading={busy&&!incoming} icon={<UploadOutlined />}>选择项目备份</Button>
        </Upload>
      </Space>
      {!incoming && warning}
    </Flex>
    <Modal width={740} className="hub-modal-scroll" open={!!incoming} title={plan?.applied?'恢复结果':'恢复项目'} closable={!busy} maskClosable={!busy}
      onCancel={()=>{if (!busy) {setIncoming(undefined);setPlan(undefined);setError('');}}}
      footer={plan?.applied?<Button onClick={()=>{setIncoming(undefined);setPlan(undefined);}}>完成</Button>:<Space>
        {plan && <Button disabled={busy} onClick={()=>setPlan(undefined)}>修改范围</Button>}
        <Button type="primary" loading={busy} disabled={!restoreGroups.length} onClick={()=>void restore(plan?.stamp)}>{plan?'确认恢复':'预览恢复结果'}</Button>
      </Space>}>
      {incoming && <Flex vertical gap={14}>
        <Typography.Text>{incoming.file.name} · {displayTime(incoming.info.createdAt)}</Typography.Text>
        <Typography.Text type={plan?.applied ? 'success' : 'secondary'} style={{ fontSize: 12 }}>
          {plan?.applied
            ? '恢复已提交，请核对计划后手动启用。'
            : '保留已有记录，跳过冲突项目，恢复的计划默认停用；未恢复密钥时请重新配置模型和通知渠道。'}
        </Typography.Text>
        {warning}
        {!plan && <Choices available={groups.filter(k=>incoming.info.groups[k])} selected={restoreGroups} change={setRestoreGroups}
          sensitive={restoreSecrets} toggle={setRestoreSecrets} allowSecrets={incoming.info.secrets} disabled={busy} />}
        {plan && <Table size="small" scroll={{x:480}} pagination={false} rowKey="key" dataSource={Object.entries(plan.counts).map(([key,count])=>({key,name:tableNames[key]||key,...count,skipped:count.rows-count.added}))}
          columns={[{title:'内容',dataIndex:'name'},{title:'备份记录',dataIndex:'rows'},{title:plan.applied?'已恢复':'将恢复',dataIndex:'added'},{title:'跳过',dataIndex:'skipped'}]} />}
      </Flex>}
    </Modal>
  </Card>;
}
