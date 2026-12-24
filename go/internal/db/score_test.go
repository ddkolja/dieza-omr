package db_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

const hash64 = "aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899"

func TestCreateScoreAndFindByHash(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9601)
	other := dbtest.Account(t, d, 9602)

	if _, err := d.FindScoreIDByHash(ctx, acc.ID, hash64); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("no score yet: want ErrNotFound, got %v", err)
	}
	sc, err := d.CreateScore(ctx, db.NewScore{AccountID: acc.ID, Title: "T", SourcePath: "/s/a.pdf", SHA256Hex: hash64, PageCount: 4, TrainConsent: true})
	if err != nil {
		t.Fatal(err)
	}
	if sc.ID == "" || sc.Title != "T" || sc.SourcePath != "/s/a.pdf" || sc.PageCount != 4 || !sc.TrainConsent || sc.AccountID != acc.ID || sc.CreatedAt.IsZero() {
		t.Fatalf("unexpected score: %+v", sc)
	}
	if len(sc.SourceSHA256) != 32 || sc.SourceSHA256[0] != 0xaa || sc.SourceSHA256[31] != 0x99 {
		t.Fatalf("sha256 not stored as 32 raw bytes: %x", []byte(sc.SourceSHA256))
	}

	id, err := d.FindScoreIDByHash(ctx, acc.ID, hash64)
	if err != nil || id != sc.ID {
		t.Fatalf("find by hash: %q, %v", id, err)
	}
	if _, err := d.FindScoreIDByHash(ctx, other.ID, hash64); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("hash of another account must not match, got %v", err)
	}
	if _, err := d.Exec(ctx, `UPDATE score SET deleted_at = now() WHERE id = #{id}`, db.P("id", sc.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.FindScoreIDByHash(ctx, acc.ID, hash64); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("deleted score must not match, got %v", err)
	}
	if _, err := d.CreateScore(ctx, db.NewScore{AccountID: 987654321, Title: "x", SourcePath: "p", SHA256Hex: hash64, PageCount: 1}); err == nil {
		t.Fatal("unknown account must fail on foreign key")
	}
}

func TestScoreHeaderAndPassportState(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9611)
	id := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")

	st, err := d.GetScorePassportState(ctx, id)
	if err != nil || !st.PassportEmpty || st.SourcePath != "/s/p.pdf" {
		t.Fatalf("fresh score: %+v, %v", st, err)
	}
	if err := d.SetScoreHeader(ctx, id, "Bach", "", "Allegro"); err != nil {
		t.Fatal(err)
	}
	st, _ = d.GetScorePassportState(ctx, id)
	if st.PassportEmpty {
		t.Fatal("passport must not be empty after header was saved")
	}
	type hdr struct {
		Composer *string `column:"composer"`
		Lyricist *string `column:"lyricist"`
		Tempo    *string `column:"tempo"`
	}
	rows, _ := db.Query[hdr](ctx, d, `SELECT composer, lyricist, tempo FROM score WHERE id = #{id}`, db.P("id", id))
	if rows[0].Composer == nil || *rows[0].Composer != "Bach" || rows[0].Lyricist != nil || rows[0].Tempo == nil || *rows[0].Tempo != "Allegro" {
		t.Fatalf("empty lyricist must become NULL: %+v", rows[0])
	}
	if _, err := d.GetScorePassportState(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unknown score: want ErrNotFound, got %v", err)
	}
}

