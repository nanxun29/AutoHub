import { Alert, Button, Card, Col, Flex, Row, Segmented, Select, Space, Statistic, Table, Tabs, Tag, Tooltip, Typography } from 'antd';
import React, { useCallback, useEffect, useState } from 'react';
import { displayTime, type Device, type Workspace as WorkspaceData } from '../../api';
import {
  canUseDeviceLiveScreen,
  fetchDiagnosticsOverview,
  fetchPerformanceMetrics,
  fetchSuccessRate,
  type DiagnosticsOverviewResponse,
  type MetricValue,
  type PerformanceResponse,
  type SuccessRateBucket,
  type SuccessRateResponse,
} from './consoleApi';
import { HubEmptyState, MetaText, UnifiedErrorPanel } from './feedback';
import { ACTION_ICONS, StatusTag } from './icons';
import { formatBytes, formatDuration, formatPercent } from './terminology';

function MetricCard({
  title,
  metric,
}: {
  title: string;
  metric: MetricValue;
}) {
  if (!metric.available) {
    return (
      <Card size="small" title={title}>
        <Flex vertical gap={6}>
          <Tag>不可用</Tag>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {metric.reason || '当前数据源未提供该指标'}
          </Typography.Text>
        </Flex>
      </Card>
    );
  }
  return (
    <Card size="small" title={title} extra={<MetaText value={`样本 ${metric.sampleCount} 条`} />}>
      <Row gutter={[12, 8]}>
        <Col span={12}>
          <Statistic title="平均值" value={formatDuration(metric.avgMs)} />
        </Col>
        <Col span={12}>
          <Statistic title="P95" value={formatDuration(metric.p95Ms)} />
        </Col>
        <Col span={12}>
          <MetaText label="中位数 P50" value={formatDuration(metric.p50Ms)} />
        </Col>
        <Col span={12}>
          <MetaText label="最大值" value={formatDuration(metric.maxMs)} />
        </Col>
      </Row>
    </Card>
  );
}

