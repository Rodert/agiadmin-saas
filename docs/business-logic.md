# 重要业务逻辑

更新日期：2026-12-09。本文记录当前代码的实际行为；设计口径见
[design-lock-checklist.md](design-lock-checklist.md)。标注「未接线/未实现」的是现状，
不要按已上线功能对外承诺。

## 租户、年费与域名（强制绑定）

- 平台管理员手动开租户；租户身份只来自域名/入口解析与令牌，不信任客户端传入的
  `tenant_id`。租户状态非 `active` 或 `contract_expires_at` 已过期时，租户站点不提供服务。
- 年费由平台管理员登记（`POST /v1/admin/tenants/{tenant}/annual-fees`，权限键
  `commerce`）：写入 `tenant_annual_fee` 凭证，并把到期时间写到租户；`suspend=true`
  时同时把租户置为 `suspended`。年费收取与停服是人工操作，无自动续费/自动停服调度。
- 域名强制绑定：每个租户必须绑定域名才对外服务。平台二级域名按租户编码生成、
  立即 `active`；自有域名先 `pending`，按返回的 TXT 记录验证通过后才 `active`。
  域名全局唯一，其他租户已占用的域名不能抢占。仅本地 `localhost`/回环调试豁免
  （平台域名为 localhost 时）；生产域名下未绑定/待绑定租户不对外服务。

## 供货积分

- 1 货币单位 = 100 积分，租户供货积分与用户零售积分同一口径，不做汇率换算。
- 租户先对公采购，平台管理员手动上分并填凭证
  （`POST /v1/admin/tenants/{tenant}/supply-purchases`）：同一事务写
  `supply_purchase`、租户可用积分与 `point_log` 流水。不允许超发：供货积分不足时
  生图受理/对话调用直接失败，且不扣用户积分。
- 租户零售价由租户自定，利润为零售与供货差价。`GET /v1/models` 响应不含
  供货价；生图价格接口对非平台作用域同样不返回供货价。

## 兑换码（租户自生成）

- 兑换码只由租户自己生成管理，归属本租户；平台后台不生成（后端拦截），
  只保留查询/作废总控。发放方与发放者记入批次。
- 码只存哈希，列表只显示掩码提示；明文仅生成时返回一次。只能在对应租户站点
  兑换，兑换成功按批次积分入账用户并写流水；重复兑换、跨租户兑换、已作废码
  均拒绝。未用码可作废（租户后台只能作废本租户的码）。
- 兑换码不计分销佣金。

## 租户自收支付与回调

- 彻底租户自收：用户付款直接进租户自己的商户账户，平台不代收、不收比例平台费。
  支付方式为易支付、支付宝、微信，商户与支付方式（`payment_key`）由租户配置；
  `payment_key` 全局唯一，不能被其他租户抢占。用户端只列出本站商户的支付方式。
- 下单先建业务订单（充值/会员），再按 `payment_key` 创建支付单取收银台 URL；
  不传 `payment_key` 时只建待支付订单。0 元会员订单直接履约。
- 回调 `GET|POST /v1/payment/notify`：验签、按支付意图去重、落库实收后异步
  履约（`OnPaid`），重复回调幂等。租户域名上回调的意图租户必须与域名租户一致；
  平台域名（配置的回调地址）上以意图租户为准。处理成功应答纯文本 `success`，
  失败应答 400 `fail`。
- 渠道费按付款总额、费率取租户分销配置 `channel_fee_bps`（默认 0）计入结算账；
  无系统退款，退款线下处理并登记财务调整账。退款联系方式：平台份为缺省值，租户未设置时用户端显示平台的，租户设置后显示自己的。
- 未接线：支付包有查单（`GetPayment`）与实收重试（`RetryDelivery`）能力，但
  当前没有定时查单补偿/重试调度在运行，回调丢失不会自动补单，需人工处理。

## 佣金与提现

- 分销最多两级，推广人是租户站普通用户，佣金由租户承担。充值与付费会员按
  付款总额计佣（一级/二级费率、结算天数由租户分销配置，表默认 10%/0%/15 天）；
  兑换码不计佣。佣金先记 `pending`，到期后在用户发起提现时结算为可用。
- 提现：用户申请时冻结可用佣金并建 `pending` 提现单；租户管理员审核，通过则
  冻结转已提现并记打款凭证，拒绝则冻结退回可用。重复审核拒绝。平台后台可
  跨租户查看提现列表，审核仍按租户作用域执行。
- 海报未实现：当前只有邀请码/邀请关系，没有海报生成接口或页面。

## 会员

- 租户配置会员套餐（价格、时长、包含应用）；用户购买后履约写入
  `user_membership`，有效期由套餐时长决定（无时长为长期）。应用准入 =
  有效会员套餐包含该应用，且租户已获授权并启用该应用。
