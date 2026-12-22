# 插件宿主核心子系统实现规格

> 本文档面向实现 Agent，覆盖三个子系统：**后台任务调度**、**数据存储**、**`>` 命令与补全系统**。文档约定接口、数据结构、行为边界与错误语义，实现时可据此直接编码。宿主基于 Go + mygo 框架，插件为运行时加载的 WebView 单元。

---

## 0. 架构原则

实现前先明确四条贯穿全文的原则：

1. **宿主是唯一可信方**。插件 WebView 一律以 `Untrusted: true` 创建，插件不能直接调用 `mygo.Bind` 绑定的方法，所有能力通过注入的 PreloadScript 桥接层暴露，权限判断在 Go 侧强制执行。
2. **插件 JS 不直接触碰文件路径和数据库句柄**。宿主用相对逻辑名（如 `config.json`、键值 key）接收请求，在 Go 侧拼接路径、校验穿越、执行读写。
3. **调度、存储、命令路由都在宿主 Go 侧**。插件只负责声明和响应，不持有调度器、不持有数据库连接。
4. **状态机尽量无状态化**。命令解析、补全筛选是输入字符串的纯函数；任务调度状态持久化在宿主侧，不依赖插件 WebView 存活。

---

## 1. 后台任务子系统

### 1.1 目标语义

- 插件通过 JS 注册定时任务或后台任务。
- 宿主集中调度，插件窗口关闭后任务仍可继续（取决于执行模式）。
- 任务生命周期（创建、触发、删除）由宿主管理，插件只声明和响应。

### 1.2 任务模型

```go
type PluginSchedule struct {
    PluginID string          // 所属插件 ID
    Code     string          // 任务唯一标识（插件内唯一），用于回调路由
    Cron     string          // 5 或 6 字段 cron 表达式，与 Interval 二选一
    Interval time.Duration   // 固定间隔，与 Cron 二选一
    OneShot  *time.Time      // 一次性任务，与上述二选一
    Payload  json.RawMessage // 传给插件的上下文，可选
    Mode     ExecMode        // 执行模式，见 1.4
    Enabled  bool
}
```

约束：

- `Code` 在插件内唯一，宿主以 `(PluginID, Code)` 为复合主键。
- `Cron`、`Interval`、`OneShot` 三者互斥，注册时校验。
- 插件卸载时，宿主删除该插件名下全部任务并取消调度。

### 1.3 注册协议（JS 桥接 API）

PreloadScript 向插件暴露：

```js
// 注册任务，返回任务 code 或抛出错误
window.utools.requestSchedule({
  code: "sync-data",
  cron: "0 */5 * * * *",   // 或 interval: 60000，或 oneShot: 1735689600000
  payload: { since: "2026-12-01" },
  mode: "host"             // "host" | "launch" | "both"，见 1.4
});

// 注册触发回调（插件启动时调用）
window.utools.onScheduleTrigger(async ({ code, payload }) => {
  // 返回或 throw；宿主以 Eval 的 resolve/reject 判定成败
});

// 删除任务
window.utools.removeSchedule("sync-data");
```

宿主 Go 侧实现要点：

- `requestSchedule` 校验 `code` 唯一性、时间字段互斥、cron 合法性（解析失败直接拒绝）。
- 注册成功写入 `plugin_schedules` 表，并注册到 mygo 的 `jobs.Scheduler`。
- 任务被禁用/删除时，从调度器取消对应 job。

### 1.4 执行模式

触发时的执行方式由 `Mode` 决定：

| Mode | 行为 | 适用场景 |
|---|---|---|
| `host` | 仅记录触发事件，若插件 WebView 存活则通过 `Eval` 投递；不存活则跳过执行，标记 `skipped` | 依赖 UI 上下文的任务 |
| `launch` | 若插件无活跃 WebView，创建隐藏窗口加载插件，等待就绪后 `Eval` 投递；执行后按策略销毁 | uTools 风格，任务需要插件 JS 执行 |
| `both` | 先走 `host` 投递，失败或无活跃页面时降级到 `launch` | 默认值，兼顾成本与可靠性 |

