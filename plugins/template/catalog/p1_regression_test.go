package templatecatalog_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	tplseam "github.com/pvkarthikk/FaktriOS/internal/seams/template"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func buildTarGz(entries map[string][]byte) []byte {
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for name, content := range entries {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))})
		_, _ = tw.Write(content)
	}
	_ = tw.Close()
	_ = gzw.Close()
	return buf.Bytes()
}

func TestP1_21_TemplatePackRealArchiveExtractionAndSafety(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatalf("mount full: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "solo")
	tpl, _ := cordis.MustUse[tplseam.Catalog](ctx, tplseam.ServiceKey)

	rustRaw, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", "templates", "rust-tauri-desktop.template.json"))
	if err != nil {
		t.Fatalf("read sample template: %v", err)
	}

	// 1. Real .tar.gz extracted automatically with TemplateJSONs: nil.
	goodArchive := buildTarGz(map[string][]byte{"templates/rust-tauri-custom.json": rustRaw})
	goodSum := sha256.Sum256(goodArchive)
	if _, err := tpl.AddPack(tplseam.AddPackRequest{
		ID: "real-tar-pack", GitURL: "https://git.example/packs.git", CommitSHA: "deadbeef1234",
		ExpectedSHA256: hex.EncodeToString(goodSum[:]), ArchiveBytes: goodArchive, ActorID: "usr_admin",
	}); err != nil {
		t.Fatalf("P1.21 AddPack real tar.gz failed: %v", err)
	}
	if info, err := tpl.Show("rust-tauri-desktop"); err != nil || info == nil || info.ID != "rust-tauri-desktop" {
		t.Fatalf("expected extracted template in catalog, got %+v (%v)", info, err)
	}

	// 2. Reject path-traversal archive entry!
	badPathArchive := buildTarGz(map[string][]byte{"../evil.json": rustRaw})
	badPathSum := sha256.Sum256(badPathArchive)
	if _, err := tpl.AddPack(tplseam.AddPackRequest{
		ID: "evil-pack", GitURL: "https://git.example/evil.git", CommitSHA: "deadbeef5678",
		ExpectedSHA256: hex.EncodeToString(badPathSum[:]), ArchiveBytes: badPathArchive, ActorID: "usr_admin",
	}); err == nil {
		t.Fatal("P1.21 expected path traversal entry rejected")
	}

	// 3. Reject empty/invalid non-archive bytes!
	junk := []byte("not-a-tar-or-zip")
	junkSum := sha256.Sum256(junk)
	if _, err := tpl.AddPack(tplseam.AddPackRequest{
		ID: "junk-pack", GitURL: "https://git.example/junk.git", CommitSHA: "deadbeef9999",
		ExpectedSHA256: hex.EncodeToString(junkSum[:]), ArchiveBytes: junk, ActorID: "usr_admin",
	}); err == nil {
		t.Fatal("P1.21 expected non-archive bytes rejected")
	}
}