- 付费会员按付款总额计佣。默认免费会员权益可由租户后台开关（生图）。

## 双账冻结与结算

- 生图受理时在同一事务内同时冻结租户供货积分与用户零售积分（双账预占），
  并写任务、消费记录与流水；任一余额不足整单拒绝、不扣分。同幂等键同参数
  重放返回已有任务，不重复冻结；同键改参数返回 409。
- 成功按实际交付结算：预占中实际消费部分扣除、差额释放回可用；失败全额
  释放。结算只执行一次（消费记录状态机 `reserved → settled/released`），
  重复结算不重复扣费。生图按交付张数（`per_image`）或按上游用量封顶预占
  （`usage`，见下）计实际值。
- 对话为同步调用：调用前做供货覆盖与用户余额预检，成功后一次性双账扣减并
  写调用明细；上游失败不扣分，只写零积分失败明细。注意对话不走冻结流程。
- 所有积分变动写 `point_log`（来源单号、前后可用/冻结、操作者）。

## 模型渠道、调度与计费模式（不交叉）

- 渠道 = 一个上游账号（协议 + 地址 + Key + 备注），Key 只写不读、列表仅掩码；
  可一键测试连通性、可拉取上游模型列表勾选批量导入。模型映射：对外模型名
  （`model`/`public_model`）可改，上游模型名（`upstream_model`）保留原名。
- 首批厂商 OpenAI、Grok、Claude、DeepSeek；Gemini 暂缓，未实现。各厂商协议
  只调用自己的模型：Claude 走 `/v1/messages`，OpenAI 走 `/v1/responses` 或
  `/v1/chat/completions`，Grok/DeepSeek（OpenAI 兼容）走 `/v1/chat/completions`；
  协议与模型厂商不匹配返回 404。
- 同一对外模型可挂多个渠道：每条规格是一条路由，优先级小者优先、同级按权重
  分流，健康状态为 `healthy`/`unhealthy`/`cooldown`（连续失败进入冷却）。
  调度为独立模块；上游明确未受理才切换渠道重试，已受理/不确定不重提，避免
  重复扣费。切换不改变已冻结金额。
- 价格与渠道关系解耦：`channel_spec` 只存映射/优先级/权重/健康/启停；
  价格在独立 `model_price` 表（一模型一份价，多渠道共用），平台后台
  「价格管理」维护，租户零售覆盖 `price_rule` 挂模型不挂规格。同步上游
  价格拉渠道 `/api/pricing`（New API 风格）换算供货积分预览勾选写入，
  官方直连无此接口同步不到。
- 未定价模型不可用：有效供货价或零售价不大于 0 的模型（导入默认 0，
  含 `price_rule` 覆盖后的有效价）不在用户端/API 模型列表出现，直接调用
  返回 403 `model_not_priced`，不扣费、不调上游；平台价格管理页标记
  「未定价 · 用户不可见」，补价后自动生效。`usage` 模式判定：分项单价
  实际填了时输入与输出单价都须大于 0，未填分项（全 0）看默认单价；
  渠道一键测试不受影响。演示种子模型价格均大于 0。
- 计费模式按应用分开、不交叉，供货与零售同模式：对话可选 `per_request`
  （按每次）或 `usage`（按 token，输入/输出/缓存/思考/工具每千 Token 单价）；
  生图可选 `per_image`（按交付张数）或 `usage`（预占估算、按上游用量结算
  并封顶预占）。计费单位由模式派生，后端校验拦截交叉组合。
- 真流式未实现：对话 `stream=true` 时上游仍以非流式调用，拿到完整结果后
  一次性以 SSE 形式返回单个 chunk；没有逐 token 转发，流式中断计费规则
  尚未落地。Claude `/v1/messages` 与 OpenAI `/v1/responses` 当前与
  `/v1/chat/completions` 共用同一请求/响应形状（OpenAI 风格
  `model`+`messages` 入、chat.completion 出），不是两家原生协议形状。

## 模型枚举目录（重要枚举集中维护）

- 主流厂商与模型系列集中枚举在 `backend/internal/modelhub/catalog.go`
  的 `modelCatalog` 列表：一条一条写厂商、系列、模型名匹配模式
  （prefix 前缀 / contains 包含）、应用类型（chat/image/video/audio/
  embedding/rerank/other）、本系统是否支持与备注。覆盖 OpenAI、Claude、
  Gemini、Grok、DeepSeek、千问、MiniMax、豆包及可灵、即梦、智谱、
  Kimi、文心、混元、星火、阶跃、零一、百川、商汤、FLUX、Midjourney、
  Runway、Llama、Mistral、Cohere 等市面主流模型。
