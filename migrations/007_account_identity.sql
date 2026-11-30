-- 007_account_identity.sql: ключ входа по провайдеру
--
-- Идентичность внешнего входа хранится отдельно от account: пара (provider, subject)
-- однозначно указывает на аккаунт. subject — каноническая строка:
--   dieza    — десятичный uid dieza.net (тот же, что в account.dieza_uid)
--   telegram — десятичный Telegram user id
--   apple    — sub из id_token, как есть
--   email    — нормализованный адрес (вход по почте)
-- Числа пишутся без ведущих нулей (strconv.FormatInt), поэтому сравнение точное.
--
-- account.dieza_uid остаётся для SSO dieza.net и совместимости со старым кодом;
-- для Apple/Telegram/почты он NULL. Прежний код писал в dieza_uid hash(sub) и
-- Telegram id, из-за чего пространства идентификаторов пересекались
-- (см. docs/trouble.md, P0-2).

CREATE TABLE IF NOT EXISTS account_identity (
  account_id     bigint      NOT NULL REFERENCES account(id) ON DELETE CASCADE,
  provider       text        NOT NULL,
  subject        text        NOT NULL CHECK (subject <> ''),
  email          text,
  email_verified boolean     NOT NULL DEFAULT false,
  created_at     timestamptz NOT NULL DEFAULT now(),
  last_login     timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT account_identity_pkey PRIMARY KEY (provider, subject),
  CONSTRAINT account_identity_account_provider_key UNIQUE (account_id, provider)
);

COMMENT ON TABLE account_identity IS 'Идентичность внешнего входа: (provider, subject) → account';
COMMENT ON COLUMN account_identity.provider IS 'dieza | telegram | apple | email';
COMMENT ON COLUMN account_identity.subject IS 'dieza/telegram — десятичный id, apple — sub из id_token, email — адрес';
COMMENT ON COLUMN account_identity.email IS 'Почта от провайдера; ключом входа не является, нужна для склейки по подтверждённой почте';

-- dieza_uid больше не обязателен: Apple и Telegram не занимают пространство UID dieza.net
ALTER TABLE account ALTER COLUMN dieza_uid DROP NOT NULL;
COMMENT ON COLUMN account.dieza_uid IS 'UID dieza.net (единый вход); NULL для Apple/Telegram/почты';

-- Существующие пользователи dieza.net получают ключ точно и без потери данных.
-- Границы 1..999999999 — диапазон UID WordPress-пользователей dieza.net; большие
-- значения в dieza_uid — следы hash(sub)/Telegram из старого кода, ключом dieza их
-- делать нельзя (судьбу этих аккаунтов решает владелец, см. P0-2 в trouble.md).
INSERT INTO account_identity (account_id, provider, subject)
SELECT id, 'dieza', dieza_uid::text
FROM account
WHERE deleted_at IS NULL
  AND dieza_uid BETWEEN 1 AND 999999999
ON CONFLICT DO NOTHING;
