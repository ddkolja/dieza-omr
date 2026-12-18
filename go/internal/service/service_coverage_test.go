package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

func TestMapNotFoundAndValidation(t *testing.T) {
	if got := mapNotFound(db.ErrNotFound, "op"); !errors.Is(got, ErrNotFound) {
		t.Fatalf("mapNotFound(ErrNotFound) = %v, want ErrNotFound", got)
	}
	wrapped := fmt.Errorf("wrap: %w", db.ErrNotFound)
	if got := mapNotFound(wrapped, "op"); !errors.Is(got, ErrNotFound) {
		t.Fatalf("mapNotFound(wrapped ErrNotFound) = %v, want ErrNotFound", got)
	}
	other := errors.New("connection lost")
	got := mapNotFound(other, "load score")
	if errors.Is(got, ErrNotFound) || !errors.Is(got, other) || !strings.Contains(got.Error(), "load score") {
		t.Fatalf("mapNotFound(other) = %v", got)
	}

	svc := New(nil)
	defer svc.Close()
	for _, sub := range []string{"", "   ", "\t\n"} {
		if _, err := svc.AccountByOIDC(context.Background(), sub, "a@b.c", true, "Name"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("AccountByOIDC(%q) = %v, want ErrInvalid", sub, err)
		}
	}
}

