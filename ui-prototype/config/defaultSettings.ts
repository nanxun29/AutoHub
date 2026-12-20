import type { ProLayoutProps } from '@ant-design/pro-components';

/**
 * AutoHub 管理台默认布局与品牌配置（P02, P15）
 */
const Settings: ProLayoutProps & {
  logo?: string;
} = {
  navTheme: 'light',
  colorPrimary: '#176953',
  layout: 'side',
  contentWidth: 'Fluid',
  fixedHeader: true,
  fixSiderbar: true,
  colorWeak: false,
  title: 'AutoHub',
  iconfontUrl: '',
  token: {
    sider: {
      colorMenuBackground: 'transparent',
    },
  },
};

export default Settings;