func TestPatchScore(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9621)
	other := dbtest.Account(t, d, 9622)
	id := dbtest.Score(t, d, acc.ID, "old", "/s/p.pdf")
	str := func(s string) *string { return &s }
	read := func() (title string, composer, lyricist, tempo *string) {
		type r struct {
			Title    string  `column:"title"`
			Composer *string `column:"composer"`
			Lyricist *string `column:"lyricist"`
			Tempo    *string `column:"tempo"`
		}
		rows, err := db.Query[r](ctx, d, `SELECT title, composer, lyricist, tempo FROM score WHERE id = #{id}`, db.P("id", id))
		if err != nil || len(rows) != 1 {
			t.Fatal(err, rows)
		}
		return rows[0].Title, rows[0].Composer, rows[0].Lyricist, rows[0].Tempo
	}

	if err := d.PatchScore(ctx, acc.ID, id, db.ScorePatch{Title: str("new"), Composer: str("Mozart")}); err != nil {
		t.Fatal(err)
	}
	title, composer, lyricist, tempo := read()
	if title != "new" || composer == nil || *composer != "Mozart" || lyricist != nil || tempo != nil {
		t.Fatalf("partial patch: %q %v %v %v", title, composer, lyricist, tempo)
	}
	// Повторный патч не трогает поля, которых в нём нет; "" очищает.
	if err := d.PatchScore(ctx, acc.ID, id, db.ScorePatch{Tempo: str("Presto"), Composer: str("")}); err != nil {
		t.Fatal(err)
	}
	title, composer, _, tempo = read()
	if title != "new" || composer != nil || tempo == nil || *tempo != "Presto" {
		t.Fatalf("second patch: %q %v %v", title, composer, tempo)
	}
	if err := d.PatchScore(ctx, acc.ID, id, db.ScorePatch{}); err != nil {
		t.Fatalf("empty patch of an existing score must succeed: %v", err)
	}

	if err := d.PatchScore(ctx, other.ID, id, db.ScorePatch{Title: str("hijack")}); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign score: want ErrNotFound, got %v", err)
	}
	if title, _, _, _ = read(); title != "new" {
		t.Fatalf("foreign patch changed the title to %q", title)
	}
	if err := d.PatchScore(ctx, acc.ID, "not-a-uuid", db.ScorePatch{Title: str("x")}); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("malformed id: want ErrNotFound, got %v", err)
	}
}

func TestExportLookups(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9631)
	other := dbtest.Account(t, d, 9632)
	scoreID := dbtest.Score(t, d, acc.ID, "t", "/s/p.pdf")

	run1, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)
	time.Sleep(5 * time.Millisecond)
	run2, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)
	for _, id := range []int64{run1.ID, run2.ID} {
		if err := d.CompleteRun(ctx, id, "done", nil); err != nil {
			t.Fatal(err)
		}
	}
	addExport := func(runID int64, kind, path string) int64 {
		id, err := db.Scalar[int64](ctx, d,
			`INSERT INTO export (run_id, kind, path, sha256) VALUES (#{run}, #{kind}, #{path}, decode('00', 'hex')) RETURNING id AS v`,
			db.P("run", runID), db.P("kind", kind), db.P("path", path))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	e1 := addExport(run1.ID, "musicxml", "/e/old.xml")
	e2 := addExport(run1.ID, "pdf", "/e/old.pdf")
	e3 := addExport(run2.ID, "musicxml", "/e/new.xml")

	if p, err := d.LatestMusicXMLExportPath(ctx, acc.ID, scoreID); err != nil || p != "/e/new.xml" {
		t.Fatalf("latest musicxml: %q, %v (want the newest run's export)", p, err)
	}
	if _, err := d.LatestMusicXMLExportPath(ctx, other.ID, scoreID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign account: want ErrNotFound, got %v", err)
	}
	if _, err := d.LatestMusicXMLExportPath(ctx, acc.ID, "garbage"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("malformed score id: want ErrNotFound, got %v", err)
	}
	// Незавершённый запуск не считается.
	run3, _ := d.EnqueueRun(ctx, scoreID, []int{1}, "v", "go", nil)
	addExport(run3.ID, "musicxml", "/e/pending.xml")
	if p, _ := d.LatestMusicXMLExportPath(ctx, acc.ID, scoreID); p != "/e/new.xml" {
		t.Fatalf("queued run must be ignored, got %q", p)
	}

	if p, err := d.ExportPath(ctx, acc.ID, int(run1.ID), int(e2)); err != nil || p != "/e/old.pdf" {
		t.Fatalf("export path: %q, %v", p, err)
	}
	if _, err := d.ExportPath(ctx, acc.ID, int(run2.ID), int(e2)); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("export of a different run: want ErrNotFound, got %v", err)
	}
	if _, err := d.ExportPath(ctx, other.ID, int(run1.ID), int(e1)); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign account: want ErrNotFound, got %v", err)
	}

	// Без run_id выбирается только последний запуск партитуры (run3), а не сквозной OFFSET по всем runs.
	if p, err := d.ScoreExportPathByIndex(ctx, acc.ID, scoreID, 0); err != nil || p != "/e/pending.xml" {
		t.Fatalf("latest run export #0 = %q, %v; want /e/pending.xml", p, err)
	}
	for _, idx := range []int{1, -1} {
		if _, err := d.ScoreExportPathByIndex(ctx, acc.ID, scoreID, idx); !errors.Is(err, db.ErrNotFound) {
			t.Fatalf("latest run export #%d: want ErrNotFound, got %v", idx, err)
		}
	}

	// Явный выбор run_id возвращает экспорты именно этого запуска.
	for i, want := range []string{"/e/old.xml", "/e/old.pdf"} {
		if p, err := d.ScoreRunExportPathByIndex(ctx, acc.ID, scoreID, run1.ID, i); err != nil || p != want {
			t.Fatalf("run1 export #%d = %q, %v; want %q", i, p, err, want)
		}
	}
	for _, idx := range []int{2, -1} {
		if _, err := d.ScoreRunExportPathByIndex(ctx, acc.ID, scoreID, run1.ID, idx); !errors.Is(err, db.ErrNotFound) {
			t.Fatalf("run1 export #%d: want ErrNotFound, got %v", idx, err)
		}
	}
	if _, err := d.ScoreRunExportPathByIndex(ctx, other.ID, scoreID, run1.ID, 0); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("foreign account run export: want ErrNotFound, got %v", err)
	}
	if _, err := d.ScoreRunExportPathByIndex(ctx, acc.ID, scoreID, 0, 0); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("zero run_id: want ErrNotFound, got %v", err)
	}
	_ = e3
}

