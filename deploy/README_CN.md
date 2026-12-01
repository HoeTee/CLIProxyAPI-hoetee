# CLIProxyAPI 迁移部署包

本包按“先启动管理页，再在前端配置额度”准备。用户ID、密钥、权限、授权、账本及历史数据保留。旧配置完整保存在 `config.legacy.yaml`；生效的 `config.yaml` 不猜测新额度，受管服务在配置就绪前拒绝调用。

## 首次部署与启动

目标服务器需要 Docker 和 Docker Compose，CPU 架构为 **Linux/amd64**。把整个 `deploy` 目录复制到服务器。下面的 `cd deploy` 在它的上一级目录执行；如果已经位于 `deploy` 内，跳过这一行。

```bash
cd deploy
sha256sum -c SHA256SUMS
docker load -i image.tar
docker compose -f docker-compose.yaml up -d
docker compose -f docker-compose.yaml ps
```

`docker load` 导入包内镜像；`up -d` 在后台启动服务。Compose 已设置不拉取镜像，也没有源码构建步骤，所以启动命令不需要另外添加 `--no-build --pull never`。`ps` 中的服务应显示为 `Up`。

两份服务器启动文件由仓库根目录的 `docker-compose.yml` 生成。默认使用包内镜像。若服务器单独导入了不同标签的镜像，在部署目录的 `.env` 中设置 `CLI_PROXY_IMAGE`。

## 使用 docker-compose 命令

`docker-compose` 这个命令名本身不决定版本。如果它报 `name` 或 `pull_policy` 不受支持，使用包内的旧版兼容文件：

```bash
docker load -i image.tar
docker-compose -p cliproxyapi -f docker-compose.legacy.yaml config -q
docker-compose -p cliproxyapi -f docker-compose.legacy.yaml up -d
docker-compose -p cliproxyapi -f docker-compose.legacy.yaml ps
```

兼容文件使用格式 3.3，保留同一个镜像、容器名、端口与数据挂载；`-p cliproxyapi` 保持现有项目和 `cliproxyapi_default` 网络，供 Nginx 继续连接。不要省略 `-p`。查看日志、重启和停止时也保留同样的 `-p` 与 `-f` 参数。

已经上传了旧更新包而没有兼容文件时，可在服务器的 `deploy` 目录从现有文件生成：

```bash
sed -e '/^name:/d' -e '/^[[:space:]]*pull_policy:/d' docker-compose.yaml > docker-compose.legacy.yaml
sed -i '1i version: "3.3"' docker-compose.legacy.yaml
```

以上仅生成兼容文件，原配置与运行数据保持不变。

## 浏览器访问地址

当前服务器已经使用独立的 HTTPS 反向代理管理入口。2026-11-18 已在浏览器观察到现有版本的管理页面可访问：

