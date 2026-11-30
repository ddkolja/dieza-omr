-- 008_account_identity_telegram.sql: текущие аккаунты — вход через Telegram
--
-- Решение владельца (2026-11-30): все аккаунты, заведённые до появления
-- account_identity, пришли через Telegram; dieza_uid до этого служил хранилищем
-- ключа любого входа (Telegram id, hash(sub) Apple). Переносим ключ в identity
-- как telegram, а dieza_uid освобождаем (NULL) — он снова принадлежит только
-- единому входу dieza.net.
--
-- 007 успела разметить dieza_uid как provider='dieza'; эта разметка неверна для
-- текущих данных и удаляется здесь. Аккаунты с dieza_uid <= 0 не переносятся:
-- такое значение не является Telegram id. После переноса dieza_uid очищается
-- у всех аккаунтов — всё, что там лежало, было ключом другого входа.

DELETE FROM account_identity WHERE provider = 'dieza';

INSERT INTO account_identity (account_id, provider, subject)
SELECT id, 'telegram', dieza_uid::text
FROM account
WHERE deleted_at IS NULL
  AND dieza_uid > 0
ON CONFLICT (provider, subject) DO NOTHING;

UPDATE account SET dieza_uid = NULL
WHERE deleted_at IS NULL
  AND dieza_uid IS NOT NULL;
