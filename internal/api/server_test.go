package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/inventory"
	"github.com/freeraid/freeraid/internal/jobs"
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
	// mock: data disks are 8 + 4 + 6 + 4 TB; parity and cache are excluded.
	if want := uint64(22_000_000_000_000); a.SizeBytes != want {
		t.Errorf("size = %d, want %d", a.SizeBytes, want)
	}
	if a.DataDisks != 4 || a.ParityDisks != 1 || !a.Protected || a.Snapshot == nil {
		t.Errorf("unexpected summary: %+v", a)
	}
}

func TestDisks(t *testing.T) {
	rec := get(t, newTest(""), "/api/v1/disks")
	var d []storage.Disk
	if err := json.NewDecoder(rec.Body).Decode(&d); err != nil {
		t.Fatal(err)
	}
	if len(d) != 6 {
		t.Fatalf("got %d disks, want 6", len(d))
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
	return New(Deps{Storage: mock.New(), Inventory: inventory.NewMock(), WebDir: webDir})
}

func TestInventoryEndpoints(t *testing.T) {
	h := newTest("")
	for _, p := range []string{"/api/v1/shares", "/api/v1/apps", "/api/v1/vms", "/api/v1/network", "/api/v1/notifications"} {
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

func TestAppStartStop(t *testing.T) {
	h := newTest("")
	postCode := func(path string) int { return post(t, h, path, "").Code }
	if code := postCode("/api/v1/apps/Jellyfin/stop"); code != http.StatusNoContent {
		t.Fatalf("stop: %d", code)
	}
	var apps []inventory.App
	if err := json.NewDecoder(get(t, h, "/api/v1/apps").Body).Decode(&apps); err != nil {
		t.Fatal(err)
	}
	if apps[0].Name != "Jellyfin" || apps[0].State != inventory.AppStopped {
		t.Errorf("Jellyfin not stopped: %+v", apps[0])
	}
	if code := postCode("/api/v1/apps/Nope/start"); code != http.StatusNotFound {
		t.Errorf("unknown app: %d, want 404", code)
	}
	if code := get(t, h, "/api/v1/apps/Jellyfin/start").Code; code == http.StatusNoContent {
		t.Error("GET must not change state")
	}
}

// post sends a request from the local machine (writes are local-only).
func post(t *testing.T, h http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:50000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRefreshNotImplementedForMock(t *testing.T) {
	if rec := post(t, newTest(""), "/api/v1/storage/refresh", ""); rec.Code != http.StatusNotImplemented {
		t.Errorf("status = %d, want 501", rec.Code)
	}
}

func TestWritesFromOtherMachinesRejected(t *testing.T) {
	h := newTest("")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/storage/sync", nil)
	req.RemoteAddr = "192.168.1.50:51234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("remote write: status = %d, want 403", rec.Code)
	}
	// Reads stay open, and /system tells the UI it cannot write.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/system", nil)
	req.RemoteAddr = "192.168.1.50:51234"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var sys map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&sys); err != nil || sys["writable"] != false {
		t.Errorf("remote /system: code=%d writable=%v err=%v", rec.Code, sys["writable"], err)
	}
	// Explicitly allowed by config.
	open := New(Deps{Storage: mock.New(), Inventory: inventory.NewMock(), Jobs: jobs.NewManager("", nil), RemoteChanges: true})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/storage/refresh", nil)
	req.RemoteAddr = "192.168.1.50:51234"
	rec = httptest.NewRecorder()
	open.ServeHTTP(rec, req)
	if rec.Code == http.StatusForbidden {
		t.Error("allow_remote_changes must lift the restriction")
	}
}

func TestSyncJobLifecycle(t *testing.T) {
	jm := jobs.NewManager("", nil)
	h := New(Deps{Storage: mock.New(), Inventory: inventory.NewMock(), Jobs: jm})

	rec := post(t, h, "/api/v1/storage/sync", `{"force":false}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	var j jobs.Job
	if err := json.NewDecoder(rec.Body).Decode(&j); err != nil || j.Kind != "sync" || j.State != jobs.Running {
		t.Fatalf("job: %+v err=%v", j, err)
	}
	if rec := post(t, h, "/api/v1/storage/scrub", ""); rec.Code != http.StatusConflict {
		t.Errorf("second job: %d, want 409", rec.Code)
	}
	if rec := get(t, h, "/api/v1/jobs/"+j.ID); rec.Code != http.StatusOK {
		t.Errorf("get job: %d", rec.Code)
	}
	if rec := post(t, h, "/api/v1/jobs/"+j.ID+"/cancel", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("cancel: %d", rec.Code)
	}
	jm.Wait()
	var list []jobs.Job
	if err := json.NewDecoder(get(t, h, "/api/v1/jobs").Body).Decode(&list); err != nil || len(list) != 1 || list[0].State != jobs.Cancelled {
		t.Fatalf("list after cancel: %+v err=%v", list, err)
	}
	if rec := post(t, h, "/api/v1/jobs/"+j.ID+"/cancel", ""); rec.Code != http.StatusConflict {
		t.Errorf("cancel finished job: %d, want 409", rec.Code)
	}
}

func TestScrubRejectsBadPercent(t *testing.T) {
	h := New(Deps{Storage: mock.New(), Inventory: inventory.NewMock(), Jobs: jobs.NewManager("", nil)})
	if rec := post(t, h, "/api/v1/storage/scrub", `{"percent":0}`); rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func planFlow(t *testing.T) (*Server, *jobs.Manager, *mock.Backend) {
	t.Helper()
	jm := jobs.NewManager("", nil)
	b := mock.New()
	return New(Deps{Storage: b, Inventory: inventory.NewMock(), Jobs: jm}), jm, b
}

func createPlan(t *testing.T, h http.Handler, op string) (storage.Plan, int) {
	t.Helper()
	rec := post(t, h, "/api/v1/storage/plans", `{"op":"`+op+`"}`)
	var p storage.Plan
	_ = json.NewDecoder(rec.Body).Decode(&p)
	return p, rec.Code
}

func TestPlanStopStart(t *testing.T) {
	h, jm, _ := planFlow(t)
	p, code := createPlan(t, h, "stop")
	if code != http.StatusCreated || p.ID == "" || p.Title == "" || len(p.Steps) == 0 {
		t.Fatalf("create: %d %+v", code, p)
	}
	if rec := get(t, h, "/api/v1/storage/plans/"+p.ID); rec.Code != http.StatusOK {
		t.Errorf("get plan: %d", rec.Code)
	}
	if rec := post(t, h, "/api/v1/storage/plans/"+p.ID+"/apply", "{}"); rec.Code != http.StatusAccepted {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body)
	}
	jm.Wait()
	var a storage.ArrayStatus
	_ = json.NewDecoder(get(t, h, "/api/v1/array").Body).Decode(&a)
	if a.State != storage.ArrayStopped || !a.StoppedByUser {
		t.Fatalf("after stop: %+v", a)
	}
	if _, code := createPlan(t, h, "stop"); code != http.StatusConflict {
		t.Errorf("stop twice: %d, want 409", code)
	}
	if rec := post(t, h, "/api/v1/storage/plans/"+p.ID+"/apply", "{}"); rec.Code != http.StatusNotFound {
		t.Errorf("a plan runs once: %d, want 404", rec.Code)
	}
	start, _ := createPlan(t, h, "start")
	post(t, h, "/api/v1/storage/plans/"+start.ID+"/apply", "{}")
	jm.Wait()
	_ = json.NewDecoder(get(t, h, "/api/v1/array").Body).Decode(&a)
	if a.State != storage.ArrayStarted {
		t.Errorf("after start: %s", a.State)
	}
}

func TestStalePlanRejected(t *testing.T) {
	h, jm, _ := planFlow(t)
	old, _ := createPlan(t, h, "stop")
	fresh, _ := createPlan(t, h, "stop")
	post(t, h, "/api/v1/storage/plans/"+fresh.ID+"/apply", "{}")
	jm.Wait()
	// The array changed since "old" was previewed.
	if rec := post(t, h, "/api/v1/storage/plans/"+old.ID+"/apply", "{}"); rec.Code != http.StatusConflict {
		t.Fatalf("stale apply: %d %s", rec.Code, rec.Body)
	}
	if rec := get(t, h, "/api/v1/storage/plans/"+old.ID); rec.Code != http.StatusNotFound {
		t.Errorf("a stale plan must be discarded: %d", rec.Code)
	}
}

func TestUnknownOpAndForcedSyncShortcut(t *testing.T) {
	h, _, _ := planFlow(t)
	if _, code := createPlan(t, h, "wipe-all"); code != http.StatusBadRequest {
		t.Errorf("unknown op: %d", code)
	}
	if rec := post(t, h, "/api/v1/storage/sync", `{"force":true}`); rec.Code != http.StatusBadRequest {
		t.Errorf("forced sync without a plan: %d, want 400", rec.Code)
	}
}

// destroyingPlanner returns a plan that erases a disk, to exercise the
// serial confirmation path.
type destroyingPlanner struct{ *mock.Backend }

func (d destroyingPlanner) PlanOp(ctx context.Context, op string, params json.RawMessage) (storage.Plan, error) {
	fp, _ := d.Fingerprint(ctx)
	return storage.Plan{Op: "stop", Title: "erase", Fingerprint: fp,
		Destroys: []storage.DiskRef{{Slot: "disk2", Model: "ST4000VN008", Serial: "ZDH3000C"}}}, nil
}

func TestApplyNeedsSerialConfirmation(t *testing.T) {
	jm := jobs.NewManager("", nil)
	h := New(Deps{Storage: destroyingPlanner{mock.New()}, Inventory: inventory.NewMock(), Jobs: jm})
	p, _ := createPlan(t, h, "erase")
	if rec := post(t, h, "/api/v1/storage/plans/"+p.ID+"/apply", `{"serials":["9999"]}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("wrong serial: %d", rec.Code)
	}
	// A wrong confirmation does not burn the plan.
	if rec := post(t, h, "/api/v1/storage/plans/"+p.ID+"/apply", `{"serials":["000c"]}`); rec.Code != http.StatusAccepted {
		t.Fatalf("right serial: %d %s", rec.Code, rec.Body)
	}
	jm.Wait()
}
