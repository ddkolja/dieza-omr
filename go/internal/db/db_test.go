package db_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

func TestAccounts(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()

	created, err := d.CreateAccount(ctx, 9101, "Ann")
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == 0 || created.DiezaUID != 9101 || created.IsAdmin || created.DeletedAt != nil || created.CreatedAt.IsZero() {
		t.Fatalf("unexpected account: %+v", created)
	}
	if created.DisplayName == nil || *created.DisplayName != "Ann" {
		t.Fatalf("display name = %v, want Ann", created.DisplayName)
	}

	byUID, err := d.GetAccountByDiezaUID(ctx, 9101)
	if err != nil || byUID.ID != created.ID {
		t.Fatalf("by dieza uid: %+v, %v", byUID, err)
	}
	byID, err := d.GetAccountByID(ctx, created.ID)
	if err != nil || byID.DiezaUID != 9101 {
		t.Fatalf("by id: %+v, %v", byID, err)
	}

	if _, err := d.GetAccountByDiezaUID(ctx, 424242); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unknown dieza uid: want ErrNotFound, got %v", err)
	}
	if _, err := d.GetAccountByID(ctx, 987654321); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unknown id: want ErrNotFound, got %v", err)
	}

	if _, err := d.Exec(ctx, `UPDATE account SET deleted_at = now() WHERE id = #{id}`, db.P("id", created.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetAccountByID(ctx, created.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("deleted account must not be found, got %v", err)
	}

	if _, err := d.CreateAccount(ctx, 9102, "dup"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateAccount(ctx, 9102, "dup"); err == nil || errors.Is(err, db.ErrNotFound) {
		t.Fatalf("duplicate dieza_uid must fail with a real error, got %v", err)
	}
}

func TestSetAdmin(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9111)
	if err := d.SetAdmin(ctx, acc.ID, true); err != nil {
		t.Fatal(err)
	}
	got, _ := d.GetAccountByID(ctx, acc.ID)
	if !got.IsAdmin {
		t.Fatal("admin flag not set")
	}
	if err := d.SetAdmin(ctx, acc.ID, false); err != nil {
		t.Fatal(err)
	}
	got, _ = d.GetAccountByID(ctx, acc.ID)
	if got.IsAdmin {
		t.Fatal("admin flag not cleared")
	}
}

func TestListScores(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	owner := dbtest.Account(t, d, 9121)
	other := dbtest.Account(t, d, 9122)

	empty, err := d.ListScores(ctx, owner.ID, 10, 0)
	if err != nil || empty != nil {
		t.Fatalf("no scores: want nil, got %v, %v", empty, err)
	}

	a := dbtest.Score(t, d, owner.ID, "first", "a.pdf")
	time.Sleep(5 * time.Millisecond)
	b := dbtest.Score(t, d, owner.ID, "second", "b.pdf")
	time.Sleep(5 * time.Millisecond)
	c := dbtest.Score(t, d, owner.ID, "third", "c.pdf")
	dbtest.Score(t, d, other.ID, "foreign", "x.pdf")
	if _, err := d.Exec(ctx, `UPDATE score SET deleted_at = now() WHERE id = #{id}`, db.P("id", b)); err != nil {
		t.Fatal(err)
	}

	got, err := d.ListScores(ctx, owner.ID, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != c || got[1].ID != a {
		t.Fatalf("want newest-first [c a] without deleted/foreign, got %+v", got)
	}
	s := got[0]
	if s.Title != "third" || s.SourcePath != "c.pdf" || s.PageCount != 1 || s.TrainConsent || s.AccountID != owner.ID || s.CreatedAt.IsZero() || s.DeletedAt != nil {
		t.Fatalf("score fields not mapped: %+v", s)
	}
	if len(s.SourceSHA256) != 32 {
		t.Fatalf("source_sha256 must be 32 bytes, got %d", len(s.SourceSHA256))
	}

	page, err := d.ListScores(ctx, owner.ID, 1, 1)
	if err != nil || len(page) != 1 || page[0].ID != a {
		t.Fatalf("limit/offset: %+v, %v", page, err)
	}
	if past, err := d.ListScores(ctx, owner.ID, 10, 5); err != nil || past != nil {
		t.Fatalf("offset past end: %v, %v", past, err)
	}
}

func TestEnqueueRunAndOverrides(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9131)
	score := dbtest.Score(t, d, acc.ID, "enq", "enq.pdf")

	plain, err := d.EnqueueRun(ctx, score, []int{1, 2, 5}, "v1", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if plain.Status != "queued" || plain.Engine != "go" || plain.EngineVersion != "v1" || plain.Progress != 0 ||
		plain.ModelSetID != nil || plain.Error != nil || plain.LockedBy != nil || plain.StartedAt != nil || plain.FinishedAt != nil || plain.QueuedAt.IsZero() {
		t.Fatalf("unexpected queued run: %+v", plain)
	}
	if len(plain.Pages) != 3 || plain.Pages[0] != 1 || plain.Pages[1] != 2 || plain.Pages[2] != 5 {
		t.Fatalf("pages = %v, want [1 2 5]", plain.Pages)
	}
	if o, err := d.GetRunOverrides(ctx, plain.ID); err != nil || o != nil {
		t.Fatalf("no overrides: want nil, got %+v, %v", o, err)
	}

	empty := &db.Overrides{}
	run2, err := d.EnqueueRun(ctx, score, []int{1}, "v1", "seq", empty)
	if err != nil {
		t.Fatal(err)
	}
	if o, err := d.GetRunOverrides(ctx, run2.ID); err != nil || o != nil {
		t.Fatalf("empty overrides must be stored as NULL, got %+v, %v", o, err)
	}

	tm, key, clef := "3/4", -2, "F4"
	run3, err := d.EnqueueRun(ctx, score, []int{3}, "v2", "musvit", &db.Overrides{Time: &tm, Key: &key, Clef: &clef})
	if err != nil {
		t.Fatal(err)
	}
	o, err := d.GetRunOverrides(ctx, run3.ID)
	if err != nil || o == nil || o.Time == nil || *o.Time != "3/4" || o.Key == nil || *o.Key != -2 || o.Clef == nil || *o.Clef != "F4" {
		t.Fatalf("overrides round trip: %+v, %v", o, err)
	}

	partial := 0
	run4, _ := d.EnqueueRun(ctx, score, []int{1}, "v2", "go", &db.Overrides{Key: &partial})
	if o, err := d.GetRunOverrides(ctx, run4.ID); err != nil || o == nil || o.Key == nil || *o.Key != 0 || o.Time != nil || o.Clef != nil {
		t.Fatalf("partial overrides (key=0 must survive): %+v, %v", o, err)
	}

	if _, err := d.GetRunOverrides(ctx, 99999999); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unknown run: want ErrNotFound, got %v", err)
	}
	if _, err := d.EnqueueRun(ctx, "00000000-0000-0000-0000-000000000000", []int{1}, "v", "go", nil); err == nil {
		t.Fatal("unknown score must fail on foreign key")
	}
}

func TestDequeueAndCompleteRun(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()

	account := dbtest.Account(t, d, 9301)
	scoreID := dbtest.Score(t, d, account.ID, "queue-test", "/tmp/queue-test.pdf")
	queued, err := d.EnqueueRun(ctx, scoreID, []int{1}, "engine-version-test", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if queued.Status != "queued" || queued.ScoreID != scoreID {
		t.Fatalf("unexpected queued run: %+v", queued)
	}

	got, err := d.DequeueRun(ctx, "worker-test")
	if err != nil {
		t.Fatalf("dequeue: %v", err)
	}
	if got.ID != queued.ID || got.Status != "running" {
		t.Fatalf("dequeued wrong run: %+v", got)
	}
	if got.LockedBy == nil || *got.LockedBy != "worker-test" || got.StartedAt == nil || got.LockedAt == nil {
		t.Fatalf("run not locked by worker: %+v", got)
	}

	// Очередь пуста: вторая задача того же запуска не выдаётся.
	if _, err := d.DequeueRun(ctx, "worker-test"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("empty queue: want ErrNotFound, got %v", err)
	}

	msg := "stopped by test"
	if err := d.CompleteRun(ctx, got.ID, "error", &msg); err != nil {
		t.Fatal(err)
	}
	type state struct {
		Status     string     `column:"status"`
		Error      *string    `column:"error"`
		LockedBy   *string    `column:"locked_by"`
		FinishedAt *time.Time `column:"finished_at"`
	}
	rows, err := db.Query[state](ctx, d, `SELECT status, error, locked_by, finished_at FROM run WHERE id = #{id}`, db.P("id", got.ID))
	if err != nil || len(rows) != 1 {
		t.Fatalf("read run: %v %v", rows, err)
	}
	if st := rows[0]; st.Status != "error" || st.Error == nil || *st.Error != msg || st.LockedBy != nil || st.FinishedAt == nil {
		t.Fatalf("run not completed: %+v", st)
	}

	// Успешное завершение без сообщения пишет error = NULL.
	again, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)
	if err := d.CompleteRun(ctx, again.ID, "done", nil); err != nil {
		t.Fatal(err)
	}
	rows, _ = db.Query[state](ctx, d, `SELECT status, error, locked_by, finished_at FROM run WHERE id = #{id}`, db.P("id", again.ID))
	if rows[0].Status != "done" || rows[0].Error != nil {
		t.Fatalf("done run: %+v", rows[0])
	}
}

func TestDequeueIsFIFOAndSkipsNonQueued(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9311)
	score := dbtest.Score(t, d, acc.ID, "fifo", "fifo.pdf")
	var ids []int64
	for i := 0; i < 3; i++ {
		r, err := d.EnqueueRun(ctx, score, []int{i + 1}, "v", "go", nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
		time.Sleep(3 * time.Millisecond)
	}
	if err := d.CompleteRun(ctx, ids[0], "canceled", nil); err != nil { // уже не queued
		t.Fatal(err)
	}
	for _, want := range ids[1:] {
		got, err := d.DequeueRun(ctx, "w")
		if err != nil || got.ID != want {
			t.Fatalf("want run %d, got %+v, %v", want, got, err)
		}
	}
	if _, err := d.DequeueRun(ctx, "w"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("queue must be empty, got %v", err)
	}
}

func TestConcurrentDequeueGivesEachRunOnce(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9321)
	score := dbtest.Score(t, d, acc.ID, "race", "race.pdf")
	const runs, workers = 8, 12
	for i := 0; i < runs; i++ {
		if _, err := d.EnqueueRun(ctx, score, []int{1}, "v", "go", nil); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	seen := map[int64]int{}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				r, err := d.DequeueRun(ctx, "w")
				if errors.Is(err, db.ErrNotFound) {
					return
				}
				if err != nil {
					t.Errorf("dequeue: %v", err)
					return
				}
				mu.Lock()
				seen[r.ID]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != runs {
		t.Fatalf("dequeued %d distinct runs, want %d", len(seen), runs)
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("run %d dequeued %d times", id, n)
		}
	}
}

