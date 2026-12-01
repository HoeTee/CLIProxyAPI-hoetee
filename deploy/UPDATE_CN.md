# 更新到 v0.0.3

管理页「快速开始」新增 curl、Python、TypeScript、Go 示例及独立的客户端配置。额度页可按租户批量分配，允许超额配置并提示当前生效限制。顶部通知跟随管理页语言。

更新包只含镜像、Compose 和说明文件，保留服务器现有配置、授权、插件、账本和历史。服务镜像为 `cli-proxy-api:v0.0.3`，财务契约仍为 v2；此版本可继续使用现有匹配的 v2 额度插件。服务器无需安装 Go 或取得源码。

## 上传更新包

在包含 `deploy-update-v0.0.3.tar.gz` 的自己电脑终端执行：

```bash
scp deploy-update-v0.0.3.tar.gz ubuntu@43.160.200.125:/home/ubuntu/deploy_cliproxyapi/
```

## 在服务器更新并启动

下面命令在 Ubuntu 服务器执行。兼容文件适用于之前不支持顶层 `name` 的 `docker-compose`：

```bash
cd ~/deploy_cliproxyapi/deploy
tar -xzf ../deploy-update-v0.0.3.tar.gz
sha256sum -c IMAGE_SHA256SUMS
docker load -i image.tar
docker-compose -p cliproxyapi -f docker-compose.legacy.yaml config -q
docker-compose -p cliproxyapi -f docker-compose.legacy.yaml up -d
docker-compose -p cliproxyapi -f docker-compose.legacy.yaml ps
```

如果使用新版 `docker compose`，加载镜像后的启动命令也可以使用：

```bash
docker compose -f docker-compose.yaml up -d
docker compose -f docker-compose.yaml ps
```

两个文件使用相同的服务、容器名、项目网络和持久化挂载。选择一种方式即可。`up -d` 会用新镜像重建服务容器，不会重置挂载目录中的配置和账本。

## 验证版本与状态

```bash
docker logs --tail 60 cli-proxy-api
docker inspect cli-proxy-api --format '{{.Config.Image}}'
curl --noproxy '*' --max-time 10 -sS -o /dev/null -w 'HTTP %{http_code}\n' http://127.0.0.1:8317/management.html
```

镜像应显示 `cli-proxy-api:v0.0.3`，日志版本应为 `v0.0.3`，管理页本机检查应返回 HTTP 200。当前 HTTPS 管理入口仍是 `https://tsen.ai-union.club/management.html`；现有 Nginx 配置不会被本更新包替换。

原有普通待结算记录会继续占用预留。额度足够时可恢复后续请求，旧账需在取得完整可信用量后沿用原请求身份补结算；本次没有新增上游逐请求查账能力或管理员核账页面。预留并不是该请求最终计费的上限。调整额度、轮换 Key 和等待周期重置都不会将未知用量自动变成零。

原 `deploy-update-v0.0.2.tar.gz` 与镜像标签可用于回退。若已保存超额额度，回退前先将配置调整至旧版可接受的范围，否则旧版会拒绝加载。不要把本地完整迁移包中的 `config.yaml`、`auths/`、`plugins/`、`logs/` 或 `data/` 覆盖到已修改过的服务器目录。
