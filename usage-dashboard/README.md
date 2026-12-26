# 用量统计面板（日 / 周 / 月）

本目录是可移植的用量统计服务：页面与只读桥接服务放在一起。把整个 `usage-dashboard` 文件夹放到任意位置即可运行，不依赖原来的 box 路径。

- 页面品牌：科技创新实验室 · api 中转站
- 统计周期：北京时间（Asia/Shanghai）当日 00:00、本周一 00:00、本月 1 日 00:00 起算，统计到快照截止时间，不含截止时刻
- 直接用浏览器打开 `app/static/index.html` 是**离线快照**，不会自动更新
- 只有通过本服务同源打开页面（例如 `http://127.0.0.1:18765/`）才会尝试每 10 秒刷新

## 与管理端核对用量

1. 在看板选择提供商、租户、当日／本周／本月和指标。切换租户会保留周期与指标，跨计费单位时会说明为何切回调用次数。
2. 在数据状态里复制北京时间截止点。快照过期时沿用原截止点。
3. 在中转站「用量历史」选择相同的提供商、租户和自然周期，点「按看板截止时间查询」并粘贴。核对个人用量时还要选中同一用户。
4. 核对指标、计费单位和数据覆盖范围。固定区间下刷新仍查询同一段时间。点「解除固定」后恢复相对时间。

用户排行只列出在所选提供商、租户和统计周期内有用量记录的用户。调用次数、输入与输出 Token 总数或扣费金额任一大于零即可列入。

点击排行中的用户即可在该行下方查看详情。再次点击、选择「收起详情」或按 Esc 都能收起。

## 目录说明

```
usage-dashboard/
  app/server.py          # 桥接服务（仅标准库）
  app/periods.py
  app/static/index.html  # 分区版页面（含标明日期的离线快照）
  tests/                 # 离线单测与夹具
  Dockerfile             # 最小镜像，非 root，不写入密钥
  compose.yaml
  build-image.sh         # Linux / macOS 构建镜像
  build-image.ps1        # Windows 构建镜像
  .env.example           # 占位配置，请复制为 .env
  requirements.txt       # 空依赖说明，无需 pip
```

不要把管理密钥写进 Dockerfile、构建参数、本目录里的任何已提交文件或镜像层。

## 唯一构建入口

Docker 的 `build.context` 必须是**本目录**（含 `Dockerfile` 和 `app/static/index.html`）。不要在旁边再放一份 `usage-dashboard`，也不要在本目录内再复制一套 `app/` 到 `deploy/` 再作为构建上下文。服务器上若使用类似 `~/deploy_cliproxyapi/dashboard/deploy` 的路径，该目录应是本项目根的拷贝，而不是只含旧 `image.tar` 的文件夹。更新后请在项目根执行 `./build-image.sh` 或 `.uild-image.ps1`，再 `docker compose up -d --force-recreate`，沿用已有 `.env` 与 compose 端口/环境配置，不要覆盖已改过的环境文件，也不要用 `docker load` 载入过期的 `image.tar` 代替重建。

## 本机直接运行

需要 Python 3.10+，无需安装第三方包。

1. 复制 `.env.example` 为 `.env`，设置 `USAGE_UPSTREAM` 和 `CLIPROXY_MANAGEMENT_KEY`。使用只读连接时，让看板的 `CLIPROXY_MANAGEMENT_KEY` 与中转站的 `USAGE_BOARD_KEY` 取同一个独立密钥。看板的 `USAGE_TENANTS` 应限定在中转站 `USAGE_BOARD_TENANTS` 允许的范围内。
2. 在当前目录加载环境变量后启动（默认只监听 `127.0.0.1:18765`）：

Linux / macOS：

```bash
set -a
source .env
set +a
python3 app/server.py
```

Windows PowerShell：

```powershell
Get-Content .env | ForEach-Object {
  if ($_ -match '^\s*#' -or $_ -notmatch '=') { return }
  $k,$v = $_.Split('=',2)
  [System.Environment]::SetEnvironmentVariable($k.Trim(), $v.Trim())
}
python app/server.py
```

3. 浏览器打开 <http://127.0.0.1:18765/>。

未设置读取密钥时，进程仍会启动，`/health` 可用。`/api/options` 和 `/api/usage` 返回 503。页面显示“未配置”并隐藏总览。只有成功读取报表后才显示零调用。离线快照仅在直接打开 HTML 文件时可见，服务器返回的页面不附带其他租户的历史快照。