func TestServiceAccountsAdminBillingIntegration(t *testing.T) {
	d := dbtest.Open(t)
	svc := New(d)
	defer svc.Close()
	ctx := context.Background()

	if err := svc.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	// AccountCreate, AccountByID, AccountByIdentity, SearchAccounts
	acc1, err := svc.AccountCreate(ctx, 81001, "Alice Service")
	if err != nil {
		t.Fatalf("AccountCreate: %v", err)
	}
	gotByID, err := svc.AccountByID(ctx, acc1.ID)
	if err != nil || gotByID.ID != acc1.ID {
		t.Fatalf("AccountByID = (%+v, %v)", gotByID, err)
	}
	if _, err := svc.AccountByID(ctx, 99999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing AccountByID = %v, want ErrNotFound", err)
	}

	accTG, err := svc.AccountByIdentity(ctx, "telegram", "tg-81002", "Bob TG", nil)
	if err != nil {
		t.Fatalf("AccountByIdentity new: %v", err)
	}
	accTGAgain, err := svc.AccountByIdentity(ctx, "telegram", "tg-81002", "Bob TG", nil)
	if err != nil || accTGAgain.ID != accTG.ID {
		t.Fatalf("AccountByIdentity existing = (%+v, %v)", accTGAgain, err)
	}

	uid := int64(81003)
	accDieza, err := svc.AccountByIdentity(ctx, "dieza", "81003", "Carol", &uid)
	if err != nil || accDieza.DiezaUID != uid {
		t.Fatalf("AccountByIdentity dieza = (%+v, %v)", accDieza, err)
	}

	matches, err := svc.SearchAccounts(ctx, "Alice", 10)
	if err != nil || len(matches) == 0 {
		t.Fatalf("SearchAccounts = (%+v, %v)", matches, err)
	}

	if err := svc.AddSupportMessage(ctx, "alice@example.com", "Need help with score"); err != nil {
		t.Fatalf("AddSupportMessage: %v", err)
	}

	// API token lookup
	rawHash := sha256.Sum256([]byte("secret-api-token"))
	tokenHex := hex.EncodeToString(rawHash[:])
	if _, err := d.Exec(ctx, `INSERT INTO api_token (token_hash, account_id) VALUES (decode(#{h}, 'hex'), #{id})`,
		db.P("h", tokenHex), db.P("id", acc1.ID)); err != nil {
		t.Fatal(err)
	}
	tokAcc, err := svc.AccountByAPIToken(ctx, tokenHex)
	if err != nil || tokAcc.ID != acc1.ID {
		t.Fatalf("AccountByAPIToken = (%+v, %v)", tokAcc, err)
	}
	if _, err := svc.AccountByAPIToken(ctx, strings.Repeat("ff", 32)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing AccountByAPIToken = %v, want ErrNotFound", err)
	}

	// Admin, Grants, Promos
	ok, err := svc.Entitled(ctx, acc1.ID)
	if err != nil || ok {
		t.Fatalf("initial Entitled = (%v, %v), want (false, nil)", ok, err)
	}
	if err := svc.SetAdmin(ctx, acc1.ID, true); err != nil {
		t.Fatalf("SetAdmin(true): %v", err)
	}
	if ok, err := svc.Entitled(ctx, acc1.ID); err != nil || !ok {
		t.Fatalf("Entitled after SetAdmin(true) = (%v, %v)", ok, err)
	}
	if err := svc.SetAdmin(ctx, acc1.ID, false); err != nil {
		t.Fatalf("SetAdmin(false): %v", err)
	}
	if ok, err := svc.Entitled(ctx, acc1.ID); err != nil || ok {
		t.Fatalf("Entitled after SetAdmin(false) = (%v, %v)", ok, err)
	}
	if err := svc.GrantAccess(ctx, acc1.ID, 7, "vip"); err != nil {
		t.Fatalf("GrantAccess: %v", err)
	}
	if ok, err := svc.Entitled(ctx, acc1.ID); err != nil || !ok {
		t.Fatalf("Entitled after GrantAccess = (%v, %v)", ok, err)
	}
	grants, err := svc.ActiveGrants(ctx)
	if err != nil || len(grants) == 0 {
		t.Fatalf("ActiveGrants = (%+v, %v)", grants, err)
	}
	if err := svc.RevokeGrants(ctx, acc1.ID); err != nil {
		t.Fatalf("RevokeGrants: %v", err)
	}
	if ok, err := svc.Entitled(ctx, acc1.ID); err != nil || ok {
		t.Fatalf("Entitled after RevokeGrants = (%v, %v)", ok, err)
	}

	if err := svc.CreatePromoCode(ctx, "SVC10", 10, 2, "two-uses"); err != nil {
		t.Fatalf("CreatePromoCode: %v", err)
	}
	promos, err := svc.PromoCodes(ctx)
	if err != nil || len(promos) == 0 {
		t.Fatalf("PromoCodes = (%+v, %v)", promos, err)
	}
	if err := svc.SetPromoActive(ctx, "SVC10", false); err != nil {
		t.Fatalf("SetPromoActive(false): %v", err)
	}
	if err := svc.SetPromoActive(ctx, "SVC10", true); err != nil {
		t.Fatalf("SetPromoActive(true): %v", err)
	}
	if _, err := svc.RedeemPromo(ctx, acc1.ID, "NOPE"); !errors.Is(err, db.ErrPromoUnknown) {
		t.Fatalf("unknown promo err = %v", err)
	}
	if until, err := svc.RedeemPromo(ctx, acc1.ID, "SVC10"); err != nil || until.Before(time.Now()) {
		t.Fatalf("RedeemPromo = (%v, %v)", until, err)
	}
	if _, err := svc.RedeemPromo(ctx, acc1.ID, "SVC10"); !errors.Is(err, db.ErrPromoUsed) {
		t.Fatalf("reused promo err = %v", err)
	}
	if until, err := svc.RedeemPromo(ctx, accTG.ID, "SVC10"); err != nil || until.Before(time.Now()) {
		t.Fatalf("RedeemPromo second account = (%v, %v)", until, err)
	}
	if _, err := svc.RedeemPromo(ctx, accDieza.ID, "SVC10"); !errors.Is(err, db.ErrPromoLimit) {
		t.Fatalf("limit promo err = %v", err)
	}

	// Billing: Stripe & App Store
	periodEnd := time.Now().Add(30 * 24 * time.Hour)
	if err := svc.UpsertStripeSubscription(ctx, accTG.ID, "sub_123", periodEnd); err != nil {
		t.Fatalf("UpsertStripeSubscription: %v", err)
	}
	subAccID, err := svc.StripeSubscriptionAccount(ctx, "sub_123")
	if err != nil || subAccID != accTG.ID {
		t.Fatalf("StripeSubscriptionAccount = (%d, %v)", subAccID, err)
	}
	if _, err := svc.StripeSubscriptionAccount(ctx, "sub_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing StripeSubscriptionAccount = %v", err)
	}
	if err := svc.UpdateStripeSubscription(ctx, accTG.ID, "active", periodEnd.Add(24*time.Hour)); err != nil {
		t.Fatalf("UpdateStripeSubscription: %v", err)
	}
	if err := svc.GrantEntitlement(ctx, accTG.ID, "stripe", "sub_123", periodEnd, "stripe"); err != nil {
		t.Fatalf("GrantEntitlement: %v", err)
	}
	if err := svc.MarkStripePastDue(ctx, accTG.ID); err != nil {
		t.Fatalf("MarkStripePastDue: %v", err)
	}
	if err := svc.RevokeStripeEntitlement(ctx, accTG.ID, "sub_123"); err != nil {
		t.Fatalf("RevokeStripeEntitlement: %v", err)
	}

	if _, err := svc.AppStoreReceiptAccount(ctx, "tx_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing AppStoreReceiptAccount = %v", err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO appstore_receipt (account_id, original_transaction_id) VALUES (#{a}, 'tx_999')`, db.P("a", accTG.ID)); err != nil {
		t.Fatal(err)
	}
	appAccID, err := svc.AppStoreReceiptAccount(ctx, "tx_999")
	if err != nil || appAccID != accTG.ID {
		t.Fatalf("AppStoreReceiptAccount = (%d, %v)", appAccID, err)
	}
	if err := svc.GrantAppStoreEntitlementByReceipt(ctx, "tx_999", periodEnd); err != nil {
		t.Fatalf("GrantAppStoreEntitlementByReceipt: %v", err)
	}
	if err := svc.RevokeAppStoreEntitlement(ctx, "tx_999"); err != nil {
		t.Fatalf("RevokeAppStoreEntitlement: %v", err)
	}
}