**[管理页面：https://tsen.ai-union.club/management.html](https://tsen.ai-union.club/management.html)**

| 用途 | 地址 |
| --- | --- |
| 当前服务器的 HTTPS 管理入口 | `https://tsen.ai-union.club/management.html` |
| 主服务 HTTP 直连管理页（公网连通性未通过） | `http://43.160.200.125:8317/management.html` |
| 在服务器本机访问管理页面 | `http://localhost:8317/management.html` |
| API Base URL（HTTP 直连，公网待核验） | `http://43.160.200.125:8317/v1` |

主服务默认使用 **HTTP 8317**，HTTPS 由单独的 Nginx 提供。主服务启动命令不会自动部署域名、证书或 Nginx。换服务器时需按实际域名/IP 和入口重新确认；在自己电脑上访问 `localhost` 指向的是自己电脑，不是远程服务器。根路径 `/` 不是主服务管理页面，请保留 `/management.html`。

现有 `nginx/tsen.conf` 只代理管理页面和管理接口，**不代理 `/v1` 模型接口**，因此不要把 HTTPS 管理域名直接当作模型 API Base URL。模型 API 的外部入口需要另行配置和验证。

用原管理密钥登录管理页面；API 客户端使用用户 API Key，两者用途不同。进入“额度与分配 → 套餐与上限”，选择已有上游连接，点击“读取套餐”。页面自动显示可核验的套餐额度与周重置时间；需要时勾选“设置本地上限”，并勾选允许模型后保存。再进入“用户分配”，按租户筛选并调整个人额度，也可以选中用户后批量设置。超出本地或已核验上游额度时可保存，实际调用仍受生效额度约束。账号 ID、套餐池、账本路径、单次预留与缓存秒数由系统管理，不需要填写。

Codex 使用手动填写的本地每周 Credits 预算，不读取或推算套餐总 Credits；即使订阅按月付费，本地预算仍按确认的周周期分配与重置。上游状态和重置时间另行核验，未核验时可先保存预算，但调用仍暂停。其他供应商无法提供可靠套餐数据时，页面会明确显示未能核验。历史排名、日期筛选及请求/Token 图表统一在“用量历史”。

## API 调用示例

管理页「快速开始」可以按供应商和模型生成 curl、Python、TypeScript 和 Go 示例。复制前核对 API Base URL 和完整请求端点。

下面的 Bash 命令在 **Ubuntu 服务器终端**执行。先在管理页“租户与用户”中创建或选择用户，取得该用户的 **API Key**，并为其配置模型权限和可用额度。这里不能使用管理密钥或上游供应商密钥；请求中无需填写租户，系统根据用户 Key 识别归属。

### 1. 设置地址和用户 Key

```bash
export PROXY_BASE_URL='http://127.0.0.1:8317/v1'
read -rs -p '粘贴用户 API Key，然后按回车: ' PROXY_API_KEY
echo
```

### 2. 查看模型列表

```bash
curl --noproxy '*' -sS "$PROXY_BASE_URL/models" \
  -H "Authorization: Bearer $PROXY_API_KEY"
```

下面以包内 GLM 连接的 `glm-5.3` 为例。若模型列表没有这个 ID，使用列表中的实际模型 ID，并确认该用户有调用权限。模型列表可读取，不代表上游套餐状态及额度一定已就绪。

### 3. 发送一次对话请求

```bash
curl --noproxy '*' -sS "$PROXY_BASE_URL/chat/completions" \
  -H "Authorization: Bearer $PROXY_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"glm-5.3","messages":[{"role":"user","content":"你好，请只回复 OK"}],"stream":false}'
```

成功时返回 JSON，回答文本在 `choices[0].message.content`。发送模型请求会产生实际用量。

### 4. 流式返回

```bash
curl --noproxy '*' -N -sS "$PROXY_BASE_URL/chat/completions" \
  -H "Authorization: Bearer $PROXY_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"glm-5.3","messages":[{"role":"user","content":"你好"}],"stream":true}'
```

流式结果使用 SSE，逐条返回 `data:` 事件。

### 从自己电脑或客户端调用

当前 HTTPS 管理域名尚未配置模型 API 路由，公网 `8317` 的可达性也未验证。可以先在 **自己电脑的终端**建立 SSH 隧道，并保持该终端打开：

```bash
ssh -N -L 18317:127.0.0.1:8317 ubuntu@43.160.200.125
```

然后在自己电脑的另一个终端使用同样的请求示例，将地址设置为：

```bash
export PROXY_BASE_URL='http://127.0.0.1:18317/v1'
```

OpenAI 兼容客户端的 Base URL 填 `http://127.0.0.1:18317/v1`，API Key 填用户 Key，模型填已配置且允许调用的模型 ID。隧道关闭后该地址不再可用。服务器本机运行的客户端直接使用 `http://127.0.0.1:8317/v1`。配置独立的 HTTPS 模型 API 入口后，再改为经核验的外部地址。

调用失败时查看响应中的错误说明及服务日志。当前受管额度耗尽、未分配额度或上游状态未就绪等拒绝情况返回 HTTP **503**；不要将它误认为一定是服务进程没有启动。

## 日常启动、日志和停止

以下命令都在服务器的 `deploy` 目录内执行。镜像已经导入后，日常启动只需：

```bash
docker compose -f docker-compose.yaml up -d
```

查看运行状态：

```bash
docker compose -f docker-compose.yaml ps
```

查看最近 100 行日志并持续跟踪：

```bash
docker compose -f docker-compose.yaml logs -f --tail 100 cli-proxy-api
```

按 `Ctrl+C` 只退出日志查看，不停止服务。

重启服务：

```bash
docker compose -f docker-compose.yaml restart cli-proxy-api
```

停止服务并保留数据：

```bash
docker compose -f docker-compose.yaml stop cli-proxy-api
```

## 页面打不开时

先在服务器执行：

```bash
docker compose -f docker-compose.yaml ps
docker compose -f docker-compose.yaml logs --tail 100 cli-proxy-api
curl --noproxy '*' --connect-timeout 5 --max-time 10 -sS -o /dev/null -w 'HTTP %{http_code}\n' http://127.0.0.1:8317/management.html
```

- 服务未显示 `Up`：根据日志检查启动错误。
- 本机连接失败或超时：先检查服务是否启动、端口是否发布以及启动日志，不据此认定是公网防火墙问题。
- 本机返回 HTTP 404/503：检查管理页面是否被禁用或管理资源是否加载失败，并查看日志。
- 本机返回 HTTP 200，自己电脑无法访问：检查服务器防火墙和云服务器安全组，允许需要访问的来源连接 TCP `8317`；本 Compose 已映射 `8317:8317`。
- 管理页面能打开但登录失败：使用原管理密钥；不要把用户 API Key 填到管理登录框。

包内配置已启用远程管理并监听 `8317`。如果自行修改配置，需保留 `host: ''` 或 `0.0.0.0`、`port: 8317`、`remote-management.allow-remote: true` 和非空管理密钥。此前隔离启动及管理接口检查通过；2026-11-18 从文档编写环境访问截图中的公网地址请求超时，尚未确定服务器端原因，不能将该地址标记为访问通过。

`nginx/` 是单独的可选 HTTPS 入口，执行上面的主服务启动命令不会启动它。若另行部署反向代理，应按实际域名、证书和代理配置确认访问入口，不能把主服务的 HTTP 地址当成已部署的 HTTPS 入口。

## 迁移处理

### v0.0.2 待结算准入修复

普通请求已发送但缺少最终用量时，保留原待结算记录与预留，按“上限 − 当前周期已结算用量 − 未释放预留”判断后续请求是否可放行，不再因单笔普通待结算冻结用户。未释放预留跨窗口、跨周和重启后继续占用；数据矛盾、未知核账原因或账本故障仍拦截。明确未发送的请求在结束时释放预留。重复补结算沿用原请求及计费事件标识，不重复扣费；不会因等待时间长而按零用量处理。

更新包为 `deploy-update-v0.0.3.tar.gz`，服务镜像为 `cli-proxy-api:v0.0.3`。保留服务器现有配置、插件及数据，只替换包内镜像和启动文件；完整步骤见 [更新说明](UPDATE_CN.md)。v0.0.1 的原更新压缩包继续保留。待结算恢复仍受用户权限、上游状态和剩余额度约束，不能保证每笔历史异常都可直接放行。

- `config.legacy.yaml` 是原配置的逐字备份；`config.yaml` 移除了旧的三个受管策略和旧用户额度，其他用户身份、密钥与权限保留。
- 没有把Token/USD换算成积分/Credits，没有填入示例额度。未配置策略或未分配额度时，受管调用失败关闭。
- 三个额度库更新为镜像内匹配版本，旧库保存在 `legacy-plugins/`；非额度插件和数据未替换。
- `auths/`、`plugins/`、`logs/`、`data/` 与配置一起迁移。旧账本保留，不清零或重新定价。
- 历史库使用SQLite一致性备份API，完整性和逻辑内容核对通过。源Docker历史卷为空，因此来自项目 `data/usage.sqlite`。
- 原有 `nginx/` 可选HTTPS配置保留，本Compose不自动启动它。

本地额度保存不等于上游状态已经核验。账号/套餐状态或旧账责任尚未核验时，界面会显示暂停或待确认，受管调用继续被拒绝；这不妨碍先使用管理页配置。若遇旧账迁移提示，请保留账本并按提示处理，不要通过删除文件绕过。

镜像标签为 `cli-proxy-api:v0.0.3`，Compose服务名为 `cli-proxy-api`。目标机不需要项目源码、Go或Node。如原终端使用 `GLM_CODING_PLAN_API_KEY`/`DEPLOY`，在目标机重新设置或放入本目录 `.env`。

更新时保留配置和数据目录，只加载新镜像并更新标签。不要同时运行两套独立财务账本。再次迁移需停止接入并关闭服务后整体备份，或使用SQLite一致性在线备份。目录含真实密钥和授权，请按敏感文件保管。
