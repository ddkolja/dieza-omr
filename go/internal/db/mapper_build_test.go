package db

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-juicedev/juice"
	"github.com/go-juicedev/juice/driver"
)

func TestQueueAndSchemaMappersBuildSQL(t *testing.T) {
	rawCfg, err := queriesFS.ReadFile(juiceConfigPath)
	if err != nil {
		t.Fatalf("read juice config: %v", err)
	}
	fsys, err := buildQueryFS(rawCfg)
	if err != nil {
		t.Fatalf("build query fs: %v", err)
	}
	cfg, err := juice.NewXMLConfigurationWithFS(fsys, juiceConfigPath)
	if err != nil {
		t.Fatalf("parse xml configuration: %v", err)
	}

	t.Run("runs.reclaim_stale", func(t *testing.T) {
		stmt, err := cfg.Statement("runs.reclaim_stale")
		if err != nil {
			t.Fatalf("statement lookup: %v", err)
		}
		cutoff := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		sqlText, args, err := stmt.Build((driver.PostgresDriver{}).Translator(), juice.H{"cutoff": cutoff})
		if err != nil {
			t.Fatalf("build statement: %v", err)
		}
		for _, want := range []string{"UPDATE run", "status = 'queued'", "status = 'running'", "locked_at IS NOT NULL", "locked_at < $1"} {
			if !strings.Contains(sqlText, want) {
				t.Fatalf("built SQL %q missing %q", sqlText, want)
			}
		}
		if !reflect.DeepEqual(args, []any{cutoff}) {
			t.Fatalf("args = %#v, want [%v]", args, cutoff)
		}
	})

	t.Run("runs.dequeue", func(t *testing.T) {
		stmt, err := cfg.Statement("runs.dequeue")
		if err != nil {
			t.Fatalf("statement lookup: %v", err)
		}
		sqlText, args, err := stmt.Build((driver.PostgresDriver{}).Translator(), juice.H{"worker": "node-1-42"})
		if err != nil {
			t.Fatalf("build statement: %v", err)
		}
		for _, want := range []string{"WHERE status = 'queued'", "ORDER BY queued_at", "FOR UPDATE SKIP LOCKED"} {
			if !strings.Contains(sqlText, want) {
				t.Fatalf("built SQL %q missing %q", sqlText, want)
			}
		}
		if !reflect.DeepEqual(args, []any{"node-1-42"}) {
			t.Fatalf("args = %#v, want [node-1-42]", args)
		}
	})

	t.Run("scores.export_path_by_index latest run", func(t *testing.T) {
		stmt, err := cfg.Statement("scores.export_path_by_index")
		if err != nil {
			t.Fatalf("statement lookup: %v", err)
		}
		sqlText, args, err := stmt.Build((driver.PostgresDriver{}).Translator(), juice.H{"score": "sid", "account": int64(7), "run_id": nil, "index": 0})
		if err != nil {
			t.Fatalf("build statement: %v", err)
		}
		if !strings.Contains(sqlText, "WITH target_run AS") || strings.Contains(sqlText, "r.id = $") {
			t.Fatalf("unexpected SQL for nil run_id: %q", sqlText)
		}
		if !reflect.DeepEqual(args, []any{"sid", int64(7), 0}) {
			t.Fatalf("args = %#v, want [sid 7 0]", args)
		}
	})

	t.Run("scores.export_path_by_index explicit run_id", func(t *testing.T) {
		stmt, err := cfg.Statement("scores.export_path_by_index")
		if err != nil {
			t.Fatalf("statement lookup: %v", err)
		}
		sqlText, args, err := stmt.Build((driver.PostgresDriver{}).Translator(), juice.H{"score": "sid", "account": int64(7), "run_id": int64(99), "index": 1})
		if err != nil {
			t.Fatalf("build statement: %v", err)
		}
		if !strings.Contains(sqlText, "AND r.id = $3") {
			t.Fatalf("expected run_id filter in SQL: %q", sqlText)
		}
		if !reflect.DeepEqual(args, []any{"sid", int64(7), int64(99), 1}) {
			t.Fatalf("args = %#v, want [sid 7 99 1]", args)
		}
	})

	t.Run("dataset.find_orphans", func(t *testing.T) {
		stmt, err := cfg.Statement("dataset.find_orphans")
		if err != nil {
			t.Fatalf("statement lookup: %v", err)
		}
		sqlText, args, err := stmt.Build((driver.PostgresDriver{}).Translator(), juice.H{})
		if err != nil {
			t.Fatalf("build statement: %v", err)
		}
		for _, want := range []string{"audit_log.target_id(score)", "entitlement.external_id(promo)", "entitlement.external_id(stripe)", "entitlement.external_id(appstore)", "edit.note_id(empty)", "model_set.models"} {
			if !strings.Contains(sqlText, want) {
				t.Fatalf("built SQL %q missing %q", sqlText, want)
			}
		}
		if len(args) != 0 {
			t.Fatalf("args = %#v, want empty", args)
		}
	})
}
