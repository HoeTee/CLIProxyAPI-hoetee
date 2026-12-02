# Codex 每周 Credits 额度

Codex 以 Credits 直接计量。管理员配置共享周总额和每个客户端的周分配；所有用户（包括停用用户）分配之和不得超过总额。Pro 100 美元套餐不新增本地 5 小时池，也不从月费推算固定周 Credits 总容量。

```yaml
clients:
  - id: user-a
    api-key: replace-with-downstream-key
    allowed-providers: [codex]
    quotas:
      codex: {weekly-credits: "50"}
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      weekly-credits: "200"
      account-id: verified-plan-account-id
      pool-id: verified-plan-pool-id
      weekly-anchor: "2026-11-16T02:15:00Z"
      ledger-path: logs/quota-v2/codex.ndjson
      reservation: "1"
      account-protection: {stop-used-percent: 90, state-ttl-seconds: 60}
```

这些数值和时间只是字段示例。实际本地总额由管理员确定；账号、额度桶、周边界、余量来源必须核验。0 或未配置额度禁止该用户调用。保护阈值须在 (0,100]，90 是本地策略而非官方套餐容量。API 金额用十进制字符串，最多 9 位小数。

Standard GPT-6.1 Sol 每百万未缓存输入、缓存输入、输出分别计 50、2.5、250 Credits；GPT-6 Luna 分别为 2.5、0.25、12.5。Fast 的 Credits 倍率为 2，与套餐内消耗倍率 2.5 分开。推理 Token 若已含在输出中不重复收费，不收单独缓存写入费，不经美元中转换算。

每次实际上游发送冻结费率版本、模型、速度、账号、池和周期。实际费用保留固定 10^-9 单位精度，合计后仅舍入一次。累计用量修正只追加新目标与已入账目标的差额。失败但已上报费用仍记账；缺失关键用量保留预留和待核验责任。

上游套餐余量与本地 Credits 独立限流。使用实际账号的窗口时长与桶标识识别周限制，不能固定认定 Secondary 是周额度。状态过期或账号受限时停止新请求，外部客户端产生的套餐消耗也计入整体保护。不会发送付费模型请求来探测余量，不自动买额度或切换到付费 API Key。

管理端「认证 / OAuth」新增独立官方 Plan 连接：动态注册、PKCE/state/nonce、JWKS 验签、直接调用 scope 和部署适用性分别核验。旧 CLI 导入或单纯 JWT 解码不等于已核验。官方连接使用 api.openai.com/v1/responses，HTTP 使用 store=false、stream=true。Chat 是本项目的显式适配，未支持的采样或输出上限字段明确拒绝。多人远程托管的适用方式须取得官方依据后再启用。

旧 weekly-usd/reservation-usd/cost_usd 保留旧单位，只读迁移；不能乘任意系数转换成 Credits。使用新账本并确认切换边界、在途请求和未决责任。停用、改额、Key 轮换和历史清理均不抹去已用与未决费用。

在仓库根目录构建 Linux 动态插件：

```powershell
$repo = (Get-Location).Path
docker run --rm --mount "type=bind,source=$repo,target=/src" -w /src/examples/plugin/codex-key-quota/go golang:1.26-bookworm go build -buildmode=c-shared -o /src/plugins/linux/amd64/codex-key-quota.so .
```

使用记账契约 v2 主程序与插件。单账本只允许一个进程写入；插件缺失、停用、不兼容或账本不可用均暂停服务。不要直接回滚为只认识美元账本的旧版本继续计费。

来源：[官方 Credits 价格](https://learn.chatgpt.com/docs/pricing)、[官方身份核验](https://developers.openai.com/siwc/token-sharing-open-source/sign-in)、[官方推理接口](https://developers.openai.com/siwc/token-sharing-open-source/models-and-inference)，核验日期 2026-11-16。