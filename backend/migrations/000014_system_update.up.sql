-- Platform one-click update page (platform scope only). Tenants only
-- see the current version number, never an update button.
INSERT INTO sys_menu (scope_type,scope_id,menu_key,name,route_path,permission,sort,visible) VALUES
 ('platform',0,'system-update','系统更新','/platform/system-update','system-update',56,1)
ON DUPLICATE KEY UPDATE name=VALUES(name),route_path=VALUES(route_path),permission=VALUES(permission),sort=VALUES(sort),visible=1;
UPDATE sys_menu m
JOIN sys_menu d ON d.scope_type=m.scope_type AND d.scope_id=m.scope_id AND d.menu_key='dir-settings'
SET m.parent_id=d.id WHERE m.menu_key='system-update' AND m.scope_type='platform';
INSERT IGNORE INTO sys_role_menu (role_id,menu_id)
SELECT r.id,m.id FROM sys_role r JOIN sys_menu m ON m.scope_type=r.scope_type AND m.scope_id=r.scope_id
WHERE r.code='owner' AND m.menu_key='system-update';