- 识别优先级：上游 `/v1/models` 元数据（type/capabilities/modalities/
  endpoints）优先；无元数据时按目录顺序匹配模型名，顺序即优先级，
  具体类型（生图/视频/音频/向量）排在同厂商对话通用规则之前
  （如 `gpt-image` 在 `gpt-` 之前、`qwen-image` 在 `qwen` 之前），
  避免多模态对话误判生图。目录未命中的模型默认按对话导入，管理员
  仍可在导入弹窗逐行改类型。本系统当前只支持对话与生图导入，
  视频/音频/向量/重排等标记暂不支持；导入弹窗每行类型可手动改
  （对话/生图/视频下拉），自动识别只给初始值、以用户选择为准；
  视频应用未接通，选视频的行明确提示并阻止导入（后端错误码
  `video_not_supported`），不静默改成对话。
- 增减方法：直接改 `catalog.go` 列表（新条目注意排在会被它遮住的
  通用规则之前），补 `catalog_test.go` 代表模型，同步本节与
  `vision.md`，整批提交随版本更新生效。
- 平台后台「模型服务 → 模型目录」只读查看本目录（按厂商分组、
  可搜索），暂不允许在后台修改；接口 `GET /v1/admin/model-catalog`，
  权限键 `model-catalog`，仅平台管理员。
- 通用规则：后续重要枚举和配置都按这种形式做——集中成枚举目录
  文件维护、文档标注位置与增减方法、平台后台只读查看，暂不做
  后台编辑。

## API Key

- 只给普通用户创建（租户要用 API 自行注册普通用户账号）。明文仅创建时返回
  一次，库里只存哈希与提示。可用 `Authorization: Bearer sk-...` 或
  `X-Api-Key` 头调用模型列表、对话、生图等接口；与前端共用账号、积分余额
  与消费记录。
- Key 带 scope（默认 `chat`、`image`，`*` 为全部）、积分配额与每分钟限额字段：
  scope 不符或配额用尽拒绝；消费后累计已用积分。删除即禁用。跨租户 Key 无效。
  注：每分钟限额字段当前仅存储，未见限流执行。

## Worker 重试、死信与 unknown

- 生图走数据库持久队列：租约领取、心跳续租、尝试记录。任务状态含
  `queued`、`running`、`retry_wait`、`success`、`failed`、`dead`、`unknown`。
- 上游明确未受理：可切换渠道并退避重试（积分保持冻结不重复扣）；达到最大
  尝试次数进入死信 `dead`。已受理只能查结果；超时且无法确认是否受理进入
  `unknown` 待核对，绝不向其他渠道重提。明确失败则释放冻结积分。
- 平台管理员可重放 `dead`/`unknown`/`failed` 作业（重置尝试次数回队列）；
  重放 unknown 前须人工核对上游是否已受理，否则可能重复生成。

## 对象存储（图片不进数据库）

- 锁定决策（2026-12-28）：生成图片不进数据库，一律存租户自己的对象存储，
  数据库只登记对象键/地址等元数据；禁止把图片 base64/data URL 落库。
  默认 Cloudflare R2，兼容阿里云 OSS 与通用 S3（S3 兼容协议）。对象存储为
  独立低耦合模块 `objectstorage`（后端 `backend/internal/objectstorage`），
  生图/资产逻辑只经其接口存取。
- 租户未配置对象存储时禁用生图：生图受理直接返回 403
  `storage_not_configured`，不扣用户/供货积分、不调上游；用户端生图页明确
  提示「本站未配置对象存储，暂不能生图，请联系站点管理员」。
- 租户后台「租户存储」页（`/tenant/tenant-storage`，别名
  `/tenant/storage-config`）可编辑本站配置：provider 下拉（Cloudflare R2
  默认/阿里云 OSS/通用 S3）、endpoint、bucket、access_key_id、
  secret_access_key、public_base_url、region、path_style、配额
  （`quota_bytes`，页面以 GiB 填）、保留天数（7/30/90/365）。默认模板预填
  R2 形式（endpoint 占位 `https://<account_id>.r2.cloudflarestorage.com`、
  region=auto、path_style 关）；选 OSS 时提示 endpoint 形如
  `https://oss-cn-hangzhou.aliyuncs.com`、region 填 `cn-hangzhou`。
  每字段带小问号说明（`frontend/src/help-texts.js` 的 `storage.*`）。
- 接口约定：`GET /v1/admin/storage-config` 返回
  `{provider,endpoint,bucket,access_key_id,secret_configured,public_base_url,region,path_style,quota_bytes,used_bytes,retention_days,configured}`，
  secret 永不回显、只给 `secret_configured`；`PUT` 同路径保存，
  `secret_access_key` 留空表示不修改已存密钥；`POST
  /v1/admin/storage-config/test` 测试连接（前端带当前表单提交，未保存填写
  也可测，secret 留空用已存密钥），页面显示成功/失败结果。
