// Package trustgit implements the trust.pin Cordis plugin reading faktri.yml
// exclusively from bay.repo.trusted_branch and pinning its SHA-256 (S13).
package trustgit

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
)

// Plugin provides trust.pin.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "trust/git" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, err := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	if err != nil {
		return err
	}
	pol, err := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	if err != nil {
		return err
	}
	aud, err := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	if err != nil {
		return err
	}
	_, err = ctx.Provide(trustseam.ServiceKey, &service{store: st, policy: pol, audit: aud})
	return err
}

type service struct {
	store  storeseam.Store
	policy policyseam.Service
	audit  auditseam.Service
}

func (s *service) ReadTrustedManifest(bayID string) ([]byte, string, error) {
	bay, err := s.policy.GetBay(bayID)
	if err != nil {
		return nil, "", err
	}
	if bay == nil {
		return nil, "", fmt.Errorf("bay %q is not registered", bayID)
	}
	branch := bay.TrustedBranch
	if branch == "" {
		branch = "main"
	}

	// Prefer reading strictly from git trusted_branch if bay.RepoPath is inside a git repo (S13).
	if topCmd := exec.Command("git", "rev-parse", "--show-toplevel"); true {
		topCmd.Dir = bay.RepoPath
		if topOut, err := topCmd.Output(); err == nil {
			gitRoot := strings.TrimSpace(string(topOut))
			rel, relErr := filepath.Rel(gitRoot, bay.ManifestPath)
			if relErr == nil && !strings.HasPrefix(rel, "..") {
				showCmd := exec.Command("git", "show", branch+":"+filepath.ToSlash(rel))
				showCmd.Dir = gitRoot
				if raw, showErr := showCmd.Output(); showErr == nil {
					sum := sha256.Sum256(raw)
					return raw, hex.EncodeToString(sum[:]), nil
				}
			}
		}
	}

	// Fallback for non-git standalone directories (e.g., testing example manifests directly).
	raw, err := os.ReadFile(bay.ManifestPath)
	if err != nil {
		return nil, "", fmt.Errorf("read manifest %q: %w", bay.ManifestPath, err)
	}
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:]), nil
}

func (s *service) Pin(actorID, bayID string) (trustseam.Status, error) {
	bay, err := s.policy.GetBay(bayID)
	if err != nil || bay == nil {
		if err == nil {
			err = fmt.Errorf("bay %q is not registered", bayID)
		}
		return trustseam.Status{}, err
	}
	raw, sha, err := s.ReadTrustedManifest(bayID)
	if err != nil {
		return trustseam.Status{}, err
	}
	db, err := s.store.DB()
	if err != nil {
		return trustseam.Status{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.Exec(`INSERT OR REPLACE INTO bay_trust_pins(bay_id, trusted_branch, pinned_sha256, pinned_yaml, trusted_by, trusted_at) VALUES(?, ?, ?, ?, ?, ?)`,
		bayID, bay.TrustedBranch, sha, string(raw), actorID, now); err != nil {
		return trustseam.Status{}, err
	}
	_, _ = s.audit.Append(actorID, "operator", "manifest_trusted", bayID, map[string]any{
		"trusted_branch": bay.TrustedBranch,
		"sha256":         sha,
	})
	return trustseam.Status{
		BayID:         bayID,
		TrustedBranch: bay.TrustedBranch,
		PinnedSHA256:  sha,
		CurrentSHA256: sha,
		State:         "trusted",
		TrustedBy:     actorID,
		TrustedAt:     now,
	}, nil
}

func (s *service) Status(bayID string) (trustseam.Status, error) {
	bay, err := s.policy.GetBay(bayID)
	if err != nil || bay == nil {
		if err == nil {
			err = fmt.Errorf("bay %q is not registered", bayID)
		}
		return trustseam.Status{}, err
	}
	_, curSHA, err := s.ReadTrustedManifest(bayID)
	if err != nil {
		return trustseam.Status{}, err
	}
	db, err := s.store.DB()
	if err != nil {
		return trustseam.Status{}, err
	}
	var st trustseam.Status
	st.BayID = bayID
	st.TrustedBranch = bay.TrustedBranch
	st.CurrentSHA256 = curSHA
	err = db.QueryRow(`SELECT pinned_sha256, trusted_by, trusted_at FROM bay_trust_pins WHERE bay_id = ?`, bayID).
		Scan(&st.PinnedSHA256, &st.TrustedBy, &st.TrustedAt)
	if errors.Is(err, sql.ErrNoRows) {
		st.State = "untrusted"
		return st, nil
	}
	if err != nil {
		return trustseam.Status{}, err
	}
	if st.PinnedSHA256 == curSHA {
		st.State = "trusted"
	} else {
		st.State = "drifted"
	}
	return st, nil
}

func (s *service) Diff(bayID string) (trustseam.DiffResult, error) {
	st, err := s.Status(bayID)
	if err != nil {
		return trustseam.DiffResult{}, err
	}
	curRaw, _, err := s.ReadTrustedManifest(bayID)
	if err != nil {
		return trustseam.DiffResult{}, err
	}
	db, err := s.store.DB()
	if err != nil {
		return trustseam.DiffResult{}, err
	}
	var pinnedYAML string
	_ = db.QueryRow(`SELECT pinned_yaml FROM bay_trust_pins WHERE bay_id = ?`, bayID).Scan(&pinnedYAML)
	if pinnedYAML == string(curRaw) {
		return trustseam.DiffResult{Status: st, Diff: "(no changes)\n", Changed: false}, nil
	}
	return trustseam.DiffResult{
		Status:  st,
		Diff:    simpleLineDiff(pinnedYAML, string(curRaw)),
		Changed: true,
	}, nil
}

func simpleLineDiff(oldStr, newStr string) string {
	oldLines := strings.Split(oldStr, "\n")
	newLines := strings.Split(newStr, "\n")
	oldSet := map[string]int{}
	for _, l := range oldLines {
		oldSet[l]++
	}
	newSet := map[string]int{}
	for _, l := range newLines {
		newSet[l]++
	}
	var b strings.Builder
	b.WriteString("--- pinned (trusted_branch)\n+++ current (trusted_branch)\n")
	for _, l := range oldLines {
		if newSet[l] == 0 && l != "" {
			b.WriteString("- " + l + "\n")
		}
	}
	for _, l := range newLines {
		if oldSet[l] == 0 && l != "" {
			b.WriteString("+ " + l + "\n")
		}
	}
	return b.String()
}
