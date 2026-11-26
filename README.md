# agiadmin-saas

多租户 AI 应用平台。后端采用 Go 模块化单体，关系数据保存在 MySQL，Redis 用于短时请求限流。表的业务含义、建模取舍和实施进度集中在[数据库设计评审稿](docs/database-design-review.md)。

## 项目目录

| 目录 | 职责 |
| --- | --- |
| `backend/migrations` | 六个版本的 MySQL 迁移，覆盖 50 张业务表。迁移器另建 `schema_migrations` 跟踪版本 |
| `backend/cmd/agiadmin` | HTTP 服务、建库、人工开站及授权命令的统一入口 |
| `backend/internal/httpapi` | HTTP 路由、请求校验、会话认证、访问日志 |
| `backend/internal/tenant`、`identity`、`app` | 租户归属与开站、终端用户会话、应用授权与会员准入 |
| `backend/internal/task`、`billing` | 提供用户任务历史、积分余额、模型报价、客服配置和已付款的人工退款登记 |
| `backend/internal/config`、`database` | 环境配置、MySQL 连接池和 GORM 设置 |
| `frontend` | 平台和租户管理后台，共用 Vue 工程、业务页面和表格 |
| `miniprogram`、`mobile` | 小程序、手机端预留目录 |

HTTP 层确定租户和用户，再把这两个 ID 交给业务包。业务包接收 context 和 GORM 连接，直接操作本域的表。一次开站或注册所需的写入共用一个本地事务。访问日志带请求 ID、方法、路径、状态和耗时，数据库日志记录慢查询和错误并隐藏绑定参数。

## Docker Compose 调试

启动 Docker（含 Compose v2），在仓库根目录执行下列命令。脚本使用系统的 `sh` 和 `openssl`，Go 编译、npm 安装和 Vite 开发服务都在容器内执行。首次运行会生成仅当前用户可读的根目录 `.env`，后续启动复用其中的密码。

```sh
./scripts/dev-up.sh --demo
```

| 入口 | 地址 | 账号 | 根目录 `.env` 中的密码字段 |
| --- | --- | --- | --- |
| 平台后台 | `http://localhost:5173/platform` | `owner` | `PLATFORM_ADMIN_PASSWORD` |
| 演示租户 | `http://demo.localhost:5173/tenant` | `owner` | `TENANT_ADMIN_PASSWORD` |
| API 就绪检查 | `http://localhost:8080/health/ready` | | |

也可以在 `http://localhost:5173/tenant` 输入开站时输出的租户 ID。平台工作台可以开站、启停租户及授予生图权限。租户工作台可以管理本站用户、设置站点资料。两端均支持管理员管理、修改本人密码、模型定价和退款联系方式。演示规格每次生成默认供货 3 积分、零售 5 积分，用于调试改价。真实模型调用仍在实施清单中。

日常启动用 `./scripts/dev-up.sh`。带 `--demo` 会创建演示账号、开通演示站的生图权限并补齐示例规格。调试时的价格覆盖和联系方式保存在 MySQL 命名卷中。默认端口只监听本机，在根目录 `.env` 可通过 `WEB_PORT`、`API_PORT`、`MYSQL_PORT`、`REDIS_PORT` 调整宿主机端口。

```sh
docker compose ps -a                    # 查看四个常驻服务和一次性迁移结果
docker compose logs -f api frontend     # 查看接口与前端日志
docker compose up -d --build --wait     # 修改 Go、SQL 迁移或依赖后重建
docker compose down                    # 停止调试，保留数据库卷
```

前端源码挂载到 Vite 容器，编辑 `frontend/src` 可热更新。前端通过容器网络里的 `API_TARGET` 转发 API 并保留原始 Host。MySQL 就绪后，独立的 `migrate` 服务执行数据库迁移，成功退出后 API 启动。Go 服务通过环境变量连接 MySQL 和 Redis。`backend/compose.yaml` 也可单独启动数据库和缓存，供已有本机 Go 开发环境使用。

## 网页管理后台

管理员凭据仅保存在当前页面内存中，刷新后需重新登录。

`src/layout/AdminLayout.vue` 接收菜单、标题和内容插槽。`src/views` 放业务页，平台和租户共用 `src/components/CrudTable.vue`。新业务页在 `src/main.js` 注册路由，并在 Go 菜单和业务接口中接入其授权条件。管理员采用负责人和看板查看员两个固定角色。看板查看员可查看本入口汇总和修改本人密码。负责人还可管理本入口的数据、账号和设置。

开发代理通过 `API_TARGET` 指定 Go 地址，默认 `http://127.0.0.1:8080`。生产执行 `npm run build` 后部署 `frontend/dist`，静态资源从 `/assets/` 提供，后台页面及其子路径回退到 `index.html`。`/v1/*` 和 `/t/{id}/v1/*` 转发到 Go 并保留原始 Host 和路径。生产入口使用 HTTPS。

## 已接通的接口

子域名和已验证的独立域名直接使用下列路径。走平台根域名时加 `/t/{租户ID}` 前缀。后端解析实际 Host，客户端传入的租户号不能覆盖当前主体。

