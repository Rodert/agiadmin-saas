# SaaS 平台数据库设计评审稿

**首版交付**　平台管理员手动开两个独立租户 A、B。平台给 B 开通生图，B 的站主绑定自己的域名、启用生图、给免费会员分配使用权限并开启推广。用户在 B 的海报入口注册，用平台商户充值，再用 B 的供货积分和自己的零售积分生成图片。平台财务能从同一笔充值追到退款、两级佣金、服务费和 B 的应收净额。

**建设顺序**　先用第 4 节的订单验算数据库，再做接口和 Worker，最后接平台后台、租户后台和用户页面。第 2 节逐表列出首版结构，第 6 节用于实施打勾。第 7 节保留 OEM、开放 API 等后续设计。数据库从空库安装。逻辑口径以本文为准，物理字段、类型、约束和索引见 [MySQL 迁移](../backend/migrations)。

## 本次接口与表结构复核

2026-11-30，按实际注册的路由核对了 66 个路径、80 项 HTTP 操作，以及迁移 1–10 中的 63 张表。建议保留 Go 模块化单体、在 HTTP 入口解析租户、在一个 MySQL 事务中登记任务与双边预占的结构。用户生图端、小程序端和手机端按用户通知启动。独立域名访问已接通已验证记录，自助绑域名、支付入账、推广佣金、提现及租户出款仍属于后续业务。退款登记针对已经完成的线下退款。[当前接口及字段](../backend/docs/openapi.json)

**后台开放自定义角色前**

- [x] **按数据库绑定授权。** 每次后台请求按账号、作用域、启用角色和菜单关联查权。撤回菜单或停用角色后，下次请求即生效。只有本站负责人可以指派其他负责人。管理员不能停用自己或更换自己的角色，负责人角色保留授权入口。[权限实现](../backend/internal/system/access.go)
- [x] **按菜单区分页面与操作。** 平台和租户均可在角色页分别勾选页面和按钮。查看用户、新建用户、启停用户、调积分和登记人工退款各有权限键。只有角色维护者可以配置整个作用域的授权，普通管理员经办人只能指派其授权范围内的角色。[管理接口](../backend/internal/httpapi/management.go)
- [ ] **按同一作用域校验关系。** 菜单写入口已在事务内校验父项归属与循环引用。部门父项仍需增加同等校验。`sys_role_menu`、`sys_admin_role`、`sys_dict_data` 的外键只核对单个 ID。建议先核查旧数据，再通过递增迁移补作用域复合键，对树结构另查循环引用。保留供新站复制的 tenant/0 模板。以 A、B 两站验证错站父项和角色关联都能被拒绝。[系统表迁移](../backend/migrations/000007_system.up.sql) · [系统写入](../backend/internal/system/system.go)
- [ ] **保证重复保存返回正确结果。** 角色和菜单保存已支持仅改勾选与原样重存。其他系统 PUT 仍需区分无变化和记录不存在。相反，`SaveChannel` 更新不存在的 ID 后使用 Scan 读回，可能以 200 返回零值对象。统一按作用域确认目标存在，角色关联在同一事务保存。验收已有记录无变化、仅改菜单和目标不存在三种情况。[角色保存](../backend/internal/system/access.go) · [渠道保存](../backend/internal/provider/catalog.go)

**启用真实计费前**

- [ ] **结算与实际交付对齐。** 现有按规格报价和一次调用扣费符合经营口径。演示 Worker 收到 1 到申请数量之间的结果即调用成功结算，此时资产仍可能是 pending。真实渠道启用前，按已约定的完整交付、部分交付待核对、确定失败分别验证，只在约定交付条件满足后结算一次。少图和待转存的处理放入 Worker 专项设计。[执行逻辑](../backend/internal/worker/worker.go) · [资产写入](../backend/internal/task/output.go) · [结算](../backend/internal/billing/settlement.go)
- [x] **任务一经受理即固定。** 任务详情和执行使用消费单中的模型与报价，作业保存提示词、参数、数量、Provider 类型、地址和密钥引用。同键改参数返回 409，要换模型须另提一单。已测试修改后台规格和渠道后，旧单和新单各按自己的快照调用、结算。升级前的未完成作业已有模型与报价，迁移 10 仅能按升级当时的渠道资料补齐其调用配置。[受理](../backend/internal/task/submit.go) · [执行](../backend/internal/worker/worker.go)
- [x] **余额不足返回 409。** 受理时租户供货积分和用户零售积分均须足额，人工扣减本站用户积分也须足额。拒绝时返回 `insufficient_points`，整笔回滚。已有欠分可以通过分次正向入账偿还。首版按规格一次报价。将来只有可核实的实际超用才可另计欠分，接入按量模型时再确定用量凭据和追账规则。[调账](../backend/internal/billing/ledger.go) · [结算](../backend/internal/billing/settlement.go)

**日常维护与第二应用**

- [ ] **让审计关联到同一次请求。** 访问日志生成服务端请求 ID 并写进响应头，操作审计却从请求头读取，导致两份日志的 ID 可能缺失或不一致。Basic 认证成功的每个后台请求还会写一次登录日志。统一传递服务端请求 ID，区分认证事件和实际登录次数，验收一次写操作能定位到同一条访问日志。[访问日志](../backend/internal/httpapi/server.go) · [操作审计](../backend/internal/httpapi/operations.go)
- [ ] **第二个应用接入前抽取共用查询。** 用户报价和任务受理分别实现价格优先级，受理还自行写入冻结流水。任务详情固定连接 image_task 并取第一张消费单。保留单一受理事务，让报价及预占归 billing，通用详情读取 ai_task，业务字段交给对应应用。在第二应用或多付费步骤出现时验证列表、详情及实际扣费一致。[定价](../backend/internal/billing/prices.go) · [受理](../backend/internal/task/submit.go) · [详情](../backend/internal/task/detail.go)

## 1. 首版经营口径

| 环节 | 谁能做、数据归谁 |
| --- | --- |
| 开站和注册 | 平台建租户、根管理员和初始配置。站内用户自行注册，同一账号名可以分别属于 A、B。各站独立管理品牌、域名、用户、应用和账目 |
| 域名与推广 | 子域名、平台根域名下的 `/t/租户ID/`、独立域名都能进站。分享人和新用户同属 B，海报跟随 B 当前主入口。站内推广按充值和会员实付计算人民币佣金，由该租户承担。经销商另售一个新站属于后续 OEM 业务 |
| 谁能生图 | 平台给 B 开生图，B 启用应用并显式分配给会员方案。建议注册自动授予本站长期零元会员，方案初始应用集合为空。单有积分还须通过应用授权 |
| 谁为生图付费 | 租户与用户各自预付，首版积分永久有效。受理时同时冻结租户供货积分和用户零售积分，按提交时确定的模型规格及报价记账。图片数量仅作结果记录。推理成本、两方积分各有自己的单位与快照 |
| 谁收人民币 | 首版平台商户收用户充值款，按配置计提代收服务费、记录租户应收，出款按需人工办理。长期会员先免费授予，佣金为零。以后开放付费会员时，按会员实付走同一套清分。租户的供货积分独立入账，用户充值收入不自动变为供货积分 |
| 范围 | 一个生图应用、一个真实模型渠道。首版包括海报、佣金到期结算和人工提现。商户自行收款、自建前端、自动售站、第二应用、限期积分和大规模归档均按第 7 节的条件启用 |

## 2. 首版表目录与重点逻辑

原清单的 12 张表覆盖租户、用户、应用开通、模型渠道、任务和积分。要在独立域名上营业并收付款，还需要身份、会员、支付退款、站内推广和结款记录。当前逻辑模型合计 **63 张**（含手工结款预留表和通用后台系统表），可分步落库。业务表继续按租户隔离，后台系统表使用 `scope_type + scope_id` 隔离平台和租户。

内部主键用 BIGINT，对外用稳定业务号。租户表均带 `tenant_id`，表格聚焦业务键，省略重复的审计字段。核心父子关系用含租户的复合引用，涉及用户的关系同时核验归属。平台级唯一键使用显式作用域。人民币存整数分，积分存统一精度的定点数，金额与积分分别核对。

### 2.1 租户、身份与域名

