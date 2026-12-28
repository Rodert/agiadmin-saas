# agiadmin-saas

多租户 AI 应用平台。后端采用 Go 模块化单体，关系数据保存在 MySQL，Redis 用于短时请求限流。[当前进度与验收清单](docs/progress.md) · [重要业务逻辑](docs/business-logic.md) · [设计锁定清单](docs/design-lock-checklist.md) · [生产部署](docs/deployment.md)

## 项目目录

| 目录 | 职责 |
| --- | --- |
| `backend/migrations` | 十一个版本的 MySQL 迁移，覆盖商业 MVP 业务与后台系统表。迁移器另建 `schema_migrations` 跟踪版本 |
| `backend/cmd/agiadmin` | HTTP 服务、Worker、建库、人工开站及授权命令的统一入口 |
| `backend/internal/httpapi` | HTTP 路由、请求校验、会话认证、访问日志 |
| `backend/internal/tenant`、`identity`、`app` | 租户归属与开站、终端用户会话、应用授权与会员准入 |
| `backend/internal/task`、`backend/internal/billing`、`backend/internal/provider`、`backend/internal/worker` | 任务受理、积分预占、任务详情与历史、模型报价、Provider 接口、Worker 重试/死信、客服联系方式配置 |
| `backend/payment` | 独立的支付包，按支付标识下单、查单、验签和登记实收 |
| `backend/internal/system` | 平台与租户作用域的角色菜单（两级分组）、审计/登录日志、在线会话和监控 |
| `backend/internal/modelhub`、`modelgate` | 模型渠道聚合（上游账号、模型获取/映射导入）、多渠道调度（优先级/权重/健康冷却/故障切换）、计费模式定价；厂商协议客户端。商业运营（订单、兑换码、分销、会员、财务调整）当前在 `httpapi` 内实现，`internal/commerce` 与 `internal/assetstore` 为未接线的独立包（仅自身测试），资产转存/清理尚未运行，见[重要业务逻辑](docs/business-logic.md) |
| `backend/internal/config`、`database` | 环境配置、MySQL 连接池和 GORM 设置 |
| `frontend` | 平台/租户管理后台与 PC/H5 用户端，共用 Vue 工程 |
| `miniprogram`、`mobile` | 小程序、手机端预留目录 |

HTTP 层确定租户和用户，再把这两个 ID 交给业务包。业务包接收 context 和 GORM 连接，直接操作本域的表。一次开站或注册所需的写入共用一个本地事务。访问日志带请求 ID、方法、路径、状态和耗时，数据库日志记录慢查询和错误并隐藏绑定参数。

## Docker Compose 本地部署

装好 Docker（含 Compose v2）后，克隆代码直接启动，不需要脚本、不需要先建 `.env`：

```sh
git clone -b main https://github.com/Rodert/agiadmin-saas.git
cd agiadmin-saas
docker compose up -d --build
```

Compose 会依次启动 MySQL、Redis、迁移、初始化种子（`init` 服务）、API、Worker、前端和更新服务（`updater`）。所有容器日志统一上限 100MB（json-file，25m×4 自动轮转）；已在运行的旧容器需重建后才生效。所有环境变量都有默认值，`.env` 只是可选覆盖（改端口、密码、密钥等）。

| 入口 | 地址 | 初始账号 | 初始密码 |
| --- | --- | --- | --- |
| 平台后台 | `http://localhost:10010/platform` | `admin` | `admin123456` |
| 演示租户后台 | `http://demo.localhost:10010/tenant` | `admin` | `admin123456` |
| 用户端 | `http://demo.localhost:10010/app` | 自助注册 | — |
| API 就绪检查 | `http://localhost:10011/health/ready` | | |

初始密码首次登录必须修改，新密码不能与初始密码相同；改密前除入口信息与改密接口外，其他管理接口返回 403 `must_change_password`。初始化种子幂等：重复 `docker compose up` 不会重置已修改的密码。普通用户自助注册不强制改密。

如果本机的 `localhost:10010` 已被其他服务占用，平台入口也可以使用 `http://127.0.0.1:10010/platform`。演示租户仍使用 `http://demo.localhost:10010/tenant`。也可以在 `http://localhost:10010/tenant` 输入租户 ID。演示规格按实际交付张数计费，默认每张供货 3 积分、零售 5 积分。演示 Worker 会生成 `demo://` 结果用于走通流程，不调用真实模型。

```sh
docker compose ps -a                    # 查看服务和一次性迁移/初始化结果
docker compose logs -f api worker frontend # 查看接口、Worker 与前端日志
docker compose up -d --build            # 修改代码后重建
docker compose down                     # 停止，保留数据库卷
docker compose down -v                  # 停止并清空数据，下次启动重新初始化
```

