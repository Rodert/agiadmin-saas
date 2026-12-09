-- 站内推广、人民币佣金和提现

CREATE TABLE `distribution_config` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `enabled` BOOLEAN NOT NULL DEFAULT 0,
    `max_level` INT NOT NULL DEFAULT 2,
    `level1_bps` INT NOT NULL DEFAULT 1000,
    `level2_bps` INT NOT NULL DEFAULT 500,
    `settle_days` INT NOT NULL DEFAULT 15,
    `channel_fee_bps` INT NOT NULL DEFAULT 0,
    `min_withdraw_minor` BIGINT NOT NULL DEFAULT 10000,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id (tenant_id),
    FOREIGN KEY (tenant_id) REFERENCES `tenant` (id),
    CHECK (max_level BETWEEN 1 AND 2 AND settle_days >= 0 AND min_withdraw_minor >= 0),
    CHECK (level1_bps >= 0 AND level2_bps >= 0 AND level1_bps + level2_bps <= 10000 AND channel_fee_bps BETWEEN 0 AND 10000)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='租户分销设置';

CREATE TABLE `distribution_relation` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `inviter_user_id` BIGINT NULL,
    `invite_code` VARCHAR(64) NOT NULL,
    `bound_at` DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_user_id (tenant_id,user_id),
    UNIQUE KEY uq_invite_code (invite_code),
    FOREIGN KEY (tenant_id,user_id) REFERENCES `user` (tenant_id,id),
    FOREIGN KEY (tenant_id,inviter_user_id) REFERENCES `user` (tenant_id,id),
    CHECK (user_id <> inviter_user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='推荐关系';

CREATE TABLE `distribution_commission` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `order_type` VARCHAR(24) NOT NULL,
    `order_no` VARCHAR(64) NOT NULL,
    `buyer_user_id` BIGINT NOT NULL,
    `beneficiary_user_id` BIGINT NOT NULL,
    `level` TINYINT NOT NULL,
    `base_minor` BIGINT NOT NULL,
    `rate_bps` INT NOT NULL,
    `amount_minor` BIGINT NOT NULL,
    `reversed_minor` BIGINT NOT NULL DEFAULT 0,
    `settle_at` DATETIME(6) NOT NULL,
    `status` VARCHAR(24) NOT NULL DEFAULT 'pending',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_order_type_order_no_level (tenant_id,order_type,order_no,level),
    KEY idx_status_settle_at (status,settle_at),
    FOREIGN KEY (tenant_id,buyer_user_id) REFERENCES `user` (tenant_id,id),
    FOREIGN KEY (tenant_id,beneficiary_user_id) REFERENCES `user` (tenant_id,id),
    CHECK (level IN (1,2) AND order_type IN ('recharge','membership') AND buyer_user_id <> beneficiary_user_id),
    CHECK (base_minor >= 0 AND rate_bps BETWEEN 0 AND 10000 AND amount_minor >= 0 AND reversed_minor BETWEEN 0 AND amount_minor)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='订单人民币佣金';

CREATE TABLE `distribution_account` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `pending` BIGINT NOT NULL DEFAULT 0,
    `available` BIGINT NOT NULL DEFAULT 0,
    `frozen` BIGINT NOT NULL DEFAULT 0,
    `withdrawn` BIGINT NOT NULL DEFAULT 0,
    `receivable` BIGINT NOT NULL DEFAULT 0,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_user_id (tenant_id,user_id),
    FOREIGN KEY (tenant_id,user_id) REFERENCES `user` (tenant_id,id),
    CHECK (LEAST(pending,available,frozen,withdrawn,receivable) >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='推广人佣金账户（分）';

CREATE TABLE `distribution_withdraw_account` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `method` VARCHAR(32) NOT NULL,
    `account_ref` VARCHAR(128) NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_user_id_id (tenant_id,user_id,id),
    FOREIGN KEY (tenant_id,user_id) REFERENCES `user` (tenant_id,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='推广人收款账户引用';

CREATE TABLE `distribution_withdrawal` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `withdraw_no` VARCHAR(64) NOT NULL,
    `account_id` BIGINT NOT NULL,
    `amount_minor` BIGINT NOT NULL,
    `destination_snapshot` JSON NOT NULL,
    `state` VARCHAR(24) NOT NULL DEFAULT 'pending',
    `reviewer_id` BIGINT NULL,
    `payout_ref` VARCHAR(160) NULL,
    `paid_at` DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_withdraw_no (withdraw_no),
    UNIQUE KEY uq_payout_ref (payout_ref),
    FOREIGN KEY (tenant_id,user_id,account_id) REFERENCES `distribution_withdraw_account` (tenant_id,user_id,id),
    FOREIGN KEY (tenant_id,user_id) REFERENCES `distribution_account` (tenant_id,user_id),
    CHECK (amount_minor > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='提现申请和人工打款核销';