func TestReclaimStaleRunsReturnsStaleToQueued(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9331)
	score := dbtest.Score(t, d, acc.ID, "stale", "stale.pdf")

	queued, err := d.EnqueueRun(ctx, score, []int{1}, "v", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := d.DequeueRun(ctx, "worker-a")
	if err != nil || first.ID != queued.ID {
		t.Fatalf("first dequeue: %+v, %v", first, err)
	}
	// Имитируем упавший worker: блокировка осталась, но ей уже 10 минут (больше RunLockTTL).
	if _, err := d.Exec(ctx, `UPDATE run SET locked_at = now() - interval '10 minutes' WHERE id = #{id}`, db.P("id", queued.ID)); err != nil {
		t.Fatal(err)
	}

	n, err := d.ReclaimStaleRuns(ctx, time.Now().Add(-db.RunLockTTL))
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if n != 1 {
		t.Fatalf("reclaimed %d runs, want 1", n)
	}

	type state struct {
		Status   string     `column:"status"`
		LockedBy *string    `column:"locked_by"`
		LockedAt *time.Time `column:"locked_at"`
	}
	rows, err := db.Query[state](ctx, d, `SELECT status, locked_by, locked_at FROM run WHERE id = #{id}`, db.P("id", queued.ID))
	if err != nil || len(rows) != 1 {
		t.Fatalf("read run: %+v, %v", rows, err)
	}
	if st := rows[0]; st.Status != "queued" || st.LockedBy != nil || st.LockedAt != nil {
		t.Fatalf("stale run not requeued: %+v", st)
	}

	second, err := d.DequeueRun(ctx, "worker-b")
	if err != nil {
		t.Fatalf("second dequeue: %v", err)
	}
	if second.ID != queued.ID || second.LockedBy == nil || *second.LockedBy != "worker-b" || second.LockedAt == nil {
		t.Fatalf("run not re-locked by worker-b: %+v", second)
	}
	if second.LockedAt.Before(time.Now().Add(-time.Minute)) {
		t.Fatalf("locked_at not refreshed: %v", second.LockedAt)
	}
}