| 目标表 | 关键字段或业务键 | 重点逻辑 |
| --- | --- | --- |
| `tenant` | `sn, access_mode, primary_domain_id, status, contract_expires_at, available_points, frozen_points` | 租户编码唯一。平台手动创建，两个供货积分余额均非负。主域名必须属于本站。合约到期控制营业，由各笔入账记录表达积分有效期 |
| `tenant_domain` | `tenant_id, normalized_host, status, verified_at` | 一个租户多域名，生效主机名全局唯一。每个租户以单一主域名指针指向自己有效的记录。停用主域名前先选择可用入口 |
| `domain_verification` | `tenant_id, host, applicant_type, applicant_id, challenge, revision, expires_at, status` | 平台代配或站主申请均留记录。验证证据关联申请版本。重新申请使旧挑战失效，停用或换绑重新核对控制权 |
| `tenant_brand` | `tenant_id, site_name, logo_key, contact` | 每租户一行。登录页、网站、后台、海报都取本站品牌 |
| `refund_contact` | `tenant_id, qr_image, wechat` | 平台和每个租户各有一份可选客服资料。分别设置二维码图片和微信号，未配置或主动清空的字段返回空字符串。页面分别按字段有值才显示图片或联系文字 |
| `platform_admin` | `account, role, status` | 平台账号唯一。开站、配置服务费、调账、审核退款和结款按角色授权并记录经办人 |
| `tenant_admin` | `tenant_id, account, role, status` | 站内账号唯一。新开时幂等创建该站的根管理员。售站关系本身不授予子站管理权限 |
| `user` | `tenant_id, account, available_points, frozen_points` | 同站账号唯一。普通提交与人工扣减须足额。用户可用积分保留有符号定点数以兼容真实超用欠分，冻结积分非负。积分变更与流水同事务 |
| `auth_session` | `principal_type, principal_id, tenant_id, token_hash, expires_at, revoked_at` | 令牌摘要唯一。认证时同时核对主体类别、会话租户和访问入口，平台管理会话有独立作用域 |

**域名落地规则。** 同时支持 `租户编码.平台域名`、`平台域名/t/租户ID/` 和独立域名。在平台根域名才按租户路径选站，已绑定独立域名上出现不同租户 ID 时拒绝请求。保留平台根域名及已分配的子域名，避免别名抢占。普通租户可由平台代配，站主也可走自助验域。自助流程记录 TXT 归属、解析到平台、HTTPS 挑战三项检查，探测在事务外完成，激活事务重查申请版本、有效期、目标租户与主机名唯一性，再切换主域名。独立域名或子域名变更后，分享链接与 H5 海报统一从当前入口生成，路由及海报缓存随切换失效，二维码缓存包含目标 URL。登录后验证签名令牌的主体和租户，逐次与入口匹配，忽略客户端自行填写的 tenant_id。旧域名移交另一租户后，原邀请码不得在新租户绑定。[三种访问入口](../../../gitee/likeadmin-aigc/app/common/service/tenant/TenantUrlService.php) · [OEM 域名验证](../../../gitee/likeadmin-aigc/app/common/service/brand/BrandDomainService.php) · [参考项目的海报链接](../../../gitee/likeadmin-aigc/app/common/service/distribution/PosterH5CodeService.php)

### 2.2 应用、渠道、报价与 AI 任务

| 目标表 | 关键字段或业务键 | 重点逻辑 |
| --- | --- | --- |
| `app` | `app_code, handler, status` | 平台应用编码唯一，业务处理器按编码注册 |
| `tenant_app` | `tenant_id, app_code, granted, enabled, expires_at` | 每站每应用一行。授权、站主营运开关、到期时间共同控制新单，历史任务按所有权可查 |
| `app_config` | `tenant_id, app_code, revision, config_json` | 每站每应用一份当前配置。首版生图配置使用此表，参数按应用校验，更新时检查版本 |
| `channel` | `code, app_code, provider_type, endpoint, secret_ref, status` | 平台管理，编码唯一。Provider 负责提交、查单和回调协议，密钥只保留引用 |
| `channel_spec` | `channel_id, spec_code, model, meter_unit, cost, default_supply, default_retail` | 平台按模型及其规格设供货价、默认零售价。上游成本口径单独保存。一次生成按选中规格报价，结果张数用于展示和排错 |
| `price_rule` | `scope, scope_id, spec_id, price_kind, value, revision` | 唯一作用域、规格和价格种类组合。租户覆盖优先，再取规格默认。平台控制供货价，租户控制零售价，零价是有效报价 |
| `submission_receipt` | `tenant_id, user_id, operation, key_hash, payload_hash, task_id` | 操作名包含应用编码，前四项联合唯一。规范化参数相同返回原任务，异参复用键返回冲突。用户明确再次生成时使用新键 |
| `ai_task` | `task_no, tenant_id, user_id, app_code, business_table, business_id, status, progress, estimated_points, actual_points` | 任务号唯一，费用摘要以用户积分为单位。业务定位取应用注册白名单，同一事务校验归属并与业务表的 task_id 对齐。下钻双边金额、用量和计费状态查消费单 |
| `consumption_log` | `consume_no, task_id, call_key, upstream_task_id, price_snapshot, usage_snapshot` | 消费号和任务内付费步骤键分别唯一。一项任务允许多个付费步骤。存渠道、三级报价、双方预占与实际积分、运行态和计费态 |
| `point_log` | `tenant_id, account_type, account_id, source_type, source_no, entry_type, consumption_id` | 前六项唯一。存可用/冻结前后值与变动额、原因和操作者。租户线下预付行另存套餐类型、到期、实收、付款凭证，并按收款账户和外部流水号防重复发分。用户充值、调账和退款分别追到原凭据 |
| `ai_task_job` | `job_key, task_id, consumption_id, asset_id, stage, status, payload, attempts, priority, next_run_at, lease_token, lease_until` | 作业键唯一。保存最大重试数、下次执行和租约过期时间。旧令牌不得更新业务、作业或余额。支持阶段分离的提交、查单、转存、结算。无法确认是否已受理的提交进入待核对 |
| `task_event` | `tenant_id, task_id, consumption_id, actor, event_type, external_event_id` | 记录回调、阶段变化和人工恢复。来自同渠道的同一事件可去重，历史只追加 |
| `image_task` | `tenant_id, user_id, task_id, prompt, params, requested_count` | 与统一任务一对一。保存业务输入及申请数量 |
| `image_result` | `tenant_id, image_task_id, output_index, asset_id` | 每张实际出图一行。任务内稳定序号唯一，重复通知不会多出一张 |
| `task_asset` | `tenant_id, user_id, consumption_id, output_key, object_key, transfer_status` | 消费单内输出标识唯一。存外链有效期、本方文件与转存状态，每个资产可独立重试，下载核对所属租户和用户 |

**受理与结算。** 提交时把回执、任务、消费单、冻结、流水和首个作业放进同一事务。Worker 按租约调上游，外呼放在事务外，供应商请求键固定。上游已接单但回执丢失时，能按原键查就查，能幂等重发才重发，无法确认则保留冻结进入待核对。成功回调只唤醒查单。转存失败独立恢复。结算事务以消费单为锁定对象，按模型价格快照和该次生成的最终交付状态记账，汇总各消费单后确定任务终态。[任务与消费表](../../../gitee/likeadmin-aigc/upgrade/20260719_ai_usage_logs.sql) · [参考项目的部分成功结算](../../../gitee/likeadmin-aigc/app/common/service/ai/AiUsageService.php)

### 2.3 收款、充值和会员

| 目标表 | 关键字段或业务键 | 重点逻辑 |
| --- | --- | --- |
| `payment_merchant` | `id, name, owner_type, owner_id, channel, gateway_url, merchant_no, app_id, credential_ref, status` | 每个收款商户一行，用主键 `id` 关联支付选项和实收。首版由平台配置。不同易支付网关可以使用相同的商户号。同一商户下的支付宝、微信和其他选项共用这套网关和凭据 |
| `payment_merchant_method`（拟新增） | `payment_key, merchant_id, display_name, upstream_type, status` | 每个可独立选择的支付选项一行。`payment_key` 全局唯一，创建后固定。`upstream_type` 填该网关要求的支付类型 |
| `payment_intent` | `pay_no, order_type, order_no, payment_key, merchant_id, channel, upstream_type, gateway_url, merchant_no, app_id, credential_ref, amount_minor, currency, expires_at` | 每次支付尝试生成唯一的 `pay_no`。下单时复制所选商户及支付选项的关键信息。凭据轮换时保留原引用供旧单核对 |
| `payment_receipt` | `merchant_id, transaction_id, intent_id, paid_minor, currency, delivered_at` | 按商户和上游交易号去重，同一个商户的多个支付选项共用这条去重规则。核对原单商户、单号、金额和币种后登记实收。`delivered_at` 为空时可重试交付实收结果。第二笔真实到账单独留账，交由人工核对 |
| `payment_refund` | `refund_no, receipt_id, amount_minor, offline_account_ref, offline_proof_ref, operator_type, approved_by, ban_requested, account_action` | 运营确认线下已退后登记。退款号和转账凭据去重。金额记录实际退还的人民币，账户清零按办理时的积分余额独立记账 |
| `recharge_package` | `tenant_id, package_code, price_minor, grant_points, status` | 站内套餐编码唯一，购买时固化实付价和到账积分 |
| `recharge_order` | `order_no, tenant_id, user_id, package_id, price_snapshot, grant_points, settlement_snapshot` | 订单号唯一，下单锁定套餐积分、计佣开关/受益人/比例、服务费率版本及承担方，支付确认时按实收分摊。订单锁下只认领一笔主收款 |
| `membership_plan` | `tenant_id, plan_code, sale_price_minor, duration, is_default` | 每站一个默认免费方案，长期以空结束时间表示，会员只提供使用权，生成照常扣积分 |
| `membership_plan_app` | `tenant_id, plan_id, app_code, entitlement` | 每方案每应用唯一。初始为空，站主从已获应用授权中明确分配，提交时取有效方案与本站开通应用的交集 |
| `membership_order` | `order_no, tenant_id, user_id, plan_id, entitlement_snapshot, settlement_snapshot` | 为付费购买、续费保存价格、期限、推荐链与服务费快照。上线收费前定稿部分退款对应的服务期限和权益规则。首版零元默认授予在权益表留来源 |
| `user_membership` | `tenant_id, user_id, plan_id, source_type, source_no, starts_at, ends_at, state` | 来源类型加来源号在同站同用户内唯一。注册免费授予、后台授予、未来实付购买均可追溯。长期 ends_at 为空，免费授予不生成商户收款或佣金 |

