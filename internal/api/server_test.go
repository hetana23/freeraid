package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/inventory"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/storage/mock"
)

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestHealth(t *testing.T) {
	rec := get(t, newTest(""), "/api/v1/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content-type = %q", ct)
	}
}

func TestArraySummarizesDataDisks(t *testing.T) {
	rec := get(t, newTest(""), "/api/v1/array")
	var a storage.ArrayStatus
	if err := json.NewDecoder(rec.Body).Decode(&a); err != nil {
		t.Fatal(err)
	}
	// mock: data disks are 8 + 4 + 6 TB; parity and cache are excluded.
	if want := uint64(18_000_000_000_000); a.SizeBytes != want {
		t.Errorf("size = %d, want %d", a.SizeBytes, want)
	}
	if a.DataDisks != 3 || a.ParityDisks != 1 || !a.Protected {
		t.Errorf("unexpected summary: %+v", a)
	}
}

func TestDisks(t *testing.T) {
	rec := get(t, newTest(""), "/api/v1/disks")
	var d []storage.Disk
	if err := json.NewDecoder(rec.Body).Decode(&d); err != nil {
		t.Fatal(err)
	}
	if len(d) != 5 {
		t.Fatalf("got %d disks, want 5", len(d))
	}
}

func TestUnknownAPIReturnsJSON404(t *testing.T) {
	rec := get(t, newTest(""), "/api/v1/nope")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestSPAFallback(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "200.html"), []byte("spa"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "app.js"), []byte("js"), 0o644))
	h := newTest(dir)

	if body := get(t, h, "/storage").Body.String(); body != "spa" {
		t.Errorf("client route body = %q, want spa shell", body)
	}
	if body := get(t, h, "/app.js").Body.String(); body != "js" {
		t.Errorf("asset body = %q, want js", body)
	}
	// Traversal must never escape webDir: ServeMux redirects to the cleaned
	// path, and the cleaned path resolves inside webDir (→ SPA shell).
	if rec := get(t, h, "/../../etc/passwd"); strings.Contains(rec.Body.String(), "root:") {
		t.Errorf("traversal leaked a host file: %q", rec.Body.String())
	}
	if body := get(t, h, "/etc/passwd").Body.String(); body != "spa" {
		t.Errorf("cleaned traversal path body = %q, want spa shell", body)
	}
}

func newTest(webDir string) *Server {
	return New(Deps{Storage: mock.New(), Inventory: inventory.Mock{}, WebDir: webDir})
}

func TestInventoryEndpoints(t *testing.T) {
	h := newTest("")
	for _, p := range []string{"/api/v1/shares", "/api/v1/apps", "/api/v1/vms"} {
		rec := get(t, h, p)
		var items []map[string]any
		if err := json.NewDecoder(rec.Body).Decode(&items); err != nil || rec.Code != 200 || len(items) == 0 {
			t.Errorf("%s: code=%d len=%d err=%v", p, rec.Code, len(items), err)
		}
	}
}

func TestSystemIncludesMetricsWithoutSampler(t *testing.T) {
	rec := get(t, newTest(""), "/api/v1/system")
	var m map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["cpuPercent"]; !ok {
		t.Errorf("cpuPercent missing from %v", m)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
