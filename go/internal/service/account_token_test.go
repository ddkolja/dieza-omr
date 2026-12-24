package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

func TestTokenToucherDebounce(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	var mu sync.Mutex
	var calls []string

	tt := newTokenToucher(func(_ context.Context, hash string) error {
		mu.Lock()
		calls = append(calls, hash)
		mu.Unlock()
		return nil
	})
	tt.debounce = time.Minute
	tt.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	defer tt.Close()

	for i := 0; i < 50; i++ {
		tt.Enqueue("tok-1")
	}
	tt.wg.Wait()

	mu.Lock()
	if len(calls) != 1 || calls[0] != "tok-1" {
		t.Fatalf("expected 1 debounced call, got %v", calls)
	}
	now = now.Add(61 * time.Second)
	mu.Unlock()

	tt.Enqueue("tok-1")
	tt.wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("expected second call after debounce window, got %v", calls)
	}
}

func TestTokenToucherBoundedConcurrencyAndQueue(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var active atomic.Int32
	var maxActive atomic.Int32
	var count atomic.Int32

	tt := newTokenToucher(func(ctx context.Context, _ string) error {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		active.Add(-1)
		count.Add(1)
		return nil
	})

	// Первый вызов заблокируется в worker'е, следующие попадут в ограниченную очередь (maxTouchQueue).
	tt.Enqueue("tok-0")
	<-started
	for i := 1; i <= maxTouchQueue+40; i++ {
		tt.Enqueue(fmt.Sprintf("tok-%d", i))
	}

	close(release)
	tt.Close()

	if maxActive.Load() != 1 {
		t.Fatalf("max concurrent TouchAPIToken = %d, want 1", maxActive.Load())
	}
	if got := int(count.Load()); got > maxTouchQueue+1 {
		t.Fatalf("processed %d touches, expected bounded <= %d", got, maxTouchQueue+1)
	}
}

func TestTokenToucherErrorAndCloseCancelsContext(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})

	tt := newTokenToucher(func(ctx context.Context, hash string) error {
		if hash == "err-tok" {
			return errors.New("boom")
		}
		close(started)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	})
	tt.shutdownGrace = 20 * time.Millisecond

	tt.Enqueue("err-tok")
	tt.Enqueue("hang-tok")
	<-started
	tt.Close()

	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("Close did not cancel in-flight touch context")
	}
}

func TestAccountByAPITokenDebouncedIntegration(t *testing.T) {
	d := dbtest.Open(t)
	svc := New(d)
	defer svc.Close()
	ctx := context.Background()

	acc := dbtest.Account(t, d, 9649)
	sum := sha256.Sum256([]byte("secret-token"))
	hashHex := hex.EncodeToString(sum[:])
	if _, err := d.Exec(ctx, `INSERT INTO api_token (token_hash, account_id) VALUES (decode(#{h}, 'hex'), #{a})`,
		db.P("h", hashHex), db.P("a", acc.ID)); err != nil {
		t.Fatal(err)
	}

	got, err := svc.AccountByAPIToken(ctx, hashHex)
	if err != nil || got.ID != acc.ID {
		t.Fatalf("AccountByAPIToken = %+v, %v", got, err)
	}
	if _, err := svc.AccountByAPIToken(ctx, hashHex); err != nil {
		t.Fatalf("second AccountByAPIToken: %v", err)
	}
	svc.Close()

	used, err := db.Scalar[bool](ctx, d, `SELECT last_used IS NOT NULL AS v FROM api_token WHERE token_hash = decode(#{h}, 'hex')`,
		db.P("h", hashHex))
	if err != nil || !used {
		t.Fatalf("last_used not updated: %v, %v", used, err)
	}
}