`launch` 模式的隐藏窗口必须设置：

```go
mygo.PageOptions{
    Untrusted:            true,
    BackgroundThrottling: mygo.ThrottlingOff, // 关键：关闭后台节流
    PreloadScript:        hostBridgeScript(pluginID),
}
```

**`ThrottlingOff` 不可省略**，否则隐藏页面会被浏览器引擎节流，定时任务可能被“睡过去”。

### 1.5 触发与路由链路

```
jobs.Scheduler 到点触发
        │
        ▼
查 plugin_schedules 取任务元数据
        │
        ▼
查 PluginID 对应活跃 Page
        │
   ┌────┴────┬─────────────┐
   │ 存在     │ 不存在       │
   ▼         ▼             ▼
直接 Eval   按 Mode 决策：launch → 创建隐藏窗口 → 等 dom-ready → Eval
   │                      host → 记录 skipped
   └────────┬─────────────┘
            ▼
Eval(`window.__utools_dispatchSchedule(code, payload)`)
            │
            ▼
插件侧 PreloadScript 路由到 onScheduleTrigger 注册的回调
            │
            ▼
Eval resolve/reject → 宿主记录执行状态
```

插件侧 PreloadScript 必须注入统一入口：

```js
window.__utools_dispatchSchedule = async (code, payload) => {
  const handler = window.__scheduleHandlers?.[code];
  if (!handler) throw new Error(`no handler for schedule: ${code}`);
  return await handler(payload);
};
```

宿主侧 `Eval` 调用示例：

```go
script := fmt.Sprintf(
    `window.__utools_dispatchSchedule(%q, %s)`,
    code, string(payload),
)
ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
defer cancel()
_, err := page.EvalWithContext(ctx, script) // 若框架无 WithContext，用 goroutine + select 包装超时
```

### 1.6 执行状态记录

```sql
CREATE TABLE plugin_schedule_runs (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    plugin_id     TEXT NOT NULL,
    code          TEXT NOT NULL,
    started_at    INTEGER NOT NULL,
    finished_at   INTEGER,
    status        TEXT NOT NULL, -- 'success' | 'failure' | 'timeout' | 'skipped'
    error_message TEXT,
    duration_ms   INTEGER
);
```

更新时机：

- 触发时插入 `status = 'running'` 行（或先记录 started_at）。
- `Eval` 返回后更新 `status`、`finished_at`、`error_message`、`duration_ms`。
- 超时记为 `timeout`，`host` 模式无页面记为 `skipped`。

**判定规则**：`Eval` resolve 视为 `success`，reject 或超时视为 `failure`。要求插件回调**返回值或 throw**，不要内部吞错后正常返回——这是桥接契约的一部分，需在插件开发文档中明确。

### 1.7 生命周期与边界

- **卸载清理**：插件卸载/禁用时，取消调度器 job、删除 `plugin_schedules` 与 `plugin_schedule_runs` 中该插件记录。
- **进程重启恢复**：宿主启动时从 `plugin_schedules` 读取 `Enabled = true` 的任务重新注册到调度器。`jobsettings` 的 last-run 持久化可用于补算错过的任务，但默认不补跑，仅记录。
- **并发上限**：每个插件同时执行的后台任务数上限（默认 1，可配置）。超过上限时新触发记为 `skipped` 并记录原因。
- **panic 恢复**：`Eval` 调用外层包 recover，panic 转为 `failure` 记录，不得影响调度器。
- **Eval 悬空**：页面导航或关闭导致 `Eval` 返回“page navigated away”或失败，记为 `failure`，允许下次重试。

### 1.8 持久化表结构

