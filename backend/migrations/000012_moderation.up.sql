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
-- 「政治」类：现任副国级以上领导人姓名（与迁移 000018 同步）。
INSERT INTO moderation_word (word,category) VALUES
 ('习近平','政治'),
 ('李强','政治'),
 ('赵乐际','政治'),
 ('王沪宁','政治'),
 ('蔡奇','政治'),
 ('丁薛祥','政治'),
 ('李希','政治'),
 ('韩正','政治'),
 ('马兴瑞','政治'),
 ('王毅','政治'),
 ('尹力','政治'),
 ('石泰峰','政治'),
 ('刘国中','政治'),
 ('李干杰','政治'),
 ('李书磊','政治'),
 ('李鸿忠','政治'),
 ('何立峰','政治'),
 ('何卫东','政治'),
 ('张又侠','政治'),
 ('张国清','政治'),
 ('陈文清','政治'),
 ('陈吉宁','政治'),
 ('陈敏尔','政治'),
 ('袁家军','政治'),
 ('黄坤明','政治'),
 ('王小洪','政治'),
 ('吴政隆','政治'),
 ('谌贻琴','政治'),
 ('王东明','政治'),
 ('肖捷','政治'),
 ('郑建邦','政治'),
 ('丁仲礼','政治'),
 ('郝明金','政治'),
 ('蔡达峰','政治'),
 ('何维','政治'),
 ('武维华','政治'),
 ('铁凝','政治'),
 ('彭清华','政治'),
 ('张庆伟','政治'),
 ('洛桑江村','政治'),
 ('雪克来提·扎克尔','政治'),
 ('胡春华','政治'),
 ('沈跃跃','政治'),
 ('王勇','政治'),
 ('周强','政治'),
 ('帕巴拉·格列朗杰','政治'),
 ('咸辉','政治'),
 ('高云龙','政治'),
 ('陈武','政治'),
 ('穆虹','政治'),
 ('蒋作君','政治'),
 ('何报翔','政治'),
 ('王光谦','政治'),
 ('秦博勇','政治'),
 ('朱永新','政治'),
 ('杨震','政治'),
 ('张军','政治'),
 ('应勇','政治')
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
