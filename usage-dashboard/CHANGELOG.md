# 数据状态固定槽位与构建入口（V5，320px 时间槽可读）

在 V5 固定三行状态槽的基础上：320px 卡片上「更新 13:21」不再被裁成「13」。时间列使用不可收缩的 `minmax(5.75ch, 5.75ch)`，时间槽 `overflow: visible` 且 `min-width: 5.75ch`，窄屏只收紧页边和日期列剩余空间，不以 ellipsis/hidden 让时间槽「通过」测试。页面品牌旁有低调可见的构建标记「V5」。`file://`、聊天附件和静态拷贝路径不会再把任意 https 同源的 `/api/usage` 当作本服务；只有用量服务自己的 `/` 或 `/index.html` 才会实时拉取。缺指标字段仍显示「无分时数据」，不会退回次数。

可交付预览请用全新文件名 `/workspace/用量面板-V5-固定状态-Token修正版.html`（不要复用「用量统计-流畅更新版.html」）。`tests/qa/measure-official-status.html` 在 `file://` 下跨文件 iframe 会被浏览器拦截，会如实报 unsupported，不会记假 PASS；请用受控静态同源 http 打开该测量页。

---

# 数据状态固定槽位与构建入口（V5）

线上截图仍是旧视觉（Token 总值下分日标题写「本月按日调用」、绿框长文含取数秒数并换行跳动），是因为部署用的是过期镜像，不是当前根目录 `app/`。

Windows `usage-dashboard` 根目录里的 `app/static/index.html` 与 `app/server.py` 已是较新源码，但 `usage-dashboard/deploy/image.tar`（2026-11-20 14:12，Asia/Shanghai）打包的仍是旧页：HTML 77237 字节、不含 `status-grid`，标题字面含「本月按日调用」；`server.py` 不含 `total_tokens` / `charged_points`。该 `deploy/compose.yaml` 写着 `build.context: .`，但 `deploy/` 下没有 Dockerfile 和 `app/`，从那里 `up` 会继续用已 load 的旧 `usage-dashboard:local`。

本轮在项目根把数据状态改成固定三行网格：左侧固定标签，数值只在定宽 `tabular-nums` 槽位里更新（范围、截止、状态、更新时间、完整/不完整）。加载 / 在线 / 离线 / 失败 / 换周期 / 月度缺口都保持相同行数和高度，长句不再写入状态框。说明区里「精确起止、记录从、覆盖、取数、缓存、校验」改为固定 7 行槽位，51.8 秒这类数字只填空，不改变行数；静态说明段落不再被改写。缺口显示「不完整」，不会写成完整。个人详情仍按所选指标（次数 / 已扣积分 / 总 Token）出标题和柱值，周期切换不会把次数当成 Token。品牌、平滑动画、9 人名单和未知不冒充 0 保持不变。

构建入口只承认本目录。`build-image.sh` / `build-image.ps1` 会检查 Dockerfile 与 `app/` 是否在同一根下，避免把嵌套 `deploy/` 当成上下文。请沿用已有 `.env` 与 compose 端口配置，不要覆盖环境文件，也不要用过期 `image.tar` 代替重建。本环境若无 Docker daemon，不能声称镜像已构建成功。

浏览器离线验收：`app/static/index.html`，以及 `tests/qa/status-layout-qa.html`（合成数据，测 320 / 390 / 桌面高度）。

---

# 个人详情不显示（V4，前端回归修复）

浏览器 QA 在 `file://`、390px 下点击示例用户/示例用户后，行能选中，但滚到底没有个人详情。

## 根因

动画版把详情改成按 DOM 复用、按桶补丁更新。小时行被插入到 `.hours` 里，但说明文字 `.note` 是 `.hours` 的兄弟节点。代码执行 `host.insertBefore(hour, note)` 时，浏览器会抛出 `NotFoundError`（参照节点不是父节点的子元素）。这个异常发生在 `detail.hidden = false` 之前，于是 `#detail` 一直带着 `hidden`。页面仍使用 `.person:has(#detail[hidden]) { display: none; }` 来收起空的详情分区，整块「个人详情」因此不占布局、滚到底也看不到。行上的选中态在调用 `renderDetail` 之前就已经写好，所以看起来像是点中了但没有详情。这不是功能被删，也不需要去掉 `:has` 或动画。

## 修法

小时行只在 `.hours` 内部按顺序挂接，不再把兄弟 `.note` 当作 insertBefore 参照。显示时同时清掉 `hidden` 属性；补丁过程若再出错，也会在 finally 里揭开面板，避免祖先再被 `:has` 藏住。动画、`:has` 收起空分区、周期/指标联动都保留。

本轮仍只改前端。Windows 上已装 V3 的，用增量包覆盖即可；从 V2 覆盖同样这份增量也能升到本版。配置文件未改。默认 Docker 镜像仍打包 `app/static/index.html`，部署请重建镜像并重建容器。只换该 HTML 也可以先验收详情。