前端镜像自包含构建产物（Nginx 托管静态文件并代理 `/v1/*` 到 API），改前端代码后重新构建镜像或拉取新镜像。本地开发热更新在 `frontend/` 目录执行 `npm run dev`。默认端口只监听本机，宿主机端口统一从 10010 起：前端 10010、API 10011、MySQL 10012、Redis 10013（容器内端口不变），可用 `.env` 里的 `WEB_PORT`、`API_PORT`、`MYSQL_PORT`、`REDIS_PORT` 调整。

## 网页管理后台

管理员登录令牌按入口与站点保存在浏览器本地，刷新自动恢复会话并停留在当前页面；管理员令牌 24 小时、普通用户令牌 7 天有效，过期、退出、改密或强制下线即失效，多标签页同步退出。每设备一会话（记录 IP 与完整 User-Agent），在线用户列表按会话展示账号、身份、租户、设备/浏览器、IP 与请求头，平台管理员可见全部身份、租户管理员仅见本租户；强制下线或改密即撤销会话。

`src/layout/AdminLayout.vue` 接收菜单、标题和内容插槽。`src/views` 放业务页，平台和租户共用 `src/components/CrudTable.vue`。新业务页在 `src/main.js` 注册路由，在对应建库 SQL 中登记菜单、按钮和初始授权，业务接口校验相应权限键。管理员权限来自按平台或租户作用域隔离的角色与菜单关系，内置负责人和看板查看员角色，角色页可勾选页面和具体操作，管理员页可更换账号的角色。角色授权修改在下一次请求生效。看板查看员可查看本入口汇总和修改本人密码。负责人还可管理本入口的数据、账号和设置。

开发代理通过 `API_TARGET` 指定 Go 地址，本地 Compose 时指向 `http://127.0.0.1:10011`（宿主机端口统一从 10010 起：前端 10010、API 10011、MySQL 10012、Redis 10013）。生产执行 `npm run build` 后部署 `frontend/dist`，静态资源从 `/assets/` 提供，后台页面及其子路径回退到 `index.html`。`/v1/*` 和 `/t/{id}/v1/*` 转发到 Go 并保留原始 Host 和路径。生产入口使用 HTTPS。

## 租户域名（强制绑定）

每个租户必须绑定域名：平台后台「域名管理」（业务分组内，也可从租户列表的「域名」进入）选择租户后，可开通平台二级域名（按租户编码生成，无需验证），或添加自有域名——添加后按返回的 TXT 记录名/记录值在 DNS 中添加 TXT 记录，再点「验证」；验证通过前显示「待绑定」，租户列表同时显示域名状态（已绑定/待绑定/未绑定）与主域名。未绑定或待绑定的租户不对公网提供服务；本地 `localhost`（含 `*.localhost` 演示站）调试豁免。新增租户时编码可手填，也可点「随机生成」，重复编码会给出可读提示。

## 模型渠道聚合

平台后台「模型渠道」按上游账号聚合，不做账号池/多账号调度：

1. 新建渠道：填编码、协议（OpenAI/Claude/Grok/DeepSeek；Gemini 暂缓，未实现）、接口地址与 API Key；Key 只写不读，列表仅显示掩码，编辑时留空保持不变。可「一键测试」连通性。
2. 「获取模型」拉取上游模型列表，勾选后批量导入。导入时逐行设置应用（对话/生图）、计费单位、供货价、零售价、优先级与权重，并支持模型映射：对外模型名（`model`，本站展示与调用名）可改，上游模型名（`upstream_model`）保留原名；列表同时显示两者。
3. 模型定价计费模式按应用分开、不交叉：对话可选按每次（`per_request`）或按 token（`usage`，填输入/输出/缓存/思考/工具的每千 Token 供货/零售单价）；生图可选按每张（`per_image`，按实际交付张数）或按 token（`usage`，预占估算、按上游返回用量结算并封顶预占）。供货与零售同模式，计费单位由模式派生。
4. 同一对外模型可挂多个渠道自动切换：每条导入记录是一条模型路由，优先级数值越小越优先，同优先级按权重分流，健康状态（`healthy`/`unhealthy`/`cooldown`）由多渠道调度模块维护并在列表显示；导入同名模型到另一渠道是新增路由，不提示冲突。定价（含计费模式）、能力、优先级/权重与启停在每条路由上维护（复用 specs 接口）。