**按支付标识下单。** 两套官方支付宝可分别配置为 `alipay-a` 和 `alipay-b`。易支付 A 可提供 `epay-a-alipay`、`epay-a-wxpay` 和 `epay-a-usdt`，易支付 B 可提供 `epay-b-alipay`、`epay-b-wxpay` 和自己的自定义选项。每个选项都有自己的 `payment_key`。调用方从本站可用列表中选中一个标识，下单时按该标识查出唯一配置，核对本站使用权限和网关支持的交易币种。所选标识停用或不可用时返回错误，由调用方另选。

**原单核对。** 回调按支付单号读取原单，用订单保存的商户、支付类型和凭据引用验签，再登记实收。网关或凭据变更用于之后的新单。下单结果未知时，先通过原商户查单，确认原尝试已无法收款后才可另选支付标识重开支付单。

**支付模块接口。** `ListMethods` 返回本站可用的标识和显示名称，`CreatePayment` 接收明确的 `payment_key`，`GetPayment` 按支付单号查询，`HandleNotify` 验签并记录实收。支付模块把实收交给充值或会员模块处理，后者按业务单号幂等发放权益。处理成功后记录 `delivered_at`，中断可从实收表重试。计佣和租户应付须可追到原单。退款由平台或租户人员确认线下付款后登记金额和凭据。[充值、会员及支付配置原表](../../../gitee/likeadmin-aigc/public/install/db/like.sql)

### 2.4 站内推广、海报、佣金和提现

| 目标表 | 关键字段或业务键 | 重点逻辑 |
| --- | --- | --- |
| `distribution_config` | `tenant_id, enabled, max_level, rates, settle_days, min_withdraw_minor` | 每租户一行。默认关闭。参考服务的缺省配置为最多两级、一级 10%、二级 5%、15 天结算、最低提现 100 元 |
| `distribution_package_rule` | `tenant_id, order_type, package_id, mode, rates` | 每站每类套餐一条规则。支持沿用本站规则、覆盖、关闭。下单时保存生效规则与比例 |
| `distribution_relation` | `tenant_id, user_id, inviter_user_id, invite_code, bound_at` | 站内每用户一条关系，同站验证上下级并禁止自邀、成环。建议邀请令牌全局唯一且长期不复用，跨域扫码仍须校验与当前租户一致 |
| `distribution_relation_log` | `tenant_id, user_id, old_inviter_id, new_inviter_id, actor_id, reason` | 冻结或调整推荐关系都留痕。历史佣金保留原受益人 |
| `distribution_poster_template` | `tenant_id, draft_json, revision, published_version, status` | 管理员编辑本站海报草稿，用户生成海报时读取已发布版 |
| `distribution_poster_version` | `tenant_id, template_id, revision, layout_json` | 每模板每版本唯一。二维码含对应站点入口与邀请信息，模板升级不会改写旧版本 |
| `distribution_commission` | `tenant_id, order_type, order_no, beneficiary_user_id, level` | 以上组合唯一。保存买家、受益人、人民币实付基数、成交比例、应得佣金、已冲销金额与到期时间。一张订单最多产生两层佣金 |
| `distribution_account` | `tenant_id, user_id, pending, available, frozen, withdrawn, receivable` | 每站每推广用户一个人民币佣金账户，分别表示待结、可提、提现冻结、累计已提和待抵扣 |
| `distribution_account_log` | `tenant_id, user_id, bucket, source_type, source_no, action` | 联合去重，以人民币分记录变动额及变动后余额。每笔账户变动指向佣金、退款或提现凭据 |
| `distribution_withdraw_account` | `tenant_id, user_id, method, account_ref, status` | 保存受控的收款资料。历史提现保留申请时资料快照，用户列表脱敏显示 |
| `distribution_withdrawal` | `withdraw_no, tenant_id, user_id, amount_minor, state, payout_ref` | 提现单号唯一。申请时锁账户并冻结，审核通过后登记凭据，确认打款再核销，驳回释放。打款结果未知时原单核对 |

**订单何时计佣。** 网站注册时验证邀请码并建立站内推荐关系。没有有效上级的层级佣金为零，该部分留在租户净额。佣金到期待结转可用时先抵已有欠款。新库建议在充值单或会员单创建时保存推荐链、佣金比例和结算天数的快照，实付确认后再按到账金额计佣。这样即使付款通知延迟，受益人和比例也有据可查。贴牌售站和按积分计费的 AI 请求独立记账。租户关闭推广后，已产生的佣金仍须结算或冲销。[分销业务实现](../../../gitee/likeadmin-aigc/app/common/service/distribution/DistributionService.php) · [海报版本表](../../../gitee/likeadmin-aigc/upgrade/20261027_distribution_posters.sql)

### 2.5 平台代收与租户结款预留

平台按实收记录用户付款、由租户承担的推广佣金及租户应得金额。结款可人工办理，以下出款批次和明细留给后续对账。以下五张表是新平台为代收增加的设计。服务费率、佣金承担方和出款主体随订单留档，例子按第 3 节的经营建议计算。

| 目标表 | 关键字段或业务键 | 重点逻辑 |
| --- | --- | --- |
| `collection_fee_rule` | `scope, scope_id, rate_bps, revision, effective_at` | 平台维护默认费率，可给租户单设费率。每个作用域的版本唯一，按生效版本取值。费率以基点存储，订单快照可重现零费率。租户自收启用时此项为零 |
| `tenant_settlement_entry` | `tenant_id, currency, source_type, source_no, action, original_entry_id, gross_minor, fee_minor, commission_minor, net_minor` | 逐笔记录平台代收实付、已确认退款的反向分摊。来源与动作在租户和币种内唯一，退款行指回原收款行。四列按同一方向带符号，逐行满足实付＝服务费＋两级佣金合计＋租户净额 |
| `tenant_settlement_account` | `tenant_id, currency, available_minor, reserved_minor, paid_minor` | 每租户每币种一行。应付净额入可结款余额。发起结款移到保留额，成功移到累计已付，明确失败释放。可结余额为负代表退款待抵，保留额非负。所有更新与对应凭据同事务，可由明细重算 |
| `tenant_payout` | `payout_no, tenant_id, currency, period, amount_minor, destination_snapshot, state, payout_ref` | 稳定批次号唯一，保留收款账户快照、审核人、打款凭据和时间。批次净额为正才出款。支付结果未知时原单查证。推广人提现单独在分销账户核销 |
| `tenant_payout_item` | `tenant_id, payout_id, settlement_entry_id, applied_minor` | 批次内每来源结算行唯一，带符号列明哪些收入和退款参与结款。锁同一结款账户，逐行校验剩余可分配额，防两个批次重复引用同一笔钱。失败批次保留历史、释放占用，重新结款可追溯 |

对单个租户按币种核对，**累计实收净分摊 − 累计退款净分摊 ＝ 可结款余额（可为负）＋ 结款保留额 ＋ 累计已付租户**。推广人领取佣金时只核销其佣金账户，租户的净额已在收款时扣过佣金。支付、退款和两类打款各自保留外部流水号，对账差异可从商户账单定位回业务单。

### 2.6 通用后台系统