func TestReclaimStaleRunsLeavesFreshLock(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9332)
	score := dbtest.Score(t, d, acc.ID, "fresh", "fresh.pdf")

	queued, err := d.EnqueueRun(ctx, score, []int{1}, "v", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DequeueRun(ctx, "worker-a"); err != nil {
		t.Fatal(err)
	}
	// Живой worker: блокировке всего 1 минута (меньше RunLockTTL).
	if _, err := d.Exec(ctx, `UPDATE run SET locked_at = now() - interval '1 minute' WHERE id = #{id}`, db.P("id", queued.ID)); err != nil {
		t.Fatal(err)
	}

	n, err := d.ReclaimStaleRuns(ctx, time.Now().Add(-db.RunLockTTL))
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if n != 0 {
		t.Fatalf("reclaimed %d runs, want 0 (fresh lock must stay)", n)
	}

	type state struct {
		Status   string     `column:"status"`
		LockedBy *string    `column:"locked_by"`
		LockedAt *time.Time `column:"locked_at"`
	}
	rows, err := db.Query[state](ctx, d, `SELECT status, locked_by, locked_at FROM run WHERE id = #{id}`, db.P("id", queued.ID))
	if err != nil || len(rows) != 1 {
		t.Fatalf("read run: %+v, %v", rows, err)
	}
	if st := rows[0]; st.Status != "running" || st.LockedBy == nil || *st.LockedBy != "worker-a" || st.LockedAt == nil {
		t.Fatalf("fresh lock was disturbed: %+v", st)
	}
	if _, err := d.DequeueRun(ctx, "worker-b"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("freshly locked run must not be handed out: want ErrNotFound, got %v", err)
	}
}

