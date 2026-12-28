import {
  Alert,
  Button,
  Card,
  Checkbox,
  Col,
  Drawer,
  Flex,
  Progress,
  Row,
  Segmented,
  Space,
  Statistic,
  Steps,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { Link } from '@umijs/max';
import React, { useEffect, useMemo, useState } from 'react';
import { active, displayTime, online, type Device, type Run, type Workspace as WorkspaceData } from '../../api';
import {
  canUseDeviceLiveScreen,
  classifyDeviceState,
  fetchSchedulesSummary,
  fetchSuccessRate,
  getDeviceIssueGuidance,
  type ScheduleSummary,
  type SuccessRateResponse,
} from './consoleApi';
import { HubEmptyState, MetaText } from './feedback';
import { ACTION_ICONS, StatusTag } from './icons';
import {
  loadOverviewSections,
  moveOverviewSection,
  resetOverviewSections,
  toggleOverviewSection,
  type OverviewSectionConfig,
  type OverviewSectionId,
} from './navigationStore';
import { formatPercent, type DeviceStateKey } from './terminology';

const ONBOARDING_DISMISSED_KEY = 'autohub-onboarding-dismissed-v1';

export default function OverviewDashboard({
  data,
  onOpenRun,
  onOpenDevice,
  onOpenPair,
  onOpenPreview,
  onManageTasks,
  onOpenDeviceLogs,
  onStopRun,
  onResetLogFilters,
  onNotifyUndo,
}: {
  data: WorkspaceData;
  onOpenRun: (runId: string) => void;
  onOpenDevice: (deviceId: string) => void;
  onOpenPair: () => void;
  onOpenPreview: (device: Device) => void;
  onManageTasks: (deviceId: string) => void;
  onOpenDeviceLogs: (deviceId: string, status?: string) => void;
  onStopRun: (run: Run, force?: boolean) => void;
  onResetLogFilters: () => void;
  onNotifyUndo?: (label: string, undo: () => void) => void;
}) {
  const [sections, setSections] = useState<OverviewSectionConfig[]>(loadOverviewSections);
  const [customizeOpen, setCustomizeOpen] = useState(false);
  const [deviceFilter, setDeviceFilter] = useState<string>('all');
  const [rateData, setRateData] = useState<SuccessRateResponse>();
  const [schedules, setSchedules] = useState<ScheduleSummary[]>([]);
  const [onboardingDismissed, setOnboardingDismissed] = useState(() => {
    try {
      return localStorage.getItem(ONBOARDING_DISMISSED_KEY) === '1';
    } catch {
      return false;
    }
  });

  useEffect(() => {
    const controller = new AbortController();
    void fetchSuccessRate({ period: '7d' }, controller.signal).then(setRateData).catch(() => {});
    void fetchSchedulesSummary(controller.signal).then(setSchedules).catch(() => {});
    return () => controller.abort();
  }, [data.runs.length]);

  const dismissOnboarding = (dismiss: boolean) => {
    setOnboardingDismissed(dismiss);
    try {
      if (dismiss) localStorage.setItem(ONBOARDING_DISMISSED_KEY, '1');
      else localStorage.removeItem(ONBOARDING_DISMISSED_KEY);
    } catch {
      // Ignore storage errors.
    }
  };

  // R01: Exceptions first — unconfirmed runs, failed runs, and device issues.
  const unconfirmedRuns = useMemo(() => data.runs.filter((r) => r.status === 'unconfirmed'), [data.runs]);
  const failedRuns = useMemo(() => data.runs.filter((r) => r.status === 'failed').slice(0, 5), [data.runs]);
  const activeRuns = useMemo(() => data.runs.filter(active), [data.runs]);

  const deviceEntries = useMemo(
    () =>
      data.devices.map((d) => {
        const state = classifyDeviceState(d, data.runs);
        const guidance = getDeviceIssueGuidance(d, state);
        return { device: d, state, guidance };
      }),
    [data.devices, data.runs],
  );

  const filteredDevices = useMemo(() => {
    if (deviceFilter === 'all') return deviceEntries;
    return deviceEntries.filter((entry) => entry.state === (deviceFilter as DeviceStateKey));
  }, [deviceEntries, deviceFilter]);

  const upcomingSchedules = useMemo(() => {
    return schedules
      .slice()
      .sort((a, b) => {
        if (a.enabled !== b.enabled) return a.enabled ? -1 : 1;
        return Date.parse(a.nextRunAt || '9999') - Date.parse(b.nextRunAt || '9999');
      })
      .slice(0, 6);
  }, [schedules]);

  // R14: Onboarding progress step.
  const onboardingStep = !data.devices.length ? 0 : !data.versions.length ? 1 : !data.runs.length ? 2 : 3;
  const showOnboarding = !onboardingDismissed && onboardingStep < 3;

  const handleToggleSection = (id: OverviewSectionId) => {
    const prev = sections;
    const next = toggleOverviewSection(sections, id);
    setSections(next);
    const target = prev.find((s) => s.id === id);
    if (target?.visible && onNotifyUndo) {
      onNotifyUndo(`已隐藏「${target.label}」区块`, () => {
        setSections(prev);
        toggleOverviewSection(next, id);
      });
    }
  };

  const renderSection = (section: OverviewSectionConfig) => {
    if (!section.visible) return null;

    switch (section.id) {
      case 'alerts': {
        const hasIssues = unconfirmedRuns.length > 0 || failedRuns.length > 0 || deviceEntries.some((d) => d.state === 'permission_issue');
        if (!hasIssues && data.devices.length > 0) return null;
        return (
          <Card key="alerts" title="异常与优先处理" extra={<Link to="/diagnostics">打开诊断中心</Link>}>
            <Flex vertical gap={10}>
              {!data.devices.length && (
                <Flex align="center" justify="space-between" gap={8} wrap>
                  <Typography.Text type="secondary">尚未配对设备，配对后即可下发任务。</Typography.Text>
                  <Button type="primary" size="small" onClick={onOpenPair}>配对设备</Button>
                </Flex>
              )}
              {unconfirmedRuns.map((run) => {
                const devName = data.devices.find((d) => d.id === run.deviceId)?.name ?? run.deviceId.slice(0, 8);
                return (
                  <button key={run.id} className="hub-run" onClick={() => onOpenRun(run.id)}>
                    <span>
                      <strong>{devName} · {run.items[0]?.name || run.id}</strong>
                      <small>状态待核实，已暂停新任务 · {displayTime(run.createdAt)}</small>
                    </span>
                    <Tag color="warning" style={{ margin: 0 }}>待核实</Tag>
                  </button>
                );
              })}
              {deviceEntries
                .filter((d) => d.state === 'permission_issue')
                .map(({ device, guidance }) => (
                  <button key={device.id} className="hub-run" onClick={() => onOpenDevice(device.id)}>
                    <span>
                      <strong>{device.name}</strong>
                      <small>{guidance?.summary || '执行权限未就绪'}</small>
                    </span>
                    <Tag color="warning" style={{ margin: 0 }}>权限异常</Tag>
                  </button>
                ))}
              {failedRuns.length > 0 && (
                <Flex vertical gap={6}>
                  <Typography.Text strong>近期失败记录（{failedRuns.length}）</Typography.Text>
                  {failedRuns.map((run) => {
                    const devName = data.devices.find((d) => d.id === run.deviceId)?.name ?? run.deviceId.slice(0, 8);
                    return (
                      <button key={run.id} className="hub-run" onClick={() => onOpenRun(run.id)}>
                        <span>
                          <strong>{run.items[0]?.name || run.id} · {devName}</strong>
                          <small>{displayTime(run.createdAt)}{run.hasFailureImage ? ' · 含失败现场截图' : ''}</small>
                        </span>
                        <StatusTag kind="run" status={run.status} short showTooltip={false} />
                      </button>
                    );
                  })}
                </Flex>
              )}
            </Flex>
          </Card>
        );
      }

      case 'metrics':
        return (
          <Row key="metrics" gutter={[16, 16]}>
            {[
              { title: '已配对设备', value: data.devices.length, to: '/devices' },
              { title: '在线设备', value: data.devices.filter(online).length, to: '/devices?online=1' },
              { title: '进行中任务', value: activeRuns.length, to: '/logs?active=1' },
              { title: '已发布插件', value: new Set(data.versions.map((v) => v.pluginId)).size, to: '/plugins' },
            ].map((item) => (
              <Col xs={12} lg={6} key={item.title}>
                <Card hoverable>
                  <Link to={item.to} onClick={onResetLogFilters}>
                    <Statistic title={item.title} value={item.value} />
                  </Link>
                </Card>
              </Col>
            ))}
          </Row>
        );

      case 'successRate':
        return (
          <Card
            key="successRate"
            title="近 7 天成功率"
            extra={<Link to="/diagnostics">完整分析</Link>}
          >
            {!rateData ? (
              <MetaText value="加载中…" />
            ) : (
              <Row gutter={[16, 12]} align="middle">
                <Col xs={12} md={6}>
                  <Statistic
                    title="终态成功率"
                    value={formatPercent(rateData.summary.successRate)}
                  />
                </Col>
                <Col xs={12} md={6}>
                  <Statistic title="有效样本" value={rateData.summary.denominator} />
                </Col>
                <Col xs={12} md={6}>
                  <Statistic title="成功 / 失败" value={`${rateData.summary.done} / ${rateData.summary.failed}`} />
                </Col>
                <Col xs={12} md={6}>
                  <MetaText value={`排除：停止 ${rateData.summary.stopped} · 运行中 ${rateData.summary.active} · 待核实 ${rateData.summary.unconfirmed}`} />
                </Col>
              </Row>
            )}
          </Card>
        );

      case 'upcoming':
        return (
          <Card key="upcoming" title="即将执行的定时计划" extra={<Link to="/schedules">管理计划</Link>}>
            {upcomingSchedules.length === 0 ? (
              <HubEmptyState
                kind="no_records"
                title="暂无定时计划"
                description="前往「定时计划」创建自动调度任务。"
                primaryAction={<Link to="/schedules"><Button size="small">前往定时计划</Button></Link>}
              />
            ) : (
              <Flex vertical gap={8}>
                {upcomingSchedules.map((sch) => {
                  const ids = Array.isArray(sch.deviceIds) && sch.deviceIds.length > 0
                    ? sch.deviceIds
                    : sch.deviceId
                      ? [sch.deviceId]
                      : [];
                  const devNames = ids.length > 0
                    ? ids.map((id) => data.devices.find((d) => d.id === id)?.name ?? id.slice(0, 8)).join('、')
                    : '未指定设备';
                  return (
                    <Flex key={sch.id} align="center" justify="space-between" wrap gap={8} style={{ paddingBlock: 4, borderBottom: '1px solid var(--hub-border-subtle)' }}>
                      <Flex vertical gap={2} style={{ minWidth: 0 }}>
                        <Space size={6} wrap>
                          <Typography.Text strong className="hub-long-text">{sch.name}</Typography.Text>
                          <Tag className="hub-long-text">{devNames}</Tag>
                          {!sch.enabled && <Tag color="default">已停用</Tag>}
                        </Space>
                        <MetaText
                          value={
                            !sch.enabled
                              ? `停用原因：${sch.pauseReason || sch.lastError || '手动停用或连续失败暂停'}`
                              : sch.nextRunAt
                                ? `下次执行：${displayTime(sch.nextRunAt)}`
                                : `规则：每日 ${sch.timeOfDay || '按计划触发'}`
                          }
                        />
                      </Flex>
                      <Link to="/schedules">查看</Link>
                    </Flex>
                  );
                })}
              </Flex>
            )}
          </Card>
        );

      case 'devices':
        return (
          <Card
            key="devices"
            title="设备概况与快捷入口"
            extra={<Link to="/devices">全部设备</Link>}
          >
            <Flex vertical gap={12}>
              {data.devices.length > 0 && (
                <div style={{ overflowX: 'auto', maxWidth: '100%' }}>
                  <Segmented
                    size="small"
                    aria-label="筛选设备状态"
                    value={deviceFilter}
                    onChange={(v) => setDeviceFilter(String(v))}
                    options={[
                      { label: `全部 (${deviceEntries.length})`, value: 'all' },
                      { label: '在线', value: 'online' },
                      { label: '忙碌', value: 'busy' },
                      { label: '离线', value: 'offline' },
                      { label: '待核实', value: 'unconfirmed' },
                      { label: '未知/异常', value: 'unknown' },
                    ]}
                  />
                </div>
              )}
              {filteredDevices.length === 0 ? (
                <HubEmptyState
                  kind={data.devices.length === 0 ? 'first_use' : 'no_match'}
                  title={data.devices.length === 0 ? '尚未配对设备' : '没有符合条件的设备'}
                  onResetFilters={data.devices.length > 0 ? () => setDeviceFilter('all') : undefined}
                  primaryAction={data.devices.length === 0 ? <Button type="primary" onClick={onOpenPair}>配对设备</Button> : undefined}
                />
              ) : (
                <Row gutter={[12, 12]}>
                  {filteredDevices.map(({ device, state, guidance }) => {
                    const screenCap = canUseDeviceLiveScreen(device);
                  return (
                    <Col xs={24} md={12} xl={8} key={device.id}>
                      <Card size="small">
                        <Flex vertical gap={8}>
                          <Flex justify="space-between" align="flex-start" gap={8}>
                            <Typography.Text strong className="hub-long-text">{device.name}</Typography.Text>
                            <StatusTag kind="device" status={state} short />
                          </Flex>
                          <MetaText value={`客户端 ${device.clientVersion || '未上报'} · 最近同步 ${displayTime(device.lastSeen)}`} />
                          {guidance && (
                            <Typography.Text type="warning" style={{ fontSize: 12 }}>
                              {guidance.summary}
                            </Typography.Text>
                          )}
                          <Space wrap size={6}>
                            <Button size="small" onClick={() => onOpenDevice(device.id)}>详情</Button>
                            <Button size="small" onClick={() => onManageTasks(device.id)}>任务</Button>
                            <Tooltip title={screenCap.reason || '查看实机画面'}>
                              <span>
                                <Button size="small" disabled={!screenCap.allowed} onClick={() => onOpenPreview(device)}>
                                  实机画面
                                </Button>
                              </span>
                            </Tooltip>
                            <Button size="small" onClick={() => onOpenDeviceLogs(device.id)}>日志</Button>
                          </Space>
                        </Flex>
                      </Card>
                    </Col>
                  );
                })}
              </Row>
            )}
            </Flex>
          </Card>
        );

      case 'recentRuns':
        return (
          <Row key="recentRuns" gutter={[16, 16]}>
            <Col xs={24} lg={12}>
              <Card title="当前运行进度" extra={<Link to="/logs?active=1">查看进行中</Link>}>
                {activeRuns.length === 0 ? (
                  <HubEmptyState kind="no_records" title="当前无正在执行的任务" description="可在「任务管理」中勾选并启动任务。" />
                ) : (
                  <Flex vertical gap={10}>
                    {activeRuns.map((run) => {
                      const devName = data.devices.find((d) => d.id === run.deviceId)?.name ?? run.deviceId.slice(0, 8);
                      const isStopping = run.status === 'stopping';
                      const isUnconfirmed = run.status === 'unconfirmed';
                      return (
                        <Card key={run.id} size="small">
                          <Flex vertical gap={6}>
                            <Flex justify="space-between" align="center" wrap gap={6}>
                              <Space size={6} wrap>
                                <Typography.Text strong>{run.items[0]?.name || run.id}</Typography.Text>
                                <Tag>{devName}</Tag>
                                <StatusTag kind="run" status={run.status} short />
                              </Space>
                              <Space size={6}>
                                <Button size="small" onClick={() => onOpenRun(run.id)}>详情</Button>
                                {!isUnconfirmed && (
                                  <Button
                                    size="small"
                                    danger
                                    disabled={isStopping}
                                    onClick={() => onStopRun(run, false)}
                                  >
                                    {isStopping ? '停止请求中' : '停止'}
                                  </Button>
                                )}
                              </Space>
                            </Flex>
                            <Progress
                              percent={run.progress}
                              size="small"
                              status="active"
                              format={(p) => (!p ? '进行中' : `${p}%`)}
                            />
                            <MetaText value={`步骤 ${run.currentItem || 0}/${run.items.length} · 启动于 ${displayTime(run.createdAt)}`} />
                          </Flex>
                        </Card>
                      );
                    })}
                  </Flex>
                )}
              </Card>
            </Col>
            <Col xs={24} lg={12}>
              <Card title="最近执行记录" extra={<Link to="/logs">全部记录</Link>}>
                {data.runs.length === 0 ? (
                  <HubEmptyState kind="no_records" title="暂无运行记录" description="首次执行任务后将在此展示最新记录。" />
                ) : (
                  data.runs.slice(0, 6).map((item) => (
                    <button key={item.id} className="hub-run" onClick={() => onOpenRun(item.id)}>
                      <span>
                        <strong>{item.items[0]?.name || item.id}</strong>
                        <small>{displayTime(item.createdAt)}</small>
                      </span>
                      <StatusTag kind="run" status={item.status} short showTooltip={false} />
                    </button>
                  ))
                )}
              </Card>
            </Col>
          </Row>
        );
    }
  };

  return (
    <Flex vertical gap="middle">
      <Flex wrap justify="space-between" align="center" gap={8}>
        <Space wrap size={8}>
          {onboardingDismissed && onboardingStep < 3 && (
            <Button size="small" onClick={() => dismissOnboarding(false)}>重新打开新手引导</Button>
          )}
        </Space>
        <Button size="small" onClick={() => setCustomizeOpen(true)}>自定义总览布局</Button>
      </Flex>

      {showOnboarding && (
        <Card
          size="small"
          title="快速上手 AutoHub"
          extra={<Button size="small" type="link" onClick={() => dismissOnboarding(true)}>跳过引导</Button>}
        >
          <Flex vertical gap={12}>
            <Steps
              size="small"
              current={onboardingStep}
              items={[
                { title: '配对设备', description: '生成配对码并绑定手机端' },
                { title: '准备插件', description: '创建节点流程或上传插件 ZIP' },
                { title: '执行首次任务', description: '在「任务管理」创建并派发任务' },
              ]}
            />
            <Space wrap>
              {onboardingStep === 0 && <Button type="primary" size="small" onClick={onOpenPair}>生成配对码</Button>}
              {onboardingStep === 1 && <Link to="/plugins"><Button type="primary" size="small">前往插件中心</Button></Link>}
              {onboardingStep === 2 && <Link to="/tasks"><Button type="primary" size="small">前往任务管理</Button></Link>}
            </Space>
          </Flex>
        </Card>
      )}

      {sections.map(renderSection)}

      <Drawer
        open={customizeOpen}
        title="自定义总览区块"
        onClose={() => setCustomizeOpen(false)}
        size={380}
        extra={
          <Button
            size="small"
            icon={ACTION_ICONS.undo}
            onClick={() => setSections(resetOverviewSections())}
          >
            恢复默认
          </Button>
        }
      >
        <Flex vertical gap={10}>
          <Typography.Text type="secondary">
            勾选需要显示的区块并调整排列顺序，设置会自动保存在本机浏览器。
          </Typography.Text>
          {sections.map((section, idx) => (
            <Card key={section.id} size="small">
              <Flex justify="space-between" align="center" gap={8}>
                <Checkbox checked={section.visible} onChange={() => handleToggleSection(section.id)}>
                  {section.label}
                </Checkbox>
                <Space size={4}>
                  <Button
                    size="small"
                    disabled={idx === 0}
                    aria-label={`上移${section.label}`}
                    onClick={() => setSections((prev) => moveOverviewSection(prev, section.id, -1))}
                  >
                    上移
                  </Button>
                  <Button
                    size="small"
                    disabled={idx === sections.length - 1}
                    aria-label={`下移${section.label}`}
                    onClick={() => setSections((prev) => moveOverviewSection(prev, section.id, 1))}
                  >
                    下移
                  </Button>
                </Space>
              </Flex>
            </Card>
          ))}
        </Flex>
      </Drawer>
    </Flex>
  );
}
