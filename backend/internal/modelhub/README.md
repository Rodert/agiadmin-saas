# modelhub 模块边界

模型渠道 + 调度 + 计费模式打包为一个独立低耦合模块 `internal/modelhub`。
租户、支付、任务、积分账本只通过本包接口交互，不直接读 `channel` /
`channel_spec` 表。

## 模块内职责

- **渠道管理**：渠道 = 一家上游账号（协议 `provider_type` + 地址 `endpoint`
  + Key `secret_ref`），一家渠道挂多个模型。Key 永不回显，列表只给
  `has_secret` / `secret_masked`。`secret_ref` 优先按环境变量名解析，
  否则即后台录入的 Key 本身；`demo` 为本地演示标记。
- **目录拉取/映射**：`FetchModels` 用渠道 endpoint+secret 调上游
  `GET /v1/models`（openai/grok/deepseek Bearer，claude
  `x-api-key`+`anthropic-version`，明确 User-Agent，15s 超时）；
  `ImportModels` 批量建渠道-模型关系。规格只含映射/调度/启停：`public_model` 对外名，
  `upstream_model` 调上游（默认同名）。
- **多渠道调度**（`scheduler.go`，模块内部）：同一对外模型可挂多个渠道，
  按 `priority`（小者优先）→ 同级 `weight` 加权 → 健康状态/失败冷却选路。
  失败上报累计 `consecutive_failures`，达阈值进入指数退避冷却；全部冷却时
  探活最早到期的一条。**重试规则**：上游明确未受理才换渠道重提；可能已受理
  （unknown：超时、5xx）绝不换渠道重提。扣费在调用方，成功后只扣一次，
  生图沿用冻结/结算，切换不重复扣费。
- **价格管理**（`model_price.go` / `pricing.go` / `pricing_sync.go`）：价格独立于
  渠道关系，一模型一份价（`model_price` 按 app_code+public_model 唯一，多渠道共用），
  平台后台「价格管理」维护计费模式与供货/零售默认价；租户零售覆盖（`price_rule`）
  挂模型不挂规格。`billing_mode` 对话 usage|per_request、生图 per_image|usage 不交叉；
  usage 为输入/输出/缓存/思考/工具每 1k token 单价。同步上游价格拉渠道
  `/api/pricing`（New API 风格）换算供货积分，预览勾选后写入；官方直连无此接口。

## 对外接口（少量）

| 接口 | 用途 |
|---|---|
| `ListAvailableModels` | 可用模型列表（按对外名去重，含渠道数） |
| `ListImageModels` / `ImageModelPriceID` | 生图模型与租户零售价（应用 price_rule 覆盖） |
| `PricingFor` / `PriceChat` / `EstimateChatPoints` | 定价查询与计价 |
| `ExecuteChat` | 执行对话调用，内部选路/切换，返回文本+用量+实际路由+尝试记录 |
| `PickRoute` / `PickImageRoute` | 生图任务选路（返回实际渠道与供货/零售价） |
| `ReportRouteSuccess` / `ReportRouteFailure` | 上报调用结果（健康/冷却） |
| `ListChannels` `SaveChannel` `ListSpecs` `SaveSpec` | 平台后台渠道/规格管理 |
| `FetchModels` `ImportModels` `TestChannel` `TestModel` | 拉目录、勾选导入、连通/单模型测试 |
| `ListModelPrices` `UpdateModelPrice` | 价格管理列表与编辑 |
| `PreviewUpstreamPricing` `ApplyUpstreamPricing` | 同步上游价格预览/写入 |
| `ResolveSecret` / `MaskSecret` | Key 解析/掩码（生图适配器共用） |

## 调用明细

每次调用在 `consumption_log` 落一行明细（时间、租户、用户、API Key、模型、
实际渠道、计费模式、用量、供货/零售积分、状态、耗时、请求 ID、路由尝试记录），
由调用方（对话 handler / 生图任务+结算）写入，模块只提供实际路由与尝试记录。
后台 `GET /v1/admin/call-logs` 分页筛选（时间/租户/用户/API Key/模型/渠道/状态），
`GET /v1/admin/call-logs/options` 提供可搜索下拉数据；租户后台只看自己。
索引 `idx_call_*` 支撑筛选，不上搜索引擎。

## 例外

- `cmd/agiadmin` 的 `seed-demo` 直接写演示渠道/规格（引导数据）。
- 集成测试夹具直接插入渠道/规格。
- 生图执行适配器在 `internal/provider`（demo / modelgate），只接收
  endpoint/secret/model 参数，不读渠道表。
