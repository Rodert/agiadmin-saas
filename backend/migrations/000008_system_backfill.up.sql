-- 将系统模块接入已有租户和管理员，保证升级前的数据继续可用。

INSERT IGNORE INTO sys_role (scope_type,scope_id,code,name,description,status)
SELECT 'tenant',t.id,r.code,r.name,r.description,r.status
FROM tenant t
JOIN sys_role r ON r.scope_type='tenant' AND r.scope_id=0;

INSERT IGNORE INTO sys_menu (scope_type,scope_id,parent_id,menu_key,name,route_path,icon,permission,menu_type,sort,visible,status)
SELECT 'tenant',t.id,NULL,m.menu_key,m.name,m.route_path,m.icon,m.permission,m.menu_type,m.sort,m.visible,m.status
FROM tenant t
JOIN sys_menu m ON m.scope_type='tenant' AND m.scope_id=0;

UPDATE sys_menu dest
 JOIN sys_menu src ON src.scope_type='tenant' AND src.scope_id=0 AND src.menu_key=dest.menu_key
 JOIN sys_menu parent ON parent.id=src.parent_id AND parent.scope_type=src.scope_type AND parent.scope_id=src.scope_id
 JOIN sys_menu dest_parent ON dest_parent.scope_type=dest.scope_type AND dest_parent.scope_id=dest.scope_id AND dest_parent.menu_key=parent.menu_key
 SET dest.parent_id=dest_parent.id WHERE dest.scope_type='tenant' AND dest.scope_id>0;

INSERT IGNORE INTO sys_role_menu (role_id,menu_id)
SELECT nr.id,nm.id
FROM sys_role old_r
JOIN sys_menu old_m ON old_m.scope_type='tenant' AND old_m.scope_id=0
JOIN sys_role_menu old_rm ON old_rm.role_id=old_r.id AND old_rm.menu_id=old_m.id
JOIN sys_role nr ON nr.scope_type='tenant' AND nr.scope_id>0 AND nr.code=old_r.code
JOIN sys_menu nm ON nm.scope_type='tenant' AND nm.scope_id=nr.scope_id AND nm.menu_key=old_m.menu_key
WHERE old_r.scope_type='tenant' AND old_r.scope_id=0;

INSERT IGNORE INTO sys_job (scope_type,scope_id,job_key,name,cron_expr,handler,status,last_status,last_error,config_json)
SELECT 'tenant',t.id,j.job_key,j.name,j.cron_expr,j.handler,j.status,j.last_status,j.last_error,j.config_json
FROM tenant t
JOIN sys_job j ON j.scope_type='tenant' AND j.scope_id=0;

INSERT IGNORE INTO sys_admin_role (scope_type,scope_id,admin_type,admin_id,role_id)
SELECT 'platform',0,'platform_admin',a.id,r.id
FROM platform_admin a
JOIN sys_role r ON r.scope_type='platform' AND r.scope_id=0 AND r.code=a.role;

INSERT IGNORE INTO sys_admin_role (scope_type,scope_id,admin_type,admin_id,role_id)
SELECT 'tenant',a.tenant_id,'tenant_admin',a.id,r.id
FROM tenant_admin a
JOIN sys_role r ON r.scope_type='tenant' AND r.scope_id=a.tenant_id AND r.code=a.role;
