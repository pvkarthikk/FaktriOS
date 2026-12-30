package approvalcombined_test

import (
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestSPEC12_SoloSelfReviewOrdinaryOnlyAndChangeSetNonSelfBothProfiles(t *testing.T) {
	// 1. SOLO profile: ordinary work allows audited self-review; linked changeset FORBIDS self-review!
	t.Run("solo", func(t *testing.T) {
		t.Setenv("FAKTRI_HOME", t.TempDir())
		ctx, err := profiles.NewContext("full")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(ctx.Dispose)

		au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
		ap, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
		aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
		_, _ = au.InitAdmin("usr_solo", "solo")
		_ = au.AddUser("usr_solo", "usr_peer", "Peer", authseam.RoleApprover)

		// Ordinary run_review self-approval succeeds with SelfApproved=true and audit record.
		ord, err := ap.CreateCombined(appseam.CreateRequest{
			RunID: "r1", BayID: "bay-a", Kind: appseam.SubjectRunReview, BoundDigest: "sha256:1111", InitiatorIDs: []string{"usr_solo"},
		})
		if err != nil {
			t.Fatal(err)
		}
		dec, err := ap.Decide(ord.ID, ord.BoundDigest, "usr_solo", true, "solo ok")
		if err != nil {
			t.Fatalf("expected solo ordinary self-review allowed, got %v", err)
		}
		if !dec.SelfApproved {
			t.Fatal("expected SelfApproved=true on solo ordinary self-review")
		}
		events, _ := aud.List(auditseam.Filter{Limit: 20})
		foundSelfAudit := false
		for _, e := range events {
			if e.Action == "approval_approved" && e.Target == ord.ID && strings.Contains(e.PayloadJSON, `"self_approved":true`) {
				foundSelfAudit = true
			}
		}
		if !foundSelfAudit {
			t.Fatalf("expected structured self_approved:true audit event for %s", ord.ID)
		}

		// Linked change_set_review self-approval MUST be denied even in solo!
		cs, err := ap.CreateCombined(appseam.CreateRequest{
			RunID: "cs1", BayID: "bay-a", Kind: appseam.SubjectChangeSetReview, BoundDigest: "sha256:2222",
			InitiatorIDs: []string{"usr_solo"}, MemberBays: []string{"bay-a", "bay-b"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ap.Decide(cs.ID, cs.BoundDigest, "usr_solo", true, "self"); err == nil || !strings.Contains(err.Error(), "self_approval_forbidden") {
			t.Fatalf("expected solo changeset self-approval forbidden, got %v", err)
		}
		// Independent approver holding scope on both bays succeeds.
		if _, err := ap.Decide(cs.ID, cs.BoundDigest, "usr_peer", true, "independent ok"); err != nil {
			t.Fatalf("expected independent peer approval on solo changeset to succeed, got %v", err)
		}
	})

	// 2. TEAM profile: ordinary self-review denied; changeset requires scope on EVERY member bay & non-self.
	t.Run("team", func(t *testing.T) {
		t.Setenv("FAKTRI_HOME", t.TempDir())
		ctx, err := profiles.NewContext("full")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(ctx.Dispose)

		au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
		ap, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
		_, _ = au.InitAdmin("usr_admin", "team")
		_ = au.AddUser("usr_admin", "usr_author", "Author", authseam.RoleApprover)
		_ = au.AddUser("usr_admin", "usr_only_a", "OnlyA", authseam.RoleViewer)
		_ = au.GrantRole("usr_admin", "usr_only_a", authseam.RoleApprover, "bay", "bay-a")
		_ = au.AddUser("usr_admin", "usr_both", "Both", authseam.RoleApprover)

		ord, _ := ap.CreateCombined(appseam.CreateRequest{
			RunID: "r2", BayID: "bay-a", Kind: appseam.SubjectRunReview, BoundDigest: "sha256:3333", InitiatorIDs: []string{"usr_author"},
		})
		if _, err := ap.Decide(ord.ID, ord.BoundDigest, "usr_author", true, "self"); err == nil || !strings.Contains(err.Error(), "self_approval_forbidden") {
			t.Fatalf("expected team ordinary self-approval forbidden, got %v", err)
		}

		cs, _ := ap.CreateCombined(appseam.CreateRequest{
			RunID: "cs2", BayID: "bay-a", Kind: appseam.SubjectChangeSetReview, BoundDigest: "sha256:4444",
			InitiatorIDs: []string{"usr_author"}, MemberBays: []string{"bay-a", "bay-b"},
		})
		if _, err := ap.Decide(cs.ID, cs.BoundDigest, "usr_author", true, "self"); err == nil || !strings.Contains(err.Error(), "self_approval_forbidden") {
			t.Fatalf("expected team changeset self-approval forbidden, got %v", err)
		}
		if _, err := ap.Decide(cs.ID, cs.BoundDigest, "usr_only_a", true, "missing bay-b"); err == nil {
			t.Fatal("expected approver missing bay-b scope to be denied")
		}
		if _, err := ap.Decide(cs.ID, cs.BoundDigest, "usr_both", true, "ok"); err != nil {
			t.Fatalf("expected independent approver with both bay scopes to succeed, got %v", err)
		}
	})
}