func TestReclaimStaleRunsIgnoresNullLockedAt(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9333)
	score := dbtest.Score(t, d, acc.ID, "null-lock", "null-lock.pdf")

	queued, err := d.EnqueueRun(ctx, score, []int{1}, "v", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	// running без locked_at: reclaim не должен его трогать (cutoff-условие требует locked_at IS NOT NULL).
	if _, err := d.Exec(ctx, `UPDATE run SET status = 'running', locked_by = 'worker-x', locked_at = NULL WHERE id = #{id}`, db.P("id", queued.ID)); err != nil {
		t.Fatal(err)
	}

	n, err := d.ReclaimStaleRuns(ctx, time.Now().Add(-db.RunLockTTL))
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if n != 0 {
		t.Fatalf("reclaimed %d runs, want 0 (locked_at IS NULL must be ignored)", n)
	}

	type state struct {
		Status   string     `column:"status"`
		LockedBy *string    `column:"locked_by"`
		LockedAt *time.Time `column:"locked_at"`
	}
	rows, err := db.Query[state](ctx, d, `SELECT status, locked_by, locked_at FROM run WHERE id = #{id}`, db.P("id", queued.ID))
	if err != nil || len(rows) != 1 {
		t.Fatalf("read run: %+v, %v", rows, err)
	}
	if st := rows[0]; st.Status != "running" || st.LockedBy == nil || *st.LockedBy != "worker-x" || st.LockedAt != nil {
		t.Fatalf("run with NULL locked_at was touched: %+v", st)
	}
}