```sql
CREATE TABLE plugin_schedules (
    plugin_id   TEXT NOT NULL,
    code        TEXT NOT NULL,
    cron        TEXT,
    interval_ms INTEGER,
    one_shot_at INTEGER,
    payload     TEXT,
    mode        TEXT NOT NULL DEFAULT 'both',
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, code)
);
```

---

## 2. 数据存储子系统

### 2.1 分层模型

| 层级 | 存储介质 | 生命周期 | 插件可见性 | 同步语义 |
|---|---|---|---|---|
| 宿主数据 | 宿主 SQLite（独立文件） | 长期 | 不可直接见 | 宿主独占 |
| 插件私有数据 | 每插件独立 SQLite 文件 | 长期，卸载按选项删除 | 通过桥接 API 读写 | 本地 |
| 插件临时数据 | 文件系统 `tmp/` 目录 | 插件运行期，启动清空 | 通过桥接 API | 本地 |
| 插件缓存 | 文件系统 `cache/` 目录 | 可重建 | 通过桥接 API | 本地 |
| 敏感凭据 | OS 级 secrets（mygo `secrets` 包） | 长期 | 不直接见，走宿主授权 API | 否 |

**原则**：同步的必须轻、结构化、可合并；重的留本地；敏感数据不进数据库明文。

### 2.2 目录约定

宿主启动时解析数据根目录（建议 `mygo.Path(mygo.PathUserData)` 下的 `plugins/`），按插件 ID 分配：

```
<data-root>/
  plugins/
    <plugin-id>/
      data/          # 长期数据（SQLite 文件 + 用户文件）
        data.db
      tmp/           # 临时数据，启动时清空
      cache/         # 可重建缓存，磁盘压力或用户手动清理
```

**路径穿越防护**：桥接 API 只接受相对逻辑名，宿主在 Go 侧拼接完整路径并校验：

```go
func safeJoin(base, rel string) (string, error) {
    cleaned := filepath.Clean(rel)
    if strings.HasPrefix(cleaned, "..") || filepath.IsAbs(cleaned) {
        return "", ErrPathTraversal
    }
    full := filepath.Join(base, cleaned)
    if !strings.HasPrefix(full, base+string(filepath.Separator)) && full != base {
        return "", ErrPathTraversal
    }
    return full, nil
}
```

### 2.3 插件私有数据：每插件独立 SQLite

用 mygo 的 `profiles` 包或直接 `sqlite.Open` 打开 `<data-root>/plugins/<id>/data/data.db`。

**桥接 API 设计**（屏蔽 SQLite，暴露语义接口）：

```js
// 键值存储（类 localStorage，对应 uTools dbStorage）
utools.storage.setItem(key, value);     // value 可为 JSON 可序列化对象
utools.storage.getItem(key);            // 返回对象或 null
utools.storage.removeItem(key);

// 文档存储（对应 uTools db，带乐观并发）
const doc = utools.db.put({ _id: "note-1", title: "..." }); // 返回含 _rev
utools.db.get("note-1");
utools.db.remove({ _id: "note-1", _rev: "..." });

// 文件读写（相对插件 data 目录）
utools.dataFs.readFile("config.json");
utools.dataFs.writeFile("config.json", content);
```

**宿主侧表结构**（单插件库内）：

```sql
-- 键值表
CREATE TABLE kv_store (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,      -- JSON 序列化
    updated_at INTEGER NOT NULL
);

-- 文档表（带 _rev 乐观锁）
CREATE TABLE documents (
    id         TEXT PRIMARY KEY,
    rev        TEXT NOT NULL,       -- 每次更新生成新 rev（如 UUID 或递增+随机）
    body       TEXT NOT NULL,       -- JSON
    updated_at INTEGER NOT NULL
);
```

**乐观并发语义**（对齐 uTools `utools.db`）：

