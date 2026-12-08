#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
if ! command -v docker >/dev/null && [ -x /Applications/Docker.app/Contents/Resources/bin/docker ]; then
  PATH="/Applications/Docker.app/Contents/Resources/bin:$PATH"
  export PATH
fi

case "${1:-}" in
  ""|--demo) ;;
  *) echo "Usage: $0 [--demo]" >&2; exit 2 ;;
esac

if [ ! -e .env ]; then
  umask 077
  tmp=$(mktemp ./.env.XXXXXX)
  trap 'rm -f "$tmp"' EXIT
  for key in MYSQL_PASSWORD MYSQL_ROOT_PASSWORD TOKEN_SECRET PLATFORM_ADMIN_PASSWORD TENANT_ADMIN_PASSWORD; do
    value=$(openssl rand -hex 24)
    printf '%s=%s\n' "$key" "$value" >> "$tmp"
  done
  ln "$tmp" .env
fi

docker compose up --build -d --wait
if [ "${1:-}" != "--demo" ]; then exit 0; fi

# The Compose exec environment is scoped to each provisioning command.
mysql_query() {
  docker compose exec -T mysql sh -c 'MYSQL_PWD="$MYSQL_PASSWORD" exec mysql --default-character-set=utf8mb4 -N -B -u "$MYSQL_USER" "$MYSQL_DATABASE"'
}

owners=$(echo "SELECT COUNT(*) FROM platform_admin WHERE account='owner'" | mysql_query)
if [ "$owners" = 0 ]; then
  docker compose exec -T -e PLATFORM_ADMIN_PASSWORD api agiadmin create-platform-admin -account owner
fi
tenants=$(echo "SELECT COUNT(*) FROM tenant WHERE sn='demo'" | mysql_query)
if [ "$tenants" = 0 ]; then
  docker compose exec -T -e TENANT_ADMIN_PASSWORD api agiadmin create-tenant -sn demo -name 演示站 -admin owner
fi
docker compose exec -T api agiadmin enable-image -sn demo

mysql_query <<'SQL'
START TRANSACTION;
INSERT INTO channel (code,app_code,provider_type,endpoint,secret_ref)
VALUES ('dev-demo-image','image','demo','https://example.invalid','demo')
ON DUPLICATE KEY UPDATE id=LAST_INSERT_ID(id);
INSERT INTO channel_spec (channel_id,spec_code,model,meter_unit,cost,cost_unit,default_supply,default_retail,max_quantity)
VALUES (LAST_INSERT_ID(),'standard','演示生图模型','call',1,'points',3,5,1)
ON DUPLICATE KEY UPDATE id=id;
INSERT INTO channel (code,app_code,provider_type,endpoint,secret_ref,vendor,route_kind)
VALUES ('dev-demo-chat','chat','demo','https://example.invalid','demo','openai','official')
ON DUPLICATE KEY UPDATE id=LAST_INSERT_ID(id);
INSERT INTO channel_spec (channel_id,spec_code,model,meter_unit,cost,cost_unit,default_supply,default_retail,max_quantity,capability)
VALUES (LAST_INSERT_ID(),'chat','demo-chat','1k_tokens',1,'points',2,3,1,'chat')
ON DUPLICATE KEY UPDATE id=id;
INSERT INTO tenant_app (tenant_id,app_code,granted,enabled)
SELECT id,'chat',1,1 FROM tenant WHERE sn='demo'
ON DUPLICATE KEY UPDATE granted=1,enabled=1;
INSERT INTO membership_plan_app (tenant_id,plan_id,app_code,entitlement)
SELECT p.tenant_id,p.id,a.app_code,JSON_OBJECT() FROM membership_plan p JOIN tenant t ON t.id=p.tenant_id AND t.sn='demo' JOIN app a ON a.app_code IN ('image','chat')
ON DUPLICATE KEY UPDATE entitlement=VALUES(entitlement);
COMMIT;
SQL
echo "演示账号均为 owner。平台与租户的密码分别见根目录 .env 中的 PLATFORM_ADMIN_PASSWORD 和 TENANT_ADMIN_PASSWORD。"