func TestSetProgressRefreshesLock(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9336)
	score := dbtest.Score(t, d, acc.ID, "heartbeat", "heartbeat.pdf")

	queued, err := d.EnqueueRun(ctx, score, []int{1, 2}, "v", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.DequeueRun(ctx, "worker-a")
	if err != nil || got.ID != queued.ID {
		t.Fatalf("dequeue: %+v, %v", got, err)
	}
	// Блокировка «просрочена»: 10 минут назад.
	if _, err := d.Exec(ctx, `UPDATE run SET locked_at = now() - interval '10 minutes' WHERE id = #{id}`, db.P("id", queued.ID)); err != nil {
		t.Fatal(err)
	}

	// Сохранение прогресса — это heartbeat: locked_at обновляется, locked_by не меняется.
	if err := d.SetRunProgress(ctx, queued.ID, 50); err != nil {
		t.Fatalf("set run progress: %v", err)
	}

	type state struct {
		Progress int16      `column:"progress"`
		LockedBy *string    `column:"locked_by"`
		LockedAt *time.Time `column:"locked_at"`
	}
	rows, err := db.Query[state](ctx, d, `SELECT progress, locked_by, locked_at FROM run WHERE id = #{id}`, db.P("id", queued.ID))
	if err != nil || len(rows) != 1 {
		t.Fatalf("read run: %+v, %v", rows, err)
	}
	st := rows[0]
	if st.Progress != 50 {
		t.Fatalf("progress = %d, want 50", st.Progress)
	}
	if st.LockedBy == nil || *st.LockedBy != "worker-a" {
		t.Fatalf("locked_by = %v, want worker-a", st.LockedBy)
	}
	if st.LockedAt == nil || st.LockedAt.Before(time.Now().Add(-time.Minute)) {
		t.Fatalf("locked_at not refreshed by progress save: %v", st.LockedAt)
	}

	n, err := d.ReclaimStaleRuns(ctx, time.Now().Add(-db.RunLockTTL))
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if n != 0 {
		t.Fatalf("reclaimed %d runs, want 0 (heartbeat must keep lock fresh)", n)
	}
}

func TestDequeueRunReclaimsStaleAutomatically(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9334)
	score := dbtest.Score(t, d, acc.ID, "auto-reclaim", "auto-reclaim.pdf")

	queued, err := d.EnqueueRun(ctx, score, []int{1}, "v", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DequeueRun(ctx, "worker-a"); err != nil {
		t.Fatal(err)
	}
	// worker-a «упал» 31 минуту назад; отдельного вызова ReclaimStaleRuns нет.
	// (31 минута остаётся stale при RunLockTTL = 5 минут.)
	if _, err := d.Exec(ctx, `UPDATE run SET locked_at = now() - interval '31 minutes' WHERE id = #{id}`, db.P("id", queued.ID)); err != nil {
		t.Fatal(err)
	}

	got, err := d.DequeueRun(ctx, "worker-b")
	if err != nil {
		t.Fatalf("dequeue after crashed worker: %v", err)
	}
	if got.ID != queued.ID || got.LockedBy == nil || *got.LockedBy != "worker-b" {
		t.Fatalf("want run %d re-locked by worker-b, got %+v", queued.ID, got)
	}
}

func TestDequeueShowsDifferentWorkerIDsInLockedBy(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9335)
	score := dbtest.Score(t, d, acc.ID, "distinct", "distinct.pdf")

	first, err := d.EnqueueRun(ctx, score, []int{1}, "v", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Millisecond)
	second, err := d.EnqueueRun(ctx, score, []int{1}, "v", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DequeueRun(ctx, "worker-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DequeueRun(ctx, "worker-b"); err != nil {
		t.Fatal(err)
	}

	type lock struct {
		ID       int64   `column:"id"`
		LockedBy *string `column:"locked_by"`
	}
	rows, err := db.Query[lock](ctx, d, `SELECT id, locked_by FROM run WHERE id IN (#{a}, #{b}) ORDER BY id`, db.P("a", first.ID), db.P("b", second.ID))
	if err != nil || len(rows) != 2 {
		t.Fatalf("read locked_by: %+v, %v", rows, err)
	}
	got := map[string]bool{}
	for _, r := range rows {
		if r.LockedBy == nil {
			t.Fatalf("run %d has NULL locked_by", r.ID)
		}
		got[*r.LockedBy] = true
	}
	if len(got) != 2 || !got["worker-a"] || !got["worker-b"] {
		t.Fatalf("locked_by values = %v, want {worker-a, worker-b}", got)
	}
}