平台与租户后台均有「调用明细」（日志分组内）：分页表格，可按时间、状态及可搜索下拉（租户（仅平台）/用户/API 密钥/模型/渠道账户，显示名称/账号/密钥标识，不手输 ID；选项来自 `GET /v1/admin/call-logs/options`，列表支持 `tenant_id/user_id/key_id/model/channel_id`）组合筛选，列含时间、租户、用户、API Key、模型、渠道、计费模式、用量、供货积分、零售积分、状态、耗时与请求 ID；租户后台只看本站。

模型模块边界：渠道（上游账号与模型导入）、调度（多渠道选路/健康/切换）与计费模式（按用量/按次/按张定价）是独立低耦合子模块。对外只暴露三类接口——可用模型列表、执行调用并返回用量、定价查询；其他模块（任务、钱包、商业运营等）只经这些接口交互，不直读渠道/规格/健康等内部表。

## 后端接口文档

所有已注册的 HTTP 操作集中在一份 [OpenAPI 3.0.3 契约](backend/docs/openapi.json)，含入口作用域、认证、权限键、路径与查询参数、请求体与错误码；部分响应结构为通用对象（行数据以实际返回字段为准）。设计口径见[设计锁定清单](docs/design-lock-checklist.md)与[重要业务逻辑](docs/business-logic.md)，表结构见[数据库设计](docs/database.md)；旧设计评审稿已废弃。

仓库未内置 Swagger UI 文档服务（compose 无 `api-docs` 服务）；可用任意 OpenAPI 查看工具打开 `backend/docs/openapi.json`，示例请求用自己的 HTTP 客户端发送到开发 API（宿主机端口 10011）。

平台管理员在平台 Host 登录（`POST /v1/admin/login`）取得 Bearer 会话令牌。租户必须绑定域名（平台二级域名或已验自有域名）后才能对外提供服务，本地 `localhost` 调试豁免；平台域名下的 `/t/{租户ID}` 仅作本地/运维入口。租户管理员使用本站登录令牌，普通用户使用本站登录返回的 Bearer 令牌。下面两个请求可核对本机入口。

```sh
curl http://localhost:10011/v1/admin/entry
curl -H 'Host: demo.localhost' http://localhost:10011/v1/site
```

在 `backend` 目录用 Go 1.25 执行以下检查。第一条运行实际注册逻辑，双向核对文档里的作用域、方法和路径。第二条用固定版本的 Go 工具检查规范、引用和示例。修改 JSON 字段或响应状态时，同步更新契约，再运行对应的业务测试。

```sh
go test ./internal/httpapi -run TestOpenAPIRoutes
go run github.com/getkin/kin-openapi/cmd/validate@v0.133.0 docs/openapi.json
```

## 支付模块

业务方可直接导入 `agiadmin/backend/payment`。初始化传入 GORM 连接、网关适配器、HTTPS 回调地址、凭据读取函数，以及可选的实收处理函数。租户自收商户配置写入 `payment_merchant`（`owner_type=tenant`），每个可选支付方式在 `payment_merchant_method` 中配置独立的 `payment_key`。比如 `epay-a-alipay` 与 `epay-b-alipay` 可同时启用，调用时精确指定一个。

| 适配器 | 首版配置 |
| --- | --- |
| `payment.Alipay{}` | 支付宝电脑网站支付、CNY、网关地址、应用 ID、卖家 ID、应用私钥和支付宝公钥 |
| `payment.EasyPay{}` | 易支付 MD5 协议、网关根地址、商户号、签名密钥。支付宝、微信及自定义方式分别填写网关的 `upstream_type`。按商户约定填写交易币种和小数位数 |
| `payment.WeChat{}` | 微信支付 APIv3。商户号、应用 ID、APIv3 密钥（凭据 `Secret`）、商户私钥（凭据 `PrivateKey`，可带证书序列号前缀）、平台公钥（凭据 `ProviderPublicKey`） |

`ListMethods` 返回本站可用标识。调用方按业务订单生成幂等请求键，调用 `CreatePayment` 取支付单号和收银台 URL。查询用 `GetPayment`。回调入口把 GET 查询或 POST 表单单独解析后传给 `HandleNotify`，处理成功时应答 `success`。充值和会员等模块通过 `OnPaid` 接收实收，按业务订单去重。处理失败可调用 `RetryDelivery` 从实收表重试（当前无定时查单补偿/重试调度接线，需人工触发，见[重要业务逻辑](docs/business-logic.md)）。支付包的测试可用 `go test ./payment` 运行，数据库集成测试使用下文的独立测试库。

