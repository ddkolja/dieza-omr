-- OMR: схема public для чистой БД и тестов (dbtest).
-- Источник истины — schema.hcl; этот файл должен совпадать с ним.
-- Проверка: make schema-verify.

CREATE TABLE account (
  id           bigserial,
  dieza_uid    bigint,
  display_name text,
  is_admin     boolean NOT NULL DEFAULT false,
  created_at   timestamptz NOT NULL DEFAULT now(),
  deleted_at   timestamptz,
  CONSTRAINT account_pkey PRIMARY KEY (id),
  CONSTRAINT account_dieza_uid_key UNIQUE (dieza_uid)
);
COMMENT ON COLUMN account.dieza_uid IS 'UID dieza.net (единый вход); NULL для Apple/Telegram/почты';

CREATE TABLE account_identity (
  account_id     bigint      NOT NULL REFERENCES account(id) ON DELETE CASCADE,
  provider       text        NOT NULL,
  subject        text        NOT NULL,
  email          text,
  email_verified boolean     NOT NULL DEFAULT false,
  created_at     timestamptz NOT NULL DEFAULT now(),
  last_login     timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT account_identity_pkey PRIMARY KEY (provider, subject),
  CONSTRAINT account_identity_account_provider_key UNIQUE (account_id, provider),
  CONSTRAINT account_identity_subject_check CHECK (subject <> '')
);
COMMENT ON TABLE account_identity IS 'Идентичность внешнего входа: (provider, subject) → account';
COMMENT ON COLUMN account_identity.provider IS 'dieza | telegram | apple | email';
COMMENT ON COLUMN account_identity.subject IS 'dieza/telegram — десятичный id, apple — sub из id_token, email — адрес';
COMMENT ON COLUMN account_identity.email IS 'Почта от провайдера; ключом входа не является, нужна для склейки по подтверждённой почте';

CREATE TABLE entitlement (
  id          bigserial,
  account_id  bigint NOT NULL REFERENCES account(id),
  source      text NOT NULL,
  external_id text,
  valid_from  timestamptz NOT NULL DEFAULT now(),
  valid_until timestamptz NOT NULL,
  note        text,
  CONSTRAINT entitlement_pkey PRIMARY KEY (id),
  CONSTRAINT entitlement_source_external_id_account_id_key UNIQUE (source, external_id, account_id),
  CONSTRAINT entitlement_source_check CHECK (source IN ('stripe','appstore','grant','promo'))
);
CREATE INDEX entitlement_account_id_valid_until_idx ON entitlement (account_id, valid_until);
COMMENT ON COLUMN entitlement.external_id IS 'Внешний идентификатор права (Stripe ID, App Store original_transaction_id, код промо или admin_grant; не FK)';

CREATE TABLE promo_code (
  code       text,
  days       int NOT NULL,
  max_uses   int,
  used       int NOT NULL DEFAULT 0,
  active     boolean NOT NULL DEFAULT true,
  note       text,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT promo_code_pkey PRIMARY KEY (code)
);

CREATE TABLE promo_redemption (
  code       text NOT NULL REFERENCES promo_code(code),
  account_id bigint NOT NULL REFERENCES account(id) ON DELETE CASCADE,
  at         timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT promo_redemption_pkey PRIMARY KEY (code, account_id)
);