func TestServiceScoresRunsEditsDatasetIntegration(t *testing.T) {
	d := dbtest.Open(t)
	svc := New(d)
	defer svc.Close()
	ctx := context.Background()

	owner := dbtest.Account(t, d, 82001)
	other := dbtest.Account(t, d, 82002)

	// Scores
	hashHex := strings.Repeat("ab", 32)
	sc, err := svc.CreateScore(ctx, db.NewScore{
		AccountID: owner.ID, Title: "Sosna", SourcePath: "/tmp/old.pdf", SHA256Hex: hashHex, PageCount: 3, TrainConsent: true,
	})
	if err != nil {
		t.Fatalf("CreateScore: %v", err)
	}
	if card, err := svc.ScoreCard(ctx, owner.ID, sc.ID); err != nil || card.Title != "Sosna" {
		t.Fatalf("ScoreCard owner = (%+v, %v)", card, err)
	}
	if _, err := svc.ScoreCard(ctx, other.ID, sc.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ScoreCard other = %v, want ErrNotFound", err)
	}
	if list, err := svc.ListScores(ctx, owner.ID, 10, 0); err != nil || len(list) != 1 {
		t.Fatalf("ListScores = (%+v, %v)", list, err)
	}
	if p, err := svc.ScoreSourcePath(ctx, owner.ID, sc.ID); err != nil || p != "/tmp/old.pdf" {
		t.Fatalf("ScoreSourcePath = (%q, %v)", p, err)
	}
	if n, err := svc.ScorePageCount(ctx, owner.ID, sc.ID); err != nil || n != 3 {
		t.Fatalf("ScorePageCount = (%d, %v)", n, err)
	}
	newTitle := "Sosna Updated"
	if err := svc.PatchScore(ctx, owner.ID, sc.ID, db.ScorePatch{Title: &newTitle}); err != nil {
		t.Fatalf("PatchScore: %v", err)
	}
	if err := svc.PatchScore(ctx, other.ID, sc.ID, db.ScorePatch{Title: &newTitle}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("PatchScore other = %v, want ErrNotFound", err)
	}
	if err := svc.SetScoreHeader(ctx, sc.ID, "Taneev", "Lermontov", "Andante"); err != nil {
		t.Fatalf("SetScoreHeader: %v", err)
	}
	if foundID, err := svc.FindScoreIDByHash(ctx, owner.ID, hashHex); err != nil || foundID != sc.ID {
		t.Fatalf("FindScoreIDByHash = (%q, %v)", foundID, err)
	}
	if _, err := svc.FindScoreIDByHash(ctx, owner.ID, strings.Repeat("cd", 32)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing FindScoreIDByHash = %v", err)
	}
	if st, err := svc.ScorePassportState(ctx, sc.ID); err != nil || st.PassportEmpty {
		t.Fatalf("ScorePassportState = (%+v, %v)", st, err)
	}
	if err := svc.RepointScoreSource(ctx, "/tmp/old.pdf", "/tmp/new.pdf"); err != nil {
		t.Fatalf("RepointScoreSource: %v", err)
	}

	// Dataset
	pieceID, err := svc.UpsertSyntheticPiece(ctx, db.NewSyntheticPiece{
		Title: "Synth1", DocType: "choir", TruthPath: "/tmp/truth.musicxml", Split: "train",
	})
	if err != nil || pieceID <= 0 {
		t.Fatalf("UpsertSyntheticPiece = (%d, %v)", pieceID, err)
	}
	sampleHex := strings.Repeat("11", 32)
	if added, err := svc.AddPageSegSample(ctx, pieceID, "/tmp/p1.png", `{"dpi":300}`, sampleHex); err != nil || !added {
		t.Fatalf("AddPageSegSample first = (%v, %v)", added, err)
	}
	if added, err := svc.AddPageSegSample(ctx, pieceID, "/tmp/p1.png", `{"dpi":300}`, sampleHex); err != nil || added {
		t.Fatalf("AddPageSegSample dup = (%v, %v)", added, err)
	}
	if paths, err := svc.SourcePaths(ctx); err != nil || len(paths) == 0 {
		t.Fatalf("SourcePaths = (%v, %v)", paths, err)
	}
	if err := svc.Audit(ctx, owner.ID, "upload", "score", sc.ID, map[string]any{"pages": 3}); err != nil {
		t.Fatalf("Audit: %v", err)
	}

	// Runs, Worker queue, Exports, Edits, Saved
	if _, err := svc.DequeueRun(ctx, "w-empty"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty DequeueRun = %v, want ErrNotFound", err)
	}
	run, err := svc.EnqueueRun(ctx, sc.ID, []int{1, 2}, "v1", "go", nil)
	if err != nil {
		t.Fatalf("EnqueueRun: %v", err)
	}
	if lr, err := svc.LatestRun(ctx, sc.ID); err != nil || lr.ID != run.ID {
		t.Fatalf("LatestRun = (%+v, %v)", lr, err)
	}
	if lrid, err := svc.LatestRunID(ctx, sc.ID); err != nil || lrid != run.ID {
		t.Fatalf("LatestRunID = (%d, %v)", lrid, err)
	}
	if lrid, err := svc.LatestRunIDForAccount(ctx, owner.ID, sc.ID); err != nil || lrid != run.ID {
		t.Fatalf("LatestRunIDForAccount = (%d, %v)", lrid, err)
	}
	if act, err := svc.LatestActiveRun(ctx, owner.ID, sc.ID); err != nil || act.ID != run.ID {
		t.Fatalf("LatestActiveRun = (%+v, %v)", act, err)
	}
	if ref, err := svc.RunRef(ctx, owner.ID, run.ID); err != nil || ref.ScoreID != sc.ID {
		t.Fatalf("RunRef = (%+v, %v)", ref, err)
	}
	if sid, err := svc.ScoreIDForRun(ctx, owner.ID, run.ID); err != nil || sid != sc.ID {
		t.Fatalf("ScoreIDForRun = (%q, %v)", sid, err)
	}

	deq, err := svc.DequeueRun(ctx, "worker-cov")
	if err != nil || deq.ID != run.ID {
		t.Fatalf("DequeueRun = (%+v, %v)", deq, err)
	}
	if err := svc.SetRunPassport(ctx, run.ID, `{"title":"Sosna"}`); err != nil {
		t.Fatalf("SetRunPassport: %v", err)
	}
	if err := svc.SetRunProgress(ctx, run.ID, 50); err != nil {
		t.Fatalf("SetRunProgress: %v", err)
	}
	if err := svc.SavePageStatus(ctx, db.PageStatus{RunID: run.ID, Page: 1, Status: "done", Measures: 10, Notes: 40, Seconds: 0.5, WarningsJSON: "[]"}); err != nil {
		t.Fatalf("SavePageStatus: %v", err)
	}
	if err := svc.AddExport(ctx, run.ID, "musicxml", "/tmp/out.musicxml", strings.Repeat("22", 32)); err != nil {
		t.Fatalf("AddExport: %v", err)
	}
	exports, err := svc.RunExports(ctx, run.ID)
	if err != nil || len(exports) != 1 {
		t.Fatalf("RunExports = (%+v, %v)", exports, err)
	}
	if p, err := svc.RunExportPathByIndex(ctx, run.ID, 0); err != nil || p != "/tmp/out.musicxml" {
		t.Fatalf("RunExportPathByIndex = (%q, %v)", p, err)
	}
	if p, err := svc.AccountExportPath(ctx, owner.ID, exports[0].ID); err != nil || p != "/tmp/out.musicxml" {
		t.Fatalf("AccountExportPath = (%q, %v)", p, err)
	}
	if p, err := svc.ExportPathByID(ctx, owner.ID, int(run.ID), int(exports[0].ID)); err != nil || p != "/tmp/out.musicxml" {
		t.Fatalf("ExportPathByID = (%q, %v)", p, err)
	}
	if p, err := svc.ScoreExportPathByIndex(ctx, owner.ID, sc.ID, 0); err != nil || p != "/tmp/out.musicxml" {
		t.Fatalf("ScoreExportPathByIndex = (%q, %v)", p, err)
	}
	if err := svc.CompleteRun(ctx, run.ID, "done", nil); err != nil {
		t.Fatalf("CompleteRun: %v", err)
	}
	if p, err := svc.LatestMusicXMLExport(ctx, owner.ID, sc.ID); err != nil || p != "/tmp/out.musicxml" {
		t.Fatalf("LatestMusicXMLExport = (%q, %v)", p, err)
	}

	// Edits & Saved
	num, err := svc.AddPitchEdit(ctx, db.NewPitchEdit{
		ID: "e1", RunID: run.ID, Source: "export:0", Path: "/tmp/edit1.musicxml",
		ChangeJSON: `{"type":"note_pitch"}`, NoteID: "n1", PitchJSON: `{"step":"D","octave":4}`,
	})
	if err != nil || num != 1 {
		t.Fatalf("AddPitchEdit = (%d, %v)", num, err)
	}
	if brief, err := svc.RunEditsBrief(ctx, run.ID); err != nil || len(brief) != 1 {
		t.Fatalf("RunEditsBrief = (%+v, %v)", brief, err)
	}
	if edits, err := svc.RunEdits(ctx, run.ID); err != nil || len(edits) != 1 {
		t.Fatalf("RunEdits = (%+v, %v)", edits, err)
	}
	if p, err := svc.RunEditPath(ctx, run.ID, "e1"); err != nil || p != "/tmp/edit1.musicxml" {
		t.Fatalf("RunEditPath = (%q, %v)", p, err)
	}
	if p, err := svc.ScoreEditPath(ctx, owner.ID, sc.ID, "e1"); err != nil || p != "/tmp/edit1.musicxml" {
		t.Fatalf("ScoreEditPath = (%q, %v)", p, err)
	}
	if ref, err := svc.LatestExportSource(ctx, owner.ID, sc.ID, 0); err != nil || ref.RunID != run.ID {
		t.Fatalf("LatestExportSource = (%+v, %v)", ref, err)
	}
	if ref, err := svc.LatestEditSource(ctx, owner.ID, sc.ID, "e1"); err != nil || ref.RunID != run.ID {
		t.Fatalf("LatestEditSource = (%+v, %v)", ref, err)
	}
	if err := svc.SaveLatestResult(ctx, owner.ID, sc.ID); err != nil {
		t.Fatalf("SaveLatestResult: %v", err)
	}
	if sr, err := svc.SavedResult(ctx, owner.ID, sc.ID); err != nil || sr == nil {
		t.Fatalf("SavedResult = (%+v, %v)", sr, err)
	}
	if p, err := svc.SavedExportPath(ctx, owner.ID, sc.ID); err != nil || p != "/tmp/out.musicxml" {
		t.Fatalf("SavedExportPath = (%q, %v)", p, err)
	}
	if ref, err := svc.SavedScoreSource(ctx, owner.ID, sc.ID); err != nil || ref.RunID != run.ID {
		t.Fatalf("SavedScoreSource = (%+v, %v)", ref, err)
	}
	if err := svc.DeleteSavedResult(ctx, owner.ID, sc.ID); err != nil {
		t.Fatalf("DeleteSavedResult: %v", err)
	}

	// Cancel / Resume
	run2, err := svc.EnqueueRun(ctx, sc.ID, []int{1}, "v1", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if stopped, err := svc.CancelRun(ctx, run2.ID, "stop"); err != nil || !stopped {
		t.Fatalf("CancelRun = (%v, %v)", stopped, err)
	}
	if err := svc.ResumeRun(ctx, owner.ID, sc.ID); err != nil {
		t.Fatalf("ResumeRun: %v", err)
	}
	if err := svc.CancelActiveRuns(ctx, owner.ID, sc.ID, "stop-all"); err != nil {
		t.Fatalf("CancelActiveRuns: %v", err)
	}

	// DeleteScore
	if err := svc.DeleteScore(ctx, owner.ID, sc.ID); err != nil {
		t.Fatalf("DeleteScore: %v", err)
	}
	if _, err := svc.ScoreCard(ctx, owner.ID, sc.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ScoreCard after delete = %v, want ErrNotFound", err)
	}
}
