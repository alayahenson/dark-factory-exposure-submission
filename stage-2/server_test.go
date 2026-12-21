package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func testAPI(t *testing.T, handler http.Handler, method, path, token, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestExposureLifecycleRetryAndRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	st, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	api := newServer(st)

	reset := `{"teams":[{"team_id":"t1","token":"team1"}],"deployments":[{"deployment_id":"d1","team_id":"t1","criticality":3,"windows":[0]}],"feed_token":"feed","scanner_token":"scanner","ops_token":"ops"}`
	if got := testAPI(t, api, http.MethodPost, "/_test/reset", "", "", reset).Code; got != 204 {
		t.Fatalf("reset status = %d", got)
	}
	for _, release := range []struct {
		version string
		key     string
	}{{"1.0.0", "rel-1"}, {"1.2.0", "rel-2"}} {
		body := `{"package":"libz","version":"` + release.version + `","day":0}`
		if got := testAPI(t, api, http.MethodPost, "/releases", "feed", release.key, body).Code; got != 201 {
			t.Fatalf("release status = %d, body=%s", got, testAPI(t, api, http.MethodPost, "/releases", "feed", release.key+"-retry", body).Body)
		}
	}
	advisory := `{"advisory_id":"A1","package":"libz","ranges":[{"introduced":"1.0.0","fixed":"1.2.0"}],"severity":90,"likelihood":100,"day":1}`
	if got := testAPI(t, api, http.MethodPost, "/advisories", "feed", "adv-1", advisory).Code; got != 201 {
		t.Fatalf("advisory status = %d", got)
	}
	scan := `{"day":2,"packages":[{"package":"libz","version":"1.0.0"}]}`
	firstScan := testAPI(t, api, http.MethodPost, "/deployments/d1/scans", "scanner", "scan-1", scan)
	if firstScan.Code != 200 {
		t.Fatalf("scan status = %d, body=%s", firstScan.Code, firstScan.Body)
	}
	exposure := testAPI(t, api, http.MethodGet, "/exposures", "team1", "", "")
	var exposureBody struct {
		Exposures []map[string]any `json:"exposures"`
		HasMore   bool             `json:"has_more"`
	}
	if err := json.Unmarshal(exposure.Body.Bytes(), &exposureBody); err != nil {
		t.Fatal(err)
	}
	if len(exposureBody.Exposures) != 1 || exposureBody.Exposures[0]["opened_day"] != float64(2) ||
		exposureBody.Exposures[0]["fix_by"] != float64(9) {
		t.Fatalf("unexpected open exposure: %s", exposure.Body)
	}
	plan := testAPI(t, api, http.MethodPost, "/plans", "ops", "plan-7", `{"day":7,"slots":1}`)
	if plan.Code != 201 || !bytes.Contains(plan.Body.Bytes(), []byte(`"version":"1.2.0"`)) {
		t.Fatalf("plan did not select the fix: status=%d body=%s", plan.Code, plan.Body)
	}
	fixedScan := `{"day":7,"packages":[{"package":"libz","version":"1.2.0"}]}`
	if got := testAPI(t, api, http.MethodPost, "/deployments/d1/scans", "scanner", "scan-2", fixedScan).Code; got != 200 {
		t.Fatalf("fix scan status = %d", got)
	}
	if got := testAPI(t, api, http.MethodGet, "/exposures", "team1", "", "").Body.String(); !bytes.Contains([]byte(got), []byte(`"exposures":[]`)) {
		t.Fatalf("exposure did not close: %s", got)
	}

	// A repeated old scan replays its saved response and does not restore the exposure.
	replay := testAPI(t, api, http.MethodPost, "/deployments/d1/scans", "scanner", "scan-1", scan)
	if replay.Code != 200 || !bytes.Contains(replay.Body.Bytes(), []byte(`"version":"1.0.0"`)) {
		t.Fatalf("scan retry did not replay: status=%d body=%s", replay.Code, replay.Body)
	}
	if got := testAPI(t, api, http.MethodGet, "/exposures", "team1", "", "").Body.String(); !bytes.Contains([]byte(got), []byte(`"exposures":[]`)) {
		t.Fatalf("retry changed current exposure state: %s", got)
	}

	restarted, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	api = newServer(restarted)
	if got := testAPI(t, api, http.MethodGet, "/exposures", "team1", "", "").Body.String(); !bytes.Contains([]byte(got), []byte(`"exposures":[]`)) {
		t.Fatalf("exposure state did not survive restart: %s", got)
	}
	exported := testAPI(t, api, http.MethodGet, "/_test/export", "", "", "")
	if exported.Code != 200 {
		t.Fatalf("export status = %d", exported.Code)
	}
	otherStore, err := openStore(filepath.Join(t.TempDir(), "other-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := testAPI(t, newServer(otherStore), http.MethodPost, "/_test/import", "", "", exported.Body.String()).Code; got != 422 {
		t.Fatalf("foreign export status = %d, want 422", got)
	}
	if got := testAPI(t, api, http.MethodPost, "/_test/reset", "", "", reset).Code; got != 204 {
		t.Fatalf("reset before import status = %d", got)
	}
	if got := testAPI(t, api, http.MethodPost, "/_test/import", "", "", exported.Body.String()).Code; got != 204 {
		t.Fatalf("import status = %d", got)
	}
	replayedAfterRestart := testAPI(t, api, http.MethodPost, "/deployments/d1/scans", "scanner", "scan-1", scan)
	if replayedAfterRestart.Code != 200 || !bytes.Contains(replayedAfterRestart.Body.Bytes(), []byte(`"version":"1.0.0"`)) {
		t.Fatalf("idempotency response did not survive restart: %d %s", replayedAfterRestart.Code, replayedAfterRestart.Body)
	}
}

func TestValidationAuthorizationAndCursor(t *testing.T) {
	state, err := resetState(ResetInput{
		Teams: []ResetTeam{{TeamID: "t1", Token: "team1"}, {TeamID: "t2", Token: "team2"}},
		Deployments: []ResetDeployment{
			{DeploymentID: "d1", TeamID: "t1", Criticality: 3, Windows: []int{0}},
			{DeploymentID: "d2", TeamID: "t2", Criticality: 2, Windows: []int{1}},
		},
		FeedToken: "feed", ScannerToken: "scanner", OpsToken: "ops",
	})
	if err != nil {
		t.Fatal(err)
	}
	api := newServer(&store{path: filepath.Join(t.TempDir(), "state.json"), data: state})
	if got := testAPI(t, api, http.MethodGet, "/deployments/d2", "team1", "", "").Code; got != 404 {
		t.Fatalf("cross-team deployment status = %d, want 404", got)
	}
	if got := testAPI(t, api, http.MethodPost, "/releases", "unknown", "k", `{}`).Code; got != 401 {
		t.Fatalf("unknown token status = %d, want 401", got)
	}
	badVersion := `{"package":"libz","version":"01.0.0","day":0}`
	if got := testAPI(t, api, http.MethodPost, "/releases", "feed", "k1", badVersion).Code; got != 422 {
		t.Fatalf("invalid version status = %d, want 422", got)
	}
	unknownField := `{"package":"libz","version":"1.0.0","day":0,"extra":true}`
	if got := testAPI(t, api, http.MethodPost, "/releases", "feed", "k2", unknownField).Code; got != 422 {
		t.Fatalf("unknown field status = %d, want 422", got)
	}
	if got := testAPI(t, api, http.MethodGet, "/exposures?after=d1", "ops", "", "").Code; got != 422 {
		t.Fatalf("invalid cursor status = %d, want 422", got)
	}
}

func TestIdempotentRefusalAndReuseConflict(t *testing.T) {
	state, err := resetState(ResetInput{
		Teams:       []ResetTeam{{TeamID: "t1", Token: "team1"}},
		Deployments: []ResetDeployment{{DeploymentID: "d1", TeamID: "t1", Criticality: 3, Windows: []int{0}}},
		FeedToken:   "feed", ScannerToken: "scanner", OpsToken: "ops",
	})
	if err != nil {
		t.Fatal(err)
	}
	st := &store{path: filepath.Join(t.TempDir(), "state.json"), data: state}
	api := newServer(st)
	if got := testAPI(t, api, http.MethodPost, "/releases", "feed", "same", `{"package":"libz","version":"1.0.0","day":4}`).Code; got != 201 {
		t.Fatalf("initial release = %d", got)
	}
	stale := `{"package":"libx","version":"1.0.0","day":3}`
	first := testAPI(t, api, http.MethodPost, "/releases", "feed", "stale-key", stale)
	if first.Code != 409 || !bytes.Contains(first.Body.Bytes(), []byte(`"stale_time"`)) {
		t.Fatalf("stale request = %d %s", first.Code, first.Body)
	}
	retry := testAPI(t, api, http.MethodPost, "/releases", "feed", "stale-key", stale)
	if retry.Code != first.Code || !bytes.Equal(retry.Body.Bytes(), first.Body.Bytes()) {
		t.Fatalf("stale retry differs: %d %s", retry.Code, retry.Body)
	}
	conflict := testAPI(t, api, http.MethodPost, "/releases", "feed", "same", `{"package":"libz","version":"1.1.0","day":4}`)
	if conflict.Code != 409 || !bytes.Contains(conflict.Body.Bytes(), []byte(`"idempotency_key_reuse"`)) {
		t.Fatalf("key reuse = %d %s", conflict.Code, conflict.Body)
	}
}