可选环境变量：

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `CLIPROXY_MANAGEMENT_KEY` | （空） | 看板只读密钥或管理密钥，仅运行时需要 |
| `USAGE_UPSTREAM` | `https://tsen.ai-union.club` | 上游管理 API 根地址 |
| `USAGE_TENANTS` | （空） | 看板允许显示和查询的租户 ID，多个 ID 用英文逗号分隔。留空时使用看板凭证允许的全部租户。切换供应商后，租户列表进一步按该供应商的用量记录筛选。 |
| `USAGE_DASHBOARD_IMAGE` | `usage-dashboard:local`（Compose） | 看板镜像名和标签。 |
| `USAGE_DASHBOARD_VERSION` | 镜像标签 | 页面左上角的版本号，例如 `v0.2.0`。没有配置版本号或镜像标签时隐藏。修改 `.env` 后重新创建看板容器即可。 |
| `USAGE_BIND_HOST` | `127.0.0.1` | 监听地址。容器内请设为 `0.0.0.0` |
| `USAGE_PORT` | `18765` | 监听端口。容器内为 `8080` |
| `USAGE_SNAPSHOT_DIR` | `usage-dashboard/data/snapshots`（源码运行） | 快照目录。Docker 镜像使用 `/var/lib/usage-dashboard/snapshots`。 |

## 构建 Docker 镜像

构建脚本只构建镜像，**不会启动容器，也不会改防火墙或生产环境**。在本目录执行：

Linux / macOS：

```bash
./build-image.sh
# 或指定标签
./build-image.sh my-registry/usage-dashboard:1.0
```

Windows PowerShell：

```powershell
.\build-image.ps1
.\build-image.ps1 my-registry/usage-dashboard:1.0
```

脚本会检查 docker CLI 和 daemon；失败时以非零状态退出。

## 用 Compose 运行（默认仅本机回环）

```bash
cp .env.example .env   # 然后编辑 .env，填入密钥
docker compose up --build
```

默认发布 `127.0.0.1:18765` → 容器 `8080`，只允许本机访问。打开 <http://127.0.0.1:18765/>。

### 手机或局域网访问

当前配置不对公网开放。若需要同一局域网的手机访问，必须由你明确改主机端口绑定（例如把 `127.0.0.1:18765:8080` 改成 `0.0.0.0:18765:8080` 或具体网卡地址），并自行确认风险。改完后用手机访问 `http://<电脑局域网IP>:18765/`，页面需由该服务同源提供才能实时刷新。不要把管理密钥放进镜像或提交到仓库。

## 用量快照

看板启动后在后台生成报表，之后每五分钟更新一次。页面打开及切换时读取已生成的报表。页面分别显示用量截止时间和快照生成时间。第一次生成前显示等待状态，更新失败时显示上一份成功快照及其截止时间。

源码运行时，最新快照保存在 `usage-dashboard/data/snapshots/latest.json`。在 Docker 内，文件位于 `/var/lib/usage-dashboard/snapshots/latest.json`，由 Compose 的 `usage-dashboard-snapshots` 数据卷保存。要在替换容器后继续读取已有快照，沿用同一个数据卷。直接打开 `app/static/index.html` 显示的是文件内嵌的离线样本。

## 看板 API

| 路径 | 参数及返回 |
| --- | --- |
| `GET /api/options` | 返回可用的 `providers`、允许查询的 `tenants` 和 `defaults`。带 `provider` 时，从快照筛出该供应商在今天、本周或本月有调用的租户。传入空的 `provider` 值时使用默认提供商。 |
| `GET /api/usage?period=week&provider=codex&tenant=union_staff` | `period` 必填，支持 `today`、`week`、`month`。`provider` 和 `tenant` 可选，值取自选项接口。不带 `provider` 时保留跨提供商汇总。 |
| `GET /api/today` | 兼容旧版的今日汇总。 |

看板使用中转站的 `view=report_series` 生成快照。今日按小时汇总，本周和本月复用按天汇总的数据。本周从周一算起，即使周一在上个月。本月从当月 1 日算起。接口沿用当前授权检查。请求报表或按提供商筛选租户时，如果没有匹配的快照，返回 HTTP 503 和 `snapshot_pending`。

`/api/usage` 和 `/api/today` 在现有报表字段之外返回 `snapshot_generated_at` 和 `snapshot_stale`。前者是快照生成时间，后者表示显示的快照已经过期或更新失败。`to` 仍为报表的统计截止时间。

指定范围的用量返回包含实际 `provider`、`tenant`、`tenant_name` 和 `billing_unit`。计费金额字段 `billed_amount` 是精确的小数字符串或 `null`，按 `billing_unit` 区分 `points`、`credits`、`CNY` 和火山方舟的 `AFP`。选中方舟提供商时，扣费指标显示「已扣 AFP」。未知的提供商返回 400，未授权的租户返回 403。

## 运行测试

在本目录执行（离线，不访问上游）：

```bash
python3 -m unittest discover -s tests -v
node tests/test_time_and_poll.js
node tests/test_period_logic.js
node tests/test_detail_and_layout.js
node tests/test_detail_visibility.js
node tests/test_motion.js
node tests/test_status_slots.js
```

浏览器离线验收（不打上游）：

- 官方页面：`app/static/index.html`（离线快照，不是实时数据）
- 状态区固定尺寸：`tests/qa/status-layout-qa.html`（合成数据，可切换在线/失败/加载/长短数值与月度缺口）
- 动画演示：`tests/qa/animation-demo.html`（合成样例，不是业务快照）

