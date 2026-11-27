-- Таблица правок (редактор нот)
CREATE TABLE edit (
    id TEXT PRIMARY KEY,
    run_id BIGINT NOT NULL REFERENCES run(id) ON DELETE CASCADE,
    source TEXT NOT NULL,
    source_sha256 BYTEA NOT NULL,
    sha256 BYTEA NOT NULL,
    path TEXT,
    change TEXT NOT NULL,
    note_id TEXT NOT NULL,
    pitch TEXT NOT NULL,
    number INT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ
);

CREATE INDEX edit_run_id_idx ON edit(run_id);

-- Сохранённый результат (saved)
CREATE TABLE saved_result (
    score_id UUID PRIMARY KEY REFERENCES score(id) ON DELETE CASCADE,
    export_id BIGINT NOT NULL REFERENCES export(id) ON DELETE CASCADE,
    saved_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ
);
