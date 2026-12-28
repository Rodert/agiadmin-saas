-- 租户自有对象存储（Cloudflare R2 / 阿里云 OSS S3 兼容端点 / S3）：
-- 生图结果上传到租户自己的桶，平台不存图片。secret 以 AES-256-GCM
-- 加密存储（密钥 SHA-256(TOKEN_SECRET)，与兑换码同一方案），接口
-- 只回掩码、永不回显明文。
-- 新建库的 000011 建表已含这些列，守卫保证本迁移在新旧库都可执行。
SET @object_storage_ddl = (SELECT IF(COUNT(*) = 0,
 'ALTER TABLE tenant_storage_config
   ADD COLUMN provider VARCHAR(16) NOT NULL DEFAULT '''',
   ADD COLUMN endpoint VARCHAR(512) NOT NULL DEFAULT '''',
   ADD COLUMN bucket VARCHAR(255) NOT NULL DEFAULT '''',
   ADD COLUMN access_key_id VARCHAR(255) NOT NULL DEFAULT '''',
   ADD COLUMN secret_cipher VARBINARY(1024) NULL,
   ADD COLUMN public_base_url VARCHAR(512) NOT NULL DEFAULT '''',
   ADD COLUMN region VARCHAR(64) NOT NULL DEFAULT ''auto'',
   ADD COLUMN path_style TINYINT(1) NOT NULL DEFAULT 0,
   ADD CONSTRAINT chk_tenant_storage_provider CHECK (provider IN ('''',''r2'',''oss'',''s3''))',
 'SELECT 1')
 FROM information_schema.COLUMNS
 WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'tenant_storage_config' AND COLUMN_NAME = 'provider');
PREPARE object_storage_stmt FROM @object_storage_ddl;
EXECUTE object_storage_stmt;
DEALLOCATE PREPARE object_storage_stmt;

-- 租户后台「对象存储」入口：页面权限 tenant-storage，保存/测试连接
-- 按钮权限 tenant-storage-write。平台侧同名页面（租户存储只读总览）
-- 已在 000011 登记，两侧作用域互不影响。
INSERT INTO sys_menu (scope_type,scope_id,menu_key,name,route_path,permission,sort,visible) VALUES
 ('tenant',0,'tenant-storage','对象存储','/tenant/tenant-storage','tenant-storage',26,1)
ON DUPLICATE KEY UPDATE name=VALUES(name),route_path=VALUES(route_path),permission=VALUES(permission),sort=VALUES(sort),visible=1;
-- 已开通租户克隆页面（新租户由模板克隆，见 system.ProvisionTenant）。
INSERT IGNORE INTO sys_menu (scope_type,scope_id,parent_id,menu_key,name,route_path,icon,permission,menu_type,sort,visible,status)
SELECT 'tenant',t.id,NULL,m.menu_key,m.name,m.route_path,m.icon,m.permission,m.menu_type,m.sort,m.visible,m.status
FROM tenant t JOIN sys_menu m ON m.scope_type='tenant' AND m.scope_id=0 AND m.menu_key='tenant-storage';
-- 页面归入「站点运营」目录（模板与各租户作用域）。
UPDATE sys_menu m
JOIN sys_menu d ON d.scope_type=m.scope_type AND d.scope_id=m.scope_id AND d.menu_key='dir-site'
SET m.parent_id=d.id WHERE m.scope_type='tenant' AND m.menu_key='tenant-storage';
-- 保存/测试按钮权限，登记在各作用域页面下。
INSERT INTO sys_menu (scope_type,scope_id,parent_id,menu_key,name,permission,menu_type,sort,visible)
SELECT p.scope_type,p.scope_id,p.id,'tenant-storage-write','保存与测试对象存储配置','tenant-storage-write','button',p.sort,0
FROM sys_menu p
WHERE p.scope_type='tenant' AND p.menu_key='tenant-storage'
AND NOT EXISTS (
    SELECT 1 FROM sys_menu existing
    WHERE existing.scope_type=p.scope_type AND existing.scope_id=p.scope_id AND existing.menu_key='tenant-storage-write'
);
-- 租户 owner 角色默认授予页面与按钮。
INSERT IGNORE INTO sys_role_menu (role_id,menu_id)
SELECT r.id,m.id FROM sys_role r
JOIN sys_menu m ON m.scope_type=r.scope_type AND m.scope_id=r.scope_id
WHERE r.scope_type='tenant' AND r.code='owner' AND m.menu_key IN ('tenant-storage','tenant-storage-write');