- `put` 时若文档已存在且请求未提供 `_rev`，返回冲突错误。
- `put` 时提供 `_rev`，宿主执行 `UPDATE documents SET rev = ?, body = ? WHERE id = ? AND rev = ?`，`RowsAffected == 0` 则返回冲突错误（调用方可重新 get 后合并重试）。
- `remove` 需提供 `_rev`，同样用 CAS 语义。

**权限裁剪**：桥接层按 manifest 的 `permissions` 暴露 API。无 `storage` 权限的插件，`utools.storage` 是 Go 侧直接 reject 的桩函数。

### 2.4 临时与缓存目录

```js
utools.paths.getTmpPath("preview.png");   // 返回 tmp/ 下的安全路径
utools.paths.getCachePath("thumbnails/"); // 返回 cache/ 下的安全路径
```

- `tmp/` 在宿主启动时清空；插件退出时可主动清理。
- `cache/` 不自动清空，宿主提供设置项或磁盘压力触发清理。
- 两个目录的路径拼接均走 `safeJoin`。

### 2.5 敏感凭据

token、API key 等走 mygo 的 `secrets` 包。桥接 API 只暴露“业务级”接口，不暴露原始 secret 读写：

```js
// 业务级授权（如 GitLab OAuth），宿主内部用 secrets 存 token
utools.auth.getStatus("gitlab");
utools.auth.startOAuth("gitlab");        // 触发宿主 OAuth 流程，返回是否成功
utools.auth.logout("gitlab");
```

宿主内部：

```go
secrets.Set("oauth.gitlab.refresh_token", token)  // OS 级密钥存储
```

**禁止**：token 明文写入插件 SQLite、写入日志、拼进 `git clone` URL 或命令行参数。克隆时用 `GIT_ASKPASS` 临时脚本或环境变量传递。

### 2.6 卸载处置策略

宿主提供两档卸载选项：

- **保留数据**（默认）：仅删除插件代码目录，保留 `<data-root>/plugins/<id>/`。
- **清除数据**：递归删除整个插件数据目录。

不要默认清除——用户可能只是临时禁用或升级。

---

## 3. 命令与补全系统（`>` cmds）

### 3.1 命令模型

```go
type Command struct {
    Namespace string        // 用于 `>ns:query` 显式调用，可为空
    Keywords  []string      // 关键词直达，如 "file"、"翻译"
    AlphaKey  string        // 预计算排序键（英文按 ASCII，中文按拼音首字母）
    Label     string        // 展示名，如 "搜索文件"
    Hint      string        // 参数提示，如 "输入文件名关键词"
    Match     *MatchRule    // 内容感知匹配规则，可选
    Source    string        // "builtin" | "plugin:<id>"
    Handler   CommandHandler
}

type MatchRule struct {
    Type      string   // "regex" | "over" | "img" | "files" | "window"
    Pattern   string   // regex 模式（Type=regex 时）
    Exclude   string   // 排除正则（Type=over 时）
    MinLength int
    MaxLength int
    FileType  []string // Type=files 时限定扩展名或 "file"/"dir"
}
```

**唯一性约束**：`Namespace` 与 `Keywords` 共享同一命名空间，注册时校验冲突，冲突则拒绝并返回“已被 `<source>` 占用”。

### 3.2 三种触发形态（共存）

**形态一：显式命名空间** `>file:简历`

用户主动声明要调用什么。输入 `>` 后展示所有命令候选，继续输入收窄。

**形态二：关键词 + 空格** `file 简历`

主触发方式，输入成本低于 `>ns:query`，中文输入法下更顺手。解析逻辑：取第一个词，若命中某命令的 `Keywords`，剩余文本作为 query 投递。

**形态三：内容感知匹配**

用户粘贴/拖入/输入内容时，宿主对当前输入或剪贴板内容跑一遍所有 `MatchRule`，命中则把命令作为候选推出。无需用户知道命令名。

**三者共享同一张命令表**，候选列表是“显式命中 + 关键词命中 + 内容感知命中”的并集，按置信度排序。

