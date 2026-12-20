import {
  ApiOutlined,
  AppstoreOutlined,
  BellOutlined,
  CheckCircleOutlined,
  ClearOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  CopyOutlined,
  DashboardOutlined,
  DeleteOutlined,
  DesktopOutlined,
  DownloadOutlined,
  EditOutlined,
  ExclamationCircleOutlined,
  FileTextOutlined,
  FilterOutlined,
  MedicineBoxOutlined,
  MobileOutlined,
  MoonOutlined,
  PauseCircleOutlined,
  PlayCircleOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
  ReloadOutlined,
  RobotOutlined,
  SaveOutlined,
  SearchOutlined,
  SettingOutlined,
  StarFilled,
  StarOutlined,
  StopOutlined,
  SunOutlined,
  SyncOutlined,
  UndoOutlined,
  UnorderedListOutlined,
  UploadOutlined,
} from '@ant-design/icons';
import { Button, Tag, Tooltip, type ButtonProps } from 'antd';
import React from 'react';
import { getDeviceStatusMeta, getRunStatusMeta, type StatusMeta } from './terminology';

// W02: Standardized icon sizes across buttons, lists, navigation, and empty states.
export const ICON_SIZE = {
  xs: 12,
  sm: 14,
  md: 16,
  lg: 20,
  empty: 32,
} as const;

// W01 & W08: Shared icon mapping for navigation and common actions.
export const NAV_ICONS = {
  overview: <DashboardOutlined />,
  devices: <MobileOutlined />,
  plugins: <AppstoreOutlined />,
  tasks: <UnorderedListOutlined />,
  schedules: <ClockCircleOutlined />,
  logs: <FileTextOutlined />,
  diagnostics: <MedicineBoxOutlined />,
  notifications: <BellOutlined />,
  ai: <RobotOutlined />,
  settings: <SettingOutlined />,
} as const;

export const ACTION_ICONS = {
  run: <PlayCircleOutlined />,
  stop: <StopOutlined />,
  pause: <PauseCircleOutlined />,
  retry: <ReloadOutlined />,
  refresh: <ReloadOutlined />,
  add: <PlusOutlined />,
  edit: <EditOutlined />,
  delete: <DeleteOutlined />,
  clear: <ClearOutlined />,
  save: <SaveOutlined />,
  copy: <CopyOutlined />,
  export: <DownloadOutlined />,
  import: <UploadOutlined />,
  search: <SearchOutlined />,
  filter: <FilterOutlined />,
  preview: <DesktopOutlined />,
  test: <ApiOutlined />,
  ai: <RobotOutlined />,
  undo: <UndoOutlined />,
  star: <StarOutlined />,
  starFilled: <StarFilled />,
  themeLight: <SunOutlined />,
  themeDark: <MoonOutlined />,
  help: <QuestionCircleOutlined />,
} as const;

// P15: Unified AutoHub brand mark using currentColor / theme primary.
export function BrandLogo({ size = 24 }: { size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 28 28"
      fill="none"
      aria-hidden="true"
      style={{ display: 'block', flexShrink: 0 }}
    >
      <rect width="28" height="28" rx="7" fill="var(--hub-primary, #176953)" />
      <path
        d="M8.5 19.5L14 7.5L19.5 19.5M10.4 15.8H17.6"
        stroke="#ffffff"
        strokeWidth="2.2"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <circle cx="14" cy="19.5" r="1.4" fill="#ffffff" />
    </svg>
  );
}

// W07: Non-color status symbol.
export function renderStatusSymbol(symbol: StatusMeta['symbol'], spinning = false): React.ReactNode {
  switch (symbol) {
    case 'check':
      return <CheckCircleOutlined aria-hidden="true" />;
    case 'sync':
      return <SyncOutlined spin={spinning} aria-hidden="true" />;
    case 'clock':
      return <ClockCircleOutlined aria-hidden="true" />;
    case 'warning':
      return <ExclamationCircleOutlined aria-hidden="true" />;
    case 'error':
      return <CloseCircleOutlined aria-hidden="true" />;
    case 'stop':
      return <StopOutlined aria-hidden="true" />;
    default:
      return <QuestionCircleOutlined aria-hidden="true" />;
  }
}

// P10, W07, W09, S11: Unified status tag for runs and devices with unknown fallback.
export function StatusTag({
  kind,
  status,
  short = false,
  showTooltip = true,
}: {
  kind: 'run' | 'device';
  status?: string;
  short?: boolean;
  showTooltip?: boolean;
}) {
  const meta = kind === 'run' ? getRunStatusMeta(status) : getDeviceStatusMeta(status);
  const tag = (
    <Tag
      className="hub-status-tag"
      color={meta.tone === 'default' ? undefined : meta.tone}
      icon={renderStatusSymbol(meta.symbol, meta.symbol === 'sync')}
    >
      {short ? meta.shortLabel : meta.label}
    </Tag>
  );
  if (!showTooltip) return tag;
  return <Tooltip title={meta.description}>{tag}</Tooltip>;
}

// W03, W04, W05, W06: Accessible icon button with guaranteed aria-label, hover/focus tooltip, and touch hit area.
export function IconActionButton({
  label,
  icon,
  tooltip,
  showText = false,
  className,
  ...props
}: Omit<ButtonProps, 'icon'> & {
  label: string;
  icon: React.ReactNode;
  tooltip?: string;
  showText?: boolean;
}) {
  const button = (
    <Button
      {...props}
      className={[!showText ? 'hub-icon-btn' : '', className].filter(Boolean).join(' ')}
      icon={icon}
      aria-label={label}
    >
      {showText ? label : undefined}
    </Button>
  );
  if (showText && !tooltip) return button;
  return (
    <Tooltip title={tooltip || label} trigger={['hover', 'focus']}>
      {props.disabled ? <span tabIndex={0} style={{ display: 'inline-flex' }}>{button}</span> : button}
    </Tooltip>
  );
}
