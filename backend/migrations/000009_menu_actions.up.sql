-- 管理员兼容列仍供旧版本展示，授权通过 sys_admin_role 关联。
ALTER TABLE platform_admin MODIFY role VARCHAR(64) NOT NULL;
ALTER TABLE tenant_admin MODIFY role VARCHAR(64) NOT NULL;

-- 代码生成只注册于平台权限目录。
DELETE rm FROM sys_role_menu rm JOIN sys_menu m ON m.id=rm.menu_id
WHERE m.scope_type='tenant' AND m.menu_key='codegen';
DELETE FROM sys_menu WHERE scope_type='tenant' AND menu_key='codegen';

-- 模板、平台和已开通站点各自在本作用域的页面下登记按钮。保留自定义角色的既有勾选。
INSERT INTO sys_menu (scope_type,scope_id,parent_id,menu_key,name,permission,menu_type,sort,visible)
SELECT p.scope_type,p.scope_id,p.id,a.action_key,a.label,a.action_key,'button',p.sort,0
FROM sys_menu p
JOIN (
    SELECT 'admins' AS parent_key, 'admins-assign' AS action_key, '新增管理员并分配角色' AS label
    UNION ALL SELECT 'admins' AS parent_key, 'admins-status' AS action_key, '启停管理员' AS label
    UNION ALL SELECT 'tenants' AS parent_key, 'tenants-create' AS action_key, '新建租户' AS label
    UNION ALL SELECT 'tenants' AS parent_key, 'tenants-status' AS action_key, '启停租户' AS label
    UNION ALL SELECT 'tenants' AS parent_key, 'tenants-image-grant' AS action_key, '管理应用开通' AS label
    UNION ALL SELECT 'users' AS parent_key, 'users-create' AS action_key, '新建用户' AS label
    UNION ALL SELECT 'users' AS parent_key, 'users-status' AS action_key, '启停用户' AS label
    UNION ALL SELECT 'users' AS parent_key, 'points-adjust' AS action_key, '调整用户积分' AS label
    UNION ALL SELECT 'tenants' AS parent_key, 'points-adjust' AS action_key, '调整用户积分' AS label
    UNION ALL SELECT 'refund-contact' AS parent_key, 'refund-records' AS action_key, '登记人工退款' AS label
    UNION ALL SELECT 'online-users' AS parent_key, 'online-users-revoke' AS action_key, '撤销会话' AS label
    UNION ALL SELECT 'roles' AS parent_key, 'roles-write' AS action_key, '管理角色与本站全部授权' AS label
    UNION ALL SELECT 'menus' AS parent_key, 'menus-write' AS action_key, '维护权限目录' AS label
    UNION ALL SELECT 'channels' AS parent_key, 'channels-write' AS action_key, '维护渠道与规格' AS label
    UNION ALL SELECT 'image-prices' AS parent_key, 'image-prices-write' AS action_key, '修改模型定价' AS label
    UNION ALL SELECT 'image-settings' AS parent_key, 'image-settings-write' AS action_key, '修改应用设置' AS label
    UNION ALL SELECT 'refund-contact' AS parent_key, 'refund-contact-write' AS action_key, '修改退款联系方式' AS label
    UNION ALL SELECT 'site-settings' AS parent_key, 'site-settings-write' AS action_key, '修改站点资料' AS label
    UNION ALL SELECT 'departments' AS parent_key, 'departments-write' AS action_key, '维护部门' AS label
    UNION ALL SELECT 'posts' AS parent_key, 'posts-write' AS action_key, '维护岗位' AS label
    UNION ALL SELECT 'dicts' AS parent_key, 'dicts-write' AS action_key, '维护字典' AS label
    UNION ALL SELECT 'configs' AS parent_key, 'configs-write' AS action_key, '修改参数' AS label
    UNION ALL SELECT 'notices' AS parent_key, 'notices-write' AS action_key, '维护公告' AS label
    UNION ALL SELECT 'jobs' AS parent_key, 'jobs-write' AS action_key, '维护任务定义' AS label
) a ON a.parent_key=p.menu_key
WHERE (p.scope_type='platform' OR p.menu_key<>'tenants') AND (p.scope_type='tenant' OR p.menu_key<>'users')
AND NOT EXISTS (
    SELECT 1 FROM sys_menu existing WHERE existing.scope_type=p.scope_type AND existing.scope_id=p.scope_id AND existing.menu_key=a.action_key
);

INSERT IGNORE INTO sys_role_menu (role_id,menu_id)
SELECT r.id,m.id FROM sys_role r
JOIN sys_menu m ON m.scope_type=r.scope_type AND m.scope_id=r.scope_id
WHERE r.code='owner' AND m.menu_type='button' AND m.permission IN (
    'admins-assign', 'admins-status', 'tenants-create', 'tenants-status', 'tenants-image-grant', 'users-create', 'users-status', 'points-adjust', 'refund-records', 'online-users-revoke', 'roles-write', 'menus-write', 'channels-write', 'image-prices-write', 'image-settings-write', 'refund-contact-write', 'site-settings-write', 'departments-write', 'posts-write', 'dicts-write', 'configs-write', 'notices-write', 'jobs-write'
);