### 3.3 输入解析（纯函数）

```go
type ParsedInput struct {
    Mode      InputMode    // Normal | CommandComplete | CommandArgs
    Namespace string       // CommandComplete/Args 时有效
    Query     string       // 参数部分
    Raw       string
}

type InputMode int
const (
    Normal InputMode = iota
    CommandComplete
    CommandArgs
)

func ParseInput(raw string, cmds []Command) ParsedInput {
    if !strings.HasPrefix(raw, ">") {
        // 尝试关键词形态
        if ns, q, ok := matchKeywordPrefix(raw, cmds); ok {
            return ParsedInput{Mode: CommandArgs, Namespace: ns, Query: q, Raw: raw}
        }
        return ParsedInput{Mode: Normal, Raw: raw}
    }
    rest := strings.TrimPrefix(raw, ">")
    if idx := strings.IndexAny(rest, ": "); idx >= 0 {
        ns := rest[:idx]
        q := strings.TrimSpace(rest[idx+1:])
        if findByNamespace(cmds, ns) != nil {
            return ParsedInput{Mode: CommandArgs, Namespace: ns, Query: q, Raw: raw}
        }
    }
    return ParsedInput{Mode: CommandComplete, Query: rest, Raw: raw}
}
```

**关键行为**：

- `>` 保留在输入框中，用户删掉 `>` 回到普通搜索。
- `>foo` 且 `foo` 不是已注册 namespace：仍处于 `CommandComplete`，候选列表展示所有命令并给出“没有名为 `foo` 的命令”轻提示；不自动回退普通搜索。
- `>file:` 或 `>file ` 进入 `CommandArgs`，下拉显示 `Hint` 参数提示或收起。
- 参数模式下删掉 `:` / 空格，回到 `CommandComplete`。
- **解析无状态**：每次 `input` 事件重新解析完整字符串，不在 Go 侧维护“当前模式”布尔量。

### 3.4 补全列表：分档排序

**排序方案（确定采用分档）**：

- **常用档**：`usage_count >= 3` 或 `last_used_at` 在最近 7 天内。档内按 `usage_count` 倒序，同频率按 `AlphaKey` 正序。
- **全部档**：其余命令，按 `AlphaKey` 正序。

两档用分组标题分隔（“常用” / “全部”）。阈值和窗口为宿主配置项。

**AlphaKey 预计算**：注册时计算并写入 `command_usage.alpha_key`。英文按 ASCII 小写排序；中文转拼音取首字母序列（如“搜索文件” → `sswj`），按该序列排序。

### 3.5 筛选算法

对候选命令按优先级分层匹配，返回第一个命中的层级作为置信度：

1. **前缀匹配**：输入 `fi` 匹配 `file`。
2. **子序列匹配**：输入 `fl` 匹配 `file`。
3. **拼音匹配**：输入 `fy` 匹配 `翻译`（匹配 AlphaKey 或拼音全拼）。
4. **Label 匹配**：输入 `search` 匹配 `搜索文件` 的 Label 部分。

**筛选后重新应用排序**：筛选结果仍按 3.4 的分档规则排序，频率提升在筛选后生效。

**无匹配**：返回空列表 + 空状态文案“无匹配命令，按回车作为普通搜索”。不自动回退。

### 3.6 候选返回结构

Go 返回扁平列表 + 分组标记，JS 直接渲染：

```go
type Candidate struct {
    Namespace  string `json:"namespace"`
    Label      string `json:"label"`
    Hint       string `json:"hint"`
    Group      string `json:"group"`       // "common" | "all"
    UsageCount int    `json:"usage_count"`
    AlphaKey   string `json:"alpha_key"`
    Source     string `json:"source"`
}
```

### 3.7 桥接 API 与防抖

搜索框用 WebView 承载（输入框 + 下拉列表整体），JS 侧：

