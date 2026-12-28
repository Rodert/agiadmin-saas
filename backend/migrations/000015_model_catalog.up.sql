-- Platform read-only model catalog page (platform scope only).
-- The enum itself lives in backend/internal/modelhub/catalog.go and is
-- maintained in code; the admin page only displays it.
INSERT INTO sys_menu (scope_type,scope_id,menu_key,name,route_path,permission,sort,visible) VALUES
 ('platform',0,'model-catalog','模型目录','/platform/model-catalog','model-catalog',33,1)
ON DUPLICATE KEY UPDATE name=VALUES(name),route_path=VALUES(route_path),permission=VALUES(permission),sort=VALUES(sort),visible=1;
UPDATE sys_menu m
JOIN sys_menu d ON d.scope_type=m.scope_type AND d.scope_id=m.scope_id AND d.menu_key='dir-model'
SET m.parent_id=d.id WHERE m.menu_key='model-catalog' AND m.scope_type='platform';
INSERT IGNORE INTO sys_role_menu (role_id,menu_id)
SELECT r.id,m.id FROM sys_role r JOIN sys_menu m ON m.scope_type=r.scope_type AND m.scope_id=r.scope_id
WHERE r.code='owner' AND m.menu_key='model-catalog';
