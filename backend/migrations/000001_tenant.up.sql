-- 租户、身份与域名

CREATE TABLE `tenant` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `sn` VARCHAR(63) NOT NULL,
    `name` VARCHAR(120) NOT NULL,
    `access_mode` VARCHAR(16) NOT NULL DEFAULT 'path',
    `primary_domain_id` BIGINT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    `contract_expires_at` DATETIME(6) NULL,
    `available_points` BIGINT NOT NULL DEFAULT 0,
    `frozen_points` BIGINT NOT NULL DEFAULT 0,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_sn (sn),
    CHECK (available_points >= 0 AND frozen_points >= 0),
    CHECK (access_mode IN ('path','subdomain','alias'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='租户和供货积分';

CREATE TABLE `tenant_domain` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `kind` VARCHAR(24) NOT NULL DEFAULT 'custom',
    `normalized_host` VARCHAR(253) NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'pending',
    `verified_at` DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_normalized_host (normalized_host),
    UNIQUE KEY uq_tenant_id_id (tenant_id,id),
    KEY idx_tenant_id_status (tenant_id,status),
    FOREIGN KEY (tenant_id) REFERENCES `tenant` (id),
    CHECK (normalized_host = LOWER(normalized_host)),
    CHECK (kind IN ('platform_subdomain','custom')),
    CHECK (status IN ('pending','active')),
    CHECK (status <> 'active' OR verified_at IS NOT NULL),
    CHECK (kind <> 'platform_subdomain' OR status = 'active')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='租户域名路由：平台子域名直接生效，自定义域名 TXT 验证后生效，host 全局唯一防抢占';

CREATE TABLE `domain_verification` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `host` VARCHAR(253) NOT NULL,
    `applicant_type` VARCHAR(24) NOT NULL,
    `applicant_id` BIGINT NOT NULL,
    `challenge` VARCHAR(128) NOT NULL,
    `revision` INT NOT NULL,
    `expires_at` DATETIME(6) NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'pending',
    `evidence` JSON NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_host_revision (tenant_id,host,revision),
    UNIQUE KEY uq_challenge (challenge),
    FOREIGN KEY (tenant_id) REFERENCES `tenant` (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='域名归属挑战和验证证据';

CREATE TABLE `tenant_brand` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `site_name` VARCHAR(120) NOT NULL,
    `logo_key` VARCHAR(255) NULL,
    `contact` VARCHAR(160) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id (tenant_id),
    FOREIGN KEY (tenant_id) REFERENCES `tenant` (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='租户品牌';

CREATE TABLE `platform_admin` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `account` VARCHAR(100) NOT NULL,
    `password_hash` VARCHAR(255) NOT NULL,
    `must_change_password` TINYINT NOT NULL DEFAULT 1,
    `role` VARCHAR(32) NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_account (account)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='平台管理员';

CREATE TABLE `tenant_admin` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `account` VARCHAR(100) NOT NULL,
    `password_hash` VARCHAR(255) NOT NULL,
    `must_change_password` TINYINT NOT NULL DEFAULT 1,
    `role` VARCHAR(32) NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_account (tenant_id,account),
    FOREIGN KEY (tenant_id) REFERENCES `tenant` (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='租户管理员';

CREATE TABLE `user` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `account` VARCHAR(100) NOT NULL,
    `password_hash` VARCHAR(255) NOT NULL,
    `available_points` BIGINT NOT NULL DEFAULT 0,
    `frozen_points` BIGINT NOT NULL DEFAULT 0,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_account (tenant_id,account),
    UNIQUE KEY uq_tenant_id_id (tenant_id,id),
    FOREIGN KEY (tenant_id) REFERENCES `tenant` (id),
    CHECK (frozen_points >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='站内用户和零售积分';

CREATE TABLE `auth_session` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NULL,
    `principal_type` VARCHAR(24) NOT NULL,
    `principal_id` BIGINT NOT NULL,
    `token_hash` BINARY(32) NOT NULL,
    `ip` VARCHAR(64) NOT NULL DEFAULT '',
    `user_agent` VARCHAR(1024) NOT NULL DEFAULT '',
    `expires_at` DATETIME(6) NOT NULL,
    `revoked_at` DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_token_hash (token_hash),
    KEY idx_tenant_id_principal_type_principal_id (tenant_id,principal_type,principal_id),
    FOREIGN KEY (tenant_id) REFERENCES `tenant` (id),
    CHECK ((principal_type = 'platform_admin' AND tenant_id IS NULL) OR (principal_type IN ('tenant_admin','user') AND tenant_id IS NOT NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='登录会话：每设备一行，存登录 IP 与完整 User-Agent，撤销即强制下线';

ALTER TABLE tenant ADD FOREIGN KEY (id, primary_domain_id) REFERENCES tenant_domain (tenant_id, id);
