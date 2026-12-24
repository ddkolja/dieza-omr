# Atlas: желаемая схема OMR. Единственный источник истины для схемы public.
# Цепочка migrations/001-008 заморожена как история; новые изменения — только здесь.
# Применение: deploy/atlas-schema.sh apply (на проде — только через ci-deploy.sh).

schema "public" {
}

table "account" {
  schema = schema.public
  column "id" {
    null = false
    type = bigserial
  }
  column "dieza_uid" {
    null    = true
    type    = bigint
    comment = "UID dieza.net (единый вход); NULL для Apple/Telegram/почты"
  }
  column "display_name" {
    null = true
    type = text
  }
  column "is_admin" {
    null    = false
    type    = boolean
    default = false
  }
  column "created_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  column "deleted_at" {
    null = true
    type = timestamptz
  }
  primary_key {
    columns = [column.id]
  }
  unique "account_dieza_uid_key" {
    columns = [column.dieza_uid]
  }
}

table "account_identity" {
  schema = schema.public
  column "account_id" {
    null = false
    type = bigint
  }
  column "provider" {
    null    = false
    type    = text
    comment = "dieza | telegram | apple | email"
  }
  column "subject" {
    null    = false
    type    = text
    comment = "dieza/telegram — десятичный id, apple — sub из id_token, email — адрес"
  }
  column "email" {
    null    = true
    type    = text
    comment = "Почта от провайдера; ключом входа не является, нужна для склейки по подтверждённой почте"
  }
  column "email_verified" {
    null    = false
    type    = boolean
    default = false
  }
  column "created_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  column "last_login" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  primary_key {
    columns = [column.provider, column.subject]
  }
  foreign_key "account_identity_account_id_fkey" {
    columns     = [column.account_id]
    ref_columns = [table.account.column.id]
    on_delete   = CASCADE
  }
  unique "account_identity_account_provider_key" {
    columns = [column.account_id, column.provider]
  }
  check "account_identity_subject_check" {
    expr = "subject <> ''::text"
  }
  comment = "Идентичность внешнего входа: (provider, subject) → account"
}

table "entitlement" {
  schema = schema.public
  column "id" {
    null = false
    type = bigserial
  }
  column "account_id" {
    null = false
    type = bigint
  }
  column "source" {
    null = false
    type = text
  }
  column "external_id" {
    null    = true
    type    = text
    comment = "Внешний идентификатор права (Stripe ID, App Store original_transaction_id, код промо или admin_grant; не FK)"
  }
  column "valid_from" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  column "valid_until" {
    null = false
    type = timestamptz
  }
  column "note" {
    null = true
    type = text
  }
  primary_key {
    columns = [column.id]
  }
  foreign_key "entitlement_account_id_fkey" {
    columns     = [column.account_id]
    ref_columns = [table.account.column.id]
  }
  unique "entitlement_source_external_id_account_id_key" {
    columns = [column.source, column.external_id, column.account_id]
  }
  index "entitlement_account_id_valid_until_idx" {
    columns = [column.account_id, column.valid_until]
  }
  check "entitlement_source_check" {
    expr = "source = ANY (ARRAY['stripe'::text, 'appstore'::text, 'grant'::text, 'promo'::text])"
  }
}

table "promo_code" {
  schema = schema.public
  column "code" {
    null = false
    type = text
  }
  column "days" {
    null = false
    type = int
  }
  column "max_uses" {
    null = true
    type = int
  }
  column "used" {
    null    = false
    type    = int
    default = 0
  }
  column "active" {
    null    = false
    type    = boolean
    default = true
  }
  column "note" {
    null = true
    type = text
  }
  column "created_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  primary_key {
    columns = [column.code]
  }
}

table "promo_redemption" {
  schema = schema.public
  column "code" {
    null = false
    type = text
  }
  column "account_id" {
    null = false
    type = bigint
  }
  column "at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  primary_key {
    columns = [column.code, column.account_id]
  }
  foreign_key "promo_redemption_code_fkey" {
    columns     = [column.code]
    ref_columns = [table.promo_code.column.code]
  }
  foreign_key "promo_redemption_account_id_fkey" {
    columns     = [column.account_id]
    ref_columns = [table.account.column.id]
    on_delete   = CASCADE
  }
}

