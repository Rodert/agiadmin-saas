-- NULL tenant_id identifies the platform's own contact card.
CREATE TABLE refund_contact (
    tenant_id BIGINT NULL,
    scope_id BIGINT AS (IFNULL(tenant_id, 0)) STORED,
    qr_image VARCHAR(512) NOT NULL DEFAULT '',
    wechat VARCHAR(128) NOT NULL DEFAULT '',
    UNIQUE KEY uq_contact_scope (scope_id),
    FOREIGN KEY (tenant_id) REFERENCES tenant(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='人工退款联系方式';

-- Older refunds retain their original state and evidence.
ALTER TABLE payment_refund
    ADD COLUMN operator_type VARCHAR(24) NULL,
    ADD COLUMN ban_requested BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN account_action VARCHAR(16) NULL COMMENT 'pending: 等待冻结积分结清，done: 已清零',
    ADD COLUMN account_closed_at DATETIME(6) NULL;
