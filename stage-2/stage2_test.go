package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestEcosystemIdentityYanksFreezesAndGroupedSlots(t *testing.T) {
	st, err := openStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	api := newServer(st)
	reset := `{"teams":[{"team_id":"t1","token":"team1"}],"deployments":[{"deployment_id":"d1","team_id":"t1","criticality":5,"windows":[0]},{"deployment_id":"d2","team_id":"t1","criticality":4,"windows":[0]}],"feed_token":"feed","scanner_token":"scanner","ops_token":"ops"}`
	if got := testAPI(t, api, http.MethodPost, "/_test/reset", "", "", reset).Code; got != 204 {
		t.Fatalf("reset status = %d", got)
	}
	releases := []struct {
		ecosystem string
		version   string
	}{
		{"heron", "1.0"}, {"heron", "2.0"}, {"heron", "2.1"},
		{"crane", "1.0"}, {"crane", "2.0"},
		{"plain", "1.0.0"},
	}
	for i, release := range releases {
		body, _ := json.Marshal(map[string]any{
			"ecosystem": release.ecosystem, "package": "libz",
			"version": release.version, "day": 0,
		})
		if got := testAPI(t, api, http.MethodPost, "/releases", "feed", string(rune('a'+i)), string(body)).Code; got != 201 {
			t.Fatalf("release %s %s status = %d", release.ecosystem, release.version, got)
		}
	}
	alias := testAPI(t, api, http.MethodPost, "/releases", "feed", "release-alias",
		`{"ecosystem":"heron","package":"libz","version":"2.0.0","day":0}`)
	if alias.Code != 409 || !bytes.Contains(alias.Body.Bytes(), []byte(`"already_released"`)) {
		t.Fatalf("semantically duplicate release = %d %s", alias.Code, alias.Body)
	}
	advisory := `{"advisory_id":"H1","ecosystem":"heron","package":"libz","ranges":[{"introduced":"1.0","fixed":"2.0"}],"severity":90,"likelihood":100,"day":1}`
	if got := testAPI(t, api, http.MethodPost, "/advisories", "feed", "advisory-heron", advisory).Code; got != 201 {
		t.Fatalf("heron advisory status = %d", got)
	}
	craneAdvisory := `{"advisory_id":"C1","ecosystem":"crane","package":"libz","ranges":[{"introduced":"1.0","fixed":"2.0"}],"severity":80,"likelihood":100,"day":1}`
	if got := testAPI(t, api, http.MethodPost, "/advisories", "feed", "advisory-crane", craneAdvisory).Code; got != 201 {
		t.Fatalf("crane advisory status = %d", got)
	}
	plainAdvisory := `{"advisory_id":"P1","package":"libz","ranges":[{"introduced":"1.0.0","fixed":null}],"severity":70,"likelihood":100,"day":1}`
	if got := testAPI(t, api, http.MethodPost, "/advisories", "feed", "advisory-plain", plainAdvisory).Code; got != 201 {
		t.Fatalf("plain advisory status = %d", got)
	}
	for _, id := range []string{"d1", "d2"} {
		packages := `[{"ecosystem":"heron","package":"libz","version":"1.0"}]`
		if id == "d1" {
			packages = `[{"ecosystem":"crane","package":"libz","version":"1.0"},{"ecosystem":"plain","package":"libz","version":"1.0.0"},{"ecosystem":"heron","package":"libz","version":"1.0"}]`
		}
		body := `{"day":2,"packages":` + packages + `}`
		if got := testAPI(t, api, http.MethodPost, "/deployments/"+id+"/scans", "scanner", "scan-"+id, body).Code; got != 200 {
			t.Fatalf("scan %s status = %d", id, got)
		}
	}
	filtered := testAPI(t, api, http.MethodGet, "/exposures?ecosystem=heron", "ops", "", "")
	var list struct {
		Exposures []map[string]any `json:"exposures"`
	}
	if err := json.Unmarshal(filtered.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Exposures) != 2 || list.Exposures[0]["ecosystem"] != "heron" {
		t.Fatalf("ecosystem filter failed: %s", filtered.Body)
	}
	all := testAPI(t, api, http.MethodGet, "/exposures", "ops", "", "")
	if !bytes.Contains(all.Body.Bytes(), []byte(`"ecosystem":"plain"`)) ||
		!bytes.Contains(all.Body.Bytes(), []byte(`"ecosystem":"crane"`)) {
		t.Fatalf("same package name was not kept separate by ecosystem: %s", all.Body)
	}
	if got := testAPI(t, api, http.MethodGet, "/exposures?ecosystem=unknown", "ops", "", "").Code; got != 422 {
		t.Fatalf("invalid ecosystem filter = %d", got)
	}

	yank := testAPI(t, api, http.MethodPost, "/yanks", "feed", "yank-2.0",
		`{"ecosystem":"heron","package":"libz","version":"2.0.0","day":3}`)
	if yank.Code != 200 || !bytes.Contains(yank.Body.Bytes(), []byte(`"version":"2.0"`)) {
		t.Fatalf("yank did not return original release text: %d %s", yank.Code, yank.Body)
	}
	freeze := testAPI(t, api, http.MethodPost, "/freezes", "team1", "freeze-d1",
		`{"deployment_id":"d1","from":14,"until":14,"day":3}`)
	if freeze.Code != 201 {
		t.Fatalf("team freeze status = %d %s", freeze.Code, freeze.Body)
	}
	plan := testAPI(t, api, http.MethodPost, "/plans", "ops", "plan-7", `{"day":7,"slots":1}`)
	if plan.Code != 201 {
		t.Fatalf("grouped plan status = %d %s", plan.Code, plan.Body)
	}
	var planBody struct {
		Plan Plan `json:"plan"`
	}
	if err := json.Unmarshal(plan.Body.Bytes(), &planBody); err != nil {
		t.Fatal(err)
	}
	if len(planBody.Plan.Upgrades) != 2 || planBody.Plan.Upgrades[0].DeploymentID != "d1" ||
		planBody.Plan.Upgrades[1].DeploymentID != "d2" ||
		planBody.Plan.Upgrades[0].Ecosystem != "heron" || planBody.Plan.Upgrades[0].Version != "2.1" ||
		planBody.Plan.Upgrades[1].Version != "2.1" {
		t.Fatalf("plan did not honor freeze/yank/slots: %+v", planBody.Plan)
	}
	plan = testAPI(t, api, http.MethodPost, "/plans", "ops", "plan-14", `{"day":14,"slots":2}`)
	if plan.Code != 201 {
		t.Fatalf("day 14 plan status = %d %s", plan.Code, plan.Body)
	}
	if got := testAPI(t, api, http.MethodGet, "/dashboard", "", "", "").Code; got != 200 {
		t.Fatalf("dashboard status = %d", got)
	}
	page := testAPI(t, api, http.MethodGet, "/dashboard", "", "", "").Body.String()
	for _, selector := range []string{
		`data-testid="dashboard-token"`, `data-testid="dashboard-open"`,
		`data-testid="dashboard-refresh"`, `data-testid="dashboard-error"`,
		`data-testid="summary-day"`, `data-testid="exposures-ecosystem"`,
		`row.dataset.testid = 'exposure-'`, `item.deployment_id + '/' + item.advisory_id`,
	} {
		if !strings.Contains(page, selector) {
			t.Errorf("dashboard is missing selector %q", selector)
		}
	}
}