---

# 用量看板流畅更新（V3，前端动效）

本轮只改前端：刷新不再整表重建，柱长和数字从当前显示值平滑过渡到新目标。后端组装逻辑与上一轮 V2 相同，不必为数据口径再改 `server.py`。但默认 Docker 镜像打包的是 `app/static/index.html`，部署仍需重建镜像并重建容器，只换运行中的 HTML 文件也可以先看动效，完整交付仍以重建镜像为准。

## 闪动原因与修法

上一版每次定时刷新都会把排行榜 `innerHTML` 整段重写，新柱又带 `width: 0` 的 CSS 过渡，看起来就像闪一下再从零拉长。现在按稳定的 `client_id` 保留行 DOM，只更新柱长和数字；已展开的个人详情同样原位更新，不会被折叠，滚动和焦点尽量保留。排序用 FLIP 平移，不用瞬移。状态框只有真实状态变化才改样式，更新时间用 `textContent` 原位改写。页面不会 `location.reload`。

动效约 750ms，克制的 Apple 缓动（cubic-bezier 0.22, 1, 0.36, 1），可被刷新、切指标、切周期打断并从当前显示值接续。数据下降也会缩短。相同数据不动画。切指标时立即换单位，不会把次数当成积分来补间。无调用、缺失、未知不伪造中间数字。`prefers-reduced-motion: reduce` 时直接到目标。页面隐藏时取消 rAF 并跳到真值，回来后数值正确。周期轮询、跨天清理、失败回退保持不变。

## 动画演示（不进镜像）

`tests/qa/animation-demo.html` 以及工作区里的 `/workspace/用量统计-动画演示.html` 是合成样例，只供本机浏览器点按钮看增加、减少、相同、中断。它不是业务快照，不连生产接口，Dockerfile 也不会把它拷进镜像。

## 未改动

`.env.example`、`compose.yaml`、`Dockerfile`、构建脚本、`app/server.py` 和数据组装均未改。请继续使用服务器上已有环境变量。

---

# 用量看板修复说明（需重建镜像）

本次修复了部署后发现的三个问题：周期切换时顶部区块跳动、状态和说明过长、个人分时图始终显示调用次数。

## 部署方式

必须重新构建 Docker 镜像，并删除旧容器后重新创建。不能只替换 `index.html`。

分时积分和分时 Token 是服务端在组装小时桶、按日桶时写入的。只覆盖静态 HTML，新容器不会去算这些字段，个人详情在「已扣积分 / 总 Token」下仍会显示「无分时数据」，或继续只有次数。

建议：

```bash
# 在项目目录中，沿用现有 .env / compose 配置，不要覆盖已改过的环境文件
./build-image.sh
docker compose up -d --force-recreate
```

Windows 可用 `.\build-image.ps1` 后同样 `docker compose up -d --force-recreate`。

本包未在构建环境构建镜像（当前没有可用的 Docker daemon）。请在部署机本地构建。

## 页面

- 顶部状态改为固定三行：短日期范围（今天 / 本周起止 / 本月起止 + 截止时刻）、短状态（实时 / 离线快照 / 连接失败 + 时间）、本月记录不完整等必要提示（行高预留，完整时也占位，避免控件跳动）。
- 详细口径、精确范围、覆盖说明默认收在「说明」里。离线、连接失败、本月历史缺失不会被写成完整实时。
- 品牌「科技创新实验室 · api 中转站」、暖浅色细线分区、姓名 16px、46px 行、44px 触控保持不变。
- 个人详情随当前指标切换：次数、已扣积分、总 Token（输入+输出，缓存不另加）。柱长、标题、单位、数值一致；已展开详情会立即更新。周期切换的竞态守卫保留。
- 某小时或某日没有对应指标的原始分时记录时，显示「无分时数据」，不用次数冒充，也不按比例拆分。无调用、无留存、部分记录会分开标注。

## 数据

- 小时桶、按日桶现在包含 `calls` / `charged_points` / `total_tokens` 及是否记录、是否部分记录。
- 已记录但缺失的值不会填成 0。嵌入快照里，12:00 及以后的小时没有完整请求明细，积分在请求级原始备份中也没有保留，这些分时格显示「无分时数据」。11:00 以前且调用次数能与已有请求对上的小时，补入了真实 Token。本周/本月已结束的自然日，以及进行中的今日，按已有 summary 补入积分和 Token。
- 测试用的 `tests/fixtures/synthetic-billing-rows.json` 是合成样例，只用于单测，没有进入页面快照。

## 未改动的文件

`.env.example`、`compose.yaml`、`Dockerfile`、`build-image.sh`、`build-image.ps1` 等构建与运行配置未改。请继续使用服务器上已有的环境变量，不要用占位密钥去打上游。
