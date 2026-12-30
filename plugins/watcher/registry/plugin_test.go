package watcherreg_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	wseam "github.com/pvkarthikk/FaktriOS/internal/seams/watcher"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestK10_RealExternalWatchers(t *testing.T) {
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/sdk/releases/latest" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"tag_name":"v2.5.0","html_url":"https://github.com/acme/sdk/releases/tag/v2.5.0","body":"notes"}`))
	}))
	defer ghSrv.Close()

	npmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lodash/latest" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"version":"4.17.22"}`))
	}))
	defer npmSrv.Close()

	pypiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/pypi/requests/json" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"info":{"version":"2.32.3","summary":"HTTP for Humans"}}`))
	}))
	defer pypiSrv.Close()

	cratesSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/crates/serde" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"crate":{"max_stable_version":"1.0.215","newest_version":"1.0.215"}}`))
	}))
	defer cratesSrv.Close()

	t.Setenv("FAKTRI_HOME", t.TempDir())
	t.Setenv("FAKTRI_GITHUB_API_URL", ghSrv.URL)
	t.Setenv("FAKTRI_NPM_REGISTRY_URL", npmSrv.URL)
	t.Setenv("FAKTRI_PYPI_URL", pypiSrv.URL)
	t.Setenv("FAKTRI_CRATES_URL", cratesSrv.URL)

	ctx, err := profiles.NewContext("local-daemon")
	if err != nil {
		t.Fatalf("mount local-daemon: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	wr, _ := cordis.MustUse[wseam.Registry](ctx, wseam.ServiceKey)
	for _, tc := range []struct {
		src, ref, bay string
	}{
		{"github", "acme/sdk", "ext-sdk"},
		{"registry", "npm:lodash", "ext-lodash"},
		{"registry", "pypi:requests", "ext-requests"},
		{"registry", "crates:serde", "ext-serde"},
	} {
		hid, changed, err := wr.PollOnce(tc.src, tc.ref, tc.bay)
		if err != nil || !changed || hid == "" {
			t.Fatalf("K10 PollOnce(%s,%s) failed: hid=%q changed=%v err=%v", tc.src, tc.ref, hid, changed, err)
		}
		// Second poll returns changed=false (deduplicated against external_watch_state).
		if _, changed2, err := wr.PollOnce(tc.src, tc.ref, tc.bay); err != nil || changed2 {
			t.Fatalf("K10 expected dedup on second poll (%s,%s): changed=%v err=%v", tc.src, tc.ref, changed2, err)
		}
	}
}
