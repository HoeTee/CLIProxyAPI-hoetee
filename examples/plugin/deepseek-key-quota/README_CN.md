# DeepSeek 累计人民币额度

每个客户端配置累计 CNY 预算，不按周或按月自动清零。总体本地余额是各客户端 max(上限−已用,0) 的和，不用某人的超额抵扣别人的余额。官方账号余额独立显示、独立限制。

```yaml
clients:
  - id: user-a
    api-key: replace-with-downstream-key
    allowed-providers: [deepseek]
    quotas:
      deepseek: {limit-cny: "100"}
plugins:
  enabled: true
  configs:
    deepseek-key-quota:
      enabled: true
      account-id: verified-deepseek-account-id
      pool-id: verified-deepseek-pool-id
      ledger-path: logs/quota-v2/deepseek.ndjson
      reservation: "0.01"
      calendar-version: verified-cn-holidays-2026
      calendar-source: verified-official-holiday-announcement-url
      calendar-valid-from: "2025-12-31T16:00:00Z"
      calendar-valid-until: "2026-12-31T16:00:00Z"
      holidays: []
      account-protection: {state-ttl-seconds: 60}
```

示例账号标识须替换为已核验的绑定；日历来源、覆盖区间与节假日列表也须核验后填写。覆盖区间左闭右开，超出区间暂停新请求，不能把未维护年份默认为无节假日。0 或未配置额度禁止调用，不表示无限。所有用户均在页面显示。客户端 Key 只配置在 clients 中，轮换保留稳定 ID 与历史。

## 价格版本

价格核验于 2026-11-16，单位是每百万 Token 人民币：

| 模型 | 时段 | 缓存命中 | 未命中输入 | 输出 |
|---|---|---:|---:|---:|
| deepseek-flash | 闲时 | 0.02 | 1 | 4 |
| deepseek-flash | 高峰 | 0.04 | 2 | 8 |
| deepseek-v4-pro | 闲时 | 0.15 | 4.5 | 13.5 |
| deepseek-v4-pro | 高峰 | 0.30 | 9 | 27 |

高峰为北京时间工作日 [09:00,12:00)、[14:00,18:00)，排除中国法定节假日；其余使用闲时表。调休上班日不自行当成周一至周五。按实际准备发送上游的 dispatch_at 判档，冻结日历和价格版本；异步落账不按当时最新价格重算。

优先读取 prompt_cache_hit_tokens、prompt_cache_miss_tokens、completion_tokens；必要时从已核验的总输入和缓存子集推导，负桶或不一致不能记零。工具使用 usage.server_tool_use 的 tool_search/tool_fetch/tool_image_search 计费次数，每次 0.005 元；不是 tool_calls 的长度。只有已知完整协议明确约定省略代表零时才补零，缺失整个 usage 或断流仍进入待核验。

独立 OCR/语音等未接入路由不宣称已计入。已接入模型与工具总费用合计后一次 half-up 舍入到 10^-9 元，API 使用十进制字符串。固定费率来源及计数随事件保存。

## 持久记账与转发

每个真实上游尝试在发送前持久化预留，失败但已有明确用量仍扣费。完成事件不提前释放预留。断流、未知计量或矛盾用量保留 pending，重启恢复后继续阻止相应客户端新请求，须有证据才释放。

原生 Chat 旁路计量，保留 JSON 扩展、工具签名、reasoning_content、SSE 事件与上游业务错误。下游 Key 在中转站鉴权后替换为上游凭据。其他协议或媒体路由须另行验收。

旧累计费用保留原金额与历史费率，不套新价格重算。切换新账本前备份、排空在途请求、核对未决责任并生成只读迁移预览；不要把旧余额初始化为零。历史数据库是账本的投影，清理历史不能删除预算负债。单账本只能由一个进程写入。

构建 Linux 动态插件：

```powershell
$repo = (Get-Location).Path
docker run --rm --mount "type=bind,source=$repo,target=/src" -w /src/examples/plugin/deepseek-key-quota/go golang:1.26-bookworm go build -buildmode=c-shared -o /src/plugins/linux/amd64/deepseek-key-quota.so .
```

主程序与插件都须支持记账契约 v2。缺失、停用、不兼容或上游状态过期时暂停受管请求。

来源：[官方价格](https://api-docs.deepseek.com/zh-cn/quick_start/pricing/)、[官方工具计费用量](https://api-docs.deepseek.com/zh-cn/guides/web_tools/)、[WorkBuddy 接入](https://api-docs.deepseek.com/zh-cn/quick_start/agent_integrations/workbuddy/)。