table "api_token" {
  schema = schema.public
  column "token_hash" {
    null = false
    type = bytea
  }
  column "account_id" {
    null = false
    type = bigint
  }
  column "created_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  column "last_used" {
    null = true
    type = timestamptz
  }
  primary_key {
    columns = [column.token_hash]
  }
  foreign_key "api_token_account_id_fkey" {
    columns     = [column.account_id]
    ref_columns = [table.account.column.id]
  }
}

table "piece" {
  schema = schema.public
  column "id" {
    null = false
    type = bigserial
  }
  column "title" {
    null = false
    type = text
  }
  column "doc_type" {
    null = false
    type = text
  }
  column "origin" {
    null = false
    type = text
  }
  column "license" {
    null = false
    type = text
  }
  column "truth_path" {
    null = true
    type = text
  }
  column "truth_level" {
    null = false
    type = text
  }
  column "split" {
    null = false
    type = text
  }
  primary_key {
    columns = [column.id]
  }
  unique "piece_title_origin_key" {
    columns = [column.title, column.origin]
  }
  index "piece_doc_type_split_idx" {
    columns = [column.doc_type, column.split]
  }
  index "piece_truth_level_idx" {
    columns = [column.truth_level]
  }
  check "piece_truth_level_check" {
    expr = "truth_level = ANY (ARRAY['gold'::text, 'silver'::text, 'pseudo'::text, 'none'::text])"
  }
  check "piece_split_check" {
    expr = "split = ANY (ARRAY['train'::text, 'val'::text, 'test'::text])"
  }
}

table "sample" {
  schema = schema.public
  column "id" {
    null = false
    type = bigserial
  }
  column "piece_id" {
    null = false
    type = bigint
  }
  column "kind" {
    null = false
    type = text
  }
  column "image_path" {
    null = false
    type = text
  }
  column "truth" {
    null = true
    type = jsonb
  }
  column "render" {
    null = true
    type = jsonb
  }
  column "sha256" {
    null = false
    type = bytea
  }
  primary_key {
    columns = [column.id]
  }
  foreign_key "sample_piece_id_fkey" {
    columns     = [column.piece_id]
    ref_columns = [table.piece.column.id]
  }
  unique "sample_sha256_key" {
    columns = [column.sha256]
  }
  index "sample_piece_id_idx" {
    columns = [column.piece_id]
  }
  index "sample_kind_idx" {
    columns = [column.kind]
  }
}

table "dataset" {
  schema = schema.public
  column "id" {
    null = false
    type = bigserial
  }
  column "name" {
    null = false
    type = text
  }
  column "version" {
    null = false
    type = int
  }
  column "manifest_sha256" {
    null = false
    type = bytea
  }
  column "n_samples" {
    null = false
    type = int
  }
  column "created_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  primary_key {
    columns = [column.id]
  }
  unique "dataset_name_version_key" {
    columns = [column.name, column.version]
  }
  comment = "Задел на будущее: реестр версий обучающих датасетов (пока не используется кодом)"
}

table "model" {
  schema = schema.public
  column "id" {
    null = false
    type = bigserial
  }
  column "name" {
    null = false
    type = text
  }
  column "version" {
    null = false
    type = int
  }
  column "file_path" {
    null = false
    type = text
  }
  column "sha256" {
    null = false
    type = bytea
  }
  column "git_commit" {
    null = false
    type = text
  }
  column "dataset_id" {
    null = true
    type = bigint
  }
  column "config" {
    null = false
    type = jsonb
  }
  column "status" {
    null = false
    type = text
  }
  column "created_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  primary_key {
    columns = [column.id]
  }
  foreign_key "model_dataset_id_fkey" {
    columns     = [column.dataset_id]
    ref_columns = [table.dataset.column.id]
  }
  unique "model_name_version_key" {
    columns = [column.name, column.version]
  }
  index "model_status_idx" {
    columns = [column.status]
  }
  check "model_status_check" {
    expr = "status = ANY (ARRAY['candidate'::text, 'production'::text, 'retired'::text])"
  }
  comment = "Задел на будущее: реестр ML-моделей (пока не используется кодом)"
}

