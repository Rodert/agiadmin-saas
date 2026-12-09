-- Chat is granted to every tenant by default; the free (default) plan must
-- include it or registered users cannot chat out of the box.
INSERT INTO membership_plan_app (tenant_id, plan_id, app_code, entitlement)
SELECT p.tenant_id, p.id, 'chat', JSON_OBJECT()
FROM membership_plan p
JOIN tenant_app t ON t.tenant_id = p.tenant_id AND t.app_code = 'chat' AND t.granted = 1 AND t.enabled = 1
WHERE p.is_default = 1 AND p.status = 'active'
ON DUPLICATE KEY UPDATE entitlement = VALUES(entitlement);
