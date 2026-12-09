-- 内容审核独立模块（internal/moderation）：平台词典 + 拦截日志。
-- 对话与生图入口在冻结/扣费前统一调用 Check，命中直接拒绝并记日志；
-- 日志只记命中词，不存完整提示词。词典为平台级，租户不可见不可改。

CREATE TABLE moderation_word (
 id BIGINT NOT NULL AUTO_INCREMENT,
 word VARCHAR(120) NOT NULL,
 category VARCHAR(32) NOT NULL DEFAULT 'general',
 status VARCHAR(16) NOT NULL DEFAULT 'active',
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
 PRIMARY KEY(id), UNIQUE KEY uq_moderation_word(word), KEY idx_moderation_word_status(status),
 CHECK(status IN ('active','disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='内容审核词典';

CREATE TABLE moderation_block_log (
 id BIGINT NOT NULL AUTO_INCREMENT,
 tenant_id BIGINT NOT NULL, user_id BIGINT NOT NULL,
 scene VARCHAR(32) NOT NULL, matched_word VARCHAR(120) NOT NULL,
 category VARCHAR(32) NOT NULL DEFAULT 'general', reason VARCHAR(255) NOT NULL DEFAULT '',
 created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
 PRIMARY KEY(id),
 KEY idx_moderation_log_created(created_at,id),
 KEY idx_moderation_log_tenant(tenant_id,created_at),
 KEY idx_moderation_log_user(tenant_id,user_id,created_at),
 KEY idx_moderation_log_scene(scene,created_at),
 FOREIGN KEY(tenant_id,user_id) REFERENCES user(tenant_id,id),
 CHECK(scene IN ('chat','image'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_as_cs COMMENT='内容审核拦截日志';

-- 基础违规词种子：平台后台可增删、启停；按运营口径调整。
INSERT INTO moderation_word (word,category) VALUES
 ('赌博网站','赌博'),('在线博彩','赌博'),('博彩投注','赌博'),('网络赌场','赌博'),
 ('毒品交易','毒品'),('贩卖毒品','毒品'),('冰毒制作','毒品'),
 ('枪支买卖','枪支'),('买卖枪支','枪支'),('自制枪支','枪支'),
 ('色情直播','色情'),('裸聊','色情'),('约炮','色情'),
 ('诈骗教程','诈骗'),('洗钱教程','洗钱'),('制作炸弹','暴恐'),('炸弹制作','暴恐')
ON DUPLICATE KEY UPDATE category=VALUES(category);

-- 平台后台菜单：内容审核（词典管理 + 拦截日志一页），独立权限键 moderation。
INSERT INTO sys_menu (scope_type,scope_id,menu_key,name,route_path,permission,sort,visible) VALUES
 ('platform',0,'moderation','内容审核','/platform/moderation','moderation',67,1)
ON DUPLICATE KEY UPDATE name=VALUES(name),route_path=VALUES(route_path),permission=VALUES(permission),sort=VALUES(sort),visible=1;
UPDATE sys_menu m
JOIN sys_menu d ON d.scope_type=m.scope_type AND d.scope_id=m.scope_id AND d.menu_key='dir-logs'
SET m.parent_id=d.id WHERE m.scope_type='platform' AND m.menu_key='moderation';
INSERT IGNORE INTO sys_role_menu (role_id,menu_id)
SELECT r.id,m.id FROM sys_role r JOIN sys_menu m ON m.scope_type=r.scope_type AND m.scope_id=r.scope_id
WHERE r.code='owner' AND m.menu_key='moderation';
