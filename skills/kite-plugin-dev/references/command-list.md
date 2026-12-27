# `>` 命令结果列表协议

适用于接入启动器命令模式（输入 `>`）的插件。Kite 不绑定插件 id：只要 `plugin.json` 声明 `commands` 权限与 `registryCommands`，并在页面里用 `kite.onCommand` / `kite.onCommandAction` 提供处理器，即可在启动器里获得带按钮的下拉结果列表，无需改动 Kite 客户端或重新安装。

## 1. 声明命令（plugin.json）

```json
{
  "permissions": ["commands", "storage"],
  "registryCommands": [
    {
      "namespace": "memo",
      "label": "备忘录搜索",
      "hint": "输入关键词，回车打开或复制内容",
      "keywords": ["memo", "笔记"]
    }
  ]
}
```

- `namespace`：`^[a-z0-9][a-z0-9._-]{0,31}$`，不要与 `file` / `dir` / `clip` / `win` 或其它插件冲突。
- `keywords`：可选。用户输入 `<keyword> 关键词`（空格）也可直接进入该命令。
- `hint`：参数模式下显示在 `>ns:` 右侧的提示。
- 若依赖 OAuth 服务，加 `"authService": "<service>"`，未授权时 Kite 自动把候选装饰为「授权 XX」。

## 2. 提供列表处理器

页面加载时必须同步注册（后台执行命令时会等待处理器就绪）：

```js
if (window.kite?.onCommand) {
  kite.onCommand("memo", async (query) => {
    // query = ">" 后冒号之后的文本（关键词形态时为关键词之后）
    const items = await buildItems(query);
    return {
      message: items.length ? `共 ${items.length} 条` : "没有匹配的记录",
      items, // 最多渲染 200 项
    };
  });
}
```

`items[]` 字段：

| 字段 | 说明 |
|---|---|
| `id` | 动作回调收到的 `itemId`；缺省为 `item-N` |
| `icon` | 内置图标名（见下）或 `data:image/...` URL；未知名称回退 `spark` |
| `title` | 主标题 |
| `subtitle` | 标题下方一行小字（可选） |
| `defaultAction` | 鼠标单击项 / Enter 触发的动作 id（缺省 `"default"`） |
| `buttons` | 最多 8 个：`{id, label, icon?, primary?, danger?}`；`id` 缺省 `btn-N` |

可用内置图标名：`file` `folder` `doc` `image` `code` `archive` `app` `run` `copy` `external` `gitlab` `terminal` `spark` `clock` `info` `puzzle` `db` `zap` `calc` `globe` `settings` `docker` `llm` `shield` `window` `minimize` `delete`。

旧协议仍兼容：`onCommand` 返回字符串或 `{title, text}` 时启动器显示文本块（`legacy:true`），回车走旧执行路径。

## 3. 提供动作处理器

鼠标单击列表项与按 Enter 是**同一个事件**：`action = item.defaultAction || "default"`；点击右侧按钮：`action = 按钮.id`。

```js
if (window.kite?.onCommandAction) {
  kite.onCommandAction("memo", async ({ namespace, query, itemId, action }) => {
    if (action === "copy") {
      return { ok: true, copy: "要写入剪贴板的内容", title: "已复制", keepOpen: true };
    }
    if (action === "open" || action === "default") {
      await api("/api/plugin/open-self", { method: "POST" });
      return { ok: true };
    }
    return { ok: false, error: "不支持的操作：" + action };
  });
}
```

返回 `CmdActionResult`：

| 字段 | 说明 |
|---|---|
| `ok` | `true` 成功（才累加命令使用频率）；`false` 失败并保持启动器打开 |
| `error` | 失败原因（中文，展示在结果区） |
| `title` / `text` | 成功后的反馈文案 |
| `copy` | 由 Kite 写入系统剪贴板并置 `copied:true`；插件不需要 `clipboard` 权限，不回传前端 |
| `keepOpen` | `true` 保持启动器打开并显示反馈；否则成功动作后自动收起启动器 |
| `refreshList` | `true` 时前端动作完成后会重新拉取当前命令列表（适合删除 / 更改条目后的刷新） |
| `authRequired` / `authExpired` | 需要重新授权时返回，启动器显示授权入口且不累加频率 |

## 4. 调试与测试

- 启动器输入 `>` 进入命令补全，`>memo:` 进入参数模式；140ms 防抖后调用列表回调。
- 未授权时不请求列表，显示授权候选；授权成功后自动重新加载。
- 可用 `kite.exe --serve` + 浏览器打开时打印的插件页地址调试页面逻辑，但 `window.kite` 仅在真实插件窗口中注入；命令列表请在真实 Kite 启动器中验证（也可通过插件管理「本地开发绑定」热加载验证）。
- 列表 / 动作回调抛错或超时会在面板显示错误，且不会累加使用频率。
- 如果插件仅通过 `kite.registerCommand(...)` 在运行时注册（不写 `registryCommands`），需先打开过插件页或由 Kite 在后台拉起页面；推荐静态声明。
- 无活跃窗口时，后台执行页面在回调完成后即销毁：动作回调不能依赖页面内存缓存，必须凭 `query + itemId` 重建数据（或重新读取 storage）。