| 目标表 | 重点逻辑 |
| --- | --- |
| `sys_role` | 当前平台或租户的角色编码、名称、启停状态。角色编码在作用域内唯一 |
| `sys_menu` | 目录、页面、按钮共同组成树。节点保存稳定编码、上级 ID、权限键、启停和导航可见性。按钮独立勾选 |
| `sys_role_menu` | 一行表示某角色获授一个节点。角色保存与勾选替换共用一个事务 |
| `sys_admin_role` | 将平台或本站管理员绑定到本作用域的角色。授权判断读取此表，管理员表的旧 role 列供兼容 |
| `sys_department / sys_post` | 维护当前作用域的部门和岗位。平台与租户数据分开，默认不跨租户读取 |
| `sys_dict_type / sys_dict_data` | 提供作用域内的字典类型和字典值，业务模块按编码读取，不把选项硬编码到业务表 |
| `sys_config` | 保存当前作用域的参数配置，键名在作用域内唯一，敏感凭据仍只保存引用 |
| `sys_notice` | 保存平台或租户公告、发布状态和发布人，正文与业务任务解耦 |
| `sys_operation_log / sys_login_log` | 记录管理员操作和登录结果，不记录密码、密钥或请求正文。查询按作用域过滤 |
| `sys_job` | 预留定时任务定义、启停和最近执行状态。Worker 的任务租约与业务作业仍由 `ai_task_job` 负责 |

平台后台和租户后台共用一套前端壳，菜单由数据库角色授权返回。租户创建时复制租户模板角色、菜单和任务定义，升级旧库时由回填迁移补齐。代码生成只开放给平台作用域，租户监控只返回本站计数，避免暴露平台数据库结构。

**日常改权限。** 在本入口的「菜单管理」维护目录、页面和操作节点，「角色管理」勾选允许的节点，「管理员管理」分配角色。父页面和子按钮可独立勾选。普通角色提交空数组即清空授权，省略 `menu_keys` 保留勾选。菜单与角色编码作为稳定标识，改名使用显示名称字段。后台写接口逐请求校验权限。

**随版本增加菜单。** likeadmin 的平台端、租户端均在事务中保存角色菜单，非空列表替换旧关联，然后清后台权限缓存。其版本升级 SQL 按各站点的父节点与稳定菜单键补入新菜单。本项目的递增 SQL 同时更新平台、租户模板及已开通站点。新开站时按键复制节点，并把上级映射为新站自己的 ID。第 9 版默认给负责人授予新增按钮，自定义角色按需勾选。以后加业务时，在同一版本登记菜单、为对应 API 声明权限键并更新接口文档。[参考角色保存](../../../gitee/likeadmin-aigc/app/tenantapi/logic/auth/RoleLogic.php) · [参考菜单升级](../../../gitee/likeadmin-aigc/app/common/service/update/system449/20261124_tenant_task_statistics.sql) · [本项目迁移](../backend/migrations/000009_menu_actions.up.sql)

## 3. 参考代码的做法与本版取舍

参考版本为本地 `likeadmin-aigc@ba4dd8072`。下表把会改变表结构、用户权限或资金结果的差异列到一起。

| 主题 | 参考代码怎么做 | 本版如何落地 |
| --- | --- | --- |
| 商户与清分 | 普通支付方式列表优先读租户配置，缺失可回退平台列表。OEM 的额度采购走平台商户、售站走卖家商户。已核对的路径中未见本站充值从服务费、应付租户到出款的完整链路。[支付列表][pay-ways] · [OEM 网关][gateway] | 统一平台代收，单笔预支付锁定真实渠道、商户和币种。平台定服务费并按原单清分，第 2.5 节记录欠款和实际出款。商户变更只影响新单 |
| 租户预付 | 原平台保存租户总余额和采购批次，消耗时优先使用将到期的批次。[批次扣减][buckets] | 首版建议平台核实租户线下预付凭据后，按一次性业务号发供货积分，登记实收金额、积分、操作者及外部凭据。赠送、纠错单独分类。租户套餐记录来源、`package_type=balance` 和 `expires_at=NULL`。站点合约到期只控制新业务 |
| 冻结与调账 | 原 AI 预占减可用、结算退差。原租户后台人工扣用户积分时检查余额。[AI 计费][settle] · [后台调账][adjust] | 租户可用、双方冻结均非负。用户可用用有符号定点数。普通消费要求双边足额。人工扣款超出可用积分返回 409。既有欠分允许分次正向入账。调账不挪用既有冻结，平台可调租户或用户、租户管理员仅调本站用户，记录业务号、前后余额、原因与操作者 |
| 退款金额和积分 | 参考项目普通充值按整单退款，检查时涉及现金和积分两种单位。[退款校验][refund-check] · [退款落账][refund-write] | 客服确认实际退还金额，线下处理。办理本站账户清零时，正余额或欠分都归零，写入操作前后积分和原因。封禁由经办人选择，默认保持账号状态 |
| 佣金与退款 | 付款成功时读取有效规则和推荐关系。退款按订单冲销原佣金，可用不足有待抵处理。[分销服务][distribution] | 下单快照锁定开关、两级受益人、费率和结算天数，实付才计佣。人工退款后按原单、实际退现金额和原费率核对佣金，清零的积分不参与人民币分摊。按原受益人先冲原笔待结或可用额，已提部分从该人的可用余额扣回，余额不足记待抵 |
| 免费会员与应用准入 | 参考代码既有自动授予免费方案，也有后台授予。应用没有绑定会员方案时，旧逻辑允许通过会员检查。[会员服务][membership] | 注册发长期免费会员，初始不带应用。提交时检查租户开通且营业、用户有效会员、当前方案显式包含生图。调整授权即时约束新单，已受理任务可查、可收尾。免费授予和重复注册回调都有同一个来源键 |
| 生图调度 | 参考生图服务有在请求中直接提交上游的路径，另有作业、回调和资产恢复机制。[生图提交][image-submit] · [作业][jobs] | 网页请求只提交本地受理事务。Worker 带持久请求键向 Provider 提交、查单。回调验签后唤醒查单。只按落入本方存储且可读取的结果结算 |

**人工退款流程。** 用户从当前站点查看二维码或微信号，联系租户或平台客服。客服核对用户及原付款凭据、商定金额，在线下退完后登记实退金额、付款账户、流水号和是否封禁。后台限定在原单租户，写退款记录及清零流水。选封禁时同时停用本站账号并撤销会话。账户有冻结积分时先记录现金已退，积分留待在途任务结清。经办人再显式办结，普通重试不会清掉后来充值的积分。现金冲账与佣金核对按实际退款及原受益人办理。

**联系方式展示。** 平台入口展示平台配置，租户入口展示本站配置。任一方留空时，本入口的对应图片或文字留白。只填微信号就只展示微信号，只填图片就只展示图片。

**已定的经营约定。** 佣金由产生订单的租户承担。租户结款按需人工办理，出款周期和自动化可在以后启用。推广人提现仍由人工审核。

**上线时填写。** 每个生图模型规格的供货价和默认零售价由平台配置，租户可覆盖本站零售价。首版报价以一次生成为单位。同一规格生成多个文件，报价相同。不同模型、尺寸或档位可有不同报价。正式服务费率、退单时的服务费处理和实际出款方在真实代收前确定。

## 4. 用具体订单验收

- [ ] **两个站、三个入口。** 平台手动开 A/B 和根管理员，三个入口都能解析到正确租户。两站可注册同名用户。把 A 的会话、任务号、文件或邀请码带到 B，应拒绝越站操作。B 换主域名后，新海报与邀请链接跳 B 的新入口。
- [ ] **开站与首个用户。** 免费方案尚未分配应用时，已注册且有积分的用户提交会被拒绝。给 B 开通并启用生图、在免费方案勾上生图，给 B 与用户分别入供货和零售积分，用同一个普通用户完成一次真实生成。免费会员授予重放仍只有一份，支付和佣金均为零。
- [ ] **不同模型、不同租户。** 模型甲一次供货 3 积分、默认零售 5 积分，模型乙默认零售 12 积分。A 站把甲设为 7，B 站沿用 5。甲生成一个或多个文件，A 站本次报价都是 7。提交后改价只影响新单。全失败释放冻结。部分结果可见时记录交付状态，待核对，不按张折算。
- [ ] **人工退 40 元并清账户。** 用户原付 100 元，办理时本站可用 12 积分，客服和用户约定退 40 元。确认线下已退后，原单登记 40 元、用户积分从 12 归零，选封禁才撤销会话。默认保持账号状态。同一笔退款再次登记，即使用户已经重新充值也不再次清零。原单佣金按 40 元实退金额核对，10% 和 5% 两级分别冲回 4 元和 2 元。
- [ ] **客服联系信息。** A 站只填微信号、B 站只填二维码、平台同时填写。各入口只显示自己填写的字段；清空配置后图片位置和整段联系文字均留白。