func TestAPITokenLookup(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9641)
	if _, err := d.GetAccountByAPIToken(ctx, hash64); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unknown token: want ErrNotFound, got %v", err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO api_token (token_hash, account_id) VALUES (decode(#{h}, 'hex'), #{a})`, db.P("h", hash64), db.P("a", acc.ID)); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetAccountByAPIToken(ctx, hash64)
	if err != nil || got.ID != acc.ID {
		t.Fatalf("token lookup: %+v, %v", got, err)
	}
	if err := d.TouchAPIToken(ctx, hash64); err != nil {
		t.Fatal(err)
	}
	used, err := db.Scalar[bool](ctx, d, `SELECT last_used IS NOT NULL AS v FROM api_token WHERE token_hash = decode(#{h}, 'hex')`, db.P("h", hash64))
	if err != nil || !used {
		t.Fatalf("last_used not set: %v, %v", used, err)
	}
	if _, err := d.Exec(ctx, `UPDATE account SET deleted_at = now() WHERE id = #{id}`, db.P("id", acc.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetAccountByAPIToken(ctx, hash64); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("token of a deleted account: want ErrNotFound, got %v", err)
	}
}

func TestAccountIdentity(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()

	sub := "001234.abcdef.0001" // sub Apple — строка, в dieza_uid не помещается
	first, err := d.CreateAccountWithIdentity(ctx, "apple", sub, nil, "Анна")
	if err != nil {
		t.Fatalf("create with identity: %v", err)
	}
	if first.DiezaUID != 0 {
		t.Fatalf("Apple-аккаунт не должен занимать dieza_uid: %d", first.DiezaUID)
	}

	// Повторный вход — тот же аккаунт.
	again, err := d.GetAccountByIdentity(ctx, "apple", sub)
	if err != nil || again.ID != first.ID {
		t.Fatalf("find by identity: %+v, %v", again, err)
	}

	// Тот же subject у другого провайдера — другой аккаунт, пространства не смешиваются.
	other, err := d.CreateAccountWithIdentity(ctx, "telegram", sub, nil, "Борис")
	if err != nil || other.ID == first.ID {
		t.Fatalf("same subject of another provider: %+v, %v", other, err)
	}

	// Гонка: повторная привязка занятого ключа — ErrIdentityTaken, второй аккаунт откатывается.
	if _, err := d.CreateAccountWithIdentity(ctx, "apple", sub, nil, "дубль"); !errors.Is(err, db.ErrIdentityTaken) {
		t.Fatalf("second bind: want ErrIdentityTaken, got %v", err)
	}

	// Единый вход dieza.net: пишет dieza_uid и находится и по identity, и по UID.
	uid := int64(424242)
	dz, err := d.CreateAccountWithIdentity(ctx, "dieza", "424242", &uid, "Владелец")
	if err != nil {
		t.Fatalf("dieza identity: %v", err)
	}
	if dz.DiezaUID != uid {
		t.Fatalf("dieza account must keep dieza_uid: %+v", dz)
	}
	if byUID, err := d.GetAccountByDiezaUID(ctx, uid); err != nil || byUID.ID != dz.ID {
		t.Fatalf("by dieza uid: %+v, %v", byUID, err)
	}
	if byID, err := d.GetAccountByIdentity(ctx, "dieza", "424242"); err != nil || byID.ID != dz.ID {
		t.Fatalf("by identity: %+v, %v", byID, err)
	}

	// Параллельные первые входы одного человека: ровно один аккаунт, остальные получают
	// ErrIdentityTaken и перечитывают его (в API это делает service.AccountByIdentity).
	const parallel = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	ids := map[int64]bool{}
	taken := 0
	for i := 0; i < parallel; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			acc, err := d.CreateAccountWithIdentity(ctx, "apple", "sub-race", nil, "гонка")
			mu.Lock()
			defer mu.Unlock()
			if errors.Is(err, db.ErrIdentityTaken) {
				taken++
				return
			}
			if err != nil {
				t.Errorf("parallel create: %v", err)
				return
			}
			ids[acc.ID] = true
		}()
	}
	wg.Wait()
	if len(ids) != 1 || taken != parallel-1 {
		t.Fatalf("parallel first sign-ins: created %d accounts, taken %d, want 1 and %d", len(ids), taken, parallel-1)
	}
	final, err := d.GetAccountByIdentity(ctx, "apple", "sub-race")
	if err != nil {
		t.Fatalf("find after race: %v", err)
	}
	if !ids[final.ID] {
		t.Fatalf("identity points to account %d, created was %v", final.ID, ids)
	}
}

