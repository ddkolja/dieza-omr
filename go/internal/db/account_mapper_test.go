package db

import (
	"reflect"
	"strings"
	"testing"

	"github.com/go-juicedev/juice"
	"github.com/go-juicedev/juice/driver"
)

func TestListIdentityProvidersMapperBuildsSQL(t *testing.T) {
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
	stmt, err := cfg.Statement("account.list_identity_providers")
	if err != nil {
		t.Fatalf("statement lookup: %v", err)
	}

	sqlText, args, err := stmt.Build((driver.PostgresDriver{}).Translator(), juice.H{"accountID": int64(42)})
	if err != nil {
		t.Fatalf("build statement: %v", err)
	}
	for _, want := range []string{"SELECT DISTINCT provider", "FROM account_identity", "WHERE account_id = $1", "ORDER BY provider"} {
		if !strings.Contains(sqlText, want) {
			t.Fatalf("built SQL %q missing %q", sqlText, want)
		}
	}
	if !reflect.DeepEqual(args, []any{int64(42)}) {
		t.Fatalf("args = %#v, want [42]", args)
	}
}
