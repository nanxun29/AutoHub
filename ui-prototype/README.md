# AutoHub UI 原型

使用 Node.js 22 或更高版本。在本目录执行 `npm ci` 和 `npm run dev`，打开 [本地预览](http://127.0.0.1:8000)。`npm run build` 生成静态产物，`npm run preview` 预览构建结果。

Web 使用 [Ant Design Pro](https://github.com/ant-design/ant-design-pro/tree/c70e0d89525933c4dab373143d486c93331392fb) 的 Umi 工程结构和默认布局设定。Android 预览参考 [NarutoMobile 所引用的 MaaFwApp](https://github.com/Aliothmoon/MaaFwApp/tree/18fa28c30498da91122eede4fd604b4f5afe6944)。

在顶部选择「连接中断」，切换到 Android 并运行一条本地任务，再选择「恢复连接」。Web 的「执行记录」会在同步后显示这条任务。设备状态、任务执行、安装与计划均为页面内演示，刷新会重置状态。
