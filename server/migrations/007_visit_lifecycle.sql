CREATE TABLE visit_states (
    order_id uuid PRIMARY KEY REFERENCES leads(id),
    booking jsonb,
    revision integer NOT NULL DEFAULT 0,
    address text NOT NULL DEFAULT '',
    reason text NOT NULL DEFAULT ''
);

INSERT INTO visit_states (order_id, booking, revision, address)
SELECT visit.order_id, visit.booking, (visit.request->>'revision')::int, visit.request->>'address'
FROM demo_crm_visits visit JOIN leads ON leads.id = visit.order_id
ON CONFLICT DO NOTHING;
