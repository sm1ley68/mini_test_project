CREATE UNIQUE INDEX IF NOT EXISTS leads_offer_token_idx
    ON leads ((payload #>> '{order,offer,token}'))
    WHERE (payload #>> '{order,offer,token}') IS NOT NULL;

CREATE INDEX IF NOT EXISTS leads_orders_number_idx
    ON leads (number DESC)
    WHERE payload ? 'order';