func TestAudit(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9661)
	if err := d.Audit(ctx, acc.ID, "upload", "score", "s-1", map[string]any{"title": "ёж \"quoted\"\n", "size": 12}); err != nil {
		t.Fatal(err)
	}
	if err := d.Audit(ctx, acc.ID, "login", "", "", nil); err != nil {
		t.Fatal(err)
	}
	type rec struct {
		Action  string  `column:"action"`
		Details *string `column:"details"`
	}
	rows, err := db.Query[rec](ctx, d, `SELECT action, details::text AS details FROM audit_log ORDER BY id`)
	if err != nil || len(rows) != 2 {
		t.Fatalf("audit rows: %+v, %v", rows, err)
	}
	if rows[0].Details == nil || *rows[0].Details != `{"size": 12, "title": "ёж \"quoted\"\n"}` {
		t.Fatalf("details json = %v", rows[0].Details)
	}
	if rows[1].Details != nil {
		t.Fatalf("nil details must be NULL, got %v", *rows[1].Details)
	}
	if err := d.Audit(ctx, 987654321, "x", "", "", nil); err == nil {
		t.Fatal("unknown account must fail on foreign key")
	}
}

func TestListScoresIncludesPassport(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	acc := dbtest.Account(t, d, 9701)
	id := dbtest.Score(t, d, acc.ID, "T", "/s/t.pdf")
	if _, err := d.Exec(ctx, `UPDATE score SET composer='Чесноков', lyricist='Лермонтов', tempo='Andante' WHERE id = #{id}`, db.P("id", id)); err != nil {
		t.Fatal(err)
	}
	bare := dbtest.Score(t, d, acc.ID, "Bare", "/s/bare.pdf")
	scores, err := d.ListScores(ctx, acc.ID, 10, 0)
	if err != nil || len(scores) != 2 {
		t.Fatalf("ListScores: %v, %d", err, len(scores))
	}
	byID := make(map[string]*db.Score, len(scores))
	for _, s := range scores {
		byID[s.ID] = s
	}
	s := byID[id]
	if s == nil {
		t.Fatalf("score %s not returned: %+v", id, scores)
	}
	if s.Composer == nil || *s.Composer != "Чесноков" || s.Lyricist == nil || *s.Lyricist != "Лермонтов" || s.Tempo == nil || *s.Tempo != "Andante" {
		t.Fatalf("passport fields = %+v", s)
	}
	b := byID[bare]
	if b == nil {
		t.Fatalf("score without passport %s not returned: %+v", bare, scores)
	}
	if b.Composer != nil || b.Lyricist != nil || b.Tempo != nil {
		t.Fatalf("score without passport must have nil fields: %+v", b)
	}
}

func TestScoreJSONDoesNotExposePassportFields(t *testing.T) {
	raw, err := json.Marshal(db.Score{})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"Composer", "Lyricist", "Tempo"} {
		if _, ok := got[key]; ok {
			t.Fatalf("public JSON of Score must not expose %q: %s", key, raw)
		}
	}
}