table "model_set" {
  schema = schema.public
  column "id" {
    null = false
    type = bigserial
  }
  column "models" {
    null = false
    type = sql("bigint[]")
  }
  column "deployed_at" {
    null = true
    type = timestamptz
  }
  primary_key {
    columns = [column.id]
  }
  comment = "Задел на будущее: набор моделей для инференса (пока не заполняется кодом)"
}

table "eval_result" {
  schema = schema.public
  column "model_set_id" {
    null = false
    type = bigint
  }
  column "benchmark" {
    null = false
    type = text
  }
  column "metric" {
    null = false
    type = text
  }
  column "value" {
    null = false
    type = float8
  }
  column "n" {
    null = false
    type = int
  }
  column "created_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  primary_key {
    columns = [column.model_set_id, column.benchmark, column.metric]
  }
  foreign_key "eval_result_model_set_id_fkey" {
    columns     = [column.model_set_id]
    ref_columns = [table.model_set.column.id]
  }
  comment = "Задел на будущее: метрики оценки model_set (пока не используется кодом)"
}

table "score" {
  schema = schema.public
  column "id" {
    null    = false
    type    = uuid
    default = sql("gen_random_uuid()")
  }
  column "account_id" {
    null = false
    type = bigint
  }
  column "title" {
    null = false
    type = text
  }
  column "source_path" {
    null = false
    type = text
  }
  column "source_sha256" {
    null = false
    type = bytea
  }
  column "page_count" {
    null = false
    type = int
  }
  column "train_consent" {
    null = false
    type = boolean
  }
  column "created_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  column "deleted_at" {
    null = true
    type = timestamptz
  }
  column "composer" {
    null = true
    type = text
  }
  column "lyricist" {
    null = true
    type = text
  }
  column "tempo" {
    null = true
    type = text
  }
  primary_key {
    columns = [column.id]
  }
  foreign_key "score_account_id_fkey" {
    columns     = [column.account_id]
    ref_columns = [table.account.column.id]
  }
  index "score_account_id_created_at_idx" {
    on {
      column = column.account_id
    }
    on {
      column = column.created_at
      desc   = true
    }
  }
  index "score_source_sha256_idx" {
    columns = [column.source_sha256]
  }
}

table "run" {
  schema = schema.public
  column "id" {
    null = false
    type = bigserial
  }
  column "score_id" {
    null = false
    type = uuid
  }
  column "status" {
    null = false
    type = text
  }
  column "pages" {
    null = false
    type = sql("int[]")
  }
  column "engine_version" {
    null = false
    type = text
  }
  column "model_set_id" {
    null    = true
    type    = bigint
    comment = "Задел на будущее (FK на model_set.id; пока всегда NULL)"
  }
  column "passport" {
    null = true
    type = jsonb
  }
  column "passport_confirmed" {
    null = true
    type = jsonb
  }
  column "progress" {
    null    = false
    type    = smallint
    default = 0
  }
  column "error" {
    null = true
    type = text
  }
  column "locked_by" {
    null = true
    type = text
  }
  column "locked_at" {
    null = true
    type = timestamptz
  }
  column "queued_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  column "started_at" {
    null = true
    type = timestamptz
  }
  column "finished_at" {
    null = true
    type = timestamptz
  }
  column "engine" {
    null    = false
    type    = text
    default = "go"
  }
  primary_key {
    columns = [column.id]
  }
  foreign_key "run_score_id_fkey" {
    columns     = [column.score_id]
    ref_columns = [table.score.column.id]
    on_delete   = CASCADE
  }
  foreign_key "run_model_set_id_fkey" {
    columns     = [column.model_set_id]
    ref_columns = [table.model_set.column.id]
  }
  index "run_queue" {
    columns = [column.queued_at]
    where   = "status = 'queued'"
  }
  index "run_running_locked_at_idx" {
    columns = [column.locked_at]
    where   = "status = 'running'"
  }
  index "run_score_id_id_idx" {
    on {
      column = column.score_id
    }
    on {
      column = column.id
      desc   = true
    }
  }
  check "run_status_check" {
    expr = "status = ANY (ARRAY['queued'::text, 'running'::text, 'confirm'::text, 'done'::text, 'error'::text, 'canceled'::text])"
  }
}

