package main

import (
	"strings"
	"testing"
)

func TestRunRequiresDatabaseURL(t *testing.T) {
	t.Setenv("OMR_DATABASE_URL", "")
	err := run(true)
	if err == nil || !strings.Contains(err.Error(), "OMR_DATABASE_URL") {
		t.Fatalf("err = %v, want OMR_DATABASE_URL error", err)
	}
}

func TestRunFailsOnUnreachableDatabase(t *testing.T) {
	// Порт 1 заведомо закрыт: команда должна вернуть ошибку соединения, а не паниковать.
	t.Setenv("OMR_DATABASE_URL", "postgres://postgres:root@127.0.0.1:1/dieza_omr_test?sslmode=disable&connect_timeout=2")
	if err := run(true); err == nil {
		t.Fatal("want connection error")
	}
}