func TestOpenAccessEntitlesEveryone(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9402)
	if ok, err := d.Entitled(ctx, acc.ID); err != nil || ok {
		t.Fatalf("closed by default: %v, %v", ok, err)
	}
	d.SetOpenAccess(true)
	if ok, err := d.Entitled(ctx, acc.ID); err != nil || !ok {
		t.Fatalf("open access must entitle any account: %v, %v", ok, err)
	}
	d.SetOpenAccess(false)
	if ok, _ := d.Entitled(ctx, acc.ID); ok {
		t.Fatal("closing must restore the normal check")
	}
}

func TestEntitled(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9401)
	check := func(want bool, why string) {
		t.Helper()
		got, err := d.Entitled(ctx, acc.ID)
		if err != nil || got != want {
			t.Fatalf("%s: Entitled = %v, %v; want %v", why, got, err, want)
		}
	}
	check(false, "new account")

	if _, err := d.Exec(ctx, `INSERT INTO entitlement (account_id, source, external_id, valid_from, valid_until)
		VALUES (#{id}, 'grant', 'expired', now() - interval '10 days', now() - interval '1 day')`, db.P("id", acc.ID)); err != nil {
		t.Fatal(err)
	}
	check(false, "expired entitlement")

	if _, err := d.Exec(ctx, `INSERT INTO entitlement (account_id, source, external_id, valid_from, valid_until)
		VALUES (#{id}, 'grant', 'future', now() + interval '1 day', now() + interval '9 days')`, db.P("id", acc.ID)); err != nil {
		t.Fatal(err)
	}
	check(false, "not yet valid entitlement")

	if _, err := d.Exec(ctx, `INSERT INTO entitlement (account_id, source, external_id, valid_until)
		VALUES (#{id}, 'grant', 'live', now() + interval '1 day')`, db.P("id", acc.ID)); err != nil {
		t.Fatal(err)
	}
	check(true, "active entitlement")

	admin := dbtest.Account(t, d, 9402)
	if got, _ := d.Entitled(ctx, admin.ID); got {
		t.Fatal("plain account without rights must not be entitled")
	}
	if err := d.SetAdmin(ctx, admin.ID, true); err != nil {
		t.Fatal(err)
	}
	if got, err := d.Entitled(ctx, admin.ID); err != nil || !got {
		t.Fatalf("admin must be entitled, got %v, %v", got, err)
	}
	if got, err := d.Entitled(ctx, 987654321); err != nil || got {
		t.Fatalf("unknown account: want false, nil; got %v, %v", got, err)
	}
}

func promo(t *testing.T, d *db.DB, code string, days int, maxUses *int, active bool) {
	t.Helper()
	if _, err := d.Exec(context.Background(),
		`INSERT INTO promo_code (code, days, max_uses, active) VALUES (#{code}, #{days}, #{max}, #{active})`,
		db.P("code", code), db.P("days", days), db.P("max", maxUses), db.P("active", active)); err != nil {
		t.Fatal(err)
	}
}

func TestRedeemPromo(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9501)
	other := dbtest.Account(t, d, 9502)
	one := 1

	promo(t, d, "WELCOME30", 30, nil, true)
	promo(t, d, "OFF", 10, nil, false)
	promo(t, d, "ONCE", 5, &one, true)

	before := time.Now()
	until, err := d.RedeemPromo(ctx, acc.ID, "  welcome30 ") // регистр и пробелы игнорируются
	if err != nil {
		t.Fatalf("redeem: %v", err)
	}
	if want := before.AddDate(0, 0, 30); until.Before(want.Add(-time.Minute)) || until.After(want.Add(time.Minute)) {
		t.Fatalf("until = %v, want ~%v", until, want)
	}
	if ok, _ := d.Entitled(ctx, acc.ID); !ok {
		t.Fatal("account must be entitled after redeeming")
	}
	if used, _ := db.Scalar[int](ctx, d, `SELECT used AS v FROM promo_code WHERE code = 'WELCOME30'`); used != 1 {
		t.Fatalf("used = %d, want 1", used)
	}

	if _, err := d.RedeemPromo(ctx, acc.ID, "WELCOME30"); !errors.Is(err, db.ErrPromoUsed) {
		t.Fatalf("repeat redeem: want ErrPromoUsed, got %v", err)
	}
	if used, _ := db.Scalar[int](ctx, d, `SELECT used AS v FROM promo_code WHERE code = 'WELCOME30'`); used != 1 {
		t.Fatalf("a rejected redeem must not bump the counter, used = %d", used)
	}
	if _, err := d.RedeemPromo(ctx, acc.ID, "NOPE"); !errors.Is(err, db.ErrPromoUnknown) {
		t.Fatalf("unknown code: want ErrPromoUnknown, got %v", err)
	}
	if _, err := d.RedeemPromo(ctx, acc.ID, "OFF"); !errors.Is(err, db.ErrPromoUnknown) {
		t.Fatalf("inactive code: want ErrPromoUnknown, got %v", err)
	}

	if _, err := d.RedeemPromo(ctx, acc.ID, "ONCE"); err != nil {
		t.Fatalf("first use of limited code: %v", err)
	}
	if _, err := d.RedeemPromo(ctx, other.ID, "ONCE"); !errors.Is(err, db.ErrPromoLimit) {
		t.Fatalf("limit reached: want ErrPromoLimit, got %v", err)
	}
	if ok, _ := d.Entitled(ctx, other.ID); ok {
		t.Fatal("rejected redeem must not grant access")
	}
}