- [ ] **提现与退款交错。** 推广人可提 120 元，申请 100 元后可用 20、冻结 100。驳回恢复 120。另测已打出 100 元才收到 30 元冲销，可用扣 20、剩余 10 待抵，实际只打过一次款。再测打款在途时发生退款，原打款查证后才办结复核。

## 5. 从数据库到首版交付

| 批次 | 工作 | 完成条件 |
| --- | --- | --- |
| 1 数据库 | 按第 2 节分域出版本化 DDL、字段字典、唯一键、复合归属约束、索引与 A/B 种子。先建租户、应用、任务和积分，再建收付、会员及分销表 | 空库可装、重复运行迁移器不重复建账。手工过账第 4 节样例并拒绝跨租户引用 |
| 2 接口与 Worker | `tenant` 解析入口、会话和权限。`app` 注册和开通。`task` 受理、领取、回调。`provider` 封装真实渠道。`storage` 转存。`billing` 执行定价、双预占、清分与退款。`admin` 提供平台和租户管理入口 | API 通过真实普通用户生成一次，模拟回调重放、转存中断、重复登记同笔人工退款 |
| 3 前端与运营验收 | 接平台、租户和用户界面。运营可查原支付、人工退款、积分清零和佣金流水 | 在本站域名注册、充值、生图、下载，验证空联系方式、可选封禁和人工退款记录重放 |

## 6. 首版实施清单

**已验收的后端基础**

- [x] 第六个迁移版本增加人工客服配置及退款办理字段，支持平台与本站分别维护空白、单项或完整联系方式。模型按规格报价，租户可独立设置零售价。
- [x] 人工退款可由平台或本站 owner 登记。已验证实退金额与积分清零独立、默认保留账号、选择封禁后撤销会话、重复凭据去重、冻结结清后显式办结。推广佣金与租户应收另按原单核对。

- [x] 最初五组迁移在空 MySQL 8.0.46 建成 49 张业务表，版本表另计。连续运行两次迁移，库停留在干净版本 5。测试库备份恢复后表数、版本和租户数一致。
- [x] CLI 人工开两个站，重复执行相同开站参数只保留一个根管理员和一份免费方案。显式启用生图后，普通用户可以查到自己的应用授权。
- [x] HTTP 已接通三种租户入口、注册、登录、会话撤销、个人积分和任务历史查询。已验证跨站令牌被拒、数据库拒绝跨站任务归属、Redis 按站点限流。独立域名测试使用已验证记录，自助验域仍在 T02。
- [x] 生图受理 API 已在单一事务内校验租户应用、会员授权、模型规格及双边积分，写入幂等回执、任务、消费快照、积分预占、账本、首个队列作业和事件。用户可按业务任务号查看报价快照与结果列表。相同键重试不重复占分，即使后续余额不足或生图授权关闭仍返回原任务；相同键不同参数返回冲突。
- [x] 演示 Worker 每次领取一个作业，90 秒租约。成功时一次性写结果、结算积分，失败或租约到期时释放两侧预占。端到端实测一次调用返回两条演示结果，租户扣 3 积分，用户扣 5 积分。
- [x] 用户查看可用应用、查看报价和提交任务共用会员授权规则。多份有效权益可授予同一应用。用户积分调账记录平台或租户经办人的身份与 ID。
- [ ] 真实渠道的回调、重试、死信、转存及上游结果不确定时的核对流程，等 Worker 专项设计确定后实施。
- [x] 平台生图授权、租户营业开关和会员方案权限已拆为三个操作。平台授权不替租户营业，也不替会员方案开权限；租户后台已有独立 API 和设置页。平台收回再授权不会改写租户选择。
- [x] 人工录入实收 100 元、退款 40 元的分摊样例，逐行平衡，累计实收净额 60 元、服务费 1.80 元、佣金 9 元、租户应得 49.20 元。该项仅验证分摊算术；实际退款走人工登记。
- [x] 2026-11-29 后端单测、`go vet` 和隔离 MySQL/Redis 集成测试全部通过。用例覆盖租户入口、角色权限、任务输入与幂等流程、积分精度、Provider 选择和演示 Worker 结算。


完成迁移和约束验证后勾选表项，通过第 4 节的对应场景后勾选功能项。参考表名省略前缀 `la_`。迁移指复用业务能力并为新库编写建表版本。

<details>
<summary>租户、应用、任务与积分的数据库迁移（27 项）</summary>

- [ ] **T01 `tenant → tenant`。** 平台手工建 A/B，按唯一租户编码幂等初始化站点、根管理员、品牌、默认会员和分销关闭配置。验证站点合约、供货余额和权限各自独立。
- [ ] **T02 `tenant_domain_alias → tenant_domain / domain_verification`。** 按第 2.1 节实现三种访问入口、平台代配和本站站主自助验域。测试域名冲突、过期挑战、证书未就绪、归属变更、同时激活和主域名切换。
- [ ] **T03 `tenant_config → tenant_brand`。** 一个租户一份品牌资料，保存站名、Logo 对象键、联系方式。以 `tenant_id` 唯一。两站首页、登录页、后台标题均读取本租户资料。
- [ ] **T04 `admin → platform_admin`。** 平台管理员独立登录，账号唯一，记录禁用态和授权角色。平台侧独占供货价、租户开通和平台费率的写权限。
- [x] **T05 `tenant_admin → tenant_admin`。** 保存 `tenant_id`、账号、角色、状态。唯一 `(tenant_id, account)`。根管理员的初始化可重放。甲、乙可以有同名管理员。
- [ ] **T06 `user → user`。** 保存租户、站内账号、状态、可用/冻结积分，站内账号唯一。创建 `(tenant_id,id)` 唯一键供业务表校验归属。两站同名账号分别登录、独立记账。
- [ ] **T07 `admin_session / tenant_admin_session / user_session → auth_session`。** 合并会话结构，保留主体类型、主体 ID、所属租户、令牌摘要、过期与撤销时间。平台主体单独作用域，令牌摘要唯一。验证退出、停用账号、跨站重放。
- [ ] **T08 `app → app`。** 平台注册生图的 `app_code`、名称、处理器和状态。编码唯一，按编码找到已注册的处理器。
- [ ] **T09 `tenant_app → tenant_app`。** 唯一 `(tenant_id,app_code)`，保存平台授权、有效期、租户营业开关和授权来源。关停后拒绝新单，原用户可查已受理订单。
- [ ] **T10 `tenant_app_config / aigc_image_config → app_config`。** 租户应用配置一行一版本化 JSON，当前行唯一 `(tenant_id,app_code)`，记录配置版本。验证字段、默认值及升级兼容。渠道凭据由平台管，定价走独立规则表。
- [x] **T11 后台权限映射。** 使用 `sys_role / sys_menu / sys_role_menu / sys_admin_role`，平台与各租户按作用域分别管理角色、菜单和管理员授权。负责人、看板查看员为初始角色，也可新增角色并配置菜单权限。菜单返回与接口鉴权使用同一角色关系，生图定价还要通过应用授权判断。已验证直接请求受保护接口时仍执行鉴权。
- [ ] **T12 `aigc_image_channel → channel`。** 记录平台渠道、Provider 类型、服务地址、密钥引用、状态及应用范围。渠道编码唯一。客户侧响应和日志使用脱敏信息。
- [ ] **T13 `aigc_image_channel_spec / power_market_product / power_market_sku → channel_spec`。** 保留模型、规格编码、计量单位、成本、默认价格、限额与有效状态。唯一 `(channel_id,spec_code)`。验证同模型不同尺寸可按不同规格报价。
- [ ] **T14 `power_market_price_rule / tenant_power_market_sku_price → price_rule`。** 首版写清每规格的默认供货价和默认零售价、特定租户覆盖、实际生效顺序。规则按租户作用域、规格和价格种类唯一，带 revision。平台管理供货规则，租户管理本站零售价。保留有效的零价覆盖。原项目有历史渠道价格及后续市场规则，按当前生效路径核对。[市场价格规则][price]
- [ ] **T15 `tenant.point_balance / user.user_money → available_points / frozen_points`。** 锁租户再锁用户，普通生成须足额，余额变动与账本同事务。租户可用及双方冻结非负。双边预占及人工扣减余额不足返回 409，正向入账先偿还已有欠分。首版按固定规格结算，真实超用凭据随未来按量计费接入。
- [ ] **T16 `tenant_point_log / user_account_log → point_log`。** 统一结构，保留账户类型、账户 ID、租户、来源类型与业务号、消费单、动作、可用与冻结变动及变动后余额。唯一 `(tenant_id,account_type,account_id,source_type,source_no,entry_type)`。支持初始化发放、冻结、实扣、差额释放、全额释放和人工调账。账本只追加。
- [ ] **T17 `ai_generation_submission → submission_receipt`。** 保留独立受理回执，存租户、用户、操作、提交键摘要、规范化参数 SHA256、受理状态和关联任务号。唯一 `(tenant_id,user_id,operation,key_hash)`。同键同参返回原任务，同键异参报冲突，新键可再次生成同样内容。
- [ ] **T18 `ai_app_task → ai_task`。** 全局任务号唯一。幂等键由 submission_receipt 唯一约束并指回任务。建 `(tenant_id,user_id,created_at,id)`、`(tenant_id,app_code,created_at,id)` 和 `(business_table,business_id)`。验收从列表、业务记录都能定位同一张任务。
- [ ] **T19 `ai_consumption_log → consumption_log`。** 一次独立的付费调用一张单，同一任务允许多张。唯一 `consume_no` 和 `(task_id,call_key)`。记录租户、用户、应用、规格、上游请求/任务号、用量、三档报价快照、两方预占/实际金额、运行态与计费态。按渠道与上游任务号查单。重试同一调用沿用同一单号。新增付费步骤另立单。
- [ ] **T20 `ai_task_job → ai_task_job`。** 记录租户、任务、消费单或资产、阶段、优先级、状态、失败次数、最大次数、下次运行时间、租约令牌/到期时间、错误。用包含阶段和消费单或资产 ID 的稳定 job_key 去重。同任务可并行转存多张图。领单候选索引 `(status,next_run_at,priority,lease_until)`，回收用 `(status,lease_until)`，以实际领单排序和 EXPLAIN 验证。
- [ ] **T21 `ai_consumption_event → task_event`。** 只追加操作、时间、来源、任务/消费单、关联作业与诊断摘要。对上游可识别的事件做渠道内去重。管理员重查、释放、调账记录操作者和理由。按任务时间线能还原一次失败。
- [ ] **T22 `aigc_image_task → image_task`。** 唯一 `task_id`，同租户同用户绑定统一任务。保存提示词、规格、参数、申请张数。公共展示状态统一读 `ai_task`。
- [ ] **T23 `aigc_image_result → image_result`。** 一张实际产图一行，记录归属、业务任务、稳定结果序号和资产 ID。唯一 `(image_task_id,output_index)`。同一回执重放后结果数量相同。
- [ ] **T24 `ai_task_result_asset → task_asset`。** 每份文件保存归属、消费单、上游资源标识或稳定序号、URL 到期时间、对象键、转存状态和错误。按消费单和输出标识去重，按租户与转存状态查待恢复项。相同文件内容是否共享由存储内部决定，下载按资产所属用户鉴权。
- [ ] **T25 校验跨表归属。** 为租户表的引用建立含 `tenant_id` 的候选键与外键或等价的事务约束。种入 A、B 两站，尝试把 A 用户、价格、文件或任务关联到 B，数据库或领域写入层必须拒绝。平台批处理从已领取的内部记录恢复租户上下文。
- [ ] **T26 校验本地事务。** 受理回执、统一与图片任务、消费单、两方冻结和首个作业一起提交。网络调用在事务外进行。终结时锁消费单，核对当前状态和租约，原子写入实际用量、账户、流水和任务终态。把故障放在每一笔关键写入后，确认没有孤单或半笔账。
- [ ] **T27 定稿并演练迁移。** 给每张目标表出字段类型、是否可空、默认值、约束、索引和迁移编号。按身份/应用 → 定价/账户 → 任务/消费 → 作业/资产/流水落库。相互引用的约束在建表后补。空库一次安装、重复运行迁移器、备份恢复后重放样例均通过。

