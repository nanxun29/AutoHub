// From ui-prototype after npm run build:app, with playwright-core and Chrome installed:
// node scripts/verify-editor.cjs (set CHROME_PATH for a custom Chromium binary).
const { chromium } = require("playwright-core"),
  fs = require("fs");
(async () => {
  let b = await chromium.launch({
    ...(process.env.CHROME_PATH
      ? { executablePath: process.env.CHROME_PATH }
      : { channel: "chrome" }),
    headless: true,
  });
  try {
    let p = await b.newPage({ deviceScaleFactor: 0.65 });
    let data = {
      devices: [
        {
          id: "a1",
          name: "测试手机 Pixel 8",
          installed: {},
          lastSeen: new Date().toISOString(),
          online: true,
        },
      ],
      plugins: [],
      runs: [],
      tasks: [],
      versions: [],
      workflowIds: [],
    };
    await p.route("**/*", (r) => {
      let path = new URL(r.request().url()).pathname;
      if (path.startsWith("/api/"))
        return r.fulfill({
          json: path.endsWith("/workflow")
            ? draft
            : path.endsWith("workspace")
              ? data
              : path.endsWith("configs")
                ? { configs: [] }
                : [],
        });
      let f = "dist-app/" + (path === "/" ? "index.html" : path.slice(1));
      return fs.existsSync(f) ? r.fulfill({ path: f }) : r.abort();
    });

    const draft = {
      manifest: {
        id: "sample",
        name: "流程",
        version: "1.0.0",
        description: "",
        tasks: [{ id: "main", name: "测试", entry: "Route" }],
      },
      defaults: { timeout: 9000 },
      taskDefaults: { main: { timeout: 4500, attempts: 4, intervalMs: 550 } },
      revision: 1,
      images: [],
      models: [],
      nodes: [
        {
          id: "Route",
          label: "判断",
          recognition: "OCR",
          action: "DoNothing",
          x: 0,
          y: 450,
          policy: {
            mode: "result",
            attempts: 2,
            intervalMs: 200,
            timeoutMs: 0,
            maxHits: 0,
            cooldownMs: 0,
            miss: "branch",
            onMiss: "End",
            cases: [{ target: "Start", op: "ge", value: "100" }],
          },
        },
        {
          id: "Start",
          group: "财务",
          label: "检查余额",
          recognition: "OCR",
          action: "DoNothing",
          x: 150,
          y: 110,
          next: "End",
        },
        {
          id: "End",
          group: "财务",
          label: "结束",
          recognition: "DirectHit",
          action: "StopTask",
          x: 620,
          y: 110,
        },
      ],
    };

    const errors = [];
    p.on("pageerror", (e) => errors.push(e));
    p.setDefaultTimeout(10000);
    await p.goto("http://localhost/#/plugin-editor?id=sample");
    const map = p.getByRole("button", { name: "小地图", exact: true });
    await map.click();
    await p.reload();
    await map.waitFor();
    if ((await map.getAttribute("aria-pressed")) !== "false")
      throw Error("map");
    console.log("map persisted");
    await map.click();
    const start = p.locator(".react-flow__node[data-id=Start]");
    const port = start.locator('[data-handleid="onError"]');
    await port.waitFor();
    await p.waitForTimeout(500);
    const branch = p.locator('.react-flow__edge[aria-label="判断 · Case 1"]');
    const originalId = await branch.getAttribute("data-id");
    const mid = await branch
      .locator(".react-flow__edge-interaction")
      .evaluate((path) => {
        if (getComputedStyle(path).vectorEffect !== "non-scaling-stroke")
          throw Error("hit area scales");
        const point = path
          .getPointAtLength(path.getTotalLength() / 2)
          .matrixTransform(path.getScreenCTM());
        return { x: point.x, y: point.y };
      });
    await p.mouse.click(mid.x, mid.y);
    const rewire = p.getByRole("combobox", { name: "改接到节点" });
    await rewire.click();
    await rewire.fill("End");
    await p
      .locator(".ant-select-item-option-content")
      .filter({ hasText: "结束 · End" })
      .first()
      .click();
    await p.waitForFunction(
      (id) =>
        document
          .querySelector('.react-flow__edge[aria-label="判断 · Case 1"]')
          ?.getAttribute("data-id")
          ?.includes("End"),
      originalId,
    );
    await p.keyboard.press("Escape");
    await p.locator(".workflow-canvas").focus();
    await p.keyboard.press("Control+z");
    await p.waitForFunction(
      (id) =>
        document
          .querySelector('.react-flow__edge[aria-label="判断 · Case 1"]')
          ?.getAttribute("data-id") === id,
      originalId,
    );
    console.log("rewire and undo");
    const originalEdges = await p.locator(".react-flow__edge").count();
    const blank = await p.locator(".react-flow__pane").evaluate((el) => {
      const rect = el.getBoundingClientRect();
      for (
        let x = rect.left + rect.width * 0.48;
        x < rect.right - 200;
        x += 40
      ) {
        for (
          let y = rect.top + rect.height * 0.6;
          y < rect.bottom - 130;
          y += 40
        )
          if (document.elementFromPoint(x, y) === el) return { x, y };
      }
    });
    if (!blank) throw Error("no free canvas area");
    async function drop(handle = port) {
      const box = await handle.boundingBox();
      await p.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await p.mouse.down();
      await p.mouse.move(blank.x, blank.y, { steps: 15 });
      await p.mouse.up();
    }
    await drop(start.locator('[data-handleid="next"]'));
    await p.getByText(/此出口已有连线/).waitFor();
    if ((await p.locator(".react-flow__edge").count()) !== originalEdges)
      throw Error("occupied port changed");
    await drop();
    const library = p.getByRole("dialog");
    const searchNode = library.getByLabel("搜索节点库");
    await searchNode.fill("全局监听");
    await library.getByText("没有匹配的节点").waitFor();
    await library.getByText("清除筛选").click();
    await p
      .getByRole("dialog")
      .getByRole("button", { name: /取.*消/ })
      .click();
    await p.getByRole("dialog").waitFor({ state: "hidden" });
    if ((await p.locator(".react-flow__node").count()) !== 3)
      throw Error("cancel created node");
    await drop();
    await p.getByRole("button", { name: "创建普通节点" }).click();
    await p.locator(".react-flow__node").nth(3).waitFor();
    await p.locator(".react-flow__edge").nth(originalEdges).waitFor();
    await p.keyboard.press("Control+z");
    await p.locator(".react-flow__node").nth(3).waitFor({ state: "detached" });
    if ((await p.locator(".react-flow__edge").count()) !== originalEdges)
      throw Error("orphan link");
    console.log("drop and undo");
    await p.getByRole("button", { name: "节点库", exact: true }).click();
    const popup = p
      .locator(".ant-popover:visible")
      .filter({ has: p.getByLabel("搜索节点库") });
    await popup.getByLabel("搜索节点库").fill("全局监听");
    await popup.getByTitle("全局监听", { exact: true }).waitFor();
    await p.getByRole("button", { name: "节点库", exact: true }).click();
    await popup.waitFor({ state: "hidden" });
    await drop();
    await library.getByRole("button", { name: "组合", exact: true }).click();
    await searchNode.fill("OCR 点击");
    await library.getByTitle("识字并点击", { exact: true }).waitFor();
    await searchNode.press("Enter");
    await library.waitFor({ state: "hidden" });
    await p.locator(".react-flow__edge").nth(originalEdges).waitFor();
    if (
      (await p.getByLabel("节点名称", { exact: true }).inputValue()) !==
      "识字并点击"
    )
      throw Error("preset");
    await p.keyboard.press("Control+z");
    await p.locator(".react-flow__node").nth(3).waitFor({ state: "detached" });
    console.log("filtered preset and undo");
    await start.click();
    const fields = p.locator("#workflow-node-panel");
    async function group(action) {
      await fields.getByRole("button", { name: /分.*组/ }).click();
      await p.getByText(action, { exact: true }).click();
    }
    async function findParam(term) {
      const search = fields.getByRole("combobox", { name: "搜索节点参数" });
      await search.click();
      await search.fill(term);
      await p
        .locator(".ant-select-item-option-content")
        .filter({ hasText: term })
        .first()
        .click();
    }
    await group("折叠全部参数");
    await findParam("后继识别超时");
    const timeout = fields.getByLabel("后继识别超时", { exact: true });
    await timeout.fill("1001");
    await timeout.blur();
    await group("折叠全部参数");
    await findParam("后继识别超时");
    if ((await timeout.inputValue()) !== "1001") throw Error("lost timeout");
    console.log("search preserved value");
    await p.locator(".react-flow__node[data-id=End]").click();
    await start.click();
    await findParam("后继识别超时");
    if ((await timeout.inputValue()) !== "1001") throw Error("change node");
    console.log("switch preserved value");
    await fields.getByText("恢复继承", { exact: true }).click();
    await fields.getByText(/继承 4500 毫秒/).waitFor();
    if ((await timeout.inputValue()) !== "") throw Error("reset");
    console.log("conditional task defaults");
    await fields.getByText("自定义识别策略", { exact: true }).click();
    await group("折叠全部参数");
    await findParam("尝试次数");
    await fields.getByLabel("恢复继承尝试次数").click();
    await fields.getByText("继承 4 次", { exact: true }).waitFor();
    await fields.getByLabel("恢复继承识别间隔 (ms)").click();
    await fields.getByText("继承 550 毫秒", { exact: true }).waitFor();
    await fields.getByText("恢复默认识别", { exact: true }).click();
    console.log("policy inheritance");
    await p.getByText(/选中同组节点/).click();
    await p.getByText("批量操作").click();
    await p.getByText("设置后继识别超时", { exact: true }).click();
    await p.getByText(/将更新 1 个节点，跳过 1/).waitFor();
    await p.getByLabel("批量超时毫秒").fill("3210");
    await p.getByText("应用超时").click();
    await start.click();
    const t = p.getByLabel("后继识别超时", { exact: true });
    if ((await t.inputValue()) !== "3210") throw Error("apply");
    await p.keyboard.press("Control+z");
    await start.click();
    console.log("undo", await t.inputValue());
    if ((await t.inputValue()) !== "") throw Error("undo");
    await p
      .locator(".react-flow__node[data-id=End]")
      .click({ button: "right" });
    await p.getByText("禁用节点", { exact: true }).click();
    console.log("context passed");
    const name = p.getByLabel("节点名称", { exact: true });
    for (const [label, expected] of [
      ["后退到上一节点", "检查余额"],
      ["前进到下一节点", "结束"],
    ]) {
      await p.getByRole("button", { name: label }).click();
      if ((await name.inputValue()) !== expected)
        throw Error(label + " " + (await name.inputValue()));
      console.log(label, expected);
    }
    const status = p.getByLabel("画布状态");
    await status.getByText("3 节点 · 3 连线").waitFor();
    await status.getByRole("button", { name: "结束" }).click();
    await p.getByRole("button", { name: "资源", exact: true }).click();
    await p.locator("#workflow-plugin-panel").waitFor();
    await p.reload();
    await p.locator("#workflow-plugin-panel").waitFor();
    await p.locator("#workflow-node-panel").waitFor();
    console.log("panel restored");
    for (const width of [390, 768, 1024, 1280]) {
      await p.setViewportSize({ width, height: 844 });
      await p.locator("#workflow-plugin-panel").waitFor({ state: "hidden" });
      await p.locator("#workflow-node-panel").waitFor();
      if (await status.evaluate((e) => e.scrollWidth > e.clientWidth + 1))
        throw Error("status overflow");
      await p.waitForTimeout(250);
      const overflow = await p
        .locator(".workflow-header")
        .evaluate((e) => e.scrollWidth - e.clientWidth);
      console.log(width, overflow);
      if (overflow > 1) throw Error("overflow");
    }

    await p.getByRole("button", { name: "面板布局" }).click();
    await p.getByText("恢复默认布局", { exact: true }).click();
    await p.locator("#workflow-node-panel").waitFor({ state: "hidden" });
    console.log("panel reset");
    await p.getByLabel("更多草稿操作").click();
    await p.getByText("模拟执行", { exact: true }).click();
    const analysis = p.getByRole("dialog");
    await analysis.getByText(/静态检查 ·/).click();
    await analysis.getByText("错误 0", { exact: true }).click();
    await analysis.getByText("当前级别没有问题").waitFor();
    await analysis.getByText("建议 1", { exact: true }).click();
    await analysis.getByText(/识别失败时没有专用处理分支/).waitFor();
    await analysis.getByRole("button", { name: "检查余额" }).click();
    await analysis.waitFor({ state: "hidden" });
    if ((await name.inputValue()) !== "检查余额")
      throw Error("diagnostic target");
    console.log("diagnostics and location");
    const assistant = p.getByRole("button", { name: "AI 助手", exact: true });
    await assistant.click();
    const pin = p.getByRole("button", { name: "停靠助手" });
    await pin.click();
    const editor = p.locator(".workflow-editor");
    await p.locator(".workflow-editor[data-docked=true]").waitFor();
    if ((await editor.boundingBox()).width > 781)
      throw Error("dock overlaps editor");
    await p.setViewportSize({ width: 390, height: 844 });
    await pin.waitFor({ state: "hidden" });
    await p.locator(".workflow-editor[data-docked=false]").waitFor();
    if ((await editor.boundingBox()).width !== 390)
      throw Error("mobile editor width");
    await p.setViewportSize({ width: 1280, height: 844 });
    await pin.waitFor();
    await p.locator(".workflow-editor[data-docked=true]").waitFor();
    console.log("responsive dock");
    const composer = p.getByLabel("助手消息");
    await p.getByText("梳理流程", { exact: true }).click();
    if (!(await composer.inputValue()).includes("梳理当前流程"))
      throw Error("starter submitted");
    const compactHeight = (await composer.boundingBox()).height;
    const expand = p.getByLabel("展开输入框");
    await expand.click();
    await p.waitForFunction(
      (height) =>
        document
          .querySelector(".ai-chat-composer textarea")
          .getBoundingClientRect().height > height,
      compactHeight,
    );
    await expand.click();
    const png = await p.evaluate(
      () => document.createElement("canvas").toDataURL().split(",")[1],
    );
    const attachment = p.locator(".ai-chat-composer input[type=file]");
    await attachment.setInputFiles({
      name: "fixture.png",
      mimeType: "image/png",
      buffer: Buffer.from(png, "base64"),
    });
    await p.getByText("已附带 PNG 原图").waitFor();
    await p.getByLabel("移除截图").click();
    await p.locator(".ai-chat-attach-preview").waitFor({ state: "hidden" });
    console.log("starter, resize and remove PNG");
    const scopeButton = p.getByRole("button", { name: "助手权限与范围" });
    await scopeButton.click();
    const settings = p
      .locator(".ant-popover:visible")
      .filter({ hasText: "操作权限与搜索范围" });
    await settings.getByText("只读", { exact: true }).click();
    if (
      !(await settings
        .getByRole("switch", { name: "自动应用修改" })
        .isDisabled())
    )
      throw Error("read-only live sync");
    await settings.getByRole("switch", { name: "搜索所有插件" }).click();
    await scopeButton.click();
    await settings.waitFor({ state: "hidden" });
    await p.getByText(/未选择设备 · 搜索所有插件/).waitFor();
    const update =
      "event: workflow_update\ndata: " +
      JSON.stringify({
        workflow: { manifest: draft.manifest, nodes: [] },
        valid: true,
      }) +
      "\n\n";
    for (const [body, expected] of [
      [update + 'event: done\ndata: {"reply":"ok","valid":true}\n\n', "已完成"],
      ['event: stage\ndata: {"stage":"working"}\n\n', "连接中断"],
    ]) {
      let release;
      const gate = new Promise((resolve) => {
        release = resolve;
      });
      await p.route(
        "**/ai-assist",
        async (route) => {
          await gate;
          await route.fulfill({ contentType: "text/event-stream", body });
        },
        { times: 1 },
      );
      const input = p.locator(".ai-chat-composer textarea").first();
      await input.fill("测试助手提醒");
      const request = p.waitForRequest("**/ai-assist");
      await p.locator(".ai-chat-composer .ant-btn-primary").last().click();
      const payload = (await request).postDataJSON();
      if (
        payload.originalPNG ||
        payload.imageBase64 ||
        !payload.readOnly ||
        payload.allowDeviceControl ||
        !payload.globalSearch
      )
        throw Error("scope payload");
      await p.locator(".workflow-assistant .ant-drawer-close").click();
      await assistant.getByText(/执行中/).waitFor();
      release();
      await assistant.getByText(new RegExp(expected)).waitFor();
      if ((await p.locator(".react-flow__node").count()) !== 3)
        throw Error("read-only canvas modified");
      console.log("assistant", expected);
      await assistant.click();
      await pin.waitFor();
    }
    const toolSteps = Array.from({ length: 240 }, (_, i) => ({
      id: "tool-" + i,
      tool: "observe",
      label: "查看页面 " + i,
      ok: i !== 3,
      summary: "结果 " + i,
    }));
    await p.route(
      "**/ai-assist",
      (r) =>
        r.fulfill({
          contentType: "text/event-stream",
          body:
            toolSteps
              .map(
                (step) =>
                  "event: tool_call\r\ndata: " +
                  JSON.stringify({
                    id: step.id,
                    tool: step.tool,
                    label: step.label,
                  }) +
                  "\r\n\r\n" +
                  "event: tool_result\r\ndata: " +
                  JSON.stringify(step) +
                  "\r\n\r\n",
              )
              .join("") +
            "event: done\ndata: " +
            JSON.stringify({ reply: "测试结束", valid: true }) +
            "\n\n",
        }),
      { times: 1 },
    );
    await composer.fill("长任务回归");
    await p.locator(".ai-chat-composer .ant-btn-primary").last().click();
    const toggle = p
      .locator(".ai-tool-toggle")
      .filter({ hasText: "240 次工具调用" });
    await p.getByText("测试结束", { exact: true }).first().waitFor();
    await toggle.waitFor();
    const entries = p.locator(".ai-chat-tool-item");
    if (await entries.count()) throw Error("collapsed tool rows");
    await toggle.click();
    if ((await entries.count()) !== 12) throw Error("tool window");
    await p.getByText(/查看较早调用/).click();
    if ((await entries.count()) !== 24) throw Error("tool expansion");
    await p.getByText("只看失败", { exact: true }).click();
    if (
      (await entries.count()) !== 1 ||
      !(await entries.first().innerText()).includes("结果 3")
    )
      throw Error("failed filter");
    await p.getByText("显示全部调用", { exact: true }).click();
    if ((await entries.count()) !== 12) throw Error("tool reset");
    await toggle.click();
    console.log("240 tools, paging and failure filter");
    data.devices[0].lastSeen = new Date().toISOString();
    draft.manifest.tasks.push({ id: "alt", name: "备用入口", entry: "End" });
    await p.reload();
    await start.click();
    await p.locator(".node-debug > summary").click();
    await p.getByRole("combobox", { name: "草稿调试入口" }).click();
    await p
      .locator(".ant-select-item-option-content")
      .filter({ hasText: "备用入口" })
      .click();
    await p.getByRole("combobox", { name: "草稿热调试设备" }).click();
    await p
      .locator(".ant-select-item-option-content")
      .filter({ hasText: "测试手机" })
      .click();
    await p.route("**/debug-run", (r) =>
      r.fulfill({ status: 409, json: { error: "草稿版本已变化" } }),
    );
    const debugRequest = p.waitForRequest("**/debug-run");
    await p.getByText("热调试草稿", { exact: true }).click();
    const debugPayload = (await debugRequest).postDataJSON();
    if (
      debugPayload.entry !== "End" ||
      debugPayload.revision !== 1 ||
      debugPayload.deviceId !== "a1"
    )
      throw Error("debug request");
    console.log("debug task and revision");
    if (errors.length) throw errors[0];
  } finally {
    await b.close();
  }
})();
