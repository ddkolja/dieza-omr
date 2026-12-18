package db

import (
	"strings"
	"testing"

	"github.com/go-juicedev/juice"
	"github.com/go-juicedev/juice/driver"
)

func TestDatasetGCMappersBuildSQL(t *testing.T) {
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

	cases := []struct {
		stmt juice.StatementID
		want []string
	}{
		{
			stmt: "dataset.list_live_source_paths",
			want: []string{"SELECT DISTINCT source_path", "FROM score", "WHERE deleted_at IS NULL"},
		},
		{
			stmt: "dataset.list_live_run_ids",
			want: []string{"SELECT r.id AS v", "FROM run r", "JOIN score s", "WHERE s.deleted_at IS NULL"},
		},
	}

	for _, tc := range cases {
		stmt, err := cfg.Statement(tc.stmt)
		if err != nil {
			t.Fatalf("statement %s: %v", tc.stmt, err)
		}
		sqlText, _, err := stmt.Build((driver.PostgresDriver{}).Translator(), juice.H{})
		if err != nil {
			t.Fatalf("build %s: %v", tc.stmt, err)
		}
		for _, w := range tc.want {
			if !strings.Contains(sqlText, w) {
				t.Fatalf("%s SQL %q missing %q", tc.stmt, sqlText, w)
			}
		}
	}
}