```mermaid
erDiagram
    TENANT ||--o{ TENANT_DOMAIN : routes
    TENANT ||--o{ USER : owns
    TENANT ||--o{ TENANT_APP : enables
    APP ||--o{ TENANT_APP : grants
    USER ||--o{ SUBMISSION_RECEIPT : submits
    AI_TASK |o--o| SUBMISSION_RECEIPT : accepted_as
    AI_TASK ||--o{ CONSUMPTION_LOG : incurs
    CONSUMPTION_LOG ||--o{ POINT_LOG : posts
    AI_TASK ||--o{ AI_TASK_JOB : schedules
    AI_TASK ||--o| IMAGE_TASK : describes
    IMAGE_TASK ||--o{ IMAGE_RESULT : produces
    TASK_ASSET ||--o{ IMAGE_RESULT : supplies
```

</details>

<details>
<summary>应用接口、后台与前端（10 项）</summary>

- [ ] **F01 租户解析与隔离。** 参考 `TenantUrlService`、登录和应用中间件。租户域名必须与登录会话匹配。未知或已停用的域名不进入他站。平台后台显式选择租户。列表、详情、导出、下载、缓存键、对象路径和后台作业都测试 A/B 隔离。
- [ ] **F02 开通与报价。** 平台建两个租户并授权生图，设置一个渠道、两档规格。两站分别设零售价。查询报价只向终端用户展示零售价。下单后改价，旧单仍按原快照结算。租户无法自行提升平台授权或更改供货成本。
- [ ] **F03 任务受理 API。** 实现报价、提交、任务详情、历史列表、逐项结果和账本查询。提交成功返回 202 与 task_no，键冲突返回 409，余额不足返回可识别的业务码。并发同键只生成一次受理回执和一次预占。[受理实现][submission]
- [ ] **F04 Provider 与 Worker。** 先用可控模拟渠道验证同步返回、异步返回、失败、超时四种响应，再接一个真实图片渠道。任务阶段含提交、查单、转存、结算。默认租约 90 秒，可续租。过期令牌无法更新业务或余额。正常轮询与失败重试分别计数。
- [ ] **F05 未知结果与补偿。** 外呼前持久化请求键。上游已经接单、本地丢回执时，按渠道能力用原键查单或安全重放。无法确认的进待核对队列。回调按渠道验签并唤醒查单，轮询和回调共用一个结果处理入口。作业耗尽重试置 dead，运营可凭回执恢复，并留下记录。[作业][jobs] · [回调][callback]
- [ ] **F06 转存与下载。** 以稳定资产键落本方存储，确认文件可读再交付。模拟对象写入后进程退出、临时链接过期和重复回调。验证同一资产可恢复、用户仅下载本人文件、转存失败不会触发重新生成。[转存恢复用例][storage-test]
- [ ] **F07 结算与核账。** 按模型规格冻结供货价与本站零售价，整次交付成功只结算一次。验证同模型不同站价、不同模型不同价、改价后旧单仍按快照。全失败释放冻结，结果未知或部分交付先核对，禁止重复扣费。
- [ ] **F08 状态和运营处理。** 用户任务支持 queued、running、success、partial_success、failed。账本单独记录 reserved、settled、released。对“已出图、待转存”“未知回执、待核对”给出明确进度。后台能按任务号关联回执、作业、资产和两方流水，定时扫描过期租约及久冻未结消费单。
- [ ] **F09 管理端接口。** 平台端管理租户、应用、渠道、供货价及带审计的调账。租户端配置品牌、零售价、营业开关和查询本站账目。先用 API 验证权限矩阵，再做页面。关停开通资格后，已受理订单仍能收尾。
- [x] **后台日常管理。** 平台从工作台开站、授予生图和启停租户。站主管理本站用户及品牌。双方可维护管理员和修改本人密码。列表支持搜索、分页，停用用户撤销会话。
- [x] **管理后台首批页面。** 同一前端工程提供 `/platform` 和 `/tenant`，共用布局、表格和业务页。已验证平台供货与零售改价、租户零售改价、空联系方式、子域名、ID 路径，以及未授权租户直达定价页被拒。
- [ ] **F10 三个前端入口。** 平台端完成开租户到核账，租户管理员完成改价到查订单，用户端完成选规格、看预计扣分、提交、查看部分成功和下载。用 A/B 两套账号从页面回放 F02 和 F07 的同一笔订单。

</details>

<details>
<summary>推广、佣金与提现（7 项）</summary>

