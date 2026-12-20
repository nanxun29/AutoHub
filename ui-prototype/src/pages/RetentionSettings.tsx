import { Alert, App, Button, Card, Flex, Form, InputNumber, Typography } from 'antd';
import React, { useEffect, useState } from 'react';
import { api, json } from '../api';

type Policy = { revision: number; runDays: number; imageDays: number; commandDays: number; maxRuns: number };
type Result = { policy: Policy; expiredRuns: number; timeoutMinutes: number };
const path = '/settings/retention';
const controls = [
  ['runDays', '执行记录保留天数', 0, 3650],
  ['maxRuns', '最多保留记录数', 0, 1000000],
  ['imageDays', '失败截图保留天数', 0, 3650],
  ['commandDays', '已确认命令保留天数', 1, 3650],
] as const;

export default function RetentionSettings() {
  const { modal, message } = App.useApp();
  const [form] = Form.useForm<Policy>();
  const [current, setCurrent] = useState<Result>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  function present(result: Result) {
    setCurrent(result);
    form.setFieldsValue(result.policy);
    setError('');
  }
  async function refresh() {
    setBusy(true);
    try { present(await api<Result>(path)); }
    catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  useEffect(() => { void refresh(); }, []);
  async function preview(values: Policy) {
    if (!current) return;
    const policy = { ...values, revision: current.policy.revision };
    setBusy(true);
    try {
      const result = await api<Result>(path + '/preview', json('POST', policy));
      modal.confirm({
        title: '保存自动清理规则？',
        content: '按当前数据，约有 ' + result.expiredRuns + ' 条已结束的执行记录及其日志、截图将在后续清理时删除。过期截图和已确认命令也会单独清理。删除后无法恢复。',
        okText: '保存规则', cancelText: '取消',
        okButtonProps: { danger: result.expiredRuns > 0 },
        onOk: async () => {
          try {
            present(await api<Result>(path, json('PUT', policy)));
            void message.success('已保存自动清理规则');
          } catch (e) { setError((e as Error).message); }
        },
      });
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  return <Card title="自动清理">
    {error && <Alert type="error" title={error} action={<Button onClick={refresh}>重新加载</Button>} />}
    <Form form={form} layout="vertical" onFinish={preview} disabled={!current || busy}>
      <Flex wrap gap={16} align="end">
        {controls.map(([name,label,min,max]) => <Form.Item key={name} name={name} label={label} rules={[{required:true, type:'integer', min, max, message:'请输入 '+min+' 至 '+max+' 的整数'}]}>
          <InputNumber min={min} max={max} precision={0} style={{width:160}} />
        </Form.Item>)}
        <Form.Item><Button type="primary" htmlType="submit" loading={busy}>预览并保存</Button></Form.Item>
      </Flex>
    </Form>
    <Typography.Paragraph type="secondary">每小时清理一次。记录天数和数量任一超限即清理，填 0 可关闭对应限制。截图随记录删除，单独保留天数填 0 时仅随记录清理。</Typography.Paragraph>
    {current && <Typography.Text>设备连续 {current.timeoutMinutes} 分钟未回报执行状态后暂停派发。待核实及未结束的任务受保护。</Typography.Text>}
  </Card>;
}
