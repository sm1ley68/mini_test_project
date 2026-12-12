CREATE TABLE IF NOT EXISTS demo_crm_visits (
    order_id uuid PRIMARY KEY,
    slot_id text NOT NULL UNIQUE,
    starts_at timestamptz NOT NULL,
    order_number bigint NOT NULL,
    request jsonb NOT NULL,
    booking jsonb NOT NULL
);

CREATE INDEX IF NOT EXISTS demo_crm_visits_starts_at_idx ON demo_crm_visits (starts_at);