export default function DiagnosticsCenter({
  data,
  initialDeviceId,
  onOpenRun,
  onOpenDevice,
  onOpenPreview,
}: {
  data: WorkspaceData;
  initialDeviceId?: string;
  onOpenRun: (runId: string) => void;
  onOpenDevice: (deviceId: string) => void;
  onOpenPreview: (device: Device) => void;
}) {
  const [period, setPeriod] = useState<string>('7d');
  const [deviceId, setDeviceId] = useState<string | undefined>(initialDeviceId);
  const [pluginId, setPluginId] = useState<string | undefined>();

  const [rateData, setRateData] = useState<SuccessRateResponse>();
  const [rateLoading, setRateLoading] = useState(false);
  const [rateError, setRateError] = useState('');

  const [diagData, setDiagData] = useState<DiagnosticsOverviewResponse>();
  const [diagLoading, setDiagLoading] = useState(false);
  const [diagError, setDiagError] = useState('');

  const [perfData, setPerfData] = useState<PerformanceResponse>();
  const [perfLoading, setPerfLoading] = useState(false);
  const [perfError, setPerfError] = useState('');

  const loadAll = useCallback(async () => {
    const controller = new AbortController();
    setRateLoading(true);
    setDiagLoading(true);
    setPerfLoading(true);

    await Promise.all([
      fetchSuccessRate({ period, device: deviceId, plugin: pluginId }, controller.signal)
        .then((res) => { setRateData(res); setRateError(''); })
        .catch((err) => { setRateError((err as Error).message); })
        .finally(() => setRateLoading(false)),
      fetchDiagnosticsOverview(deviceId, controller.signal)
        .then((res) => { setDiagData(res); setDiagError(''); })
        .catch((err) => { setDiagError((err as Error).message); })
        .finally(() => setDiagLoading(false)),
      fetchPerformanceMetrics({ period: period === 'all' ? '30d' : period, device: deviceId }, controller.signal)
        .then((res) => { setPerfData(res); setPerfError(''); })
        .catch((err) => { setPerfError((err as Error).message); })
        .finally(() => setPerfLoading(false)),
    ]);
  }, [period, deviceId, pluginId]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const bucketColumns = [
    { title: '对象', dataIndex: 'label', render: (v: string) => <span className="hub-long-text">{v}</span> },
    {
      title: '成功率',
      dataIndex: 'successRate',
      render: (v: number | null, r: SuccessRateBucket) => (
        <Space size={6}>
          <strong>{formatPercent(v)}</strong>
          <MetaText value={`(${r.done}/${r.denominator})`} />
        </Space>
      ),
    },
    { title: '成功', dataIndex: 'done' },
    { title: '失败', dataIndex: 'failed' },
    { title: '已停止（排除）', dataIndex: 'stopped' },
    { title: '运行中/待核实（排除）', render: (_: unknown, r: SuccessRateBucket) => r.active + r.unconfirmed + r.unknown },
    { title: '总计', dataIndex: 'total' },
  ];

  return (
    <Flex vertical gap="middle">
      <Card size="small">
        <Flex wrap align="center" justify="space-between" gap={10}>
          <Space wrap>
            <Segmented
              aria-label="统计周期"
              value={period}
              onChange={(val) => setPeriod(String(val))}
              options={[
                { label: '近 24 小时', value: '24h' },
                { label: '近 7 天', value: '7d' },
                { label: '近 30 天', value: '30d' },
                { label: '全部周期', value: 'all' },
              ]}
            />
            <Select
              allowClear
              placeholder="按设备筛选"
              aria-label="按设备筛选"
              style={{ width: 180 }}
              value={deviceId}
              onChange={setDeviceId}
              options={data.devices.map((d) => ({ value: d.id, label: d.name }))}
            />
            <Select
              allowClear
              placeholder="按插件筛选"
              aria-label="按插件筛选"
              style={{ width: 180 }}
              value={pluginId}
              onChange={setPluginId}
              options={data.plugins.map((p) => ({ value: p.id, label: p.draft.name || p.id }))}
            />
          </Space>
          <Button icon={ACTION_ICONS.refresh} loading={rateLoading || diagLoading || perfLoading} onClick={() => void loadAll()}>
            刷新采集
          </Button>
        </Flex>
      </Card>

      <Tabs
        defaultActiveKey="diagnostics"
        items={[
          {
            key: 'diagnostics',
            label: `诊断中心${diagData && diagData.issueCount > 0 ? `（${diagData.issueCount} 项异常）` : ''}`,
            children: (
              <Flex vertical gap="middle">
                {diagError && <UnifiedErrorPanel error={diagError} onRetry={() => void loadAll()} />}
                {diagData && (
                  <Flex wrap justify="space-between" align="center" gap={8}>
                    <MetaText label="采集时间" value={displayTime(diagData.collectedAt)} />
                    <MetaText value={`共 ${diagData.deviceCount} 台设备，其中 ${diagData.issueCount} 台存在异常或待核实项`} />
                  </Flex>
                )}
                <Card title="设备健康与权限诊断" loading={diagLoading && !diagData}>
                  {diagData && diagData.devices.length === 0 ? (
                    <HubEmptyState kind={deviceId ? 'no_match' : 'first_use'} onResetFilters={deviceId ? () => setDeviceId(undefined) : undefined} />
                  ) : (
                    <Table
                      rowKey="deviceId"
                      size="small"
                      pagination={false}
                      scroll={{ x: 860 }}
                      dataSource={diagData?.devices ?? []}
                      columns={[
                        {
                          title: '设备',
                          render: (_, item) => (
                            <Flex vertical gap={2} align="flex-start">
                              <Button
                                type="link"
                                style={{ padding: 0, height: 'auto', textAlign: 'left', justifyContent: 'flex-start', whiteSpace: 'normal' }}
                                onClick={() => onOpenDevice(item.deviceId)}
                              >
                                <span className="hub-long-text">{item.name}</span>
                              </Button>
                              <MetaText value={`版本 ${item.clientVersion || '未上报'}`} />
                            </Flex>
                          ),
                        },
                        { title: '状态', render: (_, item) => <StatusTag kind="device" status={item.state} /> },
                        {
                          title: '健康与权限',
                          render: (_, item) =>
                            item.health ? (
                              <Space wrap size={4}>
                                <Tag>{item.health.controller} · {item.health.authorization}</Tag>
                                <Tag>{item.health.battery >= 0 ? `电量 ${item.health.battery}%` : '电量未知'}</Tag>
                                <Tag>可用 {formatBytes(item.health.freeBytes)}</Tag>
                              </Space>
                            ) : (
                              <MetaText value="暂无近期报告" />
                            ),
                        },
                        {
                          title: '诊断发现与建议',
                          render: (_, item) =>
                            item.issues.length === 0 ? (
                              <Typography.Text type="secondary">未发现异常</Typography.Text>
                            ) : (
                              <Flex vertical gap={4}>
                                {item.issues.map((iss, idx) => (
                                  <Typography.Text key={idx} type="warning" style={{ fontSize: 12 }}>
                                    • {iss}
                                  </Typography.Text>
                                ))}
                                {item.checkSteps.length > 0 && (
                                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                                    排查：{item.checkSteps.join('；')}
                                  </Typography.Text>
                                )}
                              </Flex>
                            ),
                        },
                        {
                          title: '操作',
                          render: (_, item) => {
                            const dev = data.devices.find((d) => d.id === item.deviceId);
                            const cap = dev ? canUseDeviceLiveScreen(dev) : { allowed: false, reason: '设备不可用' };
                            return (
                              <Space size={4} wrap>
                                {dev && (
                                  <Tooltip title={cap.reason || '查看实机画面'}>
                                    <span>
                                      <Button size="small" disabled={!cap.allowed} onClick={() => onOpenPreview(dev)}>
                                        实机画面
                                      </Button>
                                    </span>
                                  </Tooltip>
                                )}
                                {item.lastFailureRunId && (
                                  <Button size="small" onClick={() => onOpenRun(item.lastFailureRunId!)}>
                                    最近失败
                                  </Button>
                                )}
                              </Space>
                            );
                          },
                        },
                      ]}
                    />
                  )}
                </Card>

                <Card title="近 7 天失败与待核实记录" loading={diagLoading && !diagData}>
                  {diagData && diagData.recentFailures.length === 0 ? (
                    <HubEmptyState kind="no_records" title="近期无失败或待核实记录" description="所有设备近期运行平稳。" />
                  ) : (
                    <Table
                      rowKey="runId"
                      size="small"
                      pagination={{ pageSize: 10 }}
                      scroll={{ x: 760 }}
                      dataSource={diagData?.recentFailures ?? []}
                      columns={[
                        { title: '设备', dataIndex: 'deviceName' },
                        { title: '任务', dataIndex: 'taskName', render: (v: string) => <span className="hub-long-text">{v}</span> },
                        { title: '状态', render: (_, r) => <StatusTag kind="run" status={r.status} short /> },
                        {
                          title: '最后消息（已脱敏）',
                          dataIndex: 'lastMessage',
                          render: (v: string) => <span className="hub-long-text">{v || '暂无日志消息'}</span>,
                        },
                        { title: '时间', dataIndex: 'createdAt', render: (v: string) => displayTime(v) },
                        {
                          title: '排查',
                          render: (_, r) => (
                            <Space size={4}>
                              <Button size="small" type="link" onClick={() => onOpenRun(r.runId)}>
                                {r.hasFailureImage ? '查看截图与日志' : '查看详情'}
                              </Button>
                            </Space>
                          ),
                        },
                      ]}
                    />
                  )}
                </Card>
              </Flex>
            ),
          },
          {
            key: 'success-rate',
            label: '成功率分析',
            children: (
              <Flex vertical gap="middle">
                {rateError && <UnifiedErrorPanel error={rateError} onRetry={() => void loadAll()} />}
                {rateData && (
                  <>
                    <Alert
                      type="info"
                      showIcon
                      title="统计口径（全量终态统计，非仅当前页）"
                      description={`${rateData.formula} 采集时间：${displayTime(rateData.collectedAt)}`}
                    />
                    <Row gutter={[16, 16]}>
                      <Col xs={12} md={6}>
                        <Card size="small">
                          <Statistic
                            title="终态成功率"
                            value={formatPercent(rateData.summary.successRate)}
                            suffix={
                              <Tooltip title="分母 = 成功数 + 失败数">
                                <span className="hub-meta-text"> ({rateData.summary.done}/{rateData.summary.denominator})</span>
                              </Tooltip>
                            }
                          />
                        </Card>
                      </Col>
                      <Col xs={12} md={6}>
                        <Card size="small">
                          <Statistic title="成功 / 失败" value={`${rateData.summary.done} / ${rateData.summary.failed}`} />
                        </Card>
                      </Col>
                      <Col xs={12} md={6}>
                        <Card size="small">
                          <Statistic title="已停止（排除）" value={rateData.summary.stopped} />
                        </Card>
                      </Col>
                      <Col xs={12} md={6}>
                        <Card size="small">
                          <Statistic
                            title="运行中 / 待核实 / 未知"
                            value={`${rateData.summary.active} / ${rateData.summary.unconfirmed} / ${rateData.summary.unknown}`}
                          />
                        </Card>
                      </Col>
                    </Row>
                    <Card title="按设备统计" loading={rateLoading && !rateData}>
                      {rateData.byDevice.length === 0 ? (
                        <HubEmptyState kind="no_records" description="所选周期和筛选条件下暂无执行记录。" />
                      ) : (
                        <Table rowKey="key" size="small" pagination={false} scroll={{ x: 640 }} dataSource={rateData.byDevice} columns={bucketColumns} />
                      )}
                    </Card>
                    <Card title="按插件统计" loading={rateLoading && !rateData}>
                      {rateData.byPlugin.length === 0 ? (
                        <HubEmptyState kind="no_records" description="所选周期和筛选条件下暂无插件统计样本。" />
                      ) : (
                        <Table rowKey="key" size="small" pagination={false} scroll={{ x: 640 }} dataSource={rateData.byPlugin} columns={bucketColumns} />
                      )}
                    </Card>
                  </>
                )}
              </Flex>
            ),
          },
          {
            key: 'performance',
            label: '性能监控',
            children: (
              <Flex vertical gap="middle">
                {perfError && <UnifiedErrorPanel error={perfError} onRetry={() => void loadAll()} />}
                {perfData && (
                  <>
                    <Flex wrap justify="space-between" align="center" gap={8}>
                      <Space wrap size={8}>
                        <MetaText label="采集时间" value={displayTime(perfData.collectedAt)} />
                        <Tag>{perfData.cached ? `节流缓存（最短 ${perfData.minIntervalSec} 秒）` : '实时采样'}</Tag>
                      </Space>
                      <MetaText value="未上报的底层硬件指标会明确标记为不可用，不虚构数值。" />
                    </Flex>
                    <Row gutter={[16, 16]}>
                      <Col xs={12} md={6}>
                        <Card size="small"><Statistic title="在线设备" value={`${perfData.onlineDevices} / ${perfData.totalDevices}`} /></Card>
                      </Col>
                      <Col xs={12} md={6}>
                        <Card size="small"><Statistic title="进行中任务" value={perfData.activeRuns} /></Card>
                      </Col>
                      <Col xs={12} md={6}>
                        <Card size="small"><Statistic title="排队深度" value={perfData.queuedRuns} /></Card>
                      </Col>
                      <Col xs={12} md={6}>
                        <Card size="small"><Statistic title="统计周期" value={perfData.period} /></Card>
                      </Col>
                    </Row>
                    <Row gutter={[16, 16]}>
                      <Col xs={24} md={12}>
                        <MetricCard title="任务总耗时（已结束样本）" metric={perfData.runDuration} />
                      </Col>
                      <Col xs={24} md={12}>
                        <MetricCard title="首条事件回报延迟" metric={perfData.firstEventLatency} />
                      </Col>
                      <Col xs={24} md={12}>
                        <MetricCard title="设备 CPU 占用" metric={perfData.deviceCpu} />
                      </Col>
                      <Col xs={24} md={12}>
                        <MetricCard title="设备内存占用" metric={perfData.deviceMemory} />
                      </Col>
                    </Row>
                  </>
                )}
              </Flex>
            ),
          },
        ]}
      />
    </Flex>
  );
}
