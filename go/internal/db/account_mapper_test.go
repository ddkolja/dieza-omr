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

func TestAccountAndBillingNewMappersBuildSQL(t *testing.T) {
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
		stmt   juice.StatementID
		params juice.H
		want   []string
	}{
		{"account.release_deleted_uid", juice.H{"uid": int64(7)}, []string{"UPDATE account", "SET dieza_uid = NULL", "deleted_at IS NOT NULL"}},
		{"account.cancel_account_runs", juice.H{"account": int64(7)}, []string{"UPDATE run", "status = 'canceled'", "account_id = $1"}},
		{"account.soft_delete_account_scores", juice.H{"account": int64(7)}, []string{"UPDATE score", "deleted_at = now()", "account_id = $1"}},
		{"account.delete_api_tokens", juice.H{"account": int64(7)}, []string{"DELETE FROM api_token", "account_id = $1"}},
		{"account.delete_identities", juice.H{"account": int64(7)}, []string{"DELETE FROM account_identity", "account_id = $1"}},
		{"account.soft_delete", juice.H{"id": int64(7)}, []string{"UPDATE account", "deleted_at = now()", "dieza_uid = NULL"}},
		{"billing.upsert_receipt", juice.H{"account": int64(7), "tx": "tx-1"}, []string{"INSERT INTO appstore_receipt", "ON CONFLICT (original_transaction_id) DO NOTHING"}},
	}
	for _, tc := range cases {
		stmt, err := cfg.Statement(tc.stmt)
		if err != nil {
			t.Fatalf("%s: statement lookup: %v", tc.stmt, err)
		}
		sqlText, _, err := stmt.Build((driver.PostgresDriver{}).Translator(), tc.params)
		if err != nil {
			t.Fatalf("%s: build: %v", tc.stmt, err)
		}
		for _, w := range tc.want {
			if !strings.Contains(sqlText, w) {
				t.Fatalf("%s: built SQL %q missing %q", tc.stmt, sqlText, w)
			}
		}
	}
}
