-- 应用、任务、作业和积分账本

CREATE TABLE `app` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `app_code` VARCHAR(64) NOT NULL,
    `name` VARCHAR(120) NOT NULL,
    `handler` VARCHAR(100) NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_app_code (app_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='应用注册';

CREATE TABLE `tenant_app` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `app_code` VARCHAR(64) NOT NULL,
    `granted` BOOLEAN NOT NULL DEFAULT 0,
    `enabled` BOOLEAN NOT NULL DEFAULT 0,
    `expires_at` DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_app_code (tenant_id,app_code),
    FOREIGN KEY (tenant_id) REFERENCES `tenant` (id),
    FOREIGN KEY (app_code) REFERENCES `app` (app_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='租户应用开通';

CREATE TABLE `app_config` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `app_code` VARCHAR(64) NOT NULL,
    `revision` INT NOT NULL DEFAULT 1,
    `config_json` JSON NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_app_code (tenant_id,app_code),
    FOREIGN KEY (tenant_id,app_code) REFERENCES `tenant_app` (tenant_id,app_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='租户应用配置';

CREATE TABLE `channel` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `code` VARCHAR(64) NOT NULL,
    `app_code` VARCHAR(64) NOT NULL,
    `provider_type` VARCHAR(64) NOT NULL,
    `endpoint` VARCHAR(512) NOT NULL,
    `secret_ref` VARCHAR(255) NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_code (code),
    FOREIGN KEY (app_code) REFERENCES `app` (app_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='平台模型渠道';

CREATE TABLE `channel_spec` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `channel_id` BIGINT NOT NULL,
    `spec_code` VARCHAR(64) NOT NULL,
    `model` VARCHAR(120) NOT NULL,
    `meter_unit` VARCHAR(32) NOT NULL,
    `cost` DECIMAL(20,4) NOT NULL,
    `cost_unit` VARCHAR(24) NOT NULL,
    `default_supply` DECIMAL(20,4) NOT NULL,
    `default_retail` DECIMAL(20,4) NOT NULL,
    `max_quantity` INT NOT NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_channel_id_spec_code (channel_id,spec_code),
    UNIQUE KEY uq_channel_id_id (channel_id,id),
    FOREIGN KEY (channel_id) REFERENCES `channel` (id),
    CHECK (cost >= 0 AND default_supply >= 0 AND default_retail >= 0 AND max_quantity > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='模型规格、单位和价格';

CREATE TABLE `price_rule` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL,
    `spec_id` BIGINT NOT NULL,
    `price_kind` VARCHAR(16) NOT NULL,
    `value` DECIMAL(20,4) NOT NULL,
    `revision` INT NOT NULL DEFAULT 1,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_scope_scope_id_spec_id_price_kind (scope,scope_id,spec_id,price_kind),
    FOREIGN KEY (spec_id) REFERENCES `channel_spec` (id),
    CHECK (value >= 0 AND price_kind IN ('supply','retail')),
    CHECK ((scope = 'platform' AND scope_id = 0) OR (scope = 'tenant' AND scope_id > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='规格价格覆盖';

CREATE TABLE `ai_task` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `task_no` VARCHAR(64) NOT NULL,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `app_code` VARCHAR(64) NOT NULL,
    `operation` VARCHAR(64) NOT NULL,
    `business_table` VARCHAR(64) NULL,
    `business_id` BIGINT NULL,
    `status` VARCHAR(24) NOT NULL DEFAULT 'queued',
    `progress` INT NOT NULL DEFAULT 0,
    `estimated_points` DECIMAL(20,4) NOT NULL DEFAULT 0,
    `actual_points` DECIMAL(20,4) NOT NULL DEFAULT 0,
    `finished_at` DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_task_no (task_no),
    UNIQUE KEY uq_tenant_id_user_id_id (tenant_id,user_id,id),
    UNIQUE KEY uq_tenant_id_id (tenant_id,id),
    KEY idx_tenant_id_user_id_created_at_id (tenant_id,user_id,created_at,id),
    KEY idx_tenant_id_app_code_created_at_id (tenant_id,app_code,created_at,id),
    KEY idx_business_table_business_id (business_table,business_id),
    FOREIGN KEY (tenant_id,user_id) REFERENCES `user` (tenant_id,id),
    FOREIGN KEY (tenant_id,app_code) REFERENCES `tenant_app` (tenant_id,app_code),
    CHECK (status IN ('queued','running','success','partial_success','failed') AND progress BETWEEN 0 AND 100),
    CHECK (estimated_points >= 0 AND actual_points >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='统一任务';

CREATE TABLE `submission_receipt` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `operation` VARCHAR(128) NOT NULL,
    `key_hash` BINARY(32) NOT NULL,
    `payload_hash` BINARY(32) NOT NULL,
    `task_id` BIGINT NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_id_user_id_operation_key_hash (tenant_id,user_id,operation,key_hash),
    UNIQUE KEY uq_task_id (task_id),
    FOREIGN KEY (tenant_id,user_id,task_id) REFERENCES `ai_task` (tenant_id,user_id,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='幂等受理回执';

CREATE TABLE `consumption_log` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `consume_no` VARCHAR(64) NOT NULL,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `task_id` BIGINT NOT NULL,
    `call_key` VARCHAR(64) NOT NULL,
    `channel_id` BIGINT NOT NULL,
    `spec_id` BIGINT NOT NULL,
    `upstream_request_no` VARCHAR(128) NOT NULL,
    `upstream_task_id` VARCHAR(160) NULL,
    `price_snapshot` JSON NOT NULL,
    `usage_snapshot` JSON NULL,
    `tenant_reserved` DECIMAL(20,4) NOT NULL,
    `user_reserved` DECIMAL(20,4) NOT NULL,
    `tenant_actual` DECIMAL(20,4) NOT NULL DEFAULT 0,
    `user_actual` DECIMAL(20,4) NOT NULL DEFAULT 0,
    `run_status` VARCHAR(24) NOT NULL DEFAULT 'queued',
    `billing_status` VARCHAR(24) NOT NULL DEFAULT 'reserved',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_consume_no (consume_no),
    UNIQUE KEY uq_task_id_call_key (task_id,call_key),
    UNIQUE KEY uq_channel_id_upstream_request_no (channel_id,upstream_request_no),
    UNIQUE KEY uq_tenant_id_task_id_id (tenant_id,task_id,id),
    UNIQUE KEY uq_tenant_id_user_id_id (tenant_id,user_id,id),
    UNIQUE KEY uq_tenant_id_id (tenant_id,id),
    KEY idx_channel_id_upstream_task_id (channel_id,upstream_task_id),
    FOREIGN KEY (tenant_id,user_id,task_id) REFERENCES `ai_task` (tenant_id,user_id,id),
    FOREIGN KEY (channel_id,spec_id) REFERENCES `channel_spec` (channel_id,id),
    CHECK (tenant_reserved >= 0 AND user_reserved >= 0 AND tenant_actual BETWEEN 0 AND tenant_reserved AND user_actual BETWEEN 0 AND user_reserved),
    CHECK (billing_status IN ('reserved','settled','released'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='每个付费步骤的双边积分消费单';

CREATE TABLE `point_log` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `account_type` VARCHAR(16) NOT NULL,
    `account_id` BIGINT NOT NULL,
    user_account_id BIGINT AS (IF(account_type = 'user',account_id,NULL)) STORED,
    `source_type` VARCHAR(32) NOT NULL,
    `source_no` VARCHAR(96) NOT NULL,
    `entry_type` VARCHAR(32) NOT NULL,
    `consumption_id` BIGINT NULL,
    `available_before` DECIMAL(20,4) NOT NULL,
    `available_delta` DECIMAL(20,4) NOT NULL,
    `available_after` DECIMAL(20,4) NOT NULL,
    `frozen_before` DECIMAL(20,4) NOT NULL,
    `frozen_delta` DECIMAL(20,4) NOT NULL,
    `frozen_after` DECIMAL(20,4) NOT NULL,
    `actor_type` VARCHAR(32) NOT NULL,
    `actor_id` BIGINT NULL,
    `reason` VARCHAR(255) NOT NULL,
    `package_type` VARCHAR(16) NULL,
    `expires_at` DATETIME(6) NULL,
    `paid_minor` BIGINT NULL,
    `payment_account_ref` VARCHAR(96) NULL,
    `payment_ref` VARCHAR(160) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_point_source_action (tenant_id,account_type,account_id,source_type,source_no,entry_type),
    UNIQUE KEY uq_payment_account_ref_payment_ref (payment_account_ref,payment_ref),
    FOREIGN KEY (tenant_id) REFERENCES `tenant` (id),
    FOREIGN KEY (tenant_id,consumption_id) REFERENCES `consumption_log` (tenant_id,id),
    FOREIGN KEY (tenant_id,user_account_id) REFERENCES `user` (tenant_id,id),
    FOREIGN KEY (tenant_id,user_account_id,consumption_id) REFERENCES `consumption_log` (tenant_id,user_id,id),
    CHECK ((payment_account_ref IS NULL) = (payment_ref IS NULL)),
    CHECK (available_after = available_before + available_delta AND frozen_after = frozen_before + frozen_delta AND frozen_after >= 0),
    CHECK ((account_type = 'tenant' AND account_id = tenant_id AND available_after >= 0) OR account_type = 'user')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='只追加的积分流水';

CREATE TABLE `task_asset` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `consumption_id` BIGINT NOT NULL,
    `output_key` VARCHAR(128) NOT NULL,
    `source_url` TEXT NULL,
    `url_expires_at` DATETIME(6) NULL,
    `object_key` VARCHAR(255) NOT NULL,
    `transfer_status` VARCHAR(24) NOT NULL DEFAULT 'pending',
    `last_error` VARCHAR(512) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_consumption_id_output_key (consumption_id,output_key),
    UNIQUE KEY uq_tenant_id_user_id_id (tenant_id,user_id,id),
    UNIQUE KEY uq_tenant_id_consumption_id_id (tenant_id,consumption_id,id),
    FOREIGN KEY (tenant_id,user_id,consumption_id) REFERENCES `consumption_log` (tenant_id,user_id,id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='本方文件转存凭据';

CREATE TABLE `ai_task_job` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `job_key` VARCHAR(160) NOT NULL,
    `tenant_id` BIGINT NOT NULL,
    `task_id` BIGINT NOT NULL,
    `consumption_id` BIGINT NULL,
    `asset_id` BIGINT NULL,
    `stage` VARCHAR(24) NOT NULL,
    `status` VARCHAR(24) NOT NULL DEFAULT 'pending',
    `payload` JSON NOT NULL,
    `attempts` INT NOT NULL DEFAULT 0,
    `max_attempts` INT NOT NULL DEFAULT 5,
    `priority` INT NOT NULL DEFAULT 0,
    `next_run_at` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    `lease_token` VARCHAR(64) NULL,
    `lease_until` DATETIME(6) NULL,
    `last_error` VARCHAR(512) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_job_key (job_key),
    KEY idx_status_next_run_at_priority_lease_until (status,next_run_at,priority,lease_until),
    KEY idx_status_lease_until (status,lease_until),
    FOREIGN KEY (tenant_id,task_id) REFERENCES `ai_task` (tenant_id,id),
    FOREIGN KEY (tenant_id,task_id,consumption_id) REFERENCES `consumption_log` (tenant_id,task_id,id),
    FOREIGN KEY (tenant_id,consumption_id,asset_id) REFERENCES `task_asset` (tenant_id,consumption_id,id),
    CHECK (asset_id IS NULL OR consumption_id IS NOT NULL),
    CHECK (attempts >= 0 AND max_attempts > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='数据库作业队列';

CREATE TABLE `task_event` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `task_id` BIGINT NOT NULL,
    `consumption_id` BIGINT NULL,
    `actor` VARCHAR(32) NOT NULL,
    `event_type` VARCHAR(48) NOT NULL,
    `channel_id` BIGINT NULL,
    `external_event_id` VARCHAR(160) NULL,
    `detail` JSON NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_channel_id_external_event_id (channel_id,external_event_id),
    KEY idx_tenant_id_task_id_created_at (tenant_id,task_id,created_at),
    FOREIGN KEY (tenant_id,task_id) REFERENCES `ai_task` (tenant_id,id),
    FOREIGN KEY (tenant_id,task_id,consumption_id) REFERENCES `consumption_log` (tenant_id,task_id,id),
    FOREIGN KEY (channel_id) REFERENCES `channel` (id),
    CHECK (external_event_id IS NULL OR channel_id IS NOT NULL)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='任务阶段和回调审计';

CREATE TABLE `image_task` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `task_id` BIGINT NOT NULL,
    `prompt` TEXT NOT NULL,
    `params` JSON NOT NULL,
    `requested_count` INT NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_task_id (task_id),
    UNIQUE KEY uq_tenant_id_user_id_id (tenant_id,user_id,id),
    FOREIGN KEY (tenant_id,user_id,task_id) REFERENCES `ai_task` (tenant_id,user_id,id),
    CHECK (requested_count > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='生图请求详情';

CREATE TABLE `image_result` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `tenant_id` BIGINT NOT NULL,
    `user_id` BIGINT NOT NULL,
    `image_task_id` BIGINT NOT NULL,
    `output_index` INT NOT NULL,
    `asset_id` BIGINT NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_image_task_id_output_index (image_task_id,output_index),
    UNIQUE KEY uq_asset_id (asset_id),
    FOREIGN KEY (tenant_id,user_id,image_task_id) REFERENCES `image_task` (tenant_id,user_id,id),
    FOREIGN KEY (tenant_id,user_id,asset_id) REFERENCES `task_asset` (tenant_id,user_id,id),
    CHECK (output_index >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='生图结果';

INSERT INTO app (app_code, name, handler) VALUES ('image', '生图', 'image');
