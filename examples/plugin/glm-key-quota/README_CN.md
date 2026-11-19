# GLM Coding Plan 积分额度

GLM 使用积分结算。所有用户共享一个滚动 5 小时池和一个套餐周池，个人额度是相同窗口下的分配上限。每笔消耗满 5 小时恢复；周边界取已核验的套餐周期，不按个人首笔请求或周一零点重置。

客户端只配置一次身份：

```yaml
clients:
  - id: user-a
    api-key: replace-with-downstream-key
    allowed-providers: [glm-coding-plan]
    quotas:
      glm: {five-hour-points: "5000", weekly-points: "25000"}
plugins:
  enabled: true
  configs:
    glm-key-quota:
      enabled: true
      five-hour-points: "28000"
      weekly-points: "140000"
      allowed-models: [glm-5.3, glm-5.3-flash]
      account-id: verified-upstream-account-id
      pool-id: verified-package-pool-id
      weekly-anchor: "2026-11-16T02:15:00Z"
      ledger-path: logs/quota-v2/glm.ndjson
      reservation: "1"
      account-protection: {state-ttl-seconds: 60}
```

上例容量和时间仅示范字段，不能当作实际套餐信息。账号必须与选中的上游凭据绑定。全部用户（包括停用用户）的两项分配之和分别不超过套餐总额。0 或未配置禁止调用；停用不释放分配。API 金额使用十进制字符串，最多 9 位小数。

按官方费率版本冻结该次尝试的模型、时间、价格与工具用量。未缓存输入 = 输入总数 − 缓存命中数。GLM-5.3 的未缓存输入、缓存输入、输出系数分别为 6.9、1.7、24；Flash 分别为 2.3、0.56、8。除以 10000 后，北京时间工作日 14–18 点乘 1，其他时间乘 0.5。已核验的官方 MCP 搜索、读取、仓库调用每次 1.2 积分，不套模型闲时折扣。普通 function calls 不另计官方 MCP 次费。

外置 MCP 直连不在原生 Chat 的监控范围内；未实现的工具路由标记未覆盖，不能记成免费。必要用量缺失、缓存桶矛盾、断流或未知计费项进入待核验，并暂停该用户在相应池的新请求。

GLM、DeepSeek 原生 Chat 保留上游 JSON 字段、SSE 事件和业务错误。客户端使用正式模型 ID 和下游 Key；服务端替换上游凭据并旁路计量。其他协议不自动视为已接入。

每个真实上游尝试先持久化预留，再发送；已知费用与预留释放原子落账。完成通知不能提前释放额度。重启重放未决记录，不能把未知费用当作零。上游实际余量由服务端独立核验，过期或查询失败暂停受管请求。

旧 Token 额度和 estimated_points 保留只读迁移信息，不能改名成准确积分。切换时保留仍未满 5 小时的旧消耗；无法核验时先暂停、排空并处理未决责任。不要直接复用旧账本路径。

在仓库根目录构建 Linux 动态插件：

```powershell
$repo = (Get-Location).Path
docker run --rm --mount "type=bind,source=$repo,target=/src" -w /src/examples/plugin/glm-key-quota/go golang:1.26-bookworm go build -buildmode=c-shared -o /src/plugins/linux/amd64/glm-key-quota.so .
```

主程序和插件均须支持记账契约 v2。插件缺失、停用或版本不符均暂停受管请求。账本采用单进程独占写入，不能由多个副本共享文件。备份和迁移须连同配置、旧账本、新账本及未决记录一起处理；清理历史数据库不会清除账本负债。

费率来源：[智谱官方规则](https://docs.bigmodel.cn/cn/coding-plan/overview)，核验日期 2026-11-16。