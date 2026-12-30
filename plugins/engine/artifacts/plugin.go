// Package engineartifacts implements F10 produces/consumes SHA-256 artifact verification
// as a Cordis plugin hooking run/pre-stage and run/post-stage waterfalls.
package engineartifacts

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin hooks run/pre-stage and run/post-stage to enforce F10 SHA-256 artifact integrity.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "engine/artifacts" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(storeseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, err := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	if err != nil {
		return err
	}
	if _, err := ctx.Waterfall(engseam.EventPreStage, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		p := payload.(*engseam.StageHookPayload)
		if p.Workdir != "" && len(p.Stage.Consumes) > 0 {
			if err := verifyConsumes(st, p); err != nil {
				return p, err
			}
		}
		return next(p)
	}); err != nil {
		return err
	}
	_, err = ctx.Waterfall(engseam.EventPostStage, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		p := payload.(*engseam.StageHookPayload)
		if p.ExitCode == 0 && p.Workdir != "" && p.Stage.Produces != nil && (p.Stage.Produces.ValuesFile != "" || len(p.Stage.Produces.Artifacts) > 0) {
			if err := recordProduces(st, p); err != nil {
				return p, err
			}
		}
		return next(p)
	})
	return err
}

func fileSHA256(path string) (string, int64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", 0, err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), int64(len(b)), nil
}

func upsertArtifact(st storeseam.Store, runID, stageID, name, relPath, hash string, sz int64, now string) error {
	db, err := st.DB()
	if err != nil {
		return err
	}
	var idb [6]byte
	_, _ = rand.Read(idb[:])
	id := "art_" + hex.EncodeToString(idb[:])
	_, err = db.Exec(`INSERT INTO artifacts (id, run_id, stage_id, name, rel_path, sha256, size_bytes, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(run_id, stage_id, name) DO UPDATE SET rel_path=excluded.rel_path, sha256=excluded.sha256, size_bytes=excluded.size_bytes, created_at=excluded.created_at`,
		id, runID, stageID, name, relPath, hash, sz, now)
	return err
}

func recordProduces(st storeseam.Store, p *engseam.StageHookPayload) error {
	now := time.Now().UTC().Format(time.RFC3339)
	if p.Stage.Produces.ValuesFile != "" {
		if err := mseam.CheckContainedPath(p.Workdir, p.Stage.Produces.ValuesFile); err != nil {
			return fmt.Errorf("values_file %q path invalid (S15): %w", p.Stage.Produces.ValuesFile, err)
		}
		relValues := filepath.ToSlash(filepath.Join(".faktri", "run-context", "stages", p.Stage.ID, "values.json"))
		dstFull := filepath.Join(p.Workdir, filepath.FromSlash(relValues))
		if _, err := os.Stat(dstFull); err != nil {
			srcFull := filepath.Join(p.Workdir, filepath.FromSlash(p.Stage.Produces.ValuesFile))
			raw, rErr := os.ReadFile(srcFull)
			if rErr != nil {
				return fmt.Errorf("produced values_file missing at %q (F10): %w", p.Stage.Produces.ValuesFile, rErr)
			}
			if err := os.MkdirAll(filepath.Dir(dstFull), 0o755); err != nil {
				return err
			}
			_ = os.Chmod(dstFull, 0o644)
			if err := os.WriteFile(dstFull, raw, 0o444); err != nil {
				return err
			}
		}
		hash, sz, err := fileSHA256(dstFull)
		if err != nil {
			return fmt.Errorf("hash produced values.json for stage %q (F10): %w", p.Stage.ID, err)
		}
		if err := upsertArtifact(st, p.Run.ID, p.Stage.ID, "values.json", relValues, hash, sz, now); err != nil {
			return err
		}
	}
	for _, art := range p.Stage.Produces.Artifacts {
		if err := mseam.CheckContainedPath(p.Workdir, art.Path); err != nil {
			return fmt.Errorf("artifact %q path invalid (S15): %w", art.Name, err)
		}
		full := filepath.Join(p.Workdir, filepath.FromSlash(art.Path))
		hash, sz, err := fileSHA256(full)
		if err != nil {
			if art.Required != nil && !*art.Required {
				continue
			}
			return fmt.Errorf("produced artifact %q missing at %q (F10): %w", art.Name, art.Path, err)
		}
		if err := upsertArtifact(st, p.Run.ID, p.Stage.ID, art.Name, art.Path, hash, sz, now); err != nil {
			return err
		}
	}
	return nil
}

func verifyConsumes(st storeseam.Store, p *engseam.StageHookPayload) error {
	db, err := st.DB()
	if err != nil {
		return err
	}
	for _, c := range p.Stage.Consumes {
		lookupName := c.Artifact
		if lookupName == "" || lookupName == "values" || lookupName == "values.json" {
			lookupName = "values.json"
		}
		var relPath, expectedHash string
		err := db.QueryRow(`SELECT rel_path, sha256 FROM artifacts WHERE run_id = ? AND stage_id = ? AND name = ?`,
			p.Run.ID, c.FromStage, lookupName).Scan(&relPath, &expectedHash)
		if err != nil && lookupName == "values.json" && c.Artifact != "" && c.Artifact != "values.json" {
			err = db.QueryRow(`SELECT rel_path, sha256 FROM artifacts WHERE run_id = ? AND stage_id = ? AND name = ?`,
				p.Run.ID, c.FromStage, c.Artifact).Scan(&relPath, &expectedHash)
			if err == nil {
				lookupName = c.Artifact
			}
		}
		if err != nil {
			return fmt.Errorf("F10 artifact %s/%s not found for stage %s: %w", c.FromStage, lookupName, p.Stage.ID, err)
		}
		target := filepath.Join(p.Workdir, filepath.FromSlash(relPath))
		actualHash, _, err := fileSHA256(target)
		if err != nil {
			return fmt.Errorf("F10 artifact %s/%s unreadable at %s: %w", c.FromStage, lookupName, relPath, err)
		}
		if actualHash != expectedHash {
			return fmt.Errorf("F10 artifact integrity mismatch for %s/%s: expected sha256 %s, got %s (tampered)", c.FromStage, lookupName, expectedHash, actualHash)
		}

		var dst string
		if c.MountAs == "" {
			if lookupName == "values.json" {
				dst = filepath.Join(p.Workdir, ".faktri", "run-context", "stages", c.FromStage, "values.json")
			} else {
				dst = filepath.Join(p.Workdir, ".faktri", "run-context", "stages", c.FromStage, lookupName)
			}
		} else {
			if err := mseam.CheckContainedPath(p.Workdir, c.MountAs); err != nil {
				return err
			}
			cleaned := filepath.ToSlash(filepath.Clean(strings.ReplaceAll(c.MountAs, `\`, "/")))
			if strings.HasPrefix(cleaned, ".faktri/run-context/") {
				dst = filepath.Join(p.Workdir, filepath.FromSlash(cleaned))
			} else {
				dst = filepath.Join(p.Workdir, ".faktri", "run-context", filepath.FromSlash(cleaned))
			}
		}
		if filepath.Clean(dst) != filepath.Clean(target) {
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			data, err := os.ReadFile(target)
			if err != nil {
				return err
			}
			_ = os.Chmod(dst, 0o644)
			if err := os.WriteFile(dst, data, 0o444); err != nil {
				return err
			}
		}
	}
	return nil
}
