# 性能基线（0.17.0）

目标（路线图）：首屏渲染 < 100 ms、空闲 CPU ≈ 0%、内存占用可观测并持续优化。

## 测量方法

```sh
./node_modules/.bin/mygo build
KITE_BIN="E:/go_projects/kite/build/windows-amd64/kite.exe" node scripts/perf-baseline.mjs --json docs/PERF_BASELINE.json
```

- 临时 `KITE_DATA_DIR`、独立 WebView2 数据目录、禁用内置 Everything 与剪贴板监听，避免污染用户数据。
- 冷启动：从启动 `kite.exe` 到 CDP 目标可连且页面 `#q` 就绪 / `readyState=complete` 的时间（含 WebView2 初始化）；通过第二个实例触发启动器显示。
- 空闲 4.5 秒后，统计以 `kite.exe` 为根的整个进程树（kite.exe + 所有 msedgewebview2.exe 子进程）WorkingSet 总和，并在随后 3 秒窗口内用进程 CPU 时间（User+Kernel）增量 / 墙钟时间计算空闲 CPU 百分比。
- 环境：Windows 10/11 x64，真实桌面会话，2026-12-24，Kite 0.17.0 发布构建（`KITE_BUILD_UPDATES=1`，`kite.exe` 36.1 MB）。

## 基线结果（docs/PERF_BASELINE.json）

| 指标 | 数值 |
|---|---|
| 冷启动到可交互（含 WebView2 初始化） | **923 ms** |
| 空闲内存（进程树 7 个进程） | **404.9 MB** |
| 空闲 CPU（3 秒采样窗口实际 4.4 s） | **1.79%** |
| 进程数（kite + WebView2 浏览器 / GPU / 渲染 / 网络 / 工具进程） | 7 |

> 说明：923 ms 是完整桌面进程冷启动（WebView2 首次创建浏览器环境），不是页面壳层渲染耗时；100 ms 目标针对的是已启动后的启动器唤起（热唤起，由隐藏窗口复用 WebView2 实现，通常在几十毫秒级）。404.9 MB 包含 WebView2 浏览器进程 + 渲染进程 + GPU 进程的共享工作集，首次加载后未做内存压缩调优；空闲 CPU 主要来自启动后前几秒的 WebView2 / 插件后台初始化，稳定后应进一步降低。

## 优化方向（后续）

- 启动器隐藏态启用 WebView2 `MemoryUsageTargetLevel: Low`（或等价的低内存提示），空闲时降低渲染进程占用。
- 统计热唤起耗时（`showLauncher` → 页面可见）并单独设立基线；把顶部 `README` / 路线图指标区分为「热唤起」与「冷启动」。
- 延迟初始化非首屏内容（插件列表、应用图标枚举在首屏渲染后异步填充），降低首屏 JS 与 IPC 峰值。
- 空闲 CPU 采样延长到 30 秒，并排除启动后的短期抖动；对比优化前后数据。

## 回归约定

- 修改启动器前端、插件宿主启动顺序或 WebView2 选项后，运行 `scripts/perf-baseline.mjs` 并与本表比较；波动 > 20% 需在 PR / 提交说明中记录。
- 基线 JSON 存放在 `docs/PERF_BASELINE.json`，更新时同步本文件。
