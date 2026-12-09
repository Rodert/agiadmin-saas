-- 旧作业已记录模型和报价。补入升级时可恢复的渠道信息，保留原密钥引用。
UPDATE ai_task_job j
JOIN consumption_log c ON c.id=j.consumption_id AND c.tenant_id=j.tenant_id AND c.task_id=j.task_id
JOIN channel ch ON ch.id=c.channel_id
SET j.payload=JSON_SET(j.payload,'$.provider_type',ch.provider_type,'$.endpoint',ch.endpoint,'$.secret_ref',ch.secret_ref)
WHERE j.stage='provider' AND j.status IN ('pending','running') AND JSON_EXTRACT(j.payload,'$.provider_type') IS NULL;