- 平台后台「租户存储」页只读跨租户查看配置状态（已配置/未配置（生图
  禁用））、服务商、存储桶、配额与占用、保留天数、资产数
  （`GET /v1/admin/tenant-storage`，权限键 `tenant-storage`，支持按租户
  名称/编码搜索与分页）；密钥只显示掩码/已配置，永不回显明文。每次查看按
  返回的每个租户写 `content_access_log` 审计
  （`resource_type='tenant_storage'`，可选 `reason` 参数），审计写入失败则
  不返回数据；另有通用操作日志。
- 现状与未验证：真实 R2/OSS 桶的上传、公开域名/签名地址展示、保留期清理
  与超配额拦截需接线后真实联调，未联调前不写成已上线。

## 告警监控（平台后台）

- 平台管理员「告警监控」页（`GET /v1/admin/alerts/overview`，权限键
  `alerts`，仅平台后台；逻辑在独立只读模块 `internal/alerting`）一次返回：
  服务健康（API 进程、Worker、MySQL、Redis 的 Ping 与耗时）、服务器
  CPU（`/proc/stat` 两次采样）/内存（`/proc/meminfo`）/磁盘（`statfs /`）、
  任务各状态数量与积压、近 24 小时按创建小时的趋势（创建/成功/失败）、
  各渠道近 24 小时失败率与告警列表。MySQL/Redis 不可用时仍返回快照并在
  `services`/`alerts` 标明，依赖数据的区块为空。
- Worker 无心跳表，健康由作业租约推断：有未过期 `running` 租约或无到期
  积压为正常；到期积压无活跃租约为警告，最老到期作业等待 ≥600 秒为不可用
  （疑似无 Worker 消费）。
- 渠道失败率分母只算已完成调用（`success`/`failed`/`dead`/`unknown`）；
  完成数 ≥ `min_samples`（默认 10）且失败率 ≥ `failure_rate_threshold`
  （默认 0.2）时告警，两参数可经查询参数调整。CPU/内存/磁盘 ≥85% 警告、
  ≥95% 严重；死信、unknown、过期租约各产生一条警告。告警仅页面展示，
  无短信/邮件/Webhook 推送。

## 内容审核（词典拦截）

- 独立模块 `backend/internal/moderation`：平台词典表 `moderation_word`
  （迁移 `000012` 种子基础违规词，平台后台「内容审核」页可增删、启停，
  权限键 `moderation`，租户后台不可见）与拦截日志表
  `moderation_block_log`。
- 统一接口 `Check(ctx, tenantID, userID, scene, text)`：对话入口
  （`chat.go`，system + 全部消息文本）与生图入口
  （`task.SubmitImage`，prompt）在冻结/扣费前调用；命中直接拒绝
  （400 `content_blocked` + 拒绝原因），不生成、不冻结、不扣费。
  匹配做小写与去空白/标点归一化，间隔插入空格/标点仍命中；停用词不拦截。
- 每次拦截记日志（租户/用户/场景 `chat|image`/命中词/分类/原因/时间），
  平台后台可按租户/场景/命中词查询；日志不存完整提示词。
- 词典查询失败时请求失败（fail-closed），不放行未审核内容。第三方审核
  预留 `moderation.Provider` 接口：词典先行、外部服务随后，任一拦截即
  拒绝；当前未接第三方（`External` 为空），只有词典。

## RBAC 与审计

- 平台与租户作用域隔离的角色/菜单权限：管理员权限键按作用域授予，角色授权
  修改下一次请求生效；菜单两级分组，目录不授权限。后台接口逐个校验权限键
  （OpenAPI 中以 `x-permission` 标注），无权限返回 403。
- 后台每次认证与操作写登录日志/操作日志（作用域、账号、模块、方法、路径、
  请求 ID、状态码、耗时）。日志不得记录密码、API Key、支付密钥与完整提示词。
- 内容可见性：租户管理员只能看任务元数据与排障事件，看不到用户真实提示词/
  对话内容；平台管理员可查内容用于审查，查看写 `content_access_log`
  （含可选 `reason` 查询参数）。审查原因是否必填仍待确认，当前不强制。

## 强制改密

- 所有管理员创建入口（初始化种子、平台后台开租户、管理员管理页新增、命令
  行建平台管理员）设置的都是初始密码：首次登录必须修改，新密码不能与初始
  密码相同；改密前除入口信息与改密接口外，其他管理接口返回
  403 `must_change_password`。普通用户自助注册不强制改密。
- 初始化种子幂等：重复启动不重置已修改的密码。

## 版本更新

平台统一更新全部租户：平台管理员在平台后台「系统更新」一键拉取镜像、倒计时重启，更新前自动备份数据库，健康检查失败自动回退；保留最近 3 个版本可手动回退。回退只回退镜像、不自动回滚数据库。租户后台只显示版本号。所有容器日志上限 100MB 自动轮转。细节见 [deployment.md](deployment.md)。
