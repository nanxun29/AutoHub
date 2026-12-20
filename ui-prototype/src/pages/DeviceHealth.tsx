import { Badge, Descriptions, Flex, Tag, Typography } from 'antd';
import React from 'react';
import { displayTime, online, type Device } from '../api';

const labels: Record<string,string> = {
  screen:'画面采集', remote:'远程操作', debug:'单步调试', interactive:'人工处理',
  loopScreen:'循环识别', widget:'控件', widgetV2:'控件 V2', ocr:'OCR 预览',
  apps:'应用列表', appTests:'应用测试', install:'应用安装', uninstall:'插件卸载', recognition:'识别策略',
};
const auth: Record<string,string> = {
  OFFLINE:'未启动', DISCONNECTED:'未连接', UNAUTHORIZED:'未授权', WAITING:'等待授权',
  GRANTED:'已授权', DENIED:'已拒绝', TIMEOUT:'授权超时', FAILED:'授权或连接失败',
};

export default function DeviceHealth({ device, compact }: {device:Device; compact?:boolean}) {
  const h = device.health;
  const live = online(device);
  const stale = !h || Date.now() - Date.parse(h.reportedAt) > 90_000;
  const low = h && h.battery >= 0 && h.battery < 20 && !h.charging;
  const issue = !live ? '离线' : stale ? '暂无近期报告' : h.authorization !== 'GRANTED' ?
    h.controller + ' ' + (auth[h.authorization] || '权限未知') : low ? '电量偏低' : h.freeBytes < 512*1024*1024 ? '存储不足' : '';
  const battery = !h || h.battery < 0 ? '电量未知' : h.battery+'%'+(h.charging ? ' · 充电中' : '');
  if (compact) return <Badge status={!live || stale ? 'default' : issue ? 'warning' : 'success'} text={issue || battery} />;
  const capabilities = Object.entries(labels).filter(([key])=>device.capabilities?.[key]);
  return <Flex vertical gap={12}>
    <Descriptions title="设备状态" size="small" column={2} items={[
      {key:'version',label:'客户端',children:device.clientVersion || '未上报'},
      {key:'state',label:'状态',children:issue || '正常'},
      {key:'controller',label:'控制器',children:h ? h.controller+' · '+(auth[h.authorization] || '权限未知') : '未上报'},
      {key:'battery',label:'电量',children:battery},
      {key:'space',label:'可用空间',children:h ? (h.freeBytes / 1024**3).toFixed(1)+' GB' : '未上报'},
      {key:'time',label:'状态更新',children:h ? displayTime(h.reportedAt) : '未上报'},
    ]} />
    <Typography.Text type="secondary">最近连接时客户端支持的功能</Typography.Text>
    <Flex wrap gap={6}>{capabilities.length ? capabilities.map(([key,label])=><Tag key={key}>{label}</Tag>) : '暂无能力信息'}</Flex>
  </Flex>;
}