table "run_page" {
  schema = schema.public
  column "run_id" {
    null = false
    type = bigint
  }
  column "page" {
    null = false
    type = int
  }
  column "status" {
    null = false
    type = text
  }
  column "measures" {
    null = true
    type = int
  }
  column "bad_measures" {
    null    = true
    type    = int
    comment = "Устаревшее неиспользуемое поле (движок передаёт 0; замечания пишутся в warnings)"
  }
  column "notes" {
    null = true
    type = int
  }
  column "seconds" {
    null = true
    type = real
  }
  column "warnings" {
    null = true
    type = jsonb
  }
  primary_key {
    columns = [column.run_id, column.page]
  }
  foreign_key "run_page_run_id_fkey" {
    columns     = [column.run_id]
    ref_columns = [table.run.column.id]
    on_delete   = CASCADE
  }
}

table "export" {
  schema = schema.public
  column "id" {
    null = false
    type = bigserial
  }
  column "run_id" {
    null = false
    type = bigint
  }
  column "kind" {
    null = false
    type = text
  }
  column "path" {
    null = false
    type = text
  }
  column "sha256" {
    null = false
    type = bytea
  }
  primary_key {
    columns = [column.id]
  }
  foreign_key "export_run_id_fkey" {
    columns     = [column.run_id]
    ref_columns = [table.run.column.id]
    on_delete   = CASCADE
  }
  index "export_run_id_idx" {
    columns = [column.run_id]
  }
}

table "correction" {
  schema = schema.public
  column "id" {
    null = false
    type = bigserial
  }
  column "run_id" {
    null = false
    type = bigint
  }
  column "account_id" {
    null = false
    type = bigint
  }
  column "page" {
    null = true
    type = int
  }
  column "system" {
    null = true
    type = int
  }
  column "measure" {
    null = true
    type = int
  }
  column "staff" {
    null = true
    type = int
  }
  column "kind" {
    null = false
    type = text
  }
  column "before" {
    null = false
    type = jsonb
  }
  column "after" {
    null = false
    type = jsonb
  }
  column "created_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  primary_key {
    columns = [column.id]
  }
  foreign_key "correction_run_id_fkey" {
    columns     = [column.run_id]
    ref_columns = [table.run.column.id]
    on_delete   = CASCADE
  }
  foreign_key "correction_account_id_fkey" {
    columns     = [column.account_id]
    ref_columns = [table.account.column.id]
  }
  index "correction_run_id_account_id_idx" {
    columns = [column.run_id, column.account_id]
  }
  index "correction_kind_idx" {
    columns = [column.kind]
    where   = "kind IS NOT NULL"
  }
  comment = "Задел на будущее: пользовательские правки для дообучения (пока не используется кодом)"
}

table "audit_log" {
  schema = schema.public
  column "id" {
    null = false
    type = bigserial
  }
  column "account_id" {
    null = true
    type = bigint
  }
  column "action" {
    null = false
    type = text
  }
  column "target_type" {
    null = true
    type = text
  }
  column "target_id" {
    null    = true
    type    = text
    comment = "Полиморфный внешний идентификатор объекта (UUID score, id run и др. по target_type; не FK)"
  }
  column "details" {
    null = true
    type = jsonb
  }
  column "created_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  primary_key {
    columns = [column.id]
  }
  foreign_key "audit_log_account_id_fkey" {
    columns     = [column.account_id]
    ref_columns = [table.account.column.id]
  }
  index "audit_log_account_id_created_at_idx" {
    on {
      column = column.account_id
    }
    on {
      column = column.created_at
      desc   = true
    }
  }
  index "audit_log_action_idx" {
    columns = [column.action]
  }
}