- [ ] **C01 支付、充值、会员。** 映射 `recharge_package / recharge_order`、`membership_plan / membership_plan_app / membership_order / user_membership`。验证两级受益人和费率在下单时固定，免费授予可重放，未分配应用时阻止提交，取得显式权限后能出图。
- [ ] **C02 `distribution_config / distribution_package_rule`。** 保留每租户一份总开关、启用层级、比例、结算等待天数、提现门槛及套餐覆盖。套餐规则按租户、订单类型和套餐唯一，下单时固化推荐链与比例，实付后以到账金额计佣。
- [ ] **C03 `distribution_relation / distribution_relation_log`。** 每个租户用户一条关系，目标库使用全局唯一邀请令牌并校验站点归属，保留直接推荐人、有效关系和人工调整记录。拒绝自己邀请自己、成环、跨站绑定。关系变更后可追踪历史受益人。
- [ ] **C04 `distribution_commission`。** 唯一 `(tenant_id,order_type,order_no,beneficiary_user_id,level)`。记录买家、受益人、实付基数、费率、金额、待结算/可用/冲销状态。支付通知重放后每位受益人每层只有一条佣金。
- [ ] **C05 `distribution_account / distribution_account_log`。** 每租户每推广用户一账户，分别记录待结、可用、冻结与待抵扣金额。流水按来源和动作去重。定时将到期佣金转可用，退款按原订单冲销。模拟已提现后退款，差额能追溯。
- [ ] **C06 `distribution_withdraw_account / distribution_withdrawal`。** 收款资料限定本人及授权财务，提现单号唯一，保存申请快照、审核和打款凭据。覆盖申请冻结、驳回释放、付款确认和重复回调。
- [ ] **C07 分销页面与核账。** 租户后台可配置比例、查佣金、审核提现。用户可分享邀请链接和推广海报，查看订单收益和到账记录。参考实现的普通邀请链接取当前请求域名，H5 海报按租户当前访问模式生成，小程序码携带租户 ID 和邀请码。新平台的网页邀请链接与 H5 海报统一使用租户配置的当前入口，在独立域名和平台 ID 路径下分别验收注册归属和佣金归属。用同站一级、两级各跑一笔充值，再退款，核对订单、佣金、账户及流水。AI 消费不计佣，零元会员授予也不计佣。

</details>

<details>
<summary>代收、退款、结款与财务验收（6 项）</summary>

- [ ] **P01 商户和预支付。** 实现按 `payment_key` 下单。用两套官方支付宝和两家商户号相同的易支付网关验收。提交 `epay-b-alipay` 时只请求 B，停用该选项后返回明确错误。验证自定义选项按各自的 `upstream_type` 下单，改网关或凭据后旧单仍可查单和验签。验证实收落库后可补发，重复通知只发放一次权益。两笔真实到账均留实收记录。
- [ ] **P02 服务费和清分。** 建 `collection_fee_rule / tenant_settlement_entry / tenant_settlement_account`。配置生效版本，按支付交易和退款单逐笔入账。按商户账单、租户和币种核对实退金额，充值权益、佣金、应付均可由同一原单追到。
- [ ] **P03 人工退款。** 核对客服信息为空、单项填写、清空、线下凭据去重、账户清零、选择性封禁、冻结结清后办结，以及人工退款后的现金和佣金核对。
- [ ] **P04 租户结款（后续按需）。** 保留出款批次、明细和历史退款待抵记录。运营需要时手动出款并核销。
- [ ] **P05 租户供货积分与调账。** 对同一线下预付凭据重复操作只入账一次。区分实际收款发分、赠送和纠错。检查平台与站主的权限、操作前后余额及欠分恢复。可按租户查供货积分和人民币应付款两份账。
- [ ] **P06 经营约定与对账。** 真实收付前配置服务费和出款主体。按原单核对商户账单、人工退款凭据、推广佣金及租户应收。

</details>

## 7. 后续扩展与触发条件

自动售站在出现对外售站需求时启用。开放 API 在客户需要以自己的服务端接入时启用。以下表和验收项归入相应的后续版本。

| 启用条件 | 现有设计如何衔接 | 届时的实施验收 |
| --- | --- | --- |
| 租户要自收 | 使用 `payment_merchant.owner_type` 切换新单，订单快照标识收款模式 | 按旧单核对真实收款商户及人工退款凭据。自收订单代收服务费为零，核实推广人出款资金来源 |
| 开始卖限期积分套餐 | 入账时已有套餐类型及到期字段。新增按批次的可用/冻结记录和消费分配明细 | 逐笔记录冻结来自哪些批次，按约定到期顺序使用。退差回原批次，演练冻结期间到期，防止释放后延长有效期 |
| 开始卖收费或限期会员 | 已有独立方案、应用映射、权益来源和订单快照 | 验收续费、有效期、部分及全额退款后的剩余权益、实付会员计佣 |
| 接第二款应用 | 按 app_code 注册应用处理器，提供参数校验、估价、提交、解析结果。默认用业务任务、结果表，专有配置先复用 app_config | 用新业务验证统一任务、消费单、幂等、冻结、跨应用历史。只有需要独立结构或索引的配置才加专表 |
| 任务量增加 | BIGINT、按租户和时间索引、最近三个月默认列表、按时间和 ID 游标翻页。大请求/响应与列表字段分放。完成且可追溯的 job 按保留期清理 | 用慢查询、队列积压和存储量决定按月归档时点。先验证归档恢复及在途作业排除，再考虑分表 |

<details>
<summary>OEM 与开放 API 的候选表及重点逻辑</summary>

**OEM 套餐、额度与交付**

| 目标表 | 关键字段或业务键 | 重点逻辑 |
| --- | --- | --- |
| `app_plan` | `app_code, plan_code, duration, rights` | 平台定义单应用开通权益，应用内方案编码唯一 |
| `site_plan` | `plan_code, duration_days, quota_price_minor, suggested_price_minor` | 定义站点服务期、一个开站名额的采购价及建议售价 |
| `site_plan_app` | `site_plan_id, app_code, app_plan_id` | 每个站点套餐内每个应用对应明确权益。下单时冻结套餐和权益版本 |
| `reseller_plan_price` | `seller_tenant_id, site_plan_id, sale_price_minor, on_sale` | 每卖家每套餐一行，甲可独立定价与下架 |
| `reseller_quota_order` | `order_no, seller_tenant_id, site_plan_id, quantity, amount_minor` | 服务商向平台采购名额，付款确认一次才增加可用名额 |
| `reseller_quota` | `seller_tenant_id, site_plan_id, available, reserved, used` | 每卖家每套餐一行。在同一行上锁定和变动，防止最后一个名额被两张单占用 |
| `reseller_quota_log` | `seller_tenant_id, site_plan_id, source_no, action, delta` | 采购、预占、释放、核销分别记整数流水，来源与动作联合去重 |
| `site_order` | `order_no, seller_tenant_id, buyer_user_id, delivered_tenant_id, kind, state` | 一张销售订单绑定卖家和该卖家站内的买家，保存套餐、售价、品牌快照。新开唯一建站，续费单可多次指向同一个既有站 |
| `site_order_event` | `order_id, stage, actor_type, actor_id, reason, created_at` | 支付确认、等待额度、卖家审核、平台确认、退回、交付和退款留痕 |
| `site_provision_job` | `order_id, step, lease_token, lease_until, checkpoint` | 每订单每步骤一份作业。创建租户、管理员、品牌及授权分步重放。初始站点停用，交付检查通过后激活 |
| `tenant_contract_record` | `tenant_id, source_order_no, action, previous_expiry, new_expiry` | 来源单和动作去重，合约从交付起算。正常续费在原到期日和交付日中取较晚者顺延 |
| `tenant_app_grant_log` | `tenant_id, app_code, source_order_no, action, expires_at` | 同来源、同应用、同动作只授权一次，记录授权来源后更新当前 `tenant_app` |

普通租户可先建站再绑域名。OEM 流程在已有租户能力上增加销售合同、付款、名额和交付。订单已付款但缺额度时进入待补购，补购后续办。交付前确认退款时释放已占额度。交付后的退款涉及已交付服务、合约和应用权益，应保留订单并按合同走审核。新建子站默认关闭继续售站资格。[原套餐与额度表](../../../gitee/likeadmin-aigc/upgrade/20260719_brand_tenant_package.sql) · [开站及续费验收用例](../../../gitee/likeadmin-aigc/tests/oem-provision.integration.php)

**客户自建网站调用开放 API**

