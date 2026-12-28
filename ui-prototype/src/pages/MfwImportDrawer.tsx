import { GithubOutlined, InboxOutlined } from '@ant-design/icons';
import { App, Button, Drawer, Flex, Form, Input, Progress, Segmented, Select, Typography, Upload } from 'antd';
import type { UploadFile } from 'antd';
import React, { useState } from 'react';
import { api, json } from '../api';
import { uploadFileChunked } from '../chunkedUpload';

type PrepareResult = {
  importToken: string;
  pluginId: string;
  name: string;
  version: string;
  githubUrl?: string;
  ref?: string;
  hasAgent: boolean;
  agentFileCount: number;
  taskCount: number;
  imageCount: number;
};

export default function MfwImportDrawer({
  open,
  onClose,
  onReady,
}: {
  open: boolean;
  onClose: () => void;
  onReady: (res: PrepareResult, goal: string, displayMode: string) => void;
}) {
  const { message } = App.useApp();
  const [sourceType, setSourceType] = useState<'github' | 'zip'>('github');
  const [githubUrl, setGithubUrl] = useState('');
  const [ref, setRef] = useState('');
  const [fileList, setFileList] = useState<UploadFile[]>([]);
  const [pluginId, setPluginId] = useState('');
  const [name, setName] = useState('');
  const [scope, setScope] = useState<'all' | 'daily' | 'custom'>('all');
  const [customGoal, setCustomGoal] = useState('');
  const [displayMode, setDisplayMode] = useState<'force_16_9' | 'widescreen_roi' | 'none'>('force_16_9');
  const [submitting, setSubmitting] = useState(false);
  const [uploadPercent, setUploadPercent] = useState<number | null>(null);

  const reset = () => {
    setGithubUrl('');
    setRef('');
    setFileList([]);
    setPluginId('');
    setName('');
    setScope('all');
    setCustomGoal('');
    setDisplayMode('force_16_9');
    setUploadPercent(null);
  };

  const handleSubmit = async () => {
    if (sourceType === 'github' && !githubUrl.trim()) {
      message.warning('请输入 GitHub 仓库地址（如 https://github.com/duorua/narutomobile）');
      return;
    }
    if (sourceType === 'zip' && fileList.length === 0) {
      message.warning('请选择 MFW 项目的 ZIP 压缩包');
      return;
    }
    setSubmitting(true);
    try {
      let res: PrepareResult;
      if (sourceType === 'github') {
        res = await api<PrepareResult>(
          '/plugins/import-mfw/prepare',
          json('POST', {
            githubUrl: githubUrl.trim(),
            ref: ref.trim() || undefined,
            pluginId: pluginId.trim() || undefined,
            name: name.trim() || undefined,
          }),
        );
      } else {
        const raw = fileList[0]?.originFileObj;
        if (!raw) {
          message.warning('无法读取选中的 ZIP 文件');
          return;
        }
        setUploadPercent(0);
        const { uploadId } = await uploadFileChunked(raw, {
          onProgress: (pct) => setUploadPercent(pct),
        });
        res = await api<PrepareResult>(
          '/plugins/import-mfw/prepare',
          json('POST', {
            uploadId,
            pluginId: pluginId.trim() || undefined,
            name: name.trim() || undefined,
          }),
        );
      }
      const goal =
        scope === 'daily'
          ? '优先导入日常任务分组并生成子流程与节点'
          : scope === 'custom' && customGoal.trim()
            ? customGoal.trim()
            : '导入全部可用任务，按分组生成子流程与主画布节点';
      reset();
      onReady(res, goal, displayMode);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '解析 MFW 项目失败');
    } finally {
      setSubmitting(false);
      setUploadPercent(null);
    }
  };

  return (
    <Drawer
      title="导入第三方 MaaFramework 项目"
      open={open}
      width={460}
      destroyOnClose
      onClose={() => {
        if (!submitting) onClose();
      }}
      footer={
        <Flex justify="end" gap={8}>
          <Button disabled={submitting} onClick={onClose}>
            取消
          </Button>
          <Button type="primary" loading={submitting} onClick={() => void handleSubmit()}>
            解析并进入编辑器
          </Button>
        </Flex>
      }
    >
      <Flex vertical gap={16}>
        <Typography.Text type="secondary" style={{ fontSize: 13 }}>
          解析完成后将直接打开节点编辑器并启动 AI 转换会话，实时在画布上生成子流程、节点、模板图与 Python Agent 配置。
        </Typography.Text>

        <Segmented
          block
          value={sourceType}
          onChange={(v) => setSourceType(v as 'github' | 'zip')}
          options={[
            { label: 'GitHub 仓库', value: 'github', icon: <GithubOutlined /> },
            { label: '本地 ZIP 包', value: 'zip', icon: <InboxOutlined /> },
          ]}
        />

        <Form layout="vertical" component="div" disabled={submitting}>
          {sourceType === 'github' ? (
            <>
              <Form.Item label="GitHub 仓库地址" required style={{ marginBottom: 12 }}>
                <Input
                  placeholder="https://github.com/duorua/narutomobile"
                  value={githubUrl}
                  onChange={(e) => setGithubUrl(e.target.value)}
                  onPressEnter={() => void handleSubmit()}
                />
              </Form.Item>
              <Form.Item label="分支或标签（可选）" style={{ marginBottom: 12 }}>
                <Input
                  placeholder="留空自动识别 main / master"
                  value={ref}
                  onChange={(e) => setRef(e.target.value)}
                />
              </Form.Item>
            </>
          ) : (
            <Form.Item label="MFW 项目 ZIP 压缩包" required style={{ marginBottom: 12 }}>
              <Upload.Dragger
                accept=".zip"
                maxCount={1}
                fileList={fileList}
                beforeUpload={() => false}
                onChange={({ fileList: next }) => setFileList(next.slice(-1))}
              >
                <p className="ant-upload-drag-icon">
                  <InboxOutlined />
                </p>
                <p className="ant-upload-text">点击或拖拽 MFW 项目 .zip 到此处</p>
                <p className="ant-upload-hint">支持包含 interface.json、resource/pipeline、image 与 agent/ 的压缩包</p>
              </Upload.Dragger>
              {uploadPercent !== null && (
                <Progress percent={uploadPercent} size="small" status="active" style={{ marginTop: 8 }} />
              )}
            </Form.Item>
          )}

          <Form.Item label="导入范围" style={{ marginBottom: 12 }}>
            <Select
              value={scope}
              onChange={(v) => setScope(v)}
              options={[
                { value: 'all', label: '全部任务（按分组实时生成）' },
                { value: 'daily', label: '仅日常任务' },
                { value: 'custom', label: '自定义转换要求' },
              ]}
            />
          </Form.Item>

          {scope === 'custom' && (
            <Form.Item label="转换要求" style={{ marginBottom: 12 }}>
              <Input.TextArea
                rows={2}
                placeholder="例如：只导入登录、签到和丰饶之间，跳过决斗场"
                value={customGoal}
                onChange={(e) => setCustomGoal(e.target.value)}
              />
            </Form.Item>
          )}

          <Form.Item label="分辨率与方向适配" style={{ marginBottom: 12 }}>
            <Select
              value={displayMode}
              onChange={(v) => setDisplayMode(v)}
              options={[
                { value: 'force_16_9', label: '16:9 横屏虚拟分辨率（720×1280，运行结束自动恢复）' },
                { value: 'widescreen_roi', label: '宽屏放宽 ROI（不改分辨率，自动移除硬编码 ROI）' },
                { value: 'none', label: '不调整分辨率（保持原样）' },
              ]}
            />
          </Form.Item>

          <Flex gap={12}>
            <Form.Item label="插件标识（可选）" style={{ flex: 1, marginBottom: 0 }}>
              <Input
                placeholder="默认按仓库名生成"
                value={pluginId}
                onChange={(e) => setPluginId(e.target.value)}
              />
            </Form.Item>
            <Form.Item label="插件名称（可选）" style={{ flex: 1, marginBottom: 0 }}>
              <Input
                placeholder="默认读取项目名"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Form.Item>
          </Flex>
        </Form>
      </Flex>
    </Drawer>
  );
}