table "support_message" {
  schema = schema.public
  column "id" {
    null = false
    type = bigserial
  }
  column "contact" {
    null = false
    type = text
  }
  column "message" {
    null = false
    type = text
  }
  column "created_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  primary_key {
    columns = [column.id]
  }
}

table "edit" {
  schema = schema.public
  column "id" {
    null = false
    type = text
  }
  column "run_id" {
    null = false
    type = bigint
  }
  column "source" {
    null = false
    type = text
  }
  column "source_sha256" {
    null = false
    type = bytea
  }
  column "sha256" {
    null = false
    type = bytea
  }
  column "path" {
    null = true
    type = text
  }
  column "change" {
    null = false
    type = text
  }
  column "note_id" {
    null    = false
    type    = text
    comment = "Внешний идентификатор ноты внутри MusicXML-документа (не FK)"
  }
  column "pitch" {
    null = false
    type = text
  }
  column "number" {
    null    = false
    type    = int
    default = 1
  }
  column "created_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  column "finished_at" {
    null = true
    type = timestamptz
  }
  primary_key {
    columns = [column.id]
  }
  foreign_key "edit_run_id_fkey" {
    columns     = [column.run_id]
    ref_columns = [table.run.column.id]
    on_delete   = CASCADE
  }
  index "edit_run_id_idx" {
    columns = [column.run_id]
  }
}

table "saved_result" {
  schema = schema.public
  column "score_id" {
    null = false
    type = uuid
  }
  column "export_id" {
    null = false
    type = bigint
  }
  column "saved_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  column "finished_at" {
    null = true
    type = timestamptz
  }
  primary_key {
    columns = [column.score_id]
  }
  foreign_key "saved_result_score_id_fkey" {
    columns     = [column.score_id]
    ref_columns = [table.score.column.id]
    on_delete   = CASCADE
  }
  foreign_key "saved_result_export_id_fkey" {
    columns     = [column.export_id]
    ref_columns = [table.export.column.id]
    on_delete   = CASCADE
  }
}

table "stripe_subscription" {
  schema = schema.public
  column "account_id" {
    null = false
    type = bigint
  }
  column "stripe_subscription_id" {
    null    = false
    type    = text
    comment = "Внешний идентификатор подписки Stripe (не FK)"
  }
  column "status" {
    null = false
    type = text
  }
  column "current_period_end" {
    null = true
    type = timestamptz
  }
  column "updated_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  primary_key {
    columns = [column.account_id]
  }
  foreign_key "stripe_subscription_account_id_fkey" {
    columns     = [column.account_id]
    ref_columns = [table.account.column.id]
  }
  index "stripe_subscription_sub_idx" {
    columns = [column.stripe_subscription_id]
  }
}

table "appstore_receipt" {
  schema = schema.public
  column "account_id" {
    null = false
    type = bigint
  }
  column "original_transaction_id" {
    null    = false
    type    = text
    comment = "Внешний идентификатор транзакции Apple App Store (PK таблицы, не FK)"
  }
  primary_key {
    columns = [column.original_transaction_id]
  }
  foreign_key "appstore_receipt_account_id_fkey" {
    columns     = [column.account_id]
    ref_columns = [table.account.column.id]
  }
  index "appstore_receipt_account_idx" {
    columns = [column.account_id]
  }
}

table "data_migration" {
  schema = schema.public
  column "name" {
    null = false
    type = text
  }
  column "checksum" {
    null = false
    type = text
  }
  column "applied_at" {
    null    = false
    type    = timestamptz
    default = sql("now()")
  }
  primary_key {
    columns = [column.name]
  }
  comment = "Одноразовые data-миграции: data/*.sql, применяются deploy/ci/data-migrate.sh"
}