| 目标表 | 关键字段或业务键 | 重点逻辑 |
| --- | --- | --- |
| `api_setting` | `tenant_id, granted_scope, enabled_scope, limits` | 分开保存平台授权上限与租户经营开关，求交集后决定实际可用能力 |
| `api_key` | `tenant_id, user_id, key_hash, scopes, expires_at, status` | 密钥摘要唯一，轮换可撤销旧钥。本次请求归属从已验证的 Key 取得 |
| `api_request` | `request_no, tenant_id, user_id, key_id, receipt_id, task_id` | 关联网关调用与公共受理回执。生成入口复用任务幂等和积分账本，调用来源可追到 Key |
| `api_rate_window` | `scope, scope_id, window_start, metric, count` | 每作用域、指标、窗口一行，原子计数。并发限额结合在途请求，终态和超时回收 |
| `api_contract` | `code, version, schema, status` | 接口编码与版本唯一，已发布契约可回溯 |
| `api_document` | `tenant_id, slug, version, contract_id` | 发布内容指向契约版本，租户展示范围受授权限制 |
| `api_file` | `file_no, tenant_id, user_id, object_key, task_asset_id` | 上传源文件有独立归属。输出文件可映射既有任务资产。签发下载地址前核对所有者 |
| `api_webhook` | `event_id, request_id, tenant_id, target_snapshot, status` | 对接入方的单次通知事件，事件号唯一，保存签名密钥引用、目标与重投时间 |
| `api_webhook_delivery` | `event_id, attempt, response_code, finished_at` | 事件内尝试序号唯一。重投使用原事件号，接入方据此幂等处理 |

Key 只交给接入方服务端。API、站内页面和 Worker 都使用同一任务归属、消费单和价格快照。供应商向平台发来的回调由渠道处理，平台发给接入方的通知由 API 模块投递。[开放平台表结构](../../../gitee/likeadmin-aigc/upgrade/20261011_open_platform.sql)

</details>

<details>
<summary>贴牌开站与域名交付（12 项）</summary>

- [ ] **O01 经销资格。** 在 `tenant` 扩展记录平台授予的售站资格和站点当前是否接新申请，参照 `oem_sales_enabled / oem_flow_enabled`。平台人工创建子租户、根管理员和权益，填写来源。普通用户不能直接建站。已交付子站首次登录后不会自动拥有经销权限。[销售入口][catalog]
- [ ] **O02 `tenant_package / app_plan / tenant_package_app_plan → site_plan / app_plan / site_plan_app`。** 平台定义购站价、每个开站额度的采购价、合约天数和内含应用期限。套餐与应用组合唯一，购买时固化权益快照。套餐随后下架，已付款单仍可交付。
- [ ] **O03 `tenant_brand_package_price → reseller_plan_price`。** 唯一 `(seller_tenant_id,plan_id)`，记录服务商上架与销售价格。验收甲乙两个服务商能为同一套餐定不同价格。历史订单记录成交价。
- [ ] **O04 `tenant_brand_order → site_order`。** 唯一订单号，分列销售租户、购买用户、交付租户、订单类型、套餐与品牌快照、支付/审核/交付状态。新开按订单限建一个站。续费单指向原站。索引覆盖卖家待审列表、买家订单和到期时间。
- [ ] **O05 `tenant_brand_quota_order / tenant_brand_quota_bucket / tenant_brand_quota_log → reseller_quota_order / reseller_quota / reseller_quota_log`。** 采购订单号唯一，每卖家每套餐一行额度，按来源单及动作去重采购入账、占用、核销、释放。验证两笔开站订单争最后一个名额，支付成功但暂无额度时保留订单待补购。
- [ ] **O06 `tenant_brand_payment_intent / tenant_brand_payment / tenant_brand_refund → payment_intent / payment_receipt / payment_refund`。** 按业务类型和订单号关联开站或采购。收款主体、币种、金额、支付渠道商户、交易号均入账。渠道交易号在对应商户内唯一。退款申请号唯一，累计退款受实收限制。重复通知、超时付款、重复退款均可核对。
- [ ] **O07 `tenant_brand_event / tenant_brand_job → site_order_event / site_provision_job`。** 审核和退回写事件。交付作业按订单和步骤唯一，保留租约、检查结果和重试状态。生成租户、管理员、品牌、权益、激活分步可恢复，新站激活前不可对外营业。
- [ ] **O08 `tenant_contract_record / tenant_app_order → tenant_contract_record / tenant_app_grant_log`。** 记录来源单、套餐/应用、前后到期时间和权益快照，按来源单与权益去重。测试重复审核及 Worker 重启只开一次。续费沿用原租户、品牌和管理员，按原剩余期限延长。
- [ ] **O09 `tenant_brand_domain → domain_verification`。** 保留申请域名、申请人、目标租户、挑战值、状态和验证时间。普通站申请关联本站管理员，OEM 买家申请需关联已交付订单。业务订单的卖家与最终域名归属分别存。验证通过后把 `tenant_domain` 绑定到交付租户。
- [ ] **O10 域名交付。** 站主后台显示 TXT 名称和值、解析目标。检查归属、A/AAAA 或 CNAME 最终落点，以及 HTTPS 挑战。公网验证通过后原子切换主域名。测试域名已被其他站使用、证书无效、DNS 未生效、重复验证和解除绑定。[域名用例][domain-test]
- [ ] **O11 前后台页面。** 买家可看套餐、提交品牌信息、跟踪审核、领取子站后台入口并绑定域名。服务商看自己的订单与开站额度。平台能审核、重试、核对退款。子站有独立站名、Logo、管理员与用户，支付凭据取该站启用的商户模式。
- [ ] **O12 商业链路验收。** 甲卖站给乙，平台确认并交付后，乙用自己的域名运营。丙在乙站生成图片，甲可查销售订单，丙的提示词与账户明细只对有权主体可见。再用原订单重放支付、重启交付、续费一次，核对只有一个子站、一份有效授权、一笔额度核销（续费按其订单规则另算）。

</details>

<details>
<summary>开放 API（5 项）</summary>

- [ ] **A01 `open_platform_setting / open_platform_key → api_setting / api_key`。** 平台授权额度与租户营业开关分别存。Key 归属租户和用户，摘要唯一，保存展示前缀、范围、限额、有效期、撤销状态。验证超平台授权无法开启、轮换后旧钥失效。
- [ ] **A02 `open_platform_request / open_platform_rate → api_request / api_rate_window`。** request_id 唯一，按租户与调用主体限定请求重放，关联提交回执、任务和消费单。按密钥/租户、窗口计数并校验并发与额度。测相同请求重试、超限拒绝和调用方只查自己的结果。
- [ ] **A03 `open_platform_contract / open_platform_document → api_contract / api_document`。** 以契约编码和版本发布能力，明确接口参数、状态、错误、计量与示例。启用开放 API 时建表并验收发布和回溯。
- [ ] **A04 `open_platform_file / open_platform_webhook / open_platform_webhook_delivery → api_file / api_webhook / api_webhook_delivery`。** 文件映射到有归属的资产，事件 ID 唯一，每次投递记录尝试序号、结果和时间。需对外通知时执行签名、去重、重投和历史查看。
- [ ] **A05 接入方验收。** 自建站后端使用一个受限 Key 发起同一图片任务，可查询和下载，平台与该 Key 所属账目能对上。浏览器只访问接入方自己的后端。另一个租户的 Key、过期 Key 或未开放应用都无法读取该任务。

</details>

[price]: ../../../gitee/likeadmin-aigc/upgrade/20261022_market_price_rules.sql
[submission]: ../../../gitee/likeadmin-aigc/app/common/service/ai/GenerationSubmission.php
[jobs]: ../../../gitee/likeadmin-aigc/app/common/service/ai/AiTaskJobService.php
[callback]: ../../../gitee/likeadmin-aigc/app/common/service/ai/AiTaskCallbackService.php
[storage-test]: ../../../gitee/likeadmin-aigc/tests/market-result-worker-storage-recovery.php
[settle]: ../../../gitee/likeadmin-aigc/app/common/service/ai/AiUsageService.php
[catalog]: ../../../gitee/likeadmin-aigc/app/common/service/brand/BrandCatalogService.php
[domain-test]: ../../../gitee/likeadmin-aigc/tests/oem-domain.integration.php
[pay-ways]: ../../../gitee/likeadmin-aigc/app/common/logic/PaymentLogic.php
[gateway]: ../../../gitee/likeadmin-aigc/app/common/service/brand/BrandChannelGateway.php
[buckets]: ../../../gitee/likeadmin-aigc/app/common/service/power/TenantPowerMallService.php
[adjust]: ../../../gitee/likeadmin-aigc/app/tenantapi/logic/user/UserLogic.php
[refund-check]: ../../../gitee/likeadmin-aigc/app/tenantapi/validate/recharge/RechargeRefundValidate.php
[refund-write]: ../../../gitee/likeadmin-aigc/app/tenantapi/logic/recharge/RechargeLogic.php
[distribution]: ../../../gitee/likeadmin-aigc/app/common/service/distribution/DistributionService.php
[membership]: ../../../gitee/likeadmin-aigc/app/common/service/membership/MembershipService.php
[image-submit]: ../../../gitee/likeadmin-aigc/app/common/service/app/aigc_image/AigcImageService.php