```js
inputEl.addEventListener('input', debounce(async () => {
  const candidates = await window.mygo.call(
    'CommandResolver.Resolve', { raw: inputEl.value }
  );
  renderDropdown(candidates);
}, 40));
```

- 防抖 30–50ms：Go 侧解析是纯内存操作，延迟极低，防抖主要减少桥接调用次数。
- 网络型命令（如 `glb:`）的参数输入防抖 **300ms**，并取消上一次未完成请求。

### 3.8 频率数据表

```sql
CREATE TABLE command_usage (
    namespace    TEXT PRIMARY KEY,
    usage_count  INTEGER NOT NULL DEFAULT 0,
    last_used_at INTEGER NOT NULL DEFAULT 0,
    alpha_key    TEXT NOT NULL
);
```

- 命令注册时插入初始行（`usage_count = 0`）。
- 命令**执行成功后**更新 `usage_count = usage_count + 1`、`last_used_at = now`。执行前不更新。
- 插件卸载时删除该插件名下命令的记录。
- 排序时直接读表，不在内存维护频率状态，重启不丢。

### 3.9 执行路由

```go
type CommandHandler interface {
    // Execute 由命令执行器调用，query 为参数部分
    Execute(ctx context.Context, query string) (CommandResult, error)
}
```

内置命令（`file`、`dir`）走宿主 `FileIndex` 接口（见 3.10）；插件命令走 `Page.Eval` 投递（与 1.5 的 Eval 机制同构）。

```go
func (h *PluginHandler) Execute(ctx context.Context, query string) (CommandResult, error) {
    page := h.host.ActivePage(h.pluginID)
    if page == nil {
        var err error
        page, err = h.host.LaunchHidden(h.pluginID)
        if err != nil { return CommandResult{}, err }
        defer h.host.MaybeDestroy(page)
    }
    script := fmt.Sprintf(`window.__utools_dispatchCommand(%q, %q)`, h.namespace, query)
    return evalAsResult(ctx, page, script)
}
```

插件侧 PreloadScript 注入统一入口：

```js
window.__utools_dispatchCommand = async (namespace, query) => {
  const handler = window.__commandHandlers?.[namespace];
  if (!handler) throw new Error(`no handler for command: ${namespace}`);
  return await handler(query);
};
```

### 3.10 内置文件命令：FileIndex 接口

```go
type FileIndex interface {
    Search(ctx context.Context, query string, kind FileKind, limit int) ([]FileResult, error)
}

type FileKind int
const (
    FileKindAny FileKind = iota
    FileKindFile
    FileKindDir
)

type FileResult struct {
    Name      string
    Path      string
    IsDir     bool
    Size      int64
    ModTime   time.Time
}
```

`file:` 处理器传 `FileKindFile`，`dir:` 传 `FileKindDir`。

**Everything 接入（Windows 首选）**：走 HTTP API，Go 标准库即可。

```
GET http://127.0.0.1:<port>/?search=<query>&json=1&count=30&path_column=1&sort=name
```

- 端口不硬编码，宿主首次探测或让用户配置，提供“测试连接”。
- 请求失败（未运行/未启用 HTTP 服务器）时降级到 `es.exe`，仍失败则返回引导提示“需安装并运行 Everything 并启用 HTTP 服务器”。
- 结果按 `IsDir` 过滤（或用 `file:` / `folder:` 前缀让索引层过滤）。
- 查询参数用 `url.Values` 构造，避免编码错误。

**非 Windows 或无 Everything**：降级到宿主自建的最小索引（`filepath.WalkDir` 遍历用户配置的根目录 + `WatchFiles` 增量），或提示“文件搜索需要 Everything”。

### 3.11 远程命令命名空间（OAuth 门控）

以 `glb`（GitLab）为例，说明远程命令的通用模型：

