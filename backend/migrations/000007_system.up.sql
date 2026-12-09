-- 通用后台系统能力，使用 scope_type + scope_id 隔离平台和租户。

CREATE TABLE `sys_role` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope_type` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL DEFAULT 0,
    `code` VARCHAR(64) NOT NULL,
    `name` VARCHAR(120) NOT NULL,
    `description` VARCHAR(255) NOT NULL DEFAULT '',
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_sys_role_scope_code (scope_type,scope_id,code),
    KEY idx_sys_role_scope_status (scope_type,scope_id,status),
    CHECK ((scope_type='platform' AND scope_id=0) OR (scope_type='tenant' AND scope_id>=0)),
    CHECK (status IN ('active','disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='后台角色';

CREATE TABLE `sys_menu` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope_type` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL DEFAULT 0,
    `parent_id` BIGINT NULL,
    `menu_key` VARCHAR(100) NOT NULL,
    `name` VARCHAR(120) NOT NULL,
    `route_path` VARCHAR(160) NOT NULL DEFAULT '',
    `icon` VARCHAR(80) NOT NULL DEFAULT '',
    `permission` VARCHAR(160) NOT NULL DEFAULT '',
    `menu_type` VARCHAR(16) NOT NULL DEFAULT 'menu',
    `sort` INT NOT NULL DEFAULT 0,
    `visible` BOOLEAN NOT NULL DEFAULT 1,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_sys_menu_scope_key (scope_type,scope_id,menu_key),
    KEY idx_sys_menu_scope_parent (scope_type,scope_id,parent_id,sort),
    CHECK ((scope_type='platform' AND scope_id=0) OR (scope_type='tenant' AND scope_id>=0)),
    CHECK (menu_type IN ('directory','menu','button')),
    CHECK (status IN ('active','disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='后台菜单和权限';

CREATE TABLE `sys_role_menu` (
    role_id BIGINT NOT NULL,
    menu_id BIGINT NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (role_id,menu_id),
    FOREIGN KEY (role_id) REFERENCES `sys_role` (id),
    FOREIGN KEY (menu_id) REFERENCES `sys_menu` (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='角色菜单关系';

CREATE TABLE `sys_admin_role` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope_type` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL DEFAULT 0,
    `admin_type` VARCHAR(24) NOT NULL,
    `admin_id` BIGINT NOT NULL,
    `role_id` BIGINT NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_sys_admin_role (scope_type,scope_id,admin_type,admin_id,role_id),
    KEY idx_sys_admin_role_admin (scope_type,scope_id,admin_type,admin_id),
    FOREIGN KEY (role_id) REFERENCES `sys_role` (id),
    CHECK ((scope_type='platform' AND scope_id=0 AND admin_type='platform_admin') OR
           (scope_type='tenant' AND scope_id>0 AND admin_type='tenant_admin'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='后台管理员角色关系';

CREATE TABLE `sys_department` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope_type` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL DEFAULT 0,
    `parent_id` BIGINT NULL,
    `name` VARCHAR(120) NOT NULL,
    `leader` VARCHAR(100) NOT NULL DEFAULT '',
    `phone` VARCHAR(32) NOT NULL DEFAULT '',
    `email` VARCHAR(160) NOT NULL DEFAULT '',
    `sort` INT NOT NULL DEFAULT 0,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_sys_department_scope_name (scope_type,scope_id,name),
    KEY idx_sys_department_scope_parent (scope_type,scope_id,parent_id,sort),
    CHECK ((scope_type='platform' AND scope_id=0) OR (scope_type='tenant' AND scope_id>0)),
    CHECK (status IN ('active','disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='后台部门';

CREATE TABLE `sys_post` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope_type` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL DEFAULT 0,
    `code` VARCHAR(64) NOT NULL,
    `name` VARCHAR(120) NOT NULL,
    `sort` INT NOT NULL DEFAULT 0,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_sys_post_scope_code (scope_type,scope_id,code),
    CHECK ((scope_type='platform' AND scope_id=0) OR (scope_type='tenant' AND scope_id>0)),
    CHECK (status IN ('active','disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='后台岗位';

CREATE TABLE `sys_dict_type` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope_type` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL DEFAULT 0,
    `type_code` VARCHAR(100) NOT NULL,
    `name` VARCHAR(120) NOT NULL,
    `remark` VARCHAR(255) NOT NULL DEFAULT '',
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_sys_dict_scope_code (scope_type,scope_id,type_code),
    CHECK ((scope_type='platform' AND scope_id=0) OR (scope_type='tenant' AND scope_id>0)),
    CHECK (status IN ('active','disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='字典类型';

CREATE TABLE `sys_dict_data` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope_type` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL DEFAULT 0,
    `dict_type_id` BIGINT NOT NULL,
    `label` VARCHAR(120) NOT NULL,
    `value` VARCHAR(120) NOT NULL,
    `sort` INT NOT NULL DEFAULT 0,
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    `remark` VARCHAR(255) NOT NULL DEFAULT '',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_sys_dict_data_scope_type_value (scope_type,scope_id,dict_type_id,value),
    FOREIGN KEY (dict_type_id) REFERENCES `sys_dict_type` (id),
    CHECK ((scope_type='platform' AND scope_id=0) OR (scope_type='tenant' AND scope_id>0)),
    CHECK (status IN ('active','disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='字典数据';

CREATE TABLE `sys_config` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope_type` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL DEFAULT 0,
    `config_key` VARCHAR(160) NOT NULL,
    `config_value` TEXT NOT NULL,
    `value_type` VARCHAR(24) NOT NULL DEFAULT 'string',
    `remark` VARCHAR(255) NOT NULL DEFAULT '',
    `status` VARCHAR(16) NOT NULL DEFAULT 'active',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_sys_config_scope_key (scope_type,scope_id,config_key),
    CHECK ((scope_type='platform' AND scope_id=0) OR (scope_type='tenant' AND scope_id>0)),
    CHECK (status IN ('active','disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='系统参数';

CREATE TABLE `sys_notice` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope_type` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL DEFAULT 0,
    `title` VARCHAR(200) NOT NULL,
    `content` TEXT NOT NULL,
    `notice_type` VARCHAR(24) NOT NULL DEFAULT 'notice',
    `status` VARCHAR(16) NOT NULL DEFAULT 'draft',
    `publisher_type` VARCHAR(24) NOT NULL DEFAULT '',
    `publisher_id` BIGINT NULL,
    `publish_at` DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    KEY idx_sys_notice_scope_status (scope_type,scope_id,status,publish_at),
    CHECK ((scope_type='platform' AND scope_id=0) OR (scope_type='tenant' AND scope_id>0)),
    CHECK (status IN ('draft','published','disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='通知公告';

CREATE TABLE `sys_operation_log` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope_type` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL DEFAULT 0,
    `principal_type` VARCHAR(24) NOT NULL,
    `principal_id` BIGINT NOT NULL DEFAULT 0,
    `account` VARCHAR(100) NOT NULL DEFAULT '',
    `module` VARCHAR(100) NOT NULL DEFAULT '',
    `action` VARCHAR(100) NOT NULL DEFAULT '',
    `method` VARCHAR(12) NOT NULL,
    `path` VARCHAR(255) NOT NULL,
    `request_id` VARCHAR(64) NOT NULL DEFAULT '',
    `status_code` INT NOT NULL DEFAULT 200,
    `duration_ms` BIGINT NOT NULL DEFAULT 0,
    `success` BOOLEAN NOT NULL DEFAULT 1,
    `message` VARCHAR(255) NOT NULL DEFAULT '',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    KEY idx_sys_operation_scope_created (scope_type,scope_id,created_at),
    KEY idx_sys_operation_principal_created (principal_type,principal_id,created_at),
    CHECK ((scope_type='platform' AND scope_id=0) OR (scope_type='tenant' AND scope_id>0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='操作日志';

CREATE TABLE `sys_login_log` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope_type` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL DEFAULT 0,
    `principal_type` VARCHAR(24) NOT NULL,
    `principal_id` BIGINT NOT NULL DEFAULT 0,
    `account` VARCHAR(100) NOT NULL DEFAULT '',
    `ip` VARCHAR(64) NOT NULL DEFAULT '',
    `user_agent` VARCHAR(512) NOT NULL DEFAULT '',
    `success` BOOLEAN NOT NULL DEFAULT 0,
    `message` VARCHAR(255) NOT NULL DEFAULT '',
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    KEY idx_sys_login_scope_created (scope_type,scope_id,created_at),
    KEY idx_sys_login_account_created (account,created_at),
    CHECK ((scope_type='platform' AND scope_id=0) OR (scope_type='tenant' AND scope_id>0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='登录日志';

CREATE TABLE `sys_job` (
    id BIGINT NOT NULL AUTO_INCREMENT,
    `scope_type` VARCHAR(16) NOT NULL,
    `scope_id` BIGINT NOT NULL DEFAULT 0,
    `job_key` VARCHAR(100) NOT NULL,
    `name` VARCHAR(120) NOT NULL,
    `cron_expr` VARCHAR(120) NOT NULL DEFAULT '',
    `handler` VARCHAR(160) NOT NULL DEFAULT '',
    `status` VARCHAR(16) NOT NULL DEFAULT 'paused',
    `last_run_at` DATETIME(6) NULL,
    `next_run_at` DATETIME(6) NULL,
    `last_status` VARCHAR(24) NOT NULL DEFAULT '',
    `last_error` VARCHAR(255) NOT NULL DEFAULT '',
    `config_json` JSON NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_sys_job_scope_key (scope_type,scope_id,job_key),
    CHECK ((scope_type='platform' AND scope_id=0) OR (scope_type='tenant' AND scope_id>=0)),
    CHECK (status IN ('running','paused','disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='定时任务定义';

INSERT INTO `sys_role` (`scope_type`,`scope_id`,`code`,`name`,`description`)
VALUES
    ('platform',0,'owner','平台负责人','平台全部权限'),
    ('platform',0,'viewer','平台看板查看员','仅查看工作台和账号安全'),
    ('tenant',0,'owner','租户负责人','租户全部权限'),
    ('tenant',0,'viewer','租户看板查看员','仅查看工作台和账号安全');

INSERT INTO `sys_menu` (`scope_type`,`scope_id`,`menu_key`,`name`,`route_path`,`permission`,`sort`,`visible`)
VALUES
    ('platform',0,'overview','工作台','/platform/overview','overview',10,1),
    ('platform',0,'tenants','租户管理','/platform/tenants','tenants',21,1),
    ('platform',0,'channels','模型渠道','/platform/channels','channels',31,1),
    ('platform',0,'image-prices','模型定价','/platform/image-prices','image-prices',32,1),
    ('platform',0,'admins','管理员管理','/platform/admins','admins',41,1),
    ('platform',0,'roles','角色管理','/platform/roles','roles',42,1),
    ('platform',0,'menus','菜单管理','/platform/menus','menus',43,1),
    ('platform',0,'departments','部门管理','/platform/departments','departments',80,1),
    ('platform',0,'posts','岗位管理','/platform/posts','posts',90,1),
    ('platform',0,'dicts','字典管理','/platform/dicts','dicts',100,1),
    ('platform',0,'configs','参数设置','/platform/configs','configs',51,1),
    ('platform',0,'notices','通知公告','/platform/notices','notices',120,1),
    ('platform',0,'operation-logs','操作日志','/platform/operation-logs','operation-logs',61,1),
    ('platform',0,'login-logs','登录日志','/platform/login-logs','login-logs',62,1),
    ('platform',0,'online-users','在线用户','/platform/online-users','online-users',63,1),
    ('platform',0,'jobs','定时任务','/platform/jobs','jobs',160,1),
    ('platform',0,'codegen','代码生成','/platform/codegen','codegen',170,1),
    ('platform',0,'monitor','系统监控','/platform/monitor','monitor',64,1),
    ('platform',0,'refund-contact','退款联系方式','/platform/refund-contact','refund-contact',52,1),
    ('platform',0,'security','账号安全','/platform/security','security',70,1),
    ('tenant',0,'overview','工作台','/tenant/overview','overview',10,1),
    ('tenant',0,'users','用户管理','/tenant/users','users',21,1),
    ('tenant',0,'site-settings','站点设置','/tenant/site-settings','site-settings',22,1),
    ('tenant',0,'image-prices','模型定价','/tenant/image-prices','image-prices',31,1),
    ('tenant',0,'image-settings','生图设置','/tenant/image-settings','image-settings',32,1),
    ('tenant',0,'admins','管理员管理','/tenant/admins','admins',41,1),
    ('tenant',0,'roles','角色管理','/tenant/roles','roles',42,1),
    ('tenant',0,'menus','菜单管理','/tenant/menus','menus',43,1),
    ('tenant',0,'departments','部门管理','/tenant/departments','departments',90,1),
    ('tenant',0,'posts','岗位管理','/tenant/posts','posts',100,1),
    ('tenant',0,'dicts','字典管理','/tenant/dicts','dicts',110,1),
    ('tenant',0,'configs','参数设置','/tenant/configs','configs',51,1),
    ('tenant',0,'notices','通知公告','/tenant/notices','notices',130,1),
    ('tenant',0,'operation-logs','操作日志','/tenant/operation-logs','operation-logs',61,1),
    ('tenant',0,'login-logs','登录日志','/tenant/login-logs','login-logs',62,1),
    ('tenant',0,'online-users','在线用户','/tenant/online-users','online-users',63,1),
    ('tenant',0,'jobs','定时任务','/tenant/jobs','jobs',170,1),
    ('tenant',0,'codegen','代码生成','/tenant/codegen','codegen',180,1),
    ('tenant',0,'monitor','系统监控','/tenant/monitor','monitor',64,1),
    ('tenant',0,'refund-contact','退款联系方式','/tenant/refund-contact','refund-contact',52,1),
    ('tenant',0,'security','账号安全','/tenant/security','security',70,1);

-- Sidebar groups: directories only group pages and grant no permission.
INSERT INTO `sys_menu` (`scope_type`,`scope_id`,`menu_key`,`name`,`route_path`,`permission`,`menu_type`,`sort`,`visible`)
VALUES
    ('platform',0,'dir-business','租户与商业','','','directory',20,1),
    ('platform',0,'dir-model','模型服务','','','directory',30,1),
    ('platform',0,'dir-access','权限管理','','','directory',40,1),
    ('platform',0,'dir-settings','系统设置','','','directory',50,1),
    ('platform',0,'dir-logs','日志监控','','','directory',60,1),
    ('tenant',0,'dir-site','站点运营','','','directory',20,1),
    ('tenant',0,'dir-model','模型服务','','','directory',30,1),
    ('tenant',0,'dir-access','权限管理','','','directory',40,1),
    ('tenant',0,'dir-settings','系统设置','','','directory',50,1),
    ('tenant',0,'dir-logs','日志监控','','','directory',60,1);

UPDATE `sys_menu` m
JOIN (
    SELECT 'platform' AS scope_type,'tenants' AS menu_key,'dir-business' AS parent_key
    UNION ALL SELECT 'platform','channels','dir-model'
    UNION ALL SELECT 'platform','image-prices','dir-model'
    UNION ALL SELECT 'platform','admins','dir-access'
    UNION ALL SELECT 'platform','roles','dir-access'
    UNION ALL SELECT 'platform','menus','dir-access'
    UNION ALL SELECT 'platform','configs','dir-settings'
    UNION ALL SELECT 'platform','refund-contact','dir-settings'
    UNION ALL SELECT 'platform','operation-logs','dir-logs'
    UNION ALL SELECT 'platform','login-logs','dir-logs'
    UNION ALL SELECT 'platform','online-users','dir-logs'
    UNION ALL SELECT 'platform','monitor','dir-logs'
    UNION ALL SELECT 'tenant','users','dir-site'
    UNION ALL SELECT 'tenant','site-settings','dir-site'
    UNION ALL SELECT 'tenant','image-prices','dir-model'
    UNION ALL SELECT 'tenant','image-settings','dir-model'
    UNION ALL SELECT 'tenant','admins','dir-access'
    UNION ALL SELECT 'tenant','roles','dir-access'
    UNION ALL SELECT 'tenant','menus','dir-access'
    UNION ALL SELECT 'tenant','configs','dir-settings'
    UNION ALL SELECT 'tenant','refund-contact','dir-settings'
    UNION ALL SELECT 'tenant','operation-logs','dir-logs'
    UNION ALL SELECT 'tenant','login-logs','dir-logs'
    UNION ALL SELECT 'tenant','online-users','dir-logs'
    UNION ALL SELECT 'tenant','monitor','dir-logs'
) map ON map.scope_type=m.scope_type AND map.menu_key=m.menu_key
JOIN `sys_menu` d ON d.scope_type=m.scope_type AND d.scope_id=m.scope_id AND d.menu_key=map.parent_key
SET m.parent_id=d.id
WHERE m.scope_id=0;

INSERT INTO `sys_role_menu` (`role_id`,`menu_id`)
SELECT r.id,m.id FROM `sys_role` r JOIN `sys_menu` m ON r.scope_type=m.scope_type AND r.scope_id=m.scope_id
WHERE r.code='owner';

INSERT INTO `sys_role_menu` (`role_id`,`menu_id`)
SELECT r.id,m.id FROM `sys_role` r JOIN `sys_menu` m ON r.scope_type=m.scope_type AND r.scope_id=m.scope_id
WHERE r.code='viewer' AND m.menu_key IN ('overview','security');

INSERT INTO `sys_job` (`scope_type`,`scope_id`,`job_key`,`name`,`handler`,`status`)
VALUES ('platform',0,'task-retry','任务失败重试','worker.task_retry','paused'),
       ('tenant',0,'task-retry','任务失败重试','worker.task_retry','paused');
