-- Commercial MVP completion: tenant self-collection, API keys, codes, chat, storage.
ALTER TABLE tenant_brand ADD COLUMN theme_color VARCHAR(32) NOT NULL DEFAULT '#2563eb';
ALTER TABLE tenant_brand ADD COLUMN announcement VARCHAR(500) NOT NULL DEFAULT '';
ALTER TABLE task_asset ADD COLUMN size_bytes BIGINT NOT NULL DEFAULT 0;
ALTER TABLE task_asset ADD COLUMN content_type VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE task_asset ADD COLUMN expires_at DATETIME(6) NULL;
ALTER TABLE ai_task_job ADD COLUMN heartbeat_at DATETIME(6) NULL;
ALTER TABLE ai_task_job ADD COLUMN dead_at DATETIME(6) NULL;

CREATE TABLE tenant_annual_fee (
 id BIGINT NOT NULL AUTO_INCREMENT, tenant_id BIGINT NOT NULL,
 amount_minor BIGINT NOT NULL, currency VARCHAR(12) NOT NULL DEFAULT 'CNY',
 starts_at DATETIME(6) NOT NULL, expires_at DATETIME(6) NOT NULL,
 status VARCHAR(16) NOT NULL DEFAULT 'active', proof_ref VARCHAR(255) NOT NULL DEFAULT '',
 operator_id BIGINT NOT NULL, created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY(id), KEY idx_tenant_expires(tenant_id,expires_at),
 FOREIGN KEY(tenant_id) REFERENCES tenant(id), CHECK(amount_minor>=0 AND expires_at>starts_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs;

CREATE TABLE supply_purchase (
 id BIGINT NOT NULL AUTO_INCREMENT, tenant_id BIGINT NOT NULL, purchase_no VARCHAR(64) NOT NULL,
 amount_minor BIGINT NOT NULL, currency VARCHAR(12) NOT NULL DEFAULT 'CNY',
 points BIGINT NOT NULL, proof_ref VARCHAR(255) NOT NULL,
 operator_id BIGINT NOT NULL, status VARCHAR(16) NOT NULL DEFAULT 'credited',
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY(id), UNIQUE KEY uq_purchase_no(purchase_no), UNIQUE KEY uq_proof(proof_ref),
 FOREIGN KEY(tenant_id) REFERENCES tenant(id), CHECK(amount_minor>0 AND points>0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs;

CREATE TABLE finance_adjustment (
 id BIGINT NOT NULL AUTO_INCREMENT, tenant_id BIGINT NOT NULL, adjustment_no VARCHAR(64) NOT NULL,
 kind VARCHAR(32) NOT NULL, amount_minor BIGINT NOT NULL DEFAULT 0, currency VARCHAR(12) NOT NULL DEFAULT 'CNY',
 points BIGINT NOT NULL DEFAULT 0, user_id BIGINT NULL, reason VARCHAR(500) NOT NULL,
 proof_ref VARCHAR(255) NOT NULL DEFAULT '', operator_type VARCHAR(24) NOT NULL, operator_id BIGINT NOT NULL,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY(id), UNIQUE KEY uq_adjustment_no(adjustment_no), KEY idx_tenant_created(tenant_id,created_at),
 FOREIGN KEY(tenant_id) REFERENCES tenant(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs;

CREATE TABLE redemption_batch (
 id BIGINT NOT NULL AUTO_INCREMENT, tenant_id BIGINT NOT NULL,
 issuer_type VARCHAR(16) NOT NULL, issuer_id BIGINT NOT NULL, name VARCHAR(120) NOT NULL DEFAULT '',
 points BIGINT NOT NULL, total_count INT NOT NULL, expires_at DATETIME(6) NULL,
 status VARCHAR(16) NOT NULL DEFAULT 'active', created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY(id), UNIQUE KEY uq_tenant_id_id(tenant_id,id), FOREIGN KEY(tenant_id) REFERENCES tenant(id),
 CHECK(issuer_type IN ('platform','tenant') AND points>0 AND total_count>0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs;

CREATE TABLE redemption_code (
 id BIGINT NOT NULL AUTO_INCREMENT, tenant_id BIGINT NOT NULL, batch_id BIGINT NOT NULL,
 code_hash BINARY(32) NOT NULL, code_hint VARCHAR(16) NOT NULL, code_cipher VARBINARY(128) NOT NULL,
 status VARCHAR(16) NOT NULL DEFAULT 'unused', redeemed_user_id BIGINT NULL,
 redeemed_at DATETIME(6) NULL, created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY(id), UNIQUE KEY uq_code_hash(code_hash), KEY idx_tenant_status(tenant_id,status),
 FOREIGN KEY(tenant_id,batch_id) REFERENCES redemption_batch(tenant_id,id),
 FOREIGN KEY(tenant_id,redeemed_user_id) REFERENCES user(tenant_id,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs;

CREATE TABLE api_key (
 id BIGINT NOT NULL AUTO_INCREMENT, tenant_id BIGINT NOT NULL, user_id BIGINT NOT NULL,
 name VARCHAR(120) NOT NULL, key_hash BINARY(32) NOT NULL, key_hint VARCHAR(24) NOT NULL,
 scopes JSON NOT NULL, quota_points BIGINT NULL, used_points BIGINT NOT NULL DEFAULT 0,
 rate_limit_per_minute INT NOT NULL DEFAULT 60, status VARCHAR(16) NOT NULL DEFAULT 'active',
 last_used_at DATETIME(6) NULL, expires_at DATETIME(6) NULL,
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY(id), UNIQUE KEY uq_key_hash(key_hash), KEY idx_tenant_user(tenant_id,user_id),
 FOREIGN KEY(tenant_id,user_id) REFERENCES user(tenant_id,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs;

ALTER TABLE consumption_log ADD FOREIGN KEY (api_key_id) REFERENCES api_key (id);

CREATE TABLE chat_conversation (
 id BIGINT NOT NULL AUTO_INCREMENT, tenant_id BIGINT NOT NULL, user_id BIGINT NOT NULL,
 title VARCHAR(255) NOT NULL DEFAULT '', model VARCHAR(120) NOT NULL DEFAULT '',
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
 PRIMARY KEY(id), UNIQUE KEY uq_tenant_user_id(tenant_id,user_id,id),
 FOREIGN KEY(tenant_id,user_id) REFERENCES user(tenant_id,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs;

CREATE TABLE chat_message (
 id BIGINT NOT NULL AUTO_INCREMENT, tenant_id BIGINT NOT NULL, user_id BIGINT NOT NULL,
 conversation_id BIGINT NOT NULL, role VARCHAR(16) NOT NULL, content MEDIUMTEXT NOT NULL,
 usage_json JSON NULL, created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY(id), KEY idx_conversation(conversation_id,id),
 FOREIGN KEY(tenant_id,user_id,conversation_id) REFERENCES chat_conversation(tenant_id,user_id,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs;

CREATE TABLE tenant_storage_config (
 tenant_id BIGINT NOT NULL, quota_bytes BIGINT NOT NULL DEFAULT 10737418240,
 retention_days INT NOT NULL DEFAULT 30, used_bytes BIGINT NOT NULL DEFAULT 0,
 provider VARCHAR(16) NOT NULL DEFAULT '', endpoint VARCHAR(512) NOT NULL DEFAULT '',
 bucket VARCHAR(255) NOT NULL DEFAULT '', access_key_id VARCHAR(255) NOT NULL DEFAULT '',
 secret_cipher VARBINARY(1024) NULL, public_base_url VARCHAR(512) NOT NULL DEFAULT '',
 region VARCHAR(64) NOT NULL DEFAULT 'auto', path_style TINYINT(1) NOT NULL DEFAULT 0,
 updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
 PRIMARY KEY(tenant_id), FOREIGN KEY(tenant_id) REFERENCES tenant(id),
 CHECK(quota_bytes>=0 AND used_bytes>=0 AND retention_days IN (7,30,90,365)),
 CONSTRAINT chk_tenant_storage_provider CHECK(provider IN ('','r2','oss','s3'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs;

CREATE TABLE content_access_log (
 id BIGINT NOT NULL AUTO_INCREMENT, tenant_id BIGINT NOT NULL, admin_id BIGINT NOT NULL,
 resource_type VARCHAR(32) NOT NULL, resource_id BIGINT NOT NULL, reason VARCHAR(500) NOT NULL DEFAULT '',
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY(id), KEY idx_tenant_created(tenant_id,created_at), FOREIGN KEY(tenant_id) REFERENCES tenant(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs;

-- Freeze non-core generic admin; keep RBAC/audit/config/monitor.
DELETE rm FROM sys_role_menu rm JOIN sys_menu m ON m.id=rm.menu_id
WHERE m.menu_key IN ('departments','posts','dicts','notices','jobs','codegen','departments-write','posts-write','dicts-write','notices-write','jobs-write');
DELETE FROM sys_menu WHERE menu_key IN ('departments','posts','dicts','notices','jobs','codegen','departments-write','posts-write','dicts-write','notices-write','jobs-write');

-- Business pages carry their own permission keys: domains, alerts and
-- tenant-storage (platform only), redemption-codes and call-logs are
-- granted independently of commerce.
INSERT INTO sys_menu (scope_type,scope_id,menu_key,name,route_path,permission,sort,visible) VALUES
 ('platform',0,'commerce','商业运营','/platform/commerce','commerce',22,1),
 ('tenant',0,'commerce','商业运营','/tenant/commerce','commerce',23,1),
 ('platform',0,'domains','域名管理','/platform/domains','domains',23,1),
 ('platform',0,'redemption-codes','兑换码管理','/platform/redemption-codes','redemption-codes',24,1),
 ('tenant',0,'redemption-codes','兑换码管理','/tenant/redemption-codes','redemption-codes',25,1),
 ('platform',0,'tenant-storage','租户存储','/platform/tenant-storage','tenant-storage',25,1),
 ('platform',0,'call-logs','调用明细','/platform/call-logs','call-logs',65,1),
 ('tenant',0,'call-logs','调用明细','/tenant/call-logs','call-logs',65,1),
 ('platform',0,'alerts','告警监控','/platform/alerts','alerts',66,1)
ON DUPLICATE KEY UPDATE name=VALUES(name),route_path=VALUES(route_path),permission=VALUES(permission),sort=VALUES(sort),visible=1;
INSERT IGNORE INTO sys_menu (scope_type,scope_id,parent_id,menu_key,name,route_path,icon,permission,menu_type,sort,visible,status)
SELECT 'tenant',t.id,NULL,m.menu_key,m.name,m.route_path,m.icon,m.permission,m.menu_type,m.sort,m.visible,m.status
FROM tenant t JOIN sys_menu m ON m.scope_type='tenant' AND m.scope_id=0 AND m.menu_key IN ('commerce','redemption-codes','call-logs');
UPDATE sys_menu SET permission=menu_key WHERE menu_key IN ('domains','redemption-codes','call-logs','alerts','tenant-storage');
UPDATE sys_menu m
JOIN sys_menu d ON d.scope_type=m.scope_type AND d.scope_id=m.scope_id
  AND d.menu_key=CASE WHEN m.menu_key IN ('call-logs','alerts') THEN 'dir-logs'
                      WHEN m.scope_type='platform' THEN 'dir-business' ELSE 'dir-site' END
SET m.parent_id=d.id WHERE m.menu_key IN ('commerce','domains','redemption-codes','call-logs','alerts','tenant-storage');
INSERT IGNORE INTO sys_role_menu (role_id,menu_id)
SELECT r.id,m.id FROM sys_role r JOIN sys_menu m ON m.scope_type=r.scope_type AND m.scope_id=r.scope_id
WHERE r.code='owner' AND m.menu_key IN ('commerce','domains','redemption-codes','call-logs','alerts','tenant-storage');

-- Remove conflict/obsolete tables from the final schema (tenant self-collection,
-- no percentage platform fee, no system refund, no generic org admin).
DROP TABLE IF EXISTS tenant_payout_item;
DROP TABLE IF EXISTS tenant_payout;
DROP TABLE IF EXISTS collection_fee_rule;
DROP TABLE IF EXISTS payment_refund;
DROP TABLE IF EXISTS sys_job;
DROP TABLE IF EXISTS sys_notice;
DROP TABLE IF EXISTS sys_dict_data;
DROP TABLE IF EXISTS sys_dict_type;
DROP TABLE IF EXISTS sys_post;
DROP TABLE IF EXISTS sys_department;