- **授权状态感知**：未授权时，`glb` 的候选项应展示“授权 GitLab”而非“无匹配”；选中触发 OAuth。
- **Token 过期**：搜索结果附带“授权已过期，点击重新授权”提示。
- **OAuth 流程**：PKCE + loopback 回调，`mygo.Shell.OpenExternal` 拉起系统浏览器，本地 HTTP 服务器接收 `code`，换 token 存入 `secrets`。
- **凭据安全**：克隆时用 `GIT_ASKPASS` 临时脚本或环境变量传递 token，不落命令行参数和 URL。
- **搜索防抖**：参数输入防抖 300ms，取消上一次未完成请求。

---

## 4. 桥接契约汇总

PreloadScript 注入的 `window.utools` 对象，按权限裁剪：

```js
window.utools = {
  // 命令
  registerCommand: (namespace, label, hint) => Promise<void>,
  onCommand: (namespace, handler) => void,

  // 任务
  requestSchedule: (spec) => Promise<string>,
  removeSchedule: (code) => Promise<void>,
  onScheduleTrigger: (handler) => void,

  // 存储
  storage: { setItem, getItem, removeItem },
  db: { put, get, remove },
  dataFs: { readFile, writeFile },
  paths: { getTmpPath, getCachePath },

  // 授权
  auth: { getStatus, startOAuth, logout },

  // 宿主能力（按权限暴露）
  showNotification: (msg) => void,
  getClipboard: () => Promise<string>,
};
```

**权限裁剪规则**：manifest 的 `permissions` 决定暴露哪些 API。未声明 `clipboard` 时，`getClipboard` 是 Go 侧直接 reject 的桩函数，不是前端隐藏。

**统一调度入口**（宿主注入，插件不直接调用）：

```js
window.__utools_dispatchSchedule = async (code, payload) => { ... };
window.__utools_dispatchCommand = async (namespace, query) => { ... };
```

---

## 5. 关键边界与错误语义

| 边界 | 处理 |
|---|---|
| `Eval` 超时 | `context.WithTimeout` 包装，记 `timeout`，不阻塞调度 |
| 页面导航导致 Eval 失败 | 记 `failure`，允许重试 |
| 插件回调吞错 | 契约要求 return 或 throw；文档明确，不作为宿主兜底 |
| `>foo` 未命中 namespace | 保留 `CommandComplete`，展示全部命令 + 轻提示 |
| 正则全匹配 `/.*/` | 注册时静态检查/试运行拒绝，安装时提示 |
| namespace/keyword 冲突 | 注册时拒绝，返回占用方 |
| 路径穿越 | `safeJoin` 校验，拒绝 `..` 和绝对路径 |
| token 过期刷新失败 | 清除本地凭据，提示重新授权 |
| Everything 不可达 | 降级 `es.exe` → 引导提示，不静默失败 |
| 命令执行前计数 | 禁止；仅执行成功后更新 `usage_count` |

---

## 6. 实现顺序建议

1. **存储层**：目录约定 + `safeJoin` + 插件独立 SQLite（kv/documents 表）+ 桥接 API 骨架。
2. **命令表与解析**：`Command` 结构、`ParseInput` 纯函数、`command_usage` 表。
3. **补全与排序**：分档排序、筛选分层、`AlphaKey` 预计算。
4. **内置命令**：`FileIndex` 接口 + Everything HTTP 接入 + `file:`/`dir:` 处理器。
5. **后台任务**：`plugin_schedules` 表 + `jobs.Scheduler` 注册 + `Eval` 投递 + 状态记录。
6. **插件命令**：`registerCommand` 桥接 + `Eval` 执行路由 + 权限裁剪。
7. **OAuth 远程命令**：以 `glb` 为样板，PKCE + secrets + 授权门控。
8. **治理**：卸载清理、并发上限、panic recover、Everything 降级引导。

---

**文档结束**。实现时如有与 mygo 具体 API 签名不符之处，以 mygo 实际文档为准；本文档约定的是**行为语义与数据结构**，接口签名可适配。