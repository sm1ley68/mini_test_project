CREATE TABLE automation_rules (
    version bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    status text NOT NULL CHECK (status IN ('draft', 'superseded', 'active', 'archived')),
    rate bigint NOT NULL CHECK (rate BETWEEN 1 AND 10000000),
    minutes integer NOT NULL CHECK (minutes BETWEEN 5 AND 240),
    unknown_type text NOT NULL CHECK (unknown_type IN ('ask', 'manager')),
    created_at timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz,
    published_by text
);
CREATE UNIQUE INDEX automation_active_rule_idx ON automation_rules (status) WHERE status = 'active';
CREATE UNIQUE INDEX automation_draft_rule_idx ON automation_rules (status) WHERE status = 'draft';

CREATE TABLE automation_handoffs (
    lead_id uuid NOT NULL REFERENCES leads(id),
    chat_version integer NOT NULL CHECK (chat_version > 0),
    category text NOT NULL CHECK (category IN ('missing_rate', 'missing_data', 'manager_decision')),
    code text NOT NULL,
    evidence text NOT NULL,
    snapshot jsonb NOT NULL,
    demo boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (lead_id, chat_version, category, code)
);
CREATE INDEX automation_handoff_group_idx ON automation_handoffs (category, code, created_at DESC);

CREATE TABLE automation_replays (
    id uuid PRIMARY KEY,
    rule_version bigint NOT NULL REFERENCES automation_rules(version),
    active_version bigint NOT NULL,
    tariff_version integer NOT NULL,
    result jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE automation_rules ADD COLUMN published_replay uuid REFERENCES automation_replays(id);
