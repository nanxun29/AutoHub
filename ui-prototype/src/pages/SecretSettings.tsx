import { Alert, Button, Drawer, Flex, Form, Input, Popconfirm, Space, Switch, Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { api, displayTime, json } from '../api';

export type GlobalSecretItem = {
  name: string;
  value?: string;
  hasValue: boolean;
  valueHint?: string;
  isSecret: boolean;
  description: string;
  updatedAt: string;
};

type SecretForm = {
  name: string;
  value?: string;
  isSecret: boolean;
  description?: string;
};

export default function SecretSettings() {
  const [rows, setRows] = useState<GlobalSecretItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [editing, setEditing] = useState<GlobalSecretItem | 'new'>();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [form] = Form.useForm<SecretForm>();

  async function refresh() {
    setLoading(true);
    try {
      const res = await api<{ secrets: GlobalSecretItem[] }>('/secrets');
      setRows(res.secrets ?? []);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void refresh();
  }, []);

  function open(item: GlobalSecretItem | 'new') {
    setError('');
    setEditing(item);
    form.resetFields();
    if (item === 'new') {
      form.setFieldsValue({ isSecret: true, description: '' });
    } else {
      form.setFieldsValue({
        name: item.name,
        value: item.isSecret ? '' : (item.value ?? ''),
        isSecret: item.isSecret,
        description: item.description,
      });
    }
  }

  async function save(values: SecretForm) {
    setSaving(true);
    setError('');
    try {
      const isEdit = editing && editing !== 'new';
      const path = isEdit ? `/secrets/${encodeURIComponent(editing.name)}` : '/secrets';
      await api(path, json(isEdit ? 'PUT' : 'POST', {
        name: values.name.trim(),
        value: values.value ?? '',
        isSecret: values.isSecret,
        description: values.description?.trim() ?? '',
      }));
      setEditing(undefined);
      setNotice(isEdit ? `已更新「${editing.name}」` : `已新增「${values.name.trim()}」`);
      await refresh();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <Flex vertical gap="middle">
      {error && !editing && <Alert closable type="error" title={error} onClose={() => setError('')} />}
      {notice && <Alert closable type="success" title={notice} onClose={() => setNotice('')} />}
      <Flex gap={8} wrap>
        <Button type="primary" onClick={() => open('new')}>新增凭据 / 变量</Button>
        <Button onClick={() => void refresh()} loading={loading}>刷新</Button>
      </Flex>
      <Table<GlobalSecretItem>
        rowKey="name"
        loading={loading}
        pagination={false}
        dataSource={rows}
        scroll={{ x: 680 }}
        locale={{ emptyText: '暂无全局凭据或变量' }}
        columns={[
          {
            title: '变量名与引用',
            dataIndex: 'name',
            render: (name: string) => (
              <Flex vertical gap={2}>
                <Typography.Text strong>{name}</Typography.Text>
                <Typography.Text copyable code style={{ fontSize: 12 }}>
                  {`{{secret.${name}}}`}
                </Typography.Text>
              </Flex>
            ),
          },
          {
            title: '类型',
            dataIndex: 'isSecret',
            width: 110,
            render: (isSecret: boolean) => (
              <Tag color={isSecret ? 'purple' : 'blue'}>{isSecret ? '敏感凭据' : '普通变量'}</Tag>
            ),
          },
          {
            title: '值 / 脱敏预览',
            render: (_, r) => (
              r.isSecret
                ? <Typography.Text type="secondary" code>{r.valueHint || '****'}</Typography.Text>
                : <Typography.Text code>{r.value || ''}</Typography.Text>
            ),
          },
          {
            title: '说明',
            dataIndex: 'description',
            render: (desc: string) => desc || <Typography.Text type="secondary">—</Typography.Text>,
          },
          {
            title: '更新时间',
            dataIndex: 'updatedAt',
            width: 170,
            render: (t: string) => displayTime(t),
          },
          {
            title: '操作',
            width: 140,
            render: (_, r) => (
              <Space>
                <Button type="link" onClick={() => open(r)}>编辑</Button>
                <Popconfirm
                  title={`删除「${r.name}」？引用该变量的流程将无法替换。`}
                  okText="删除"
                  okButtonProps={{ danger: true }}
                  onConfirm={async () => {
                    try {
                      await api(`/secrets/${encodeURIComponent(r.name)}`, { method: 'DELETE' });
                      setNotice(`已删除「${r.name}」`);
                      await refresh();
                    } catch (e) {
                      setError((e as Error).message);
                    }
                  }}
                >
                  <Button type="link" danger>删除</Button>
                </Popconfirm>
              </Space>
            ),
          },
        ]}
      />
      <Drawer
        title={editing === 'new' ? '新增凭据 / 变量' : `编辑「${editing?.name ?? ''}」`}
        open={!!editing}
        forceRender
        size={540}
        onClose={() => setEditing(undefined)}
        footer={
          <Flex justify="end">
            <Space>
              <Button onClick={() => setEditing(undefined)}>取消</Button>
              <Button type="primary" loading={saving} onClick={() => form.submit()}>保存</Button>
            </Space>
          </Flex>
        }
      >
        {error && editing && <Alert type="error" title={error} style={{ marginBottom: 12 }} />}
        <Form form={form} layout="vertical" onFinish={(v) => void save(v)}>
          <Form.Item
            name="name"
            label="变量名"
            rules={[
              { required: true, message: '请输入变量名' },
              { pattern: /^[A-Za-z_][A-Za-z0-9_]{0,63}$/, message: '须以字母或下划线开头，仅含字母、数字和下划线' },
            ]}
          >
            <Input
              disabled={editing !== 'new'}
              placeholder="例如：unlock_pin 或 account_phone"
              maxLength={64}
            />
          </Form.Item>
          <Form.Item
            name="isSecret"
            label="敏感凭据（脱敏显示并在运行日志中自动打码）"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            noStyle
            shouldUpdate={(prev, cur) => prev.isSecret !== cur.isSecret}
          >
            {({ getFieldValue }) => {
              const isSecret = Boolean(getFieldValue('isSecret'));
              const isEdit = editing && editing !== 'new';
              return (
                <Form.Item
                  name="value"
                  label={isEdit && isSecret ? '新凭据值（留空则保持原值不变）' : '变量值'}
                  rules={isEdit && isSecret ? [] : [{ required: true, message: '请输入变量值' }]}
                >
                  {isSecret ? (
                    <Input.Password
                      placeholder={isEdit ? '留空保持原值不变' : '输入密码、PIN 或 Token'}
                      autoComplete="new-password"
                    />
                  ) : (
                    <Input.TextArea rows={2} placeholder="输入普通变量值" />
                  )}
                </Form.Item>
              );
            }}
          </Form.Item>
          <Form.Item name="description" label="说明（可选）">
            <Input maxLength={240} placeholder="例如：主力机锁屏密码" />
          </Form.Item>
        </Form>
      </Drawer>
    </Flex>
  );
}