| 请求 | 作用 |
| --- | --- |
| `GET /v1/site` | 查询当前站点品牌名与标识 |
| `POST /v1/register`、`POST /v1/login` | JSON 字段为 `account` 和 `password`。注册时发免费会员，登录时返回 `token`。每站、每来源 IP、每入口每分钟最多 30 次 |
| `GET /v1/me` | 查本人及当前可用应用。该接口与下列用户接口使用 `Authorization: Bearer <token>` |
| `GET /v1/points` | 查询可用及冻结积分，按十进制字符串返回 |
| `GET /v1/tasks` | 查询本人近三个月任务，按时间倒序每页最多 50 项，下一页传 `before_id` |
| `POST /v1/logout` | 撤销当前令牌 |
| `GET /health/live`、`GET /health/ready` | 进程存活，以及 MySQL 迁移版本、Redis 连通状态 |

## 运营接口

平台管理员在平台根域名操作，租户的 owner 在本站域名或平台的租户路径操作。运营管理接口使用对应管理员的 HTTP Basic 认证，写入时传 `application/json`，线上通过 HTTPS 访问。首次创建平台管理员时从环境变量 `PLATFORM_ADMIN_PASSWORD` 读取密码，可运行 `docker compose exec -e PLATFORM_ADMIN_PASSWORD api agiadmin create-platform-admin -account owner`。租户使用开站时创建的 owner。

| 请求 | 用法 |
| --- | --- |
| `GET /v1/admin/overview` | 工作台实时汇总，租户只统计本站用户、任务和管理员 |
| `GET/POST /v1/admin/tenants`、`PUT /v1/admin/tenants/{id}/status`、`PUT /v1/admin/tenants/{sn}/image-grant` | 平台负责人查询、开站、启停站点及开通或收回生图授权 |
| `GET/POST /v1/admin/users`、`PUT /v1/admin/users/{id}/status` | 站主查询、新增、启停本站用户。停用时撤销已有用户会话 |
| `GET/POST /v1/admin/admins`、`PUT /v1/admin/admins/{id}/status` | 负责人管理本入口管理员。三个列表均支持 `q` 搜索和 `page` 翻页，每页 20 条 |
| `GET/PUT /v1/admin/site-settings`、`PUT /v1/admin/security` | 站主维护本站名称及联系方式。管理员通过账号安全页修改本人密码后重新登录 |
| `GET /v1/admin/entry` | 公开返回入口的 `scope` 和站点名称，供登录页展示 |
| `GET /v1/admin/platform/menu`、`GET /v1/admin/tenant/menu` | 在对应入口验证管理员并按角色返回菜单。租户的生图定价要求平台应用有效、本站已获授权、已营业且在有效期内 |
| `GET /v1/admin/image-prices` | 平台 owner 查看供货价与零售价，开通生图的租户 owner 查看本站生效零售价。规格 ID 与积分按字符串返回；写入定价时重新检查授权 |
| `GET /v1/refund-contact` | 公开返回当前入口的 `qr_image` 和 `wechat`。空配置返回两个空字符串，客户端只渲染有值的图片或联系文字 |
| `PUT /v1/admin/refund-contact` | 整体保存当前入口的两项资料。二维码可填本站绝对路径或 HTTPS 图片地址，微信号填纯文本。提交 `{}` 可清空。平台与各租户资料独立 |
| `PUT /v1/admin/image-prices/{spec}` | spec 为已注册的模型规格 ID。平台可传 `{"supply_points":"3","retail_points":"8"}`，租户可传 `{"retail_points":"7"}` 设置本站零售价。使用积分十进制字符串，可设为零 |
| `GET /v1/image-prices` | 已登录、获生图权限的用户查询每个模型规格一次生成的本站零售价。优先取本站覆盖，再取平台规则和规格默认值 |
| `POST /v1/admin/refund-records` | 租户 owner 登记本站客户已经收到的线下退款 |
| `POST /v1/admin/tenants/{tenant}/refund-records` | 平台 owner 为指定租户办理同一项操作 |

客服核实退款到账后，填写关联充值或会员订单的主收款记录 ID、实退金额（分）、付款账户和外部转账凭据。例如一次实退 40 元的登记如下。

```json
{"refund_no":"R-2026-001","receipt_id":123,"amount_minor":4000,"payer_ref":"service-wechat","proof_ref":"transfer-001","ban":false}
```

办理范围是原单用户在本站的积分账户。系统记录实退、一次性清零和操作流水。默认保留账号状态。选 `ban:true` 时封禁并撤销会话。如果返回 `account_action: pending`，现金退款已登记，需待冻结积分结清后核实当前余额，用原参数加 `"finish_pending":true` 办结。返回 `done` 后重放不影响后来充值。现金和佣金按线下凭据对账，退款登记接口仅处理退款凭据及用户积分、封禁。租户承担推广佣金，租户结款按需人工办理。

## 修改和验证

改数据库结构时，在 `backend/migrations` 新增递增编号的 `.up.sql` 文件。已部署的版本留档，手工 SQL 是表结构的依据。迁移使用数据库锁串行执行；MySQL 多条 DDL 中途失败会留下 dirty 记录，应先核对已落地的语句与备份，补齐或恢复后再校正版本。完整的启动命令再次执行会跳过已应用的版本。

测试在 `backend` 运行。带 `integration` 的用例需要已执行迁移的**测试库**和 Redis，每次会创建两个独立测试站。它覆盖租户入口、同名用户、会员授权、会话撤销、串站约束及限流。

```sh
go test ./...
go test -tags integration -count=1 ./...
go vet ./...
```

数据库已包含任务、消费、文件、支付、分销和结款记录。生图写入链路按受理事务、Worker 调 Provider、文件转存、按提交时的模型报价结算实施。Provider 处理上游协议，存储层负责按资产键转存，积分账本在 MySQL 事务内更新。真实生图扣费、支付入账和推广提现仍在实施清单中。
