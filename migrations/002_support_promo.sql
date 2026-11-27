-- 002: обращения в поддержку и учёт использованных промокодов

CREATE TABLE support_message (
  id         bigserial PRIMARY KEY,
  contact    text NOT NULL,
  message    text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE promo_redemption (
  code       text NOT NULL REFERENCES promo_code(code),
  account_id bigint NOT NULL REFERENCES account(id) ON DELETE CASCADE,
  at         timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (code, account_id)
);
