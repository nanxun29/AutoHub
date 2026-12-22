import {
  Alert,
  App,
  Button,
  Card,
  Col,
  Empty,
  Flex,
  Input,
  Modal,
  Popover,
  Progress,
  Row,
  Skeleton,
  Space,
  Tag,
  Typography,
  type FormInstance,
} from 'antd';
import React, { useCallback, useRef, useState } from 'react';
import { ACTION_ICONS } from './icons';
import {
  classifyErrorAdvice,
  EMPTY_STATE_DEFAULTS,
  formatDuration,
  sanitizeSensitiveText,
  searchGlossary,
  type EmptyStateKind,
} from './terminology';
import type { AggregatedError } from './feedbackStore';

// P07: Prevent double-submit on async buttons.
export function useSubmitGuard() {
  const busyRef = useRef(false);
  const [busy, setBusy] = useState(false);
  const run = useCallback(async <T,>(fn: () => Promise<T>): Promise<T | undefined> => {
    if (busyRef.current) return undefined;
    busyRef.current = true;
    setBusy(true);
    try {
      return await fn();
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  }, []);
  return { busy, run };
}

// X11: Scroll and focus the first invalid field while preserving user input.
export function scrollToFirstFormError(form: FormInstance, errorFields?: { name: (string | number)[] }[]) {
  const first = errorFields?.[0]?.name;
  if (first) {
    form.scrollToField(first, { behavior: 'smooth', block: 'center' });
  }
}

// P14: Structured skeleton matching actual dashboard/table layout during initial load.
export function WorkspaceSkeleton() {
  return (
    <Flex vertical gap={16} style={{ padding: 24, maxWidth: 1320, margin: '0 auto' }} aria-busy="true" aria-label="正在加载管理台">
      <Skeleton.Input active style={{ width: 220 }} />
      <Row gutter={[16, 16]}>
        {[0, 1, 2, 3].map((i) => (
          <Col xs={12} lg={6} key={i}>
            <Card>
              <Skeleton active paragraph={{ rows: 1 }} title={{ width: '50%' }} />
            </Card>
          </Col>
        ))}
      </Row>
      <Row gutter={[16, 16]}>
        <Col xs={24} xl={15}>
          <Card>
            <Skeleton active paragraph={{ rows: 5 }} />
          </Card>
        </Col>
        <Col xs={24} xl={9}>
          <Card>
            <Skeleton active paragraph={{ rows: 5 }} />
          </Card>
        </Col>
      </Row>
    </Flex>
  );
}

// V14, X12, F21: Unified empty state distinguishing first_use, no_records, no_match, no_permission, offline, error.
export function HubEmptyState({
  kind,
  title,
  description,
  primaryAction,
  onResetFilters,
  onRetry,
}: {
  kind: EmptyStateKind;
  title?: string;
  description?: string;
  primaryAction?: React.ReactNode;
  onResetFilters?: () => void;
  onRetry?: () => void;
}) {
  const defaults = EMPTY_STATE_DEFAULTS[kind];
  const desc = description === undefined ? defaults.description : description.trim();
  return (
    <Empty
      image={Empty.PRESENTED_IMAGE_SIMPLE}
      description={
        <Flex vertical gap={4} align="center">
          <Typography.Text strong>{title || defaults.title}</Typography.Text>
          {desc && (
            <Typography.Text type="secondary" style={{ maxWidth: 420 }}>
              {desc}
            </Typography.Text>
          )}
        </Flex>
      }
    >
      <Space wrap>
        {kind === 'no_match' && onResetFilters && (
          <Button onClick={onResetFilters}>清除筛选条件</Button>
        )}
        {kind === 'error' && onRetry && (
          <Button type="primary" icon={ACTION_ICONS.retry} onClick={onRetry}>
            重试
          </Button>
        )}
        {primaryAction}
      </Space>
    </Empty>
  );
}

// F22, V10, X02, X04, X07: Unified error display with sanitized raw reason, copy, retry, and locate actions.
export function UnifiedErrorPanel({
  error,
  status,
  count,
  lastAt,
  onRetry,
  onLocate,
  locateLabel = '定位问题',
  onDismiss,
}: {
  error: string;
  status?: number;
  count?: number;
  lastAt?: number;
  onRetry?: () => void;
  onLocate?: () => void;
  locateLabel?: string;
  onDismiss?: () => void;
}) {
  const { message } = App.useApp();
  const advice = classifyErrorAdvice(error, status);
  if (advice.transient) {
    return (
      <Flex role="status" wrap align="center" gap={8}>
        <span>{advice.title}</span>
        {onRetry && <Button size="small" type="link" onClick={onRetry}>重试</Button>}
        {onDismiss && <Button size="small" type="text" onClick={onDismiss}>关闭</Button>}
      </Flex>
    );
  }
  const copyDetails = () => {
    const payload = [
      `错误摘要：${advice.title}`,
      `原始原因：${advice.raw}`,
      count && count > 1 ? `累计次数：${count}` : '',
      lastAt ? `最近发生：${new Date(lastAt).toLocaleString('zh-CN', { hour12: false })}` : '',
    ]
      .filter(Boolean)
      .join('\n');
    if (navigator.clipboard) {
      void navigator.clipboard.writeText(payload).then(() => message.success('已复制脱敏错误详情'));
    }
  };

  return (
    <Alert
      type="error"
      showIcon
      closable={!!onDismiss}
      onClose={onDismiss}
      title={
        <Space wrap size={6}>
          <span>{advice.title}</span>
          {count && count > 1 ? <Tag color="red">重复 {count} 次</Tag> : null}
        </Space>
      }
      description={
        <Flex vertical gap={6}>
          <div className="hub-long-text">原因：{advice.cause}</div>
          <div className="hub-meta-text">影响：{advice.impact}</div>
          <ul style={{ margin: '2px 0 0', paddingLeft: 18 }}>
            {advice.steps.map((step, idx) => (
              <li key={idx}>{step}</li>
            ))}
          </ul>
          {advice.raw !== advice.cause && (
            <details>
              <summary className="hub-meta-text" style={{ cursor: 'pointer' }}>查看原始原因（已脱敏）</summary>
              <div className="hub-code-block" style={{ marginTop: 4 }}>{advice.raw}</div>
            </details>
          )}
          <Space wrap size={8} style={{ marginTop: 4 }}>
            {onRetry && (
              <Button size="small" type="primary" icon={ACTION_ICONS.retry} onClick={onRetry}>
                重试
              </Button>
            )}
            {onLocate && (
              <Button size="small" onClick={onLocate}>
                {locateLabel}
              </Button>
            )}
            <Button size="small" icon={ACTION_ICONS.copy} onClick={copyDetails}>
              复制错误详情
            </Button>
          </Space>
        </Flex>
      }
    />
  );
}

// X02: Aggregated error strip for multiple deduplicated errors.
export function ErrorAggregatorBanner({
  errors,
  onClearSource,
  onRetrySource,
}: {
  errors: AggregatedError[];
  onClearSource: (source: string) => void;
  onRetrySource?: (source: string) => void;
}) {
  if (!errors.length) return null;
  const latest = errors[0];
  return (
    <UnifiedErrorPanel
      error={sanitizeSensitiveText(latest.message)}
      count={latest.count}
      lastAt={latest.lastAt}
      onRetry={onRetrySource ? () => onRetrySource(latest.source) : undefined}
      onDismiss={() => onClearSource(latest.source)}
    />
  );
}

// X03 & V09: On-demand collapsible help near a technical field with optional copyable raw identifier.
export function InlineHelp({
  term,
  explanation,
  rawId,
}: {
  term: string;
  explanation: string;
  rawId?: string;
}) {
  return (
    <Space size={4} align="center">
      <span>{term}</span>
      <Popover
        trigger={['click', 'hover']}
        title={term}
        content={
          <Flex vertical gap={6} style={{ maxWidth: 280 }}>
            <Typography.Text style={{ fontSize: 13 }}>{explanation}</Typography.Text>
            {rawId && (
              <Typography.Text code copyable className="hub-long-text">
                {rawId}
              </Typography.Text>
            )}
          </Flex>
        }
      >
        <Button
          type="text"
          size="small"
          aria-label={`查看「${term}」说明`}
          icon={ACTION_ICONS.help}
          style={{ paddingInline: 4, minWidth: 24, height: 24 }}
        />
      </Popover>
    </Space>
  );
}

// X05: De-emphasized secondary metadata that remains inspectable and copyable.
export function MetaText({
  label,
  value,
  copyable = false,
}: {
  label?: string;
  value: string;
  copyable?: boolean;
}) {
  return (
    <span className="hub-meta-text">
      {label ? `${label}：` : null}
      <Typography.Text type="secondary" copyable={copyable} style={{ fontSize: 12 }} className="hub-long-text">
        {value}
      </Typography.Text>
    </span>
  );
}

// X06 & S09: Long-running task progress banner with last update time and cancel/stop control.
export function LongTaskBanner({
  title,
  percent,
  statusText,
  updatedAt,
  elapsedMs,
  canStop,
  stopping,
  onStop,
}: {
  title: string;
  percent: number;
  statusText: string;
  updatedAt: string;
  elapsedMs?: number;
  canStop?: boolean;
  stopping?: boolean;
  onStop?: () => void;
}) {
  return (
    <Card size="small">
      <Flex vertical gap={8}>
        <Flex align="center" justify="space-between" wrap gap={8}>
          <Space wrap size={8}>
            <Typography.Text strong>{title}</Typography.Text>
            <Tag color={stopping ? 'warning' : 'processing'}>{statusText}</Tag>
          </Space>
          {canStop && onStop && (
            <Button size="small" danger icon={ACTION_ICONS.stop} loading={stopping} disabled={stopping} onClick={onStop}>
              {stopping ? '停止请求中' : '停止执行'}
            </Button>
          )}
        </Flex>
        <Progress percent={percent} size="small" status="active" />
        <Flex wrap gap={12} className="hub-meta-text">
          <span>最后更新：{updatedAt}</span>
          {elapsedMs !== undefined && <span>已持续：{formatDuration(elapsedMs)}</span>}
        </Flex>
      </Flex>
    </Card>
  );
}

// V01: Searchable Glossary Modal accessible from Settings and Command Palette.
export function GlossaryModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const [keyword, setKeyword] = useState('');
  const items = searchGlossary(keyword);
  return (
    <Modal
      open={open}
      onCancel={onClose}
      footer={null}
      title="AutoHub 术语表"
      width={620}
      className="hub-modal-scroll"
      destroyOnHidden
    >
      <Flex vertical gap={12}>
        <Input.Search
          allowClear
          placeholder="搜索术语、状态或概念，例如：强停、配对、Pipeline"
          aria-label="搜索术语表"
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
        />
        {items.length === 0 ? (
          <HubEmptyState kind="no_match" onResetFilters={() => setKeyword('')} />
        ) : (
          <Flex vertical gap={8}>
            {items.map((item) => (
              <Card key={item.term} size="small">
                <Flex vertical gap={4}>
                  <Space wrap size={6}>
                    <Typography.Text strong>{item.term}</Typography.Text>
                    <Tag>{item.category}</Tag>
                    {item.aliases?.map((alias) => (
                      <Typography.Text key={alias} type="secondary" style={{ fontSize: 12 }}>
                        又称：{alias}
                      </Typography.Text>
                    ))}
                  </Space>
                  <Typography.Text style={{ fontSize: 13 }}>{item.definition}</Typography.Text>
                  {item.example && (
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      示例：<Typography.Text code>{item.example}</Typography.Text>
                    </Typography.Text>
                  )}
                </Flex>
              </Card>
            ))}
          </Flex>
        )}
      </Flex>
    </Modal>
  );
}