func TestStage1ExportImportCompatibility(t *testing.T) {
	st, err := openStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}

	api := newServer(st)
	stage1 := `{
	  "state": {
	    "format":"exposure-stage-1-v1","highest_day":1,
	    "reset":{"teams":[{"team_id":"t1","token":"team1"}],"deployments":[{"deployment_id":"d1","team_id":"t1","criticality":3,"windows":[0]}],"feed_token":"feed","scanner_token":"scanner","ops_token":"ops"},
	    "teams":{"t1":{"team_id":"t1"}},
	    "deployments":{"d1":{"deployment_id":"d1","team_id":"t1","criticality":3,"windows":[0],"packages":[],"last_scan_day":null}},
	    "tokens":{"team1":{"kind":"team","team_id":"t1"},"feed":{"kind":"feed"},"scanner":{"kind":"scanner"},"ops":{"kind":"ops"}},
	    "used_tokens":{"team1":true,"feed":true,"scanner":true,"ops":true},
	    "releases":[{"package":"libz","version":"1.0.0","day":0}],"advisories":{},"exposures":[],"active_exposures":{},"plans":{},
	    "scans":[],"changes":[],"token_changes":[],
	    "idempotency":{"feed":{"saved":{"path":"/releases","body":{"day":0,"package":"libz","version":"1.0.0"},"status":201,"result":{"release":{"day":0,"package":"libz","version":"1.0.0"}}}}}
	  },
	  "digest":"0000000000000000000000000000000000000000000000000000000000000000"
	}`
	if got := testAPI(t, api, http.MethodPost, "/_test/import", "", "", stage1).Code; got != 204 {
		t.Fatalf("stage-1 import status = %d", got)
	}
	summary := testAPI(t, api, http.MethodGet, "/summary", "ops", "", "")
	if summary.Code != 200 || !bytes.Contains(summary.Body.Bytes(), []byte(`"day":1`)) {
		t.Fatalf("import did not preserve stage-1 day: %d %s", summary.Code, summary.Body)
	}
	replayed := testAPI(t, api, http.MethodPost, "/releases", "feed", "saved",
		`{"package":"libz","version":"1.0.0","day":0}`)
	if replayed.Code != 201 || replayed.Body.String() != `{"release":{"day":0,"package":"libz","version":"1.0.0"}}` {
		t.Fatalf("stage-1 idempotency response was not replayed exactly: %d %s", replayed.Code, replayed.Body)
	}
}

func TestConcurrentAPIRequests(t *testing.T) {
	st, err := openStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	api := newServer(st)
	reset := `{"teams":[{"team_id":"t1","token":"team1"}],"deployments":[{"deployment_id":"d1","team_id":"t1","criticality":3,"windows":[0]}],"feed_token":"feed","scanner_token":"scanner","ops_token":"ops"}`
	if got := testAPI(t, api, http.MethodPost, "/_test/reset", "", "", reset).Code; got != 204 {
		t.Fatalf("reset status = %d", got)
	}
	errs := make(chan string, 100)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			body := fmt.Sprintf(`{"ecosystem":"plain","package":"lib%02d","version":"1.0.0","day":0}`, i)
			if got := testAPI(t, api, http.MethodPost, "/releases", "feed", fmt.Sprintf("release-%d", i), body).Code; got != 201 {
				errs <- fmt.Sprintf("release %d returned %d", i, got)
			}
		}(i)
		go func() {
			defer wg.Done()
			if got := testAPI(t, api, http.MethodGet, "/summary", "ops", "", "").Code; got != 200 {
				errs <- fmt.Sprintf("summary returned %d", got)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	exported := testAPI(t, api, http.MethodGet, "/_test/export", "", "", "")
	var doc exportDocument
	if err := json.Unmarshal(exported.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.State.Releases) != 50 {
		t.Fatalf("got %d concurrent releases, want 50", len(doc.State.Releases))
	}
}
