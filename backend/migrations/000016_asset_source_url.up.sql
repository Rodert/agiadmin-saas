-- 上游生图可能返回 base64 data URL（数 MB），TEXT 上限 64KB 存不下，扩为 MEDIUMTEXT。
ALTER TABLE task_asset MODIFY COLUMN source_url MEDIUMTEXT NULL;
