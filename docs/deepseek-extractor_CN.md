# DeepSeek 提取器配置与数据来源

CLIProxyAPI 用同一个 DeepSeek 提取器读取 GLM Coding Plan 费率、辅助解析 Codex Credits 费率，以及在发布接口失效时识别 Codex CLI 的稳定版本。网关转发 DeepSeek 模型使用「AI 提供商」中该供应商自己的 Key。 [提取器设置](../internal/glmrates/extractor_config.go) · [网关凭证加载](../internal/watcher/synthesizer/config.go)

## 配置入口

在运行目录的私有 `.env` 中设置。使用根目录 Compose 时放在根目录，使用 `deploy/` 的 Compose 时放在部署目录。

```dotenv
DEEPSEEK_EXTRACTOR_API_KEY=your-deepseek-api-key
# DEEPSEEK_EXTRACTOR_MODEL=deepseek-flash
```

Key 为空时停用模型提取。模型名默认是 `deepseek-flash`。更新 `.env` 后，Docker 部署需重建容器，直接运行需重启服务。 [环境变量样例](../.env.example) · [根目录 Compose](../docker-compose.yml) · [部署 Compose](../deploy/docker-compose.yaml) · [直接启动入口](../cmd/server/main.go)

## 2026 年 11 月 27 日晚至 28 日凌晨的改动

| 阶段 | 工作结果 |
| --- | --- |
| 排查 Codex Business 模型缺失 | 实测确认，同一凭证的模型目录会随请求里的 Codex CLI `client_version` 改变。旧版本请求看到的目录更小。 |
| 接入动态模型目录 | 普通 Codex OAuth 按凭证和工作区拉取模型，用提供商的前缀发布模型名。优先查询稳定 CLI 版本，查版失败时可复用该连接上次验证过的版本。 [版本与上游请求](../internal/auth/codex/model_catalog.go) · [逐凭证刷新](../sdk/cliproxy/service_codex_catalog.go) · [注册入口](../sdk/cliproxy/service_models.go) |
| 接入官方费率同步 | Codex 按个人或 Business 价目表同步 Credits 费率。DeepSeek 自己的计费费率读取 DeepSeek 官网。解析或校验失败时继续使用已验证的费率。 [管理端同步入口](../internal/api/handlers/management/provider_official_rates.go) · [费率校验与保存](../internal/providerrates/store.go) |
| 收敛提取器配置 | 将本机提取器 Key 迁入 `.env`，三处提取逻辑共用同一个环境变量读取入口。6 项定向测试、Go 编译和三份 Compose 渲染通过。 [配置加载](../internal/glmrates/extractor_config.go) · [配置测试](../internal/glmrates/extractor_config_test.go) |

这些代码改动可在本机工作树查看。另一次只读检查发现，部署归档的镜像标签与 Compose 有错位。发布包修复及新代码的远端部署仍待执行。

## 上游来源和相关文件

| 用途 | 网关行为和链接 |
| --- | --- |
| GLM Coding Plan 费率 | 下载智谱的套餐概览。启用提取器时由 DeepSeek 提议费率和规则，代码按原文校验后保存。停用提取器时使用代码解析。 [智谱套餐概览](https://docs.bigmodel.cn/cn/coding-plan/overview.md) · [同步逻辑](../internal/glmrates/store.go) · [提取与校验](../internal/glmrates/model_extractor.go) |
| Codex Credits 费率 | 按个人或 Business 选择价目表。先用代码解析，失败时才使用 DeepSeek，并按价目表原文核对结果。 [个人定价](https://learn.chatgpt.com/docs/pricing.md) · [Business 费率表](https://help.openai.com/en/articles/11481834-chatgpt-rate-card-business-enterpriseedu-credit-based-pricing) · [费率来源代码](../internal/providerrates/store.go) |
| Codex CLI 稳定版本 | 依次查 GitHub 最新发布的 JSON、npm 包的发布元数据。两者都失败时用 DeepSeek 从官方发布页提取并校验。 [GitHub 发布 JSON](https://api.github.com/repos/openai/codex/releases/latest) · [npm 元数据](https://registry.npmjs.org/@openai%2fcodex/latest) · [官方发布页](https://github.com/openai/codex/releases/latest) · [查版实现](../internal/auth/codex/model_catalog.go) |
| 普通 Codex OAuth 模型目录 | 网关把查询到的版本填入 ChatGPT 的内部目录端点 `/backend-api/codex/models?client_version=…`，再按当前 OAuth 工作区查询。 [目录请求实现](../internal/auth/codex/model_catalog.go) · [快照和模型注册](../sdk/cliproxy/service_codex_catalog.go) |
| DeepSeek 自身费率和提取 API | DeepSeek 自身的输入、缓存输入和输出费率由代码解析官方定价。提取器的模型请求使用 DeepSeek Chat Completions 的 JSON 输出模式。 [DeepSeek 定价](https://api-docs.deepseek.com/zh-cn/quick_start/pricing/) · [JSON 输出文档](https://api-docs.deepseek.com/guides/json_mode/) · [费率同步](../internal/providerrates/store.go) |

费率快照存放在有效 `config.yaml` 同级目录的 `data/glm-rate-catalog.json` 和 `data/official-rate-catalog.json`。Codex 模型目录按连接保存在认证目录的 `managed-quota/` 下。 [费率快照路径](../internal/api/server.go) · [模型快照路径](../sdk/cliproxy/service_codex_catalog.go)