func TestRedeemPromoExtendsFromCurrentEnd(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9511)
	promo(t, d, "EXT10", 10, nil, true)
	if _, err := d.Exec(ctx, `INSERT INTO entitlement (account_id, source, external_id, valid_until)
		VALUES (#{id}, 'grant', 'g', now() + interval '20 days')`, db.P("id", acc.ID)); err != nil {
		t.Fatal(err)
	}
	until, err := d.RedeemPromo(ctx, acc.ID, "EXT10")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Now().AddDate(0, 0, 30)
	if until.Before(want.Add(-time.Minute)) || until.After(want.Add(time.Minute)) {
		t.Fatalf("until = %v, want ~%v (20 days left + 10)", until, want)
	}
}

func TestRedeemPromoConcurrentLimit(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	one := 1
	promo(t, d, "RACE", 7, &one, true)
	const n = 6
	accounts := make([]*db.Account, n)
	for i := range accounts {
		accounts[i] = dbtest.Account(t, d, int64(9520+i))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var ok, limited int
	for _, a := range accounts {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			_, err := d.RedeemPromo(ctx, id, "RACE")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, db.ErrPromoLimit):
				limited++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}(a.ID)
	}
	wg.Wait()
	if ok != 1 || limited != n-1 {
		t.Fatalf("limit 1 under concurrency: %d succeeded, %d limited (want 1, %d)", ok, limited, n-1)
	}
}

func TestAddSupportMessage(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	if err := d.AddSupportMessage(ctx, "a@example.com", "it's broken; #{x} ${y} 'quote'"); err != nil {
		t.Fatal(err)
	}
	type msg struct {
		Contact string `column:"contact"`
		Message string `column:"message"`
	}
	rows, err := db.Query[msg](ctx, d, `SELECT contact, message FROM support_message`)
	if err != nil || len(rows) != 1 || rows[0].Contact != "a@example.com" || rows[0].Message != "it's broken; #{x} ${y} 'quote'" {
		t.Fatalf("stored message mangled (parameters must be bound, not interpolated): %+v, %v", rows, err)
	}
}

func TestListIdentityProviders(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()

	acc := dbtest.Account(t, d, 9601)
	other := dbtest.Account(t, d, 9602)

	empty, err := d.ListIdentityProviders(ctx, acc.ID)
	if err != nil {
		t.Fatalf("empty list: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("want non-nil empty slice, got %#v", empty)
	}

	for _, p := range []struct {
		accID    int64
		provider string
		subject  string
	}{
		{acc.ID, "telegram", "tg-1"},
		{acc.ID, "sso", "sso-1"},
		{acc.ID, "apple", "ap-1"},
		{other.ID, "dieza", "dz-other"},
	} {
		if ok, err := d.BindIdentity(ctx, p.accID, p.provider, p.subject); err != nil || !ok {
			t.Fatalf("bind (%d, %s): ok=%v err=%v", p.accID, p.provider, ok, err)
		}
	}

	got, err := d.ListIdentityProviders(ctx, acc.ID)
	if err != nil {
		t.Fatalf("list providers: %v", err)
	}
	want := []string{"apple", "sso", "telegram"}
	if !slices.Equal(got, want) {
		t.Fatalf("ListIdentityProviders = %v, want %v", got, want)
	}
}
