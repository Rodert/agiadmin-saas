-- 服务费、租户应付和结款

CREATE TABLE `collection_fee_rule` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL,
    `rate_bps` INT NOT NULL,
    `revision` INT NOT NULL,
    `effective_at` DATETIME(6) NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_scope_scope_id_revision (scope,scope_id,revision),
    KEY idx_scope_scope_id_effective_at (scope,scope_id,effective_at),
    CHECK (rate_bps BETWEEN 0 AND 10000),
    CHECK ((scope = 'platform' AND scope_id = 0) OR (scope = 'tenant' AND scope_id > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='代收服务费版本';

CREATE TABLE `tenant_settlement_account` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `currency` CHAR(3) NOT NULL DEFAULT 'CNY',
    `available_minor` BIGINT NOT NULL DEFAULT 0,
    `reserved_minor` BIGINT NOT NULL DEFAULT 0,
    `paid_minor` BIGINT NOT NULL DEFAULT 0,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_currency (tenant_id,currency),
    FOREIGN KEY (tenant_id) REFERENCES `tenant` (id),
    CHECK (reserved_minor >= 0 AND paid_minor >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='租户应付账户（分）';

CREATE TABLE `tenant_settlement_entry` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `currency` CHAR(3) NOT NULL,
    `source_type` VARCHAR(24) NOT NULL,
    `source_no` VARCHAR(96) NOT NULL,
    `action` VARCHAR(24) NOT NULL,
    `original_entry_id` BIGINT NULL,
    `gross_minor` BIGINT NOT NULL,
    `fee_minor` BIGINT NOT NULL,
    `commission_minor` BIGINT NOT NULL,
    `net_minor` BIGINT NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_currency_source_type_source_no_action (tenant_id,currency,source_type,source_no,action),
    UNIQUE KEY uq_tenant_id_currency_id (tenant_id,currency,id),
    FOREIGN KEY (tenant_id,currency) REFERENCES `tenant_settlement_account` (tenant_id,currency),
    FOREIGN KEY (tenant_id,currency,original_entry_id) REFERENCES `tenant_settlement_entry` (tenant_id,currency,id),
    CHECK (gross_minor = fee_minor + commission_minor + net_minor),
    CHECK ((action = 'collect' AND original_entry_id IS NULL AND gross_minor > 0 AND LEAST(fee_minor,commission_minor,net_minor) >= 0) OR (action = 'refund' AND original_entry_id IS NOT NULL AND gross_minor < 0 AND GREATEST(fee_minor,commission_minor,net_minor) <= 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='代收分摊和退款冲回';

CREATE TABLE `tenant_payout` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `currency` CHAR(3) NOT NULL,
    `payout_no` VARCHAR(64) NOT NULL,
    `period_start` DATETIME(6) NOT NULL,
    `period_end` DATETIME(6) NOT NULL,
    `amount_minor` BIGINT NOT NULL,
    `destination_snapshot` JSON NOT NULL,
    `state` VARCHAR(24) NOT NULL DEFAULT 'pending',
    `reviewer_id` BIGINT NULL,
    `payout_ref` VARCHAR(160) NULL,
    `paid_at` DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_payout_no (payout_no),
    UNIQUE KEY uq_payout_ref (payout_ref),
    UNIQUE KEY uq_tenant_id_currency_id (tenant_id,currency,id),
    FOREIGN KEY (tenant_id,currency) REFERENCES `tenant_settlement_account` (tenant_id,currency),
    CHECK (amount_minor > 0 AND period_end > period_start)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='租户结款批次';

CREATE TABLE `tenant_payout_item` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `currency` CHAR(3) NOT NULL,
    `payout_id` BIGINT NOT NULL,
    `settlement_entry_id` BIGINT NOT NULL,
    `applied_minor` BIGINT NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_payout_id_settlement_entry_id (payout_id,settlement_entry_id),
    FOREIGN KEY (tenant_id,currency,payout_id) REFERENCES `tenant_payout` (tenant_id,currency,id),
    FOREIGN KEY (tenant_id,currency,settlement_entry_id) REFERENCES `tenant_settlement_entry` (tenant_id,currency,id),
    CHECK (applied_minor <> 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='结款所含的收入及退款';
