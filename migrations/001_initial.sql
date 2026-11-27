-- 001_initial.sql: начальная схема PostgreSQL для Dieza OMR
-- Создает все таблицы для аккаунтов, проектов, распознавания и обучения

-- Доступ и оплата ----------------------------------------------------------

CREATE TABLE account (
  id           bigserial PRIMARY KEY,
  dieza_uid    bigint UNIQUE NOT NULL,          -- пользователь единого входа dieza.net
  display_name text,
  is_admin     boolean NOT NULL DEFAULT false,
  created_at   timestamptz NOT NULL DEFAULT now(),
  deleted_at   timestamptz
);

CREATE TABLE entitlement (                       -- любое право на распознавание
  id          bigserial PRIMARY KEY,
  account_id  bigint NOT NULL REFERENCES account(id),
  source      text NOT NULL CHECK (source IN ('stripe','appstore','grant','promo')),
  external_id text,                              -- подписка Stripe, транзакция Apple, код
  valid_from  timestamptz NOT NULL DEFAULT now(),
  valid_until timestamptz NOT NULL,
  note        text,
  UNIQUE (source, external_id, account_id)
);
CREATE INDEX ON entitlement (account_id, valid_until);

CREATE TABLE promo_code (
  code      text PRIMARY KEY,
  days      int NOT NULL,
  max_uses  int,                                 -- NULL = без ограничения
  used      int NOT NULL DEFAULT 0,
  active    boolean NOT NULL DEFAULT true,
  note      text,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE api_token (                         -- вход приложения
  token_hash bytea PRIMARY KEY,
  account_id bigint NOT NULL REFERENCES account(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  last_used  timestamptz
);

-- Обучение (создаётся раньше run, потому что run ссылается на model_set) ----

CREATE TABLE piece (                             -- произведение: единица, по которой делится выборка
  id        bigserial PRIMARY KEY,
  title     text NOT NULL,
  doc_type  text NOT NULL,                       -- choir, vocal_score, piano, guitar, lead_sheet, manuscript…
  origin    text NOT NULL,                       -- own_typeset, openscore, user_upload, synthetic
  license   text NOT NULL,
  truth_path text,                               -- MusicXML-эталон, если есть
  truth_level text NOT NULL CHECK (truth_level IN ('gold','silver','pseudo','none')),
  split     text NOT NULL CHECK (split IN ('train','val','test')),
  UNIQUE (title, origin)
);
CREATE INDEX ON piece (doc_type, split);
CREATE INDEX ON piece (truth_level);

CREATE TABLE sample (                            -- одна обучающая картинка с ответом
  id        bigserial PRIMARY KEY,
  piece_id  bigint NOT NULL REFERENCES piece(id),
  kind      text NOT NULL,                       -- page_seg, measure_crop, line_crop, lyric_line
  image_path text NOT NULL,
  truth     jsonb,
  render    jsonb,                               -- шрифт, искажения — для синтетики
  sha256    bytea UNIQUE NOT NULL
);
CREATE INDEX ON sample (piece_id);
CREATE INDEX ON sample (kind);

CREATE TABLE dataset (                           -- замороженный список примеров
  id        bigserial PRIMARY KEY,
  name      text NOT NULL, version int NOT NULL,
  manifest_sha256 bytea NOT NULL,
  n_samples int NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (name, version)
);

CREATE TABLE model (
  id        bigserial PRIMARY KEY,
  name      text NOT NULL, version int NOT NULL, -- reader 7, segmenter 6…
  file_path text NOT NULL, sha256 bytea NOT NULL,
  git_commit text NOT NULL,
  dataset_id bigint REFERENCES dataset(id),
  config    jsonb NOT NULL,
  status    text NOT NULL CHECK (status IN ('candidate','production','retired')),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (name, version)
);
CREATE INDEX ON model (status);

CREATE TABLE model_set (                         -- набор моделей, который работает вместе на сайте
  id bigserial PRIMARY KEY,
  models bigint[] NOT NULL,
  deployed_at timestamptz
);

CREATE TABLE eval_result (                       -- оценка модели на замороженном наборе
  model_set_id bigint NOT NULL REFERENCES model_set(id),
  benchmark   text NOT NULL,                     -- choir, klavier, piano, guitar, manuscript, scan
  metric      text NOT NULL,                     -- note_f1, measure_exact, lyric_acc, bad_measure_rate
  value       double precision NOT NULL,
  n           int NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (model_set_id, benchmark, metric)
);

-- Проекты ------------------------------------------------------------------

CREATE TABLE score (                             -- одна загруженная партитура
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id  bigint NOT NULL REFERENCES account(id),
  title       text NOT NULL,
  source_path text NOT NULL,
  source_sha256 bytea NOT NULL,                  -- один и тот же файл не хранить дважды
  page_count  int NOT NULL,
  train_consent boolean NOT NULL,                -- можно ли учиться на этом файле
  created_at  timestamptz NOT NULL DEFAULT now(),
  deleted_at  timestamptz
);
CREATE INDEX ON score (account_id, created_at DESC);
CREATE INDEX ON score (source_sha256);

CREATE TABLE run (                               -- один запуск распознавания
  id          bigserial PRIMARY KEY,
  score_id    uuid NOT NULL REFERENCES score(id) ON DELETE CASCADE,
  status      text NOT NULL CHECK (status IN
              ('queued','running','confirm','done','error','canceled')),
  pages       int[] NOT NULL,
  engine_version text NOT NULL,                  -- версия кода
  model_set_id bigint REFERENCES model_set(id),  -- какими моделями читали
  passport    jsonb,                             -- что движок понял по первой странице
  passport_confirmed jsonb,                      -- что подтвердил пользователь
  progress    smallint NOT NULL DEFAULT 0,
  error       text,
  locked_by   text, locked_at timestamptz,       -- очередь задач
  queued_at   timestamptz NOT NULL DEFAULT now(),
  started_at  timestamptz, finished_at timestamptz
);
CREATE INDEX run_queue ON run (queued_at) WHERE status = 'queued';
CREATE INDEX ON run (score_id, id DESC);

CREATE TABLE run_page (
  run_id   bigint NOT NULL REFERENCES run(id) ON DELETE CASCADE,
  page     int NOT NULL,
  status   text NOT NULL,
  measures int, bad_measures int, notes int,
  seconds  real,
  warnings jsonb,
  PRIMARY KEY (run_id, page)
);

CREATE TABLE export (
  id      bigserial PRIMARY KEY,
  run_id  bigint NOT NULL REFERENCES run(id) ON DELETE CASCADE,
  kind    text NOT NULL,                         -- musicxml, mxl, nometer, bundle
  path    text NOT NULL,
  sha256  bytea NOT NULL
);
CREATE INDEX ON export (run_id);

CREATE TABLE correction (                        -- правка пользователя: топливо для обучения
  id         bigserial PRIMARY KEY,
  run_id     bigint NOT NULL REFERENCES run(id) ON DELETE CASCADE,
  account_id bigint NOT NULL REFERENCES account(id),
  page int, system int, measure int, staff int,
  kind       text NOT NULL,                      -- pitch, duration, lyric, passport, part
  before     jsonb NOT NULL,
  after      jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON correction (run_id, account_id);
CREATE INDEX ON correction (kind) WHERE kind IS NOT NULL;

-- Журнал действий ----------------------------------------------------------

CREATE TABLE audit_log (
  id          bigserial PRIMARY KEY,
  account_id  bigint REFERENCES account(id),
  action      text NOT NULL,                     -- login, upload, recognize, correct, pay, etc
  target_type text,                              -- score, run, promotion, etc
  target_id   text,
  details     jsonb,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON audit_log (account_id, created_at DESC);
CREATE INDEX ON audit_log (action);