CREATE TABLE api_token (
  token_hash bytea,
  account_id bigint NOT NULL REFERENCES account(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  last_used  timestamptz,
  CONSTRAINT api_token_pkey PRIMARY KEY (token_hash)
);

CREATE TABLE piece (
  id          bigserial,
  title       text NOT NULL,
  doc_type    text NOT NULL,
  origin      text NOT NULL,
  license     text NOT NULL,
  truth_path  text,
  truth_level text NOT NULL,
  split       text NOT NULL,
  CONSTRAINT piece_pkey PRIMARY KEY (id),
  CONSTRAINT piece_title_origin_key UNIQUE (title, origin),
  CONSTRAINT piece_truth_level_check CHECK (truth_level IN ('gold','silver','pseudo','none')),
  CONSTRAINT piece_split_check CHECK (split IN ('train','val','test'))
);
CREATE INDEX piece_doc_type_split_idx ON piece (doc_type, split);
CREATE INDEX piece_truth_level_idx ON piece (truth_level);

CREATE TABLE sample (
  id         bigserial,
  piece_id   bigint NOT NULL REFERENCES piece(id),
  kind       text NOT NULL,
  image_path text NOT NULL,
  truth      jsonb,
  render     jsonb,
  sha256     bytea NOT NULL,
  CONSTRAINT sample_pkey PRIMARY KEY (id),
  CONSTRAINT sample_sha256_key UNIQUE (sha256)
);
CREATE INDEX sample_piece_id_idx ON sample (piece_id);
CREATE INDEX sample_kind_idx ON sample (kind);

CREATE TABLE dataset (
  id              bigserial,
  name            text NOT NULL,
  version         int NOT NULL,
  manifest_sha256 bytea NOT NULL,
  n_samples       int NOT NULL,
  created_at      timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT dataset_pkey PRIMARY KEY (id),
  CONSTRAINT dataset_name_version_key UNIQUE (name, version)
);
COMMENT ON TABLE dataset IS 'Задел на будущее: реестр версий обучающих датасетов (пока не используется кодом)';

CREATE TABLE model (
  id         bigserial,
  name       text NOT NULL,
  version    int NOT NULL,
  file_path  text NOT NULL,
  sha256     bytea NOT NULL,
  git_commit text NOT NULL,
  dataset_id bigint REFERENCES dataset(id),
  config     jsonb NOT NULL,
  status     text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT model_pkey PRIMARY KEY (id),
  CONSTRAINT model_name_version_key UNIQUE (name, version),
  CONSTRAINT model_status_check CHECK (status IN ('candidate','production','retired'))
);
CREATE INDEX model_status_idx ON model (status);
COMMENT ON TABLE model IS 'Задел на будущее: реестр ML-моделей (пока не используется кодом)';

CREATE TABLE model_set (
  id          bigserial,
  models      bigint[] NOT NULL,
  deployed_at timestamptz,
  CONSTRAINT model_set_pkey PRIMARY KEY (id)
);
COMMENT ON TABLE model_set IS 'Задел на будущее: набор моделей для инференса (пока не заполняется кодом)';

CREATE TABLE eval_result (
  model_set_id bigint NOT NULL REFERENCES model_set(id),
  benchmark    text NOT NULL,
  metric       text NOT NULL,
  value        double precision NOT NULL,
  n            int NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT eval_result_pkey PRIMARY KEY (model_set_id, benchmark, metric)
);
COMMENT ON TABLE eval_result IS 'Задел на будущее: метрики оценки model_set (пока не используется кодом)';

CREATE TABLE score (
  id            uuid DEFAULT gen_random_uuid(),
  account_id    bigint NOT NULL REFERENCES account(id),
  title         text NOT NULL,
  source_path   text NOT NULL,
  source_sha256 bytea NOT NULL,
  page_count    int NOT NULL,
  train_consent boolean NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  deleted_at    timestamptz,
  composer      text,
  lyricist      text,
  tempo         text,
  CONSTRAINT score_pkey PRIMARY KEY (id)
);
CREATE INDEX score_account_id_created_at_idx ON score (account_id, created_at DESC);
CREATE INDEX score_source_sha256_idx ON score (source_sha256);

CREATE TABLE run (
  id                 bigserial,
  score_id           uuid NOT NULL REFERENCES score(id) ON DELETE CASCADE,
  status             text NOT NULL,
  pages              int[] NOT NULL,
  engine_version     text NOT NULL,
  model_set_id       bigint REFERENCES model_set(id),
  passport           jsonb,
  passport_confirmed jsonb,
  progress           smallint NOT NULL DEFAULT 0,
  error              text,
  locked_by          text,
  locked_at          timestamptz,
  queued_at          timestamptz NOT NULL DEFAULT now(),
  started_at         timestamptz,
  finished_at        timestamptz,
  engine             text NOT NULL DEFAULT 'go',
  CONSTRAINT run_pkey PRIMARY KEY (id),
  CONSTRAINT run_status_check CHECK (status IN ('queued','running','confirm','done','error','canceled'))
);
CREATE INDEX run_queue ON run (queued_at) WHERE status = 'queued';
CREATE INDEX run_running_locked_at_idx ON run (locked_at) WHERE status = 'running';
CREATE INDEX run_score_id_id_idx ON run (score_id, id DESC);
COMMENT ON COLUMN run.model_set_id IS 'Задел на будущее (FK на model_set.id; пока всегда NULL)';

CREATE TABLE run_page (
  run_id       bigint NOT NULL REFERENCES run(id) ON DELETE CASCADE,
  page         int NOT NULL,
  status       text NOT NULL,
  measures     int,
  bad_measures int,
  notes        int,
  seconds      real,
  warnings     jsonb,
  CONSTRAINT run_page_pkey PRIMARY KEY (run_id, page)
);
COMMENT ON COLUMN run_page.bad_measures IS 'Устаревшее неиспользуемое поле (движок передаёт 0; замечания пишутся в warnings)';

CREATE TABLE export (
  id     bigserial,
  run_id bigint NOT NULL REFERENCES run(id) ON DELETE CASCADE,
  kind   text NOT NULL,
  path   text NOT NULL,
  sha256 bytea NOT NULL,
  CONSTRAINT export_pkey PRIMARY KEY (id)
);
CREATE INDEX export_run_id_idx ON export (run_id);

CREATE TABLE correction (
  id         bigserial,
  run_id     bigint NOT NULL REFERENCES run(id) ON DELETE CASCADE,
  account_id bigint NOT NULL REFERENCES account(id),
  page       int,
  system     int,
  measure    int,
  staff      int,
  kind       text NOT NULL,
  before     jsonb NOT NULL,
  after      jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT correction_pkey PRIMARY KEY (id)
);
CREATE INDEX correction_run_id_account_id_idx ON correction (run_id, account_id);
CREATE INDEX correction_kind_idx ON correction (kind) WHERE kind IS NOT NULL;
COMMENT ON TABLE correction IS 'Задел на будущее: пользовательские правки для дообучения (пока не используется кодом)';

CREATE TABLE audit_log (
  id          bigserial,
  account_id  bigint REFERENCES account(id),
  action      text NOT NULL,
  target_type text,
  target_id   text,
  details     jsonb,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT audit_log_pkey PRIMARY KEY (id)
);
CREATE INDEX audit_log_account_id_created_at_idx ON audit_log (account_id, created_at DESC);
CREATE INDEX audit_log_action_idx ON audit_log (action);
COMMENT ON COLUMN audit_log.target_id IS 'Полиморфный внешний идентификатор объекта (UUID score, id run и др. по target_type; не FK)';

CREATE TABLE support_message (
  id         bigserial,
  contact    text NOT NULL,
  message    text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT support_message_pkey PRIMARY KEY (id)
);

CREATE TABLE edit (
  id            text,
  run_id        bigint NOT NULL REFERENCES run(id) ON DELETE CASCADE,
  source        text NOT NULL,
  source_sha256 bytea NOT NULL,
  sha256        bytea NOT NULL,
  path          text,
  change        text NOT NULL,
  note_id       text NOT NULL,
  pitch         text NOT NULL,
  number        int NOT NULL DEFAULT 1,
  created_at    timestamptz NOT NULL DEFAULT now(),
  finished_at   timestamptz,
  CONSTRAINT edit_pkey PRIMARY KEY (id)
);
CREATE INDEX edit_run_id_idx ON edit (run_id);
COMMENT ON COLUMN edit.note_id IS 'Внешний идентификатор ноты внутри MusicXML-документа (не FK)';

CREATE TABLE saved_result (
  score_id    uuid REFERENCES score(id) ON DELETE CASCADE,
  export_id   bigint NOT NULL REFERENCES export(id) ON DELETE CASCADE,
  saved_at    timestamptz NOT NULL DEFAULT now(),
  finished_at timestamptz,
  CONSTRAINT saved_result_pkey PRIMARY KEY (score_id)
);

CREATE TABLE stripe_subscription (
  account_id             bigint REFERENCES account(id),
  stripe_subscription_id text NOT NULL,
  status                 text NOT NULL,
  current_period_end     timestamptz,
  updated_at             timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT stripe_subscription_pkey PRIMARY KEY (account_id)
);
CREATE INDEX stripe_subscription_sub_idx ON stripe_subscription (stripe_subscription_id);
COMMENT ON COLUMN stripe_subscription.stripe_subscription_id IS 'Внешний идентификатор подписки Stripe (не FK)';

CREATE TABLE appstore_receipt (
  account_id              bigint NOT NULL REFERENCES account(id),
  original_transaction_id text,
  CONSTRAINT appstore_receipt_pkey PRIMARY KEY (original_transaction_id)
);
CREATE INDEX appstore_receipt_account_idx ON appstore_receipt (account_id);
COMMENT ON COLUMN appstore_receipt.original_transaction_id IS 'Внешний идентификатор транзакции Apple App Store (PK таблицы, не FK)';

CREATE TABLE data_migration (
  name       text,
  checksum   text NOT NULL,
  applied_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT data_migration_pkey PRIMARY KEY (name)
);
COMMENT ON TABLE data_migration IS 'Одноразовые data-миграции: data/*.sql, применяются deploy/ci/data-migrate.sh';
