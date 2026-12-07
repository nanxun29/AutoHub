import { defineConfig } from '@umijs/max';

const live = process.env.AUTOHUB_MODE === 'app';
const component = live ? '@/pages/Workspace' : '@/pages/Prototype';

export default defineConfig({
  title: live ? 'AutoHub' : 'AutoHub · UI 原型',
  routes: [
    { path: '/', component },
    { path: '/:section', component },
  ],
  ...(live ? { outputPath: 'dist-app', hash: true } : {}),
  history: { type: 'hash' },
  npmClient: 'npm',
  mfsu: false,
});
