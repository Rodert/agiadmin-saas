-- 收款退款、充值和会员

CREATE TABLE `payment_merchant` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `owner_type` VARCHAR(16) NOT NULL,
    `owner_id` BIGINT NOT NULL,
    `channel` VARCHAR(32) NOT NULL,
    `merchant_no` VARCHAR(128) NOT NULL,
    `name` VARCHAR(96) NOT NULL DEFAULT '',
    `gateway_url` VARCHAR(512) NOT NULL DEFAULT '',
    `app_id` VARCHAR(128) NOT NULL DEFAULT '',
    `credential_ref` VARCHAR(255) NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_channel_id (channel,id),
    CHECK ((owner_type = 'platform' AND owner_id = 0) OR (owner_type = 'tenant' AND owner_id > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='收款商户';

CREATE TABLE payment_merchant_method (
    payment_key VARCHAR(64) NOT NULL,
    merchant_id BIGINT NOT NULL,
    display_name VARCHAR(96) NOT NULL,
    upstream_type VARCHAR(64) NOT NULL,
    currency VARCHAR(12) NOT NULL DEFAULT 'CNY',
    amount_scale TINYINT UNSIGNED NOT NULL DEFAULT 2,
    status VARCHAR(16) NOT NULL DEFAULT 'active',
    PRIMARY KEY (payment_key),
    KEY idx_merchant_id (merchant_id),
    FOREIGN KEY (merchant_id) REFERENCES payment_merchant (id),
    CHECK (amount_scale <= 8)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='可独立选择的支付方式';

CREATE TABLE `payment_intent` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `pay_no` VARCHAR(64) NOT NULL,
    `order_type` VARCHAR(24) NOT NULL,
    `order_no` VARCHAR(64) NOT NULL,
    `merchant_id` BIGINT NOT NULL,
    `channel` VARCHAR(32) NOT NULL,
    payment_key VARCHAR(64) NOT NULL DEFAULT '',
    request_key VARCHAR(64) NULL,
    upstream_type VARCHAR(64) NOT NULL DEFAULT '',
    gateway_url VARCHAR(512) NOT NULL DEFAULT '',
    merchant_no VARCHAR(128) NOT NULL DEFAULT '',
    app_id VARCHAR(128) NOT NULL DEFAULT '',
    credential_ref VARCHAR(255) NOT NULL DEFAULT '',
    amount_scale TINYINT UNSIGNED NOT NULL DEFAULT 2,
    subject VARCHAR(128) NOT NULL DEFAULT '',
    notify_url VARCHAR(512) NOT NULL DEFAULT '',
    return_url VARCHAR(512) NOT NULL DEFAULT '',
    `amount_minor` BIGINT NOT NULL,
    `currency` VARCHAR(12) NOT NULL DEFAULT 'CNY',
    `state` VARCHAR(24) NOT NULL DEFAULT 'pending',
    `expires_at` DATETIME(6) NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_pay_no (pay_no),
    UNIQUE KEY uq_tenant_request (tenant_id,request_key),
    UNIQUE KEY uq_tenant_id_merchant_id_id (tenant_id,merchant_id,id),
    KEY idx_tenant_id_order_type_order_no (tenant_id,order_type,order_no),
    FOREIGN KEY (channel,merchant_id) REFERENCES `payment_merchant` (channel,id),
    CHECK (amount_minor > 0 AND amount_scale <= 8)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='预支付尝试';

CREATE TABLE `payment_receipt` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `channel` VARCHAR(32) NOT NULL,
    `merchant_id` BIGINT NOT NULL,
    `transaction_id` VARCHAR(128) NOT NULL,
    `intent_id` BIGINT NOT NULL,
    `paid_minor` BIGINT NOT NULL,
    `currency` VARCHAR(12) NOT NULL,
    `paid_at` DATETIME(6) NOT NULL,
    `state` VARCHAR(24) NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    delivered_at DATETIME(6) NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uq_merchant_transaction (merchant_id,transaction_id),
    KEY idx_delivery (delivered_at,id),
    UNIQUE KEY uq_tenant_id_id (tenant_id,id),
    FOREIGN KEY (channel,merchant_id) REFERENCES `payment_merchant` (channel,id),
    FOREIGN KEY (tenant_id,merchant_id,intent_id) REFERENCES `payment_intent` (tenant_id,merchant_id,id),
    CHECK (paid_minor > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='渠道实收记录';

CREATE TABLE `payment_refund` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `refund_no` VARCHAR(64) NOT NULL,
    `receipt_id` BIGINT NOT NULL,
    `source` VARCHAR(16) NOT NULL,
    `amount_minor` BIGINT NOT NULL,
    `reserved_points` DECIMAL(20,4) NOT NULL DEFAULT 0,
    `approved_shortfall` DECIMAL(20,4) NOT NULL DEFAULT 0,
    `recovered_points` DECIMAL(20,4) NOT NULL DEFAULT 0,
    `pending_points` DECIMAL(20,4) NOT NULL DEFAULT 0,
    `state` VARCHAR(24) NOT NULL DEFAULT 'pending',
    `channel_ref` VARCHAR(160) NULL,
    `offline_account_ref` VARCHAR(96) NULL,
    `offline_proof_ref` VARCHAR(160) NULL,
    `approved_by` BIGINT NULL,
    `succeeded_at` DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_refund_no (refund_no),
    UNIQUE KEY uq_offline_account_ref_offline_proof_ref (offline_account_ref,offline_proof_ref),
    FOREIGN KEY (tenant_id,receipt_id) REFERENCES `payment_receipt` (tenant_id,id),
    CHECK (amount_minor > 0 AND source IN ('channel','offline')),
    CHECK (source <> 'offline' OR state <> 'success' OR (offline_account_ref IS NOT NULL AND offline_proof_ref IS NOT NULL)),
    CHECK (reserved_points >= 0 AND approved_shortfall >= 0 AND recovered_points >= 0 AND pending_points >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='退款申请及确认';

CREATE TABLE `recharge_package` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `package_code` VARCHAR(64) NOT NULL,
    `price_minor` BIGINT NOT NULL,
    `grant_points` DECIMAL(20,4) NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_package_code (tenant_id,package_code),
    UNIQUE KEY uq_tenant_id_id (tenant_id,id),
    FOREIGN KEY (tenant_id) REFERENCES `tenant` (id),
    CHECK (price_minor > 0 AND grant_points > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='站内充值套餐';

CREATE TABLE `recharge_order` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `order_no` VARCHAR(64) NOT NULL,
    `package_id` BIGINT NOT NULL,
    `price_snapshot` JSON NOT NULL,
    `grant_points` DECIMAL(20,4) NOT NULL,
    `settlement_snapshot` JSON NOT NULL,
    `amount_minor` BIGINT NOT NULL,
    `receipt_id` BIGINT NULL,
    `state` VARCHAR(24) NOT NULL DEFAULT 'pending',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_order_no (order_no),
    UNIQUE KEY uq_receipt_id (receipt_id),
    FOREIGN KEY (tenant_id,user_id) REFERENCES `user` (tenant_id,id),
    FOREIGN KEY (tenant_id,package_id) REFERENCES `recharge_package` (tenant_id,id),
    FOREIGN KEY (tenant_id,receipt_id) REFERENCES `payment_receipt` (tenant_id,id),
    CHECK (amount_minor > 0 AND grant_points > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='用户充值订单';

CREATE TABLE `membership_plan` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `plan_code` VARCHAR(64) NOT NULL,
    `name` VARCHAR(120) NOT NULL,
    `sale_price_minor` BIGINT NOT NULL DEFAULT 0,
    `duration_days` INT NULL,
    `is_default` BOOLEAN NOT NULL DEFAULT 0,
    `default_tenant` BIGINT AS (IF(is_default, tenant_id, NULL)) STORED,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_plan_code (tenant_id,plan_code),
    UNIQUE KEY uq_default_tenant (default_tenant),
    UNIQUE KEY uq_tenant_id_id (tenant_id,id),
    FOREIGN KEY (tenant_id) REFERENCES `tenant` (id),
    CHECK (sale_price_minor >= 0 AND (duration_days IS NULL OR duration_days > 0)),
    CHECK (is_default = 0 OR (sale_price_minor = 0 AND duration_days IS NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='会员方案';

CREATE TABLE `membership_plan_app` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `plan_id` BIGINT NOT NULL,
    `app_code` VARCHAR(64) NOT NULL,
    `entitlement` JSON NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_plan_id_app_code (tenant_id,plan_id,app_code),
    FOREIGN KEY (tenant_id,plan_id) REFERENCES `membership_plan` (tenant_id,id),
    FOREIGN KEY (tenant_id,app_code) REFERENCES `tenant_app` (tenant_id,app_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='明确分配给会员的应用';

CREATE TABLE `membership_order` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `order_no` VARCHAR(64) NOT NULL,
    `plan_id` BIGINT NOT NULL,
    `amount_minor` BIGINT NOT NULL,
    `entitlement_snapshot` JSON NOT NULL,
    `settlement_snapshot` JSON NOT NULL,
    `receipt_id` BIGINT NULL,
    `state` VARCHAR(24) NOT NULL DEFAULT 'pending',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_order_no (order_no),
    UNIQUE KEY uq_receipt_id (receipt_id),
    FOREIGN KEY (tenant_id,user_id) REFERENCES `user` (tenant_id,id),
    FOREIGN KEY (tenant_id,plan_id) REFERENCES `membership_plan` (tenant_id,id),
    FOREIGN KEY (tenant_id,receipt_id) REFERENCES `payment_receipt` (tenant_id,id),
    CHECK (amount_minor > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='付费会员订单';

CREATE TABLE `user_membership` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `plan_id` BIGINT NOT NULL,
    `source_type` VARCHAR(24) NOT NULL,
    `source_no` VARCHAR(96) NOT NULL,
    `starts_at` DATETIME(6) NOT NULL,
    `ends_at` DATETIME(6) NULL,
    `state` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_user_id_source_type_source_no (tenant_id,user_id,source_type,source_no),
    FOREIGN KEY (tenant_id,user_id) REFERENCES `user` (tenant_id,id),
    FOREIGN KEY (tenant_id,plan_id) REFERENCES `membership_plan` (tenant_id,id),
    CHECK (ends_at IS NULL OR ends_at > starts_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='用户会员权益';
