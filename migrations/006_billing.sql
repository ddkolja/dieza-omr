-- Подписки Stripe и чеки App Store (P0-1). IF NOT EXISTS: на проде таблицы могли быть созданы вручную.
CREATE TABLE IF NOT EXISTS stripe_subscription (
  account_id             bigint PRIMARY KEY REFERENCES account(id),
  stripe_subscription_id text NOT NULL,
  status                 text NOT NULL,
  current_period_end     timestamptz,
  updated_at             timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS stripe_subscription_sub_idx ON stripe_subscription (stripe_subscription_id);

CREATE TABLE IF NOT EXISTS appstore_receipt (
  account_id              bigint NOT NULL REFERENCES account(id),
  original_transaction_id text PRIMARY KEY
);
CREATE INDEX IF NOT EXISTS appstore_receipt_account_idx ON appstore_receipt (account_id);
