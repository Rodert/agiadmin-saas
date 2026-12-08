# 浏览器验收记录（2026-12-08）

Playwright Chromium headless，本地全栈（MySQL 8.0.46 / Redis 7.4 / API / Worker / Vite 前端）。

逐项检查：
- 平台后台登录及 15 个菜单页：工作台、租户管理、模型渠道、商业运营、模型定价、管理员、角色、菜单、参数、操作日志、登录日志、在线用户、系统监控、退款联系方式、账号安全。
- 租户后台登录及 16 个菜单页：工作台、用户管理、站点设置、模型定价、生图设置、商业运营、管理员、角色、菜单、参数、操作日志、登录日志、在线用户、系统监控、退款联系方式、账号安全。
- PC/H5 用户端首页、注册登录及 7 个标签：AI 对话、AI 生图、充值兑换、积分记录、API Key、邀请佣金、会员。
- 移动端 390×844 布局。

结果：全部页面正常渲染，无控制台错误、无页面异常、无 5xx 网络请求、无空白页。
截图保存在验收环境 `~/workspace/agiadmin-browser-shots/`（不入 Git）。

说明：当前执行环境的 Docker daemon 因沙箱 mount/network namespace 限制无法启动容器；本次以同一 MySQL/Redis 镜像提取的二进制在宿主复现 Compose 服务拓扑，并已用 `docker compose config --quiet` 与 `docker compose -f compose.prod.yaml config --quiet` 验证两份 Compose 配置。容器化启动需在可运行 Docker 的机器上复验。