管理端商业运营页已可配置商户与支付方式，充值、会员、兑换码与分销履约已接入；真实商户下单、回调与查单需在部署环境联调。系统不提供退款功能，退款由客服线下处理并登记财务调整账。

## 修改和验证

当前处于开发阶段。修改表结构时直接整理 `backend/migrations` 中尚未正式发布的建库 SQL，并在独立空库上验证。一键启动仍按文件编号执行迁移。正式发版后，新增结构变更使用递增的 `.up.sql` 文件，保留已发布的迁移。迁移通过数据库锁串行执行。MySQL 多条 DDL 中途失败会留下 dirty 记录，应先核对已落地的语句与备份，再修复并校正版本。

单元测试不依赖服务。在仓库根目录运行下面的命令，可在 Go 1.25 容器里测试和检查后端，无需本机安装 Go。集成测试连接 Redis 和已迁移的独立 MySQL 测试库，可通过 `MYSQL_TEST_DATABASE` 指定库名。集成测试会写入租户、用户、账本和队列作业，运行时由测试自身领取作业。

```sh
docker run --rm -v "$PWD/backend:/src" -w /src golang:1.25-alpine sh -c 'go test ./... && go vet ./...'
go test -p 1 -tags integration -count=1 ./...
```

当前已完成平台与租户隔离、用户会话、两级分组角色菜单、商业运营（租户自收、兑换码、分销提现、付费会员、财务调整）、模型网关与按量/按张计价、任务受理与双边积分预占结算、Worker 重试/死信。部门、岗位、公告、字典、代码生成等非核心通用后台已删除。当前前端交付平台后台、租户后台和 PC/H5 用户端（`/app`）；小程序和手机端暂缓。真实商户、模型密钥、OSS 与域名需在部署环境配置后联调。

## 发布与镜像

镜像发布到 GitHub 镜像仓库（GHCR），均为 linux/amd64 + linux/arm64 多架构：

- 后端：`ghcr.io/rodert/agiadmin-saas-backend`
- 前端：`ghcr.io/rodert/agiadmin-saas-frontend`

首次发布前需确认权限：仓库 Settings → Actions → General → Workflow permissions 选 Read and write；两个 GHCR 包各自在 Package settings → Manage Actions access 中给本仓库 Write 权限，否则流水线推送镜像会报 `permission_denied: read_package`。

**测试镜像**：现在是测试阶段，`main` 每次提交或合并自动构建测试镜像，标签为 `test`（滚动最新）和 `test-<日期>-<短SHA>`（可追溯），不占用正式版本号。本地测试用测试版 compose，每次拉取最新测试镜像：`docker compose -f docker-compose.test.yaml pull && docker compose -f docker-compose.test.yaml up -d`（旧版 Docker 把 `docker compose` 换成 `docker-compose`，命令相同）。默认 `docker-compose.yaml` 是正式版，拉 `latest` 正式镜像（或 `IMAGE_TAG=v<版本号>` 指定版本）；想本地构建用 `docker compose up -d --build`。

**正式镜像**：推送 `v*` 版本 tag 时构建正式镜像，标签为该版本号和 `latest`。起始版本号由项目负责人确定，之后每次正式发布在上一版本号上 patch +1，打 tag 时确定，例如：

```sh
git tag v<起始版本>
git push origin v<起始版本>
```

正式部署用默认 compose：`docker compose up -d`（`latest`），或指定版本 `IMAGE_TAG=v<版本号> docker compose up -d`。手动拉取：

```sh
docker pull ghcr.io/rodert/agiadmin-saas-backend:test
docker pull ghcr.io/rodert/agiadmin-saas-frontend:test
```

## 一键更新

平台后台「系统设置 → 系统更新」：检测新版 → 点「一键更新」拉取镜像 → 点「立即更新并重启」（5 秒倒计时可取消）→ 自动备份数据库、执行迁移、重建容器、健康检查，失败自动回退。保留最近 3 个版本可手动回退；回退只回退程序镜像，不自动回滚数据库（备份保存在 `backup_data` 数据卷，可人工恢复）。租户后台只显示当前版本号。

更新由独立 `updater` 容器执行（复用后端镜像、命令 `updater`，是唯一挂载宿主机 Docker socket 的服务，端口不映射到宿主机，与 API 用 `UPDATER_TOKEN` 内部令牌鉴权，生产必须改掉默认值）。通道由 `UPDATE_CHANNEL` 控制：正式版 compose 默认 `stable`（检测 GHCR 最高 `vX.Y.Z` 标签），测试版 compose 默认 `test`（按 test 镜像摘要判断新版）。
