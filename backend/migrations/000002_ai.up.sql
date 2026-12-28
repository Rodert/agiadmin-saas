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

-- 渠道 = 一家上游账号（协议 provider_type + 地址 endpoint + Key secret_ref），
-- 一家渠道挂多个模型规格；应用归属在规格上，不在渠道上。
CREATE TABLE `channel` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `code` VARCHAR(64) NOT NULL,
    `name` VARCHAR(120) NOT NULL DEFAULT '',
    `provider_type` VARCHAR(64) NOT NULL,
    `remark` VARCHAR(255) NOT NULL DEFAULT '',
    `endpoint` VARCHAR(512) NOT NULL,
    `secret_ref` VARCHAR(512) NOT NULL DEFAULT '',
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_code (code),
    CHECK (status IN ('active','disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='平台模型渠道（一家上游多模型）';

-- 规格 = 渠道下的一个对外模型路由，只存渠道-模型关系：public_model 对外名，
-- upstream_model 调上游时使用（模型映射，默认同名）。同一模型可挂多个渠道，
-- 由调度模块按 priority（小者优先）/weight/健康冷却选路；价格不在这里，
-- 见 model_price（一模型一份价，多渠道共用）。
CREATE TABLE `channel_spec` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `channel_id` BIGINT NOT NULL,
    `app_code` VARCHAR(64) NOT NULL DEFAULT 'image',
    `spec_code` VARCHAR(64) NOT NULL,
    `public_model` VARCHAR(160) NOT NULL,
    `upstream_model` VARCHAR(160) NOT NULL,
    `priority` INT NOT NULL DEFAULT 100,
    `weight` INT NOT NULL DEFAULT 1,
    `health_status` VARCHAR(16) NOT NULL DEFAULT 'healthy',
    `consecutive_failures` INT NOT NULL DEFAULT 0,
    `cooldown_until` DATETIME(6) NULL,
    `last_success_at` DATETIME(6) NULL,
    `last_failure_at` DATETIME(6) NULL,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_channel_id_spec_code (channel_id,spec_code),
    UNIQUE KEY uq_channel_id_app_model (channel_id,app_code,public_model),
    UNIQUE KEY uq_channel_id_id (channel_id,id),
    KEY idx_route (app_code,public_model,status,priority),
    FOREIGN KEY (channel_id) REFERENCES `channel` (id),
    FOREIGN KEY (app_code) REFERENCES `app` (app_code),
    CHECK (status IN ('active','disabled') AND weight > 0 AND priority >= 0 AND consecutive_failures >= 0),
    CHECK (health_status IN ('healthy','unhealthy','cooldown'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='渠道-模型关系：映射/优先级/权重/健康/启停，不含价格';

-- 模型价格：一模型一份价（app_code+public_model 唯一），多渠道共用。
-- billing_mode usage=按量(price_json零售/supply_price_json供货，输入/输出/缓存/思考/工具每1k单价)，
-- per_request=对话按次、per_image=生图按每张(default_supply/default_retail固定积分)；
-- 对话与生图计费模式不交叉。max_quantity 为单次最大数量（生图张数）。
CREATE TABLE `model_price` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `app_code` VARCHAR(64) NOT NULL,
    `public_model` VARCHAR(160) NOT NULL,
    `billing_mode` VARCHAR(16) NOT NULL DEFAULT 'usage',
    `default_supply` BIGINT NOT NULL DEFAULT 0,
    `default_retail` BIGINT NOT NULL DEFAULT 0,
    `price_json` JSON NULL,
    `supply_price_json` JSON NULL,
    `max_quantity` INT NOT NULL DEFAULT 1,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_app_model (app_code,public_model),
    FOREIGN KEY (app_code) REFERENCES `app` (app_code),
    CHECK (default_supply >= 0 AND default_retail >= 0 AND max_quantity > 0),
    CHECK ((app_code='chat' AND billing_mode IN ('usage','per_request')) OR (app_code='image' AND billing_mode IN ('per_image','usage')))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='模型价格：一模型一份价，多渠道共用';

-- 价格覆盖挂模型（model_price），不挂渠道规格：租户零售覆盖、平台供货/零售覆盖。
CREATE TABLE `price_rule` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL,
    `model_price_id` BIGINT NOT NULL,
    `price_kind` VARCHAR(16) NOT NULL,
    `value` BIGINT NOT NULL,
    `revision` INT NOT NULL DEFAULT 1,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_scope_scope_id_model_price_kind (scope,scope_id,model_price_id,price_kind),
    FOREIGN KEY (model_price_id) REFERENCES `model_price` (id),
    CHECK (value >= 0 AND price_kind IN ('supply','retail')),
    CHECK ((scope = 'platform' AND scope_id = 0) OR (scope = 'tenant' AND scope_id > 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='模型价格覆盖（挂模型不挂规格）';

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
    `estimated_points` BIGINT NOT NULL DEFAULT 0,
    `actual_points` BIGINT NOT NULL DEFAULT 0,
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
    CHECK (status IN ('queued','running','retry_wait','success','partial_success','failed','dead','unknown') AND progress BETWEEN 0 AND 100),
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
    `api_key_id` BIGINT NULL,
    `app_code` VARCHAR(64) NOT NULL DEFAULT '',
    `public_model` VARCHAR(160) NOT NULL DEFAULT '',
    `upstream_model` VARCHAR(160) NOT NULL DEFAULT '',
    `billing_mode` VARCHAR(16) NOT NULL DEFAULT 'per_request',
    `request_id` VARCHAR(64) NOT NULL DEFAULT '',
    `route_attempts` JSON NULL,
    `input_tokens` BIGINT NOT NULL DEFAULT 0,
    `output_tokens` BIGINT NOT NULL DEFAULT 0,
    `cache_tokens` BIGINT NOT NULL DEFAULT 0,
    `thinking_tokens` BIGINT NOT NULL DEFAULT 0,
    `tool_tokens` BIGINT NOT NULL DEFAULT 0,
    `quantity` INT NOT NULL DEFAULT 0,
    `duration_ms` BIGINT NOT NULL DEFAULT 0,
    `finished_at` DATETIME(6) NULL,
    `upstream_request_no` VARCHAR(128) NOT NULL,
    `upstream_task_id` VARCHAR(160) NULL,
    `price_snapshot` JSON NOT NULL,
    `usage_snapshot` JSON NULL,
    `tenant_reserved` BIGINT NOT NULL,
    `user_reserved` BIGINT NOT NULL,
    `tenant_actual` BIGINT NOT NULL DEFAULT 0,
    `user_actual` BIGINT NOT NULL DEFAULT 0,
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
    KEY idx_call_tenant_time (tenant_id,created_at,id),
    KEY idx_call_time (created_at,id),
    KEY idx_call_tenant_user_time (tenant_id,user_id,created_at,id),
    KEY idx_call_model_time (public_model,created_at,id),
    KEY idx_call_status_time (run_status,created_at,id),
    KEY idx_call_api_key_time (api_key_id,created_at,id),
    KEY idx_call_channel_time (channel_id,created_at,id),
    FOREIGN KEY (tenant_id,user_id,task_id) REFERENCES `ai_task` (tenant_id,user_id,id),
    FOREIGN KEY (channel_id,spec_id) REFERENCES `channel_spec` (channel_id,id),
    CHECK (tenant_reserved >= 0 AND user_reserved >= 0 AND tenant_actual BETWEEN 0 AND tenant_reserved AND user_actual BETWEEN 0 AND user_reserved),
    CHECK (billing_status IN ('reserved','settled','released'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='调用明细兼双边积分消费单：一次调用一行，含实际渠道/计费模式/用量/耗时/请求ID';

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
    `available_before` BIGINT NOT NULL,
    `available_delta` BIGINT NOT NULL,
    `available_after` BIGINT NOT NULL,
    `frozen_before` BIGINT NOT NULL,
    `frozen_delta` BIGINT NOT NULL,
    `frozen_after` BIGINT NOT NULL,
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
    `source_url` MEDIUMTEXT NULL,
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

INSERT INTO app (app_code, name, handler) VALUES ('image', '生图', 'image'), ('chat', '对话', 'chat');
