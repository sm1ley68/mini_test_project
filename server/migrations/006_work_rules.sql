ALTER TABLE automation_rules ADD COLUMN work_code text NOT NULL DEFAULT 'oven_inside';
ALTER TABLE automation_rules ADD COLUMN config jsonb;
DROP INDEX automation_active_rule_idx;
DROP INDEX automation_draft_rule_idx;
CREATE UNIQUE INDEX automation_active_work_idx ON automation_rules (work_code) WHERE status = 'active';
CREATE UNIQUE INDEX automation_draft_work_idx ON automation_rules (work_code) WHERE status = 'draft';
ALTER TABLE automation_replays ADD COLUMN catalog_signature text NOT NULL DEFAULT '';
