# 生产部署

## 组件
- MySQL 8、Redis 7、Go API、Go Worker、Vue 静态前端、updater 更新服务、HTTPS 反向代理。所有容器日志统一上限 100MB（json-file，25m×4 自动轮转），旧容器重建后生效。
- 租户域名与平台域名都指向反向代理；代理必须保留原始 `Host`，并转发 `/v1/*`、`/t/{id}/v1/*` 到 API。域名强制绑定：租户须绑定平台二级域名或已验自有域名才对外服务，本地 localhost 豁免。
- 本地 Compose 宿主机端口统一从 10010 起：前端 10010、API 10011、MySQL 10012、Redis 10013。
- 前端构建产物部署到静态目录，`/platform`、`/tenant`、`/app` 及子路径回退到 `index.html`。

## 必填环境变量
见根目录 `.env.example`。真实密钥只放部署环境或密钥管理系统，不入仓：
- 模型渠道 API Key 在平台后台「模型渠道」中填写（只写不读、列表仅掩码），不要写进仓库或前端代码。
- 支付商户 `credential_ref` 指向的环境变量名（或 `PAYMENT_CREDENTIAL_<REF 大写、- 转 _>`），值为 JSON，键名与 `payment.Credentials` 字段一致（大小写不敏感，但下划线键名不识别）：`{"Secret":"...","PrivateKey":"...","ProviderPublicKey":"..."}`。易支付用 `Secret`（签名密钥）；支付宝用 `PrivateKey`（应用私钥）+ `ProviderPublicKey`（支付宝公钥）；微信用 `Secret`（APIv3 密钥，32 字节）+ `PrivateKey`（商户私钥，可写 `证书序列号:私钥`）+ `ProviderPublicKey`（平台公钥，可写 `序列号:公钥`）。非 JSON 的纯文本值按 `Secret` 处理。
- `PAYMENT_NOTIFY_URL` 必须是公网 HTTPS 回调地址。

## 初始账号
本地 Docker Compose（根目录 `docker-compose.yaml`）直接 `docker compose up -d --build` 即可，`init` 服务幂等创建固定初始账号：平台管理员 `admin` / `admin123456`，演示租户（`demo`）管理员 `admin` / `admin123456`。首次登录强制改密，重复启动不会重置已改密码。
生产部署（`docker-compose.yaml`）不要使用默认密钥：在 `.env` 覆盖 `MYSQL_PASSWORD`、`MYSQL_ROOT_PASSWORD`、`TOKEN_SECRET`、`INITIAL_ADMIN_PASSWORD` 等。注意 compose 的 `init` 服务始终执行演示种子（`seed-demo`）：幂等创建平台管理员 `admin`、演示租户 `demo` 及其管理员，初始密码取 `INITIAL_ADMIN_PASSWORD`（未设置时默认 `admin123456`）；已存在的账号不重置，重复启动不会重置已改密码。生产环境如不想要演示租户/演示渠道，需在首次启动后停用演示租户，或改用命令行建号（`create-platform-admin` 读 `PLATFORM_ADMIN_PASSWORD`，`create-tenant` 读 `TENANT_ADMIN_PASSWORD`）并自行处理种子。普通用户在租户站点自助注册（邮箱或手机号），无需预置。
- 普通用户在租户站点自助注册（邮箱或手机号），无需预置。

所有管理员创建入口（初始化命令、平台后台开租户、管理员管理页新增）设置的都是初始密码：首次登录必须修改，新密码不能与初始密码相同；改密前除入口信息与改密接口外，其他管理接口返回 403 `must_change_password`。普通用户自助注册不强制改密。

## 上线顺序
1. 备份数据库；在独立空库执行 `agiadmin migrate` 验证迁移可重建。
2. 部署 API 与 Worker，检查 `/health/ready`。
3. 部署前端与 HTTPS 证书，确认平台域名、租户子域名、独立域名 Host 透传。
4. 平台管理员手动开租户（编码可随机生成）、登记年费、在域名管理页绑定并验证域名（强制绑定，localhost 豁免）、在模型渠道页建渠道→一键测试→获取模型→映射/定价导入（同名模型可多渠道挂载自动切换）。
5. 租户管理员配置自有支付商户、充值套餐、会员、分销与存储保留策略。
6. 租户对公采购供货积分，平台管理员手动上分并填写凭证。

## 运维
- 每日备份 MySQL 并定期恢复演练。资产转存/OSS 清理当前未接线（见 [business-logic.md](business-logic.md)），生图结果只登记上游地址，不要把 OSS 当已上线备份对象。
- 监控 API/Worker 健康、任务 dead/unknown、支付回调失败（无自动查单补偿调度，回调丢失需人工核对）、供货积分低水位。存储 `used_bytes` 当前不随生成更新，不能作真实用量监控。
- 日志不得记录密码、API Key、支付密钥或完整提示词。

## 一键更新与回退

- 平台后台「系统更新」页完成检测、拉镜像、倒计时重启、备份、迁移、重建、健康检查与自动回退；保留最近 3 个版本镜像（本地 `rollback-<版本>` 标签）可手动回退。
- `updater` 是唯一挂载宿主机 Docker socket 的容器（等同宿主机 root 权限），复用后端镜像以 `updater` 命令运行，只执行固定更新动作；端口不映射宿主机，API 以 `UPDATER_TOKEN` 调用，生产必须在 `.env` 改掉默认令牌。
- 更新前自动 `mysqldump` 到 `backup_data` 数据卷，备份失败中止更新。数据库迁移必须向后兼容；回退只回退镜像、不自动回滚数据库，备份文件保留供人工恢复。
- 通道：`UPDATE_CHANNEL=stable` 检测 GHCR 最高 `vX.Y.Z` 正式标签；`test` 按 test 镜像摘要检测。正式起始版本号未定前，stable 通道显示尚未发布正式版本。
