#!/bin/sh
# Only this reviewed manifest is executable; add new migrations here deliberately.
set -eu
fail() { printf '%s\n' "$*" >&2; exit 1; }
mode=${1:-} through=${2:-}
case $mode:$through in apply:|status:|check:|baseline:001|baseline:002|baseline:003) ;; *) fail 'usage: migrate.sh status|check|apply or migrate.sh baseline 001|002|003 (requires OMR_DATABASE_URL)' ;; esac
: "${OMR_DATABASE_URL:?set the explicit target PostgreSQL connection}"
# Bundled in deploy/ in the checkout, or beside migrations/ in a staged release.
cd "$(dirname "$0")"
[ -d migrations ] || cd ..
cd migrations
if command -v sha256sum >/dev/null; then hash() { sha256sum "$1"; }; else hash() { shasum -a 256 "$1"; }; fi
h1=$(hash 001_initial.sql); h2=$(hash 002_support_promo.sql); h3=$(hash 003_edit_table.sql)
# Build arguments: file and its complete table footprint, in order. Fixed input
# means neither filenames nor SQL values below come from the operator or DB.
set -- \
    001_initial.sql "${h1%% *}" 'account,entitlement,promo_code,api_token,piece,sample,dataset,model,model_set,eval_result,score,run,run_page,export,correction,audit_log' \
    002_support_promo.sql "${h2%% *}" 'support_message,promo_redemption' \
    003_edit_table.sql "${h3%% *}" 'edit,saved_result'
{
    if [ "$mode" = apply ] || [ "$mode" = baseline ]; then
        printf '%s\n' 'BEGIN;' "SET LOCAL lock_timeout = '5s';" 'SELECT pg_advisory_xact_lock(1816425558, 1);'
    else
        printf '%s\n' 'BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;'
    fi
    # Keep pg_get_* qualification consistent across operator and service roles.
    cat <<'SQL'
SET LOCAL search_path = public;
SELECT to_regclass('public.omr_schema_migrations') IS NOT NULL AS ledger \gset
SQL
    if [ "$mode" = apply ] || [ "$mode" = baseline ]; then
        cat <<'SQL'
\if :ledger
\else
CREATE TABLE public.omr_schema_migrations (
    filename text PRIMARY KEY, checksum text NOT NULL, fingerprint text NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT now()
);
\set ledger true
\endif
SQL
    fi
    cat <<'SQL'
\if :ledger
DO $$ BEGIN
    IF EXISTS (SELECT FROM public.omr_schema_migrations WHERE filename NOT IN
        ('001_initial.sql','002_support_promo.sql','003_edit_table.sql')) THEN
        RAISE EXCEPTION 'unrecognized migration in ledger; use the matching release tooling';
    END IF;
END $$;
\endif
\set gap false
SQL
    while [ "$#" != 0 ]; do
        migration=$1 checksum=$2 tables=$3; shift 3
        printf '\\set migration %s\n\\set checksum %s\n\\set tables %s\n' "$migration" "$checksum" "$tables"
        cat <<'SQL'
\set applied false
\if :ledger
SELECT EXISTS (SELECT FROM public.omr_schema_migrations WHERE filename = :'migration') AS applied \gset
\endif
\if :applied
    \if :gap
        DO $$ BEGIN RAISE EXCEPTION 'non-contiguous migration ledger'; END $$;
    \endif
\else
    \set gap true
\endif
SELECT count(c.oid) = 0 AS absent,
       count(*) FILTER (WHERE c.relkind = 'r') = count(*) AS complete
FROM unnest(string_to_array(:'tables',',')) AS t(name)
LEFT JOIN pg_class c ON c.relname = t.name AND c.relnamespace = 'public'::regnamespace \gset
SQL
        if [ "$mode" = apply ]; then
            cat <<'SQL'
\if :applied
\else
    \if :absent
SQL
            printf '\\echo applying %s\n\\ir %s\n' "$migration" "$migration"
            cat <<'SQL'
        \set complete true
        \set record true
    \else
        \echo Untracked objects for :migration
        DO $$ BEGIN RAISE EXCEPTION 'refusing existing tables; review schema before explicit baseline'; END $$;
    \endif
\endif
SQL
        elif [ "$mode" = baseline ] && [ "${migration%%_*}" -le "$through" ]; then
            cat <<'SQL'
\if :applied
\else
    \set record true
\endif
SQL
        fi
        cat <<'SQL'
\if :applied
    \set verify true
\elif :{?record}
    \set verify true
\else
    \set verify false
    \if :absent
        \echo pending :migration
    \else
        \echo untracked :migration
    \endif
\endif
\if :verify
    \if :complete
    \else
        DO $$ BEGIN RAISE EXCEPTION 'required migration tables missing or not ordinary tables'; END $$;
    \endif
    WITH tables AS (
        SELECT c.oid, c.relname FROM pg_class c
        WHERE c.relnamespace = 'public'::regnamespace
          AND c.relname = ANY(string_to_array(:'tables', ','))
    ), shape(entry) AS (
        SELECT jsonb_build_array(t.relname,'column',a.attnum,a.attname,
            format_type(a.atttypid,a.atttypmod),a.attnotnull,a.attidentity,a.attgenerated,
            pg_get_expr(d.adbin,d.adrelid))
        FROM tables t JOIN pg_attribute a ON a.attrelid=t.oid
        LEFT JOIN pg_attrdef d ON d.adrelid=t.oid AND d.adnum=a.attnum
        WHERE a.attnum > 0 AND NOT a.attisdropped
        UNION ALL
        SELECT jsonb_build_array(t.relname,'constraint',c.conname,c.convalidated,pg_get_constraintdef(c.oid))
        FROM tables t JOIN pg_constraint c ON c.conrelid=t.oid
        UNION ALL
        SELECT jsonb_build_array(t.relname,'index',i.indisvalid,pg_get_indexdef(i.indexrelid))
        FROM tables t JOIN pg_index i ON i.indrelid=t.oid
    )
    SELECT md5(string_agg(entry::text,E'\n' ORDER BY entry::text COLLATE "C")) AS fingerprint FROM shape \gset
    \if :{?record}
        INSERT INTO public.omr_schema_migrations(filename,checksum,fingerprint)
        VALUES (:'migration',:'checksum',:'fingerprint');
        \echo recorded :migration
        \unset record
        \set gap false
    \else
        SELECT EXISTS (SELECT FROM public.omr_schema_migrations WHERE filename=:'migration'
            AND checksum=:'checksum' AND fingerprint=:'fingerprint') AS matches \gset
        \if :matches
            \echo applied :migration
        \else
            \echo Checksum or schema drift for :migration
            DO $$ BEGIN RAISE EXCEPTION 'migration verification failed'; END $$;
        \endif
    \endif
\endif
SQL
    done
    if [ "$mode" = check ]; then
        cat <<'SQL'
\if :gap
DO $$ BEGIN RAISE EXCEPTION 'schema has pending or untracked migrations'; END $$;
\endif
SQL
    fi
    printf '%s\n' 'COMMIT;'
} | psql -X -q -w -v ON_ERROR_STOP=1 -d "$OMR_DATABASE_URL" -f -
