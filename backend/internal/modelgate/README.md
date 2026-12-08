# modelgate — 模型网关

统一 Provider 接口，封装 OpenAI / Grok / Claude / DeepSeek 四种上游协议。
官方直连与中转只差 `BaseURL + APIKey`；同一模型一条路由由上层保证，本包不做路由竞争、不重试、不落库、不计费。

## 整合方式（httpapi / worker）

```go
provider, err := modelgate.New(modelgate.Config{
    Vendor:  modelgate.VendorOpenAI, // 按模型路由选厂商，协议只调自己的模型
    BaseURL: channel.Endpoint,       // 官方或中转根地址，可带或不带 /v1
    APIKey:  secret,                 // 上层从密钥存储取出明文传入
    Timeout: 120 * time.Second,
})

// 对话（非流式 / 流式）
resp, err := provider.Chat(ctx, modelgate.ChatRequest{Model: model, Messages: msgs})
resp, err := provider.ChatStream(ctx, req, func(ev modelgate.StreamEvent) error {
    // 同步回调：把 ev.ContentDelta 写给客户端并 Flush；返回 error 中止流
    return nil
})
// 流式出错时 resp 仍含已输出内容与（若上游已给）确认用量，按已输出封顶结算。

// 生图：SubmitImage 同步完成直接带图；异步中转返回 pending/running + TaskID
result, err := provider.SubmitImage(ctx, modelgate.ImageRequest{Model: model, Prompt: prompt, N: n})
if result.Status == modelgate.TaskPending || result.Status == modelgate.TaskRunning {
    // 先持久化 result.TaskID，再由 worker 轮询，绝不重提
    result, err = provider.QueryImage(ctx, result.TaskID)
}
// 按 len(result.Images) 实际交付张数收费。
```

## 错误分类（worker 决策依据）

所有失败都是 `*modelgate.Error`，用 `AcceptanceOf(err)` / `IsRetryable(err)` 判断：

| Acceptance | 含义 | worker 动作 |
|---|---|---|
| `not_accepted` | 上游结构化报错明确拒绝，或请求可证明未发出（校验失败、DNS、连接拒绝） | `Retryable=true`（429/结构化 5xx/网络预发失败）时可退避重提 |
| `accepted` | 上游已受理（已发任务号、流式已输出、查单失败） | 只查单 / 按部分输出结算，绝不重提 |
| `unknown` | 超时、发送后断连、无结构网关 5xx、成功响应不可解析 | 任务进 `unknown` 待核对，绝不盲目重提 |

查单（`QueryImage`）是只读操作：失败时 `Acceptance=accepted`，429/5xx 可重试轮询。

## 用量归一化

`Usage` 为互斥分桶，不重复计：`InputTokens`（未缓存输入）、`CacheReadTokens`、
`CacheWriteTokens`、`OutputTokens`（不含思考）、`ThinkingTokens`、`ToolTokens`
（仅上游单独上报时）、`ToolCalls`（次数）、`Images`（交付张数）。
`Confirmed=false` 表示上游未给用量（如流中断在用量块之前），须进待核对而非按零计。
`Usage.Raw` 保留上游用量原文供审计/重定价。

厂商差异：

- OpenAI/Grok：`prompt_tokens` 含缓存、`completion_tokens` 含 reasoning，已拆分。
- DeepSeek：`prompt_cache_hit/miss_tokens` 映射缓存读/未缓存输入；`reasoning_content` 单独返回；`ReasoningEffort` 映射为 thinking 开关。
- Claude：`input_tokens` 本就不含缓存读写；`output_tokens` 含 thinking 且上游不拆分，
  故 Claude 思考按输出价计（`ThinkingTokens=0`），定价时注意。
- Claude / DeepSeek 协议无生图端点，`SubmitImage` 返回 `KindUnsupported`。

## 限制 / 约定

- 异步生图查单路径默认 `/v1/images/generations/{id}`，中转不同用
  `Config.AsyncImageQueryPath`（如 `/v1/tasks/{id}`）配置；官方 OpenAI/Grok 生图是同步的，无查单端点。
- 厂商专有参数走 `Extra` 合并进请求体（不能覆盖 `model/messages/stream/system/prompt`）。
- 本包不做重试、限流、熔断、密钥存储与内容审查；`Raw` 响应可能含用户内容/base64 图片，勿打日志。
- Gemini 按设计锁定暂缓，未实现。
