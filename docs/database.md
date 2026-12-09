# 数据库设计（商业 MVP）

迁移以空库可重建为准：`backend/migrations/000001`–`000011` 顺序执行。
原 64 张业务/系统表，新增 12 张，删除 10 张冲突/无用表，最终 66 张（另有迁移跟踪表）。

## 新增
`tenant_annual_fee`（年费）、`supply_purchase`（供货采购凭证）、`finance_adjustment`（内部财务调整）、
`redemption_batch`/`redemption_code`（兑换码租户自生成）、`api_key`、`chat_conversation`/`chat_message`（对话与用量）、
`tenant_storage_config`（保留/配额）、`content_access_log`（平台审查审计）、`payment_outbox`（回调补偿）、`job_attempt`（作业尝试）。

## 删除
`tenant_payout_item`/`tenant_payout`/`collection_fee_rule`（平台代收与比例平台费，已改为租户自收+年费）、
`payment_refund`（无系统退款，改财务调整账）、`sys_job`/`sys_notice`/`sys_dict_data`/`sys_dict_type`/`sys_post`/`sys_department`（非核心通用后台）。

## 口径
- 积分与金额用整数最小单位（`BIGINT` 积分/分），1 货币单位=100 积分；费率用基点整数。
- 核心表带 `tenant_id` 与租户内唯一键（如订单号、兑换码、API Key 哈希）、幂等键（如支付回调、任务提交、履约）与状态索引。
- 租户身份只来自域名/入口与令牌，不信任客户端传入的 `tenant_id`。
- `sys_menu` 用 `parent_id` + `menu_type=directory` 做两级分组目录，按钮挂在页面下；目录不授权限。
