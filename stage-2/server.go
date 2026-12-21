package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	idPattern      = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)
	packagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
)

type server struct {
	store *store
}

func (s *server) postYank(w http.ResponseWriter, r *http.Request, caller Caller) {
	var body struct {
		Ecosystem string `json:"ecosystem"`
		Package   string `json:"package"`
		Version   string `json:"version"`
		Day       int64  `json:"day"`
	}
	raw, err := decodeBody(r, &body, []string{"ecosystem", "package", "version", "day"}, []string{"package", "version", "day"})
	if err != nil || !validatePackage(body.Package) || !validDay(body.Day) {
		writeValidation(w)
		return
	}
	body.Ecosystem, err = parseEcosystem(raw, "ecosystem")
	if err != nil {
		writeValidation(w)
		return
	}
	version, err := parseVersion(body.Ecosystem, body.Version)
	if err != nil {
		writeValidation(w)
		return
	}
	s.mutate(w, caller, r, "/yanks", raw, body.Day, func(state *State) response {
		for i := range state.Releases {
			release := &state.Releases[i]
			if release.Ecosystem != body.Ecosystem || release.Package != body.Package || !sameVersion(release.Version, version) {
				continue
			}
			if release.Yanked {
				return errorResponse(409, "already_yanked", "release is already yanked")
			}
			release.Yanked = true
			return jsonResponse(200, map[string]any{"yank": map[string]any{
				"ecosystem": release.Ecosystem, "package": release.Package,
				"version": release.Text, "day": body.Day,
			}})
		}
		return errorResponse(409, "unknown_release", "package version has not been released")
	})
}

func (s *server) postFreeze(w http.ResponseWriter, r *http.Request, caller Caller) {
	var body struct {
		DeploymentID string `json:"deployment_id"`
		From         int64  `json:"from"`
		Until        int64  `json:"until"`
		Day          int64  `json:"day"`
	}
	raw, err := decodeBody(r, &body, []string{"deployment_id", "from", "until", "day"}, []string{"deployment_id", "from", "until", "day"})
	if err != nil || !validateID(body.DeploymentID) || !validDay(body.Day) ||
		body.From < body.Day || body.Until < body.From {
		writeValidation(w)
		return
	}
	s.mutate(w, caller, r, "/freezes", raw, body.Day, func(state *State) response {
		deployment, exists := state.Deployments[body.DeploymentID]
		if !exists || caller.Kind == "team" && deployment.TeamID != caller.TeamID {
			return errorResponse(404, "not_found", "deployment not found")
		}
		freeze := Freeze{DeploymentID: body.DeploymentID, From: body.From, Until: body.Until, Day: body.Day}
		state.Freezes = append(state.Freezes, freeze)
		return jsonResponse(201, map[string]any{"freeze": freeze})
	})
}

type response struct {
	status int
	body   []byte
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func newServer(s *store) http.Handler {
	return &server{store: s}
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/dashboard" && r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(dashboardHTML))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/health" && r.Method == http.MethodGet {
		writeResponse(w, response{200, []byte(`{"status":"ok"}`)})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/_test/") {
		s.serveTest(w, r)
		return
	}
	if r.URL.Path == "/health" {
		writeError(w, 405, "method_not_allowed", "method not allowed")
		return
	}

	if r.Method == http.MethodPost {
		s.store.mu.Lock()
		defer s.store.mu.Unlock()
	} else {
		s.store.mu.RLock()
		defer s.store.mu.RUnlock()
	}
	caller, ok := s.authenticate(r, s.store.data)
	if !ok {
		writeError(w, 401, "unauthenticated", "missing or unknown bearer token")
		return
	}
	route := classifyRoute(r)
	if route == nil {
		writeError(w, 404, "not_found", "route not found")
		return
	}
	if !allowed(caller, route.permission, route.deploymentID, s.store.data) {
		if route.permission == "deployment_read" && caller.Kind == "team" {
			writeError(w, 404, "not_found", "deployment not found")
		} else {
			writeError(w, 403, "forbidden", "caller is not allowed to perform this operation")
		}
		return
	}
	if route.deploymentID != "" && !validateID(route.deploymentID) ||
		route.advisoryID != "" && !validateID(route.advisoryID) {
		writeValidation(w)
		return
	}
	if route.deploymentID != "" {
		if _, exists := s.store.data.Deployments[route.deploymentID]; !exists {
			writeError(w, 404, "not_found", "deployment not found")
			return
		}
	}
	if route.advisoryID != "" {
		if _, exists := s.store.data.Advisories[route.advisoryID]; !exists && route.needsAdvisory {
			writeError(w, 404, "not_found", "advisory not found")
			return
		}
	}

	switch route.operation {
	case "release":
		s.postRelease(w, r, caller)
	case "advisory":
		s.postAdvisory(w, r, caller)
	case "exploited":
		s.postExploited(w, r, caller, route.advisoryID)
	case "advisory_get":
		s.getAdvisory(w, route.advisoryID)
	case "scan":
		s.postScan(w, r, caller, route.deploymentID)
	case "deployment_get":
		s.getDeployment(w, route.deploymentID)
	case "change":
		s.postChange(w, r, caller, route.deploymentID)
	case "exposures":
		s.getExposures(w, r, caller)
	case "plan":
		s.postPlan(w, r, caller)
	case "summary":
		s.getSummary(w)
	case "token":
		s.postToken(w, r, caller)
	case "yank":
		s.postYank(w, r, caller)
	case "freeze":
		s.postFreeze(w, r, caller)
	default:
		writeError(w, 404, "not_found", "route not found")
	}
}

type routeInfo struct {
	operation     string
	permission    string
	deploymentID  string
	advisoryID    string
	needsAdvisory bool
}

func classifyRoute(r *http.Request) *routeInfo {
	p := strings.Trim(r.URL.Path, "/")
	parts := strings.Split(p, "/")
	switch {
	case p == "releases" && r.Method == http.MethodPost:
		return &routeInfo{operation: "release", permission: "feed"}
	case p == "advisories" && r.Method == http.MethodPost:
		return &routeInfo{operation: "advisory", permission: "feed"}
	case len(parts) == 3 && parts[0] == "advisories" && parts[2] == "exploited" && r.Method == http.MethodPost:
		return &routeInfo{operation: "exploited", permission: "feed", advisoryID: parts[1], needsAdvisory: true}
	case len(parts) == 2 && parts[0] == "advisories" && r.Method == http.MethodGet:
		return &routeInfo{operation: "advisory_get", permission: "ops", advisoryID: parts[1], needsAdvisory: true}
	case len(parts) == 3 && parts[0] == "deployments" && parts[2] == "scans" && r.Method == http.MethodPost:
		return &routeInfo{operation: "scan", permission: "scanner", deploymentID: parts[1]}
	case len(parts) == 2 && parts[0] == "deployments" && r.Method == http.MethodGet:
		return &routeInfo{operation: "deployment_get", permission: "deployment_read", deploymentID: parts[1]}
	case len(parts) == 3 && parts[0] == "deployments" && parts[2] == "changes" && r.Method == http.MethodPost:
		return &routeInfo{operation: "change", permission: "ops", deploymentID: parts[1]}
	case p == "exposures" && r.Method == http.MethodGet:
		return &routeInfo{operation: "exposures", permission: "exposures_read"}
	case p == "plans" && r.Method == http.MethodPost:
		return &routeInfo{operation: "plan", permission: "ops"}
	case p == "summary" && r.Method == http.MethodGet:
		return &routeInfo{operation: "summary", permission: "ops"}
	case p == "tokens" && r.Method == http.MethodPost:
		return &routeInfo{operation: "token", permission: "ops"}
	case p == "yanks" && r.Method == http.MethodPost:
		return &routeInfo{operation: "yank", permission: "feed"}
	case p == "freezes" && r.Method == http.MethodPost:
		return &routeInfo{operation: "freeze", permission: "freeze"}
	default:
		return nil
	}
}

func allowed(c Caller, permission, deploymentID string, state State) bool {
	switch permission {
	case "feed":
		return c.Kind == "feed"
	case "scanner":
		return c.Kind == "scanner"
	case "ops":
		return c.Kind == "ops"
	case "deployment_read":
		if c.Kind == "ops" {
			return true
		}
		d, ok := state.Deployments[deploymentID]
		return ok && c.Kind == "team" && d.TeamID == c.TeamID
	case "exposures_read":
		return c.Kind == "ops" || c.Kind == "team"
	case "freeze":
		return c.Kind == "ops" || c.Kind == "team"
	}
	return false
}

func (s *server) authenticate(r *http.Request, state State) (Caller, bool) {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return Caller{}, false
	}
	token := strings.TrimPrefix(header, "Bearer ")
	caller, ok := state.Tokens[token]
	return caller, ok && token != ""
}

func (s *server) serveTest(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/_test/reset" && r.Method == http.MethodPost:
		var input ResetInput
		raw, err := decodeBody(r, &input, []string{"teams", "deployments", "feed_token", "scanner_token", "ops_token"}, []string{"teams", "deployments", "feed_token", "scanner_token", "ops_token"})
		if err == nil && (isJSONNull(raw, "teams") || isJSONNull(raw, "deployments")) {
			err = errors.New("teams and deployments must be arrays")
		}
		if err != nil {
			writeValidation(w)
			return
		}
		state, err := resetState(input)
		if err != nil {
			writeValidation(w)
			return
		}
		s.store.mu.Lock()
		defer s.store.mu.Unlock()
		if err := s.store.persist(state); err != nil {
			writeError(w, 500, "internal_error", "could not persist state")
			return
		}
		s.store.data = state
		w.WriteHeader(204)
	case r.URL.Path == "/_test/export" && r.Method == http.MethodGet:
		s.store.mu.RLock()
		doc, err := makeExport(s.store.data, s.store.key)
		s.store.mu.RUnlock()
		if err != nil {
			writeError(w, 500, "internal_error", "could not export state")
			return
		}
		writeJSON(w, 200, doc)
	case r.URL.Path == "/_test/import" && r.Method == http.MethodPost:
		var doc struct {
			State  json.RawMessage `json:"state"`
			Digest string          `json:"digest"`
		}
		_, err := decodeBody(r, &doc, []string{"state", "digest"}, []string{"state", "digest"})
		var imported State
		if err == nil {
			var metadata struct {
				Format string `json:"format"`
			}
			err = json.Unmarshal(doc.State, &metadata)
			if err == nil && metadata.Format == "exposure-stage-1-v1" {
				decoded, decodeErr := hex.DecodeString(doc.Digest)
				if decodeErr != nil || len(decoded) != 32 {
					err = errors.New("invalid stage-1 digest")
				} else {
					imported, err = convertStage1State(doc.State)
				}
			} else if err == nil {
				dec := json.NewDecoder(bytes.NewReader(doc.State))
				dec.DisallowUnknownFields()
				err = dec.Decode(&imported)
				if err == nil {
					var digest string
					digest, err = stateDigest(imported, s.store.key)
					if err == nil && (doc.Digest == "" || digest != doc.Digest) {
						err = errors.New("invalid digest")
					}
				}
				if err == nil {
					err = hydrateState(&imported)
				}
				if err == nil {
					err = validateState(imported)
				}
			}
		}
		if err != nil {
			writeValidation(w)
			return
		}
		s.store.mu.Lock()
		defer s.store.mu.Unlock()
		if err := s.store.persist(imported); err != nil {
			writeError(w, 500, "internal_error", "could not persist state")
			return
		}
		s.store.data = imported
		w.WriteHeader(204)
	default:
		writeError(w, 404, "not_found", "test route not found")
	}
}

func decodeBody(r *http.Request, target any, allowed, required []string) ([]byte, error) {
	defer r.Body.Close()
	limited := http.MaxBytesReader(nil, r.Body, 64<<20)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, errors.New("body must be an object")
	}
	allow := map[string]bool{}
	for _, k := range allowed {
		allow[k] = true
	}
	for k := range fields {
		if !allow[k] {
			return nil, errors.New("unexpected field")
		}
	}
	for _, k := range required {
		value, ok := fields[k]
		if !ok {
			return nil, errors.New("missing field")
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, errors.New("required field is null")
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return nil, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("trailing data")
	}
	return raw, nil
}

func canonicalJSON(raw []byte) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	return b, err
}

func validatePackage(name string) bool { return packagePattern.MatchString(name) }
func validateID(id string) bool        { return idPattern.MatchString(id) }

func validDay(day int64) bool { return day >= 0 }

func validateWindows(windows []int) bool {
	if len(windows) == 0 {
		return false
	}
	seen := map[int]bool{}
	for _, w := range windows {
		if w < 0 || w > 6 || seen[w] {
			return false
		}
		seen[w] = true
	}
	return true
}

func resetState(input ResetInput) (State, error) {
	if len(input.Teams) > 20 || len(input.Deployments) > 300 {
		return State{}, errors.New("too many initial records")
	}
	state := emptyState()
	state.Reset = input
	allTokens := map[string]bool{}
	addToken := func(token string, caller Caller) error {
		if token == "" || allTokens[token] {
			return errors.New("invalid or duplicate token")
		}
		allTokens[token] = true
		state.Tokens[token] = caller
		state.UsedTokens[token] = true
		return nil
	}
	for _, team := range input.Teams {
		if !validateID(team.TeamID) || team.Token == "" {
			return State{}, errors.New("invalid team")
		}
		if _, exists := state.Teams[team.TeamID]; exists {
			return State{}, errors.New("duplicate team")
		}
		state.Teams[team.TeamID] = Team{TeamID: team.TeamID}
		if err := addToken(team.Token, Caller{Kind: "team", TeamID: team.TeamID}); err != nil {
			return State{}, err
		}
	}
	for _, dep := range input.Deployments {
		if !validateID(dep.DeploymentID) || dep.Criticality < 1 || dep.Criticality > 5 || !validateWindows(dep.Windows) {
			return State{}, errors.New("invalid deployment")
		}
		if _, exists := state.Deployments[dep.DeploymentID]; exists {
			return State{}, errors.New("duplicate deployment")
		}
		if _, exists := state.Teams[dep.TeamID]; !exists {
			return State{}, errors.New("unknown deployment team")
		}
		state.Deployments[dep.DeploymentID] = Deployment{
			DeploymentID: dep.DeploymentID,
			TeamID:       dep.TeamID,
			Criticality:  dep.Criticality,
			Windows:      append([]int{}, dep.Windows...),
			Packages:     []PackageVersion{},
		}
	}
	for _, entry := range []struct {
		token string
		kind  string
	}{{input.FeedToken, "feed"}, {input.ScannerToken, "scanner"}, {input.OpsToken, "ops"}} {
		if err := addToken(entry.token, Caller{Kind: entry.kind}); err != nil {
			return State{}, err
		}
	}
	return state, nil
}

func (s *server) postRelease(w http.ResponseWriter, r *http.Request, caller Caller) {
	var body struct {
		Ecosystem string `json:"ecosystem"`
		Package   string `json:"package"`
		Version   string `json:"version"`
		Day       int64  `json:"day"`
	}
	raw, err := decodeBody(r, &body, []string{"ecosystem", "package", "version", "day"}, []string{"package", "version", "day"})
	if err != nil || !validatePackage(body.Package) || !validDay(body.Day) {
		writeValidation(w)
		return
	}
	body.Ecosystem, err = parseEcosystem(raw, "ecosystem")
	if err != nil {
		writeValidation(w)
		return
	}
	version, err := parseVersion(body.Ecosystem, body.Version)
	if err != nil {
		writeValidation(w)
		return
	}
	s.mutate(w, caller, r, "/releases", raw, body.Day, func(state *State) response {
		for _, release := range state.Releases {
			if release.Ecosystem == body.Ecosystem && release.Package == body.Package && sameVersion(release.Version, version) {
				return errorResponse(409, "already_released", "package version is already released")
			}
		}
		release := Release{Ecosystem: body.Ecosystem, Package: body.Package, Version: version, Text: body.Version, Day: body.Day}
		state.Releases = append(state.Releases, release)
		return jsonResponse(201, map[string]any{"release": map[string]any{
			"ecosystem": body.Ecosystem, "package": body.Package, "version": body.Version, "day": body.Day,
		}})
	})
}

func (s *server) postAdvisory(w http.ResponseWriter, r *http.Request, caller Caller) {
	var body struct {
		AdvisoryID string `json:"advisory_id"`
		Ecosystem  string `json:"ecosystem"`
		Package    string `json:"package"`
		Ranges     []struct {
			Introduced *string `json:"introduced"`
			Fixed      *string `json:"fixed"`
		} `json:"ranges"`
		Severity   int   `json:"severity"`
		Likelihood int   `json:"likelihood"`
		Day        int64 `json:"day"`
	}
	raw, err := decodeBody(r, &body, []string{"advisory_id", "ecosystem", "package", "ranges", "severity", "likelihood", "day"}, []string{"advisory_id", "package", "ranges", "severity", "likelihood", "day"})
	if err != nil || !validateID(body.AdvisoryID) || !validatePackage(body.Package) || len(body.Ranges) < 1 || len(body.Ranges) > 10 || body.Severity < 0 || body.Severity > 100 || body.Likelihood < 0 || body.Likelihood > 1000 || !validDay(body.Day) {
		writeValidation(w)
		return
	}
	body.Ecosystem, err = parseEcosystem(raw, "ecosystem")
	if err != nil || validateRangeFields(raw) != nil {
		writeValidation(w)
		return
	}
	ranges := make([]Range, 0, len(body.Ranges))
	for _, item := range body.Ranges {
		var introduced, fixed *Version
		if item.Introduced != nil {
			v, e := parseVersion(body.Ecosystem, *item.Introduced)
			if e != nil {
				writeValidation(w)
				return
			}
			introduced = &v
		}
		if item.Fixed != nil {
			v, e := parseVersion(body.Ecosystem, *item.Fixed)
			if e != nil {
				writeValidation(w)
				return
			}
			fixed = &v
		}
		if introduced != nil && fixed != nil && !versionLess(*introduced, *fixed) {
			writeValidation(w)
			return
		}
		ranges = append(ranges, makeRange(introduced, fixed))
	}
	s.mutate(w, caller, r, "/advisories", raw, body.Day, func(state *State) response {
		if _, exists := state.Advisories[body.AdvisoryID]; exists {
			return errorResponse(409, "already_exists", "advisory already exists")
		}
		advisory := Advisory{
			AdvisoryID: body.AdvisoryID, Ecosystem: body.Ecosystem, Package: body.Package, Ranges: ranges,
			RangesJSON: ranges, Severity: body.Severity, Likelihood: body.Likelihood,
			PublishedDay: body.Day,
		}
		state.Advisories[body.AdvisoryID] = advisory
		for _, d := range sortedDeployments(*state) {
			pkg, ok := currentPackage(d, body.Ecosystem, body.Package)
			if ok && advisoryContains(advisory, pkg.Version) {
				openExposure(state, d.DeploymentID, advisory, pkg, body.Day)
			}
		}
		return jsonResponse(201, map[string]any{"advisory": advisoryJSON(advisory)})
	})
}

func makeRange(introduced, fixed *Version) Range {
	r := Range{Introduced: introduced, Fixed: fixed}
	if introduced != nil {
		text := versionText(*introduced)
		r.IntroText = &text
	}
	if fixed != nil {
		text := versionText(*fixed)
		r.FixedText = &text
	}
	return r
}

func advisoryJSON(a Advisory) map[string]any {
	ranges := make([]map[string]any, 0, len(a.Ranges))
	for _, r := range a.Ranges {
		var introduced, fixed any
		if r.IntroText != nil {
			introduced = *r.IntroText
		}
		if r.FixedText != nil {
			fixed = *r.FixedText
		}
		ranges = append(ranges, map[string]any{"introduced": introduced, "fixed": fixed})
	}
	return map[string]any{
		"advisory_id": a.AdvisoryID, "ecosystem": a.Ecosystem, "package": a.Package, "ranges": ranges,
		"severity": a.Severity, "likelihood": a.Likelihood,
		"published_day": a.PublishedDay, "exploited_day": a.ExploitedDay,
	}
}

func (s *server) postExploited(w http.ResponseWriter, r *http.Request, caller Caller, advisoryID string) {
	var body struct {
		Day int64 `json:"day"`
	}
	raw, err := decodeBody(r, &body, []string{"day"}, []string{"day"})
	if err != nil || !validDay(body.Day) {
		writeValidation(w)
		return
	}
	s.mutate(w, caller, r, r.URL.Path, raw, body.Day, func(state *State) response {
		a := state.Advisories[advisoryID]
		if a.ExploitedDay != nil {
			return errorResponse(409, "already_exploited", "advisory is already flagged")
		}
		day := body.Day
		a.ExploitedDay = &day
		state.Advisories[advisoryID] = a
		return jsonResponse(200, map[string]any{"advisory": advisoryJSON(a)})
	})
}

func (s *server) getAdvisory(w http.ResponseWriter, id string) {
	writeJSON(w, 200, map[string]any{"advisory": advisoryJSON(s.store.data.Advisories[id])})
}

func (s *server) postScan(w http.ResponseWriter, r *http.Request, caller Caller, deploymentID string) {
	var body struct {
		Day      int64 `json:"day"`
		Packages []struct {
			Ecosystem string `json:"ecosystem"`
			Package   string `json:"package"`
			Version   string `json:"version"`
		} `json:"packages"`
	}
	raw, err := decodeBody(r, &body, []string{"day", "packages"}, []string{"day", "packages"})
	if err != nil || isJSONNull(raw, "packages") || !validDay(body.Day) || len(body.Packages) > 30 {
		writeValidation(w)
		return
	}
	ecosystems, err := nestedEcosystems(raw, "packages")
	if err != nil {
		writeValidation(w)
		return
	}
	packages := make([]PackageVersion, 0, len(body.Packages))
	seen := map[string]bool{}
	for i, item := range body.Packages {
		ecosystem := ecosystems[i]
		if !validatePackage(item.Package) || seen[ecosystem+"\x00"+item.Package] {
			writeValidation(w)
			return
		}
		version, e := parseVersion(ecosystem, item.Version)
		if e != nil {
			writeValidation(w)
			return
		}
		seen[ecosystem+"\x00"+item.Package] = true
		packages = append(packages, PackageVersion{Ecosystem: ecosystem, Package: item.Package, Version: version, Text: item.Version})
	}
	sort.Slice(packages, func(i, j int) bool {
		if packages[i].Ecosystem != packages[j].Ecosystem {
			return packages[i].Ecosystem < packages[j].Ecosystem
		}
		return packages[i].Package < packages[j].Package
	})
	s.mutate(w, caller, r, r.URL.Path, raw, body.Day, func(state *State) response {
		for _, pkg := range packages {
			found := false
			for _, release := range state.Releases {
				if release.Ecosystem == pkg.Ecosystem && release.Package == pkg.Package && sameVersion(release.Version, pkg.Version) {
					found = true
					break
				}
			}
			if !found {
				return errorResponse(409, "unknown_release", "package version has not been released")
			}
		}
		d := state.Deployments[deploymentID]
		d.Packages = packages
		day := body.Day
		d.LastScanDay = &day
		state.Deployments[deploymentID] = d
		state.Scans = append(state.Scans, ScanRecord{DeploymentID: deploymentID, Day: body.Day, Packages: packages})
		refreshDeploymentExposures(state, deploymentID, body.Day)
		return jsonResponse(200, map[string]any{"deployment": deploymentJSON(d)})
	})
}

func deploymentJSON(d Deployment) map[string]any {
	packages := make([]map[string]string, 0, len(d.Packages))
	for _, p := range d.Packages {
		packages = append(packages, map[string]string{"ecosystem": p.Ecosystem, "package": p.Package, "version": p.Text})
	}
	return map[string]any{
		"deployment_id": d.DeploymentID, "team_id": d.TeamID,
		"criticality": d.Criticality, "windows": d.Windows,
		"packages": packages, "last_scan_day": d.LastScanDay,
	}
}

func (s *server) getDeployment(w http.ResponseWriter, id string) {
	writeJSON(w, 200, map[string]any{"deployment": deploymentJSON(s.store.data.Deployments[id])})
}

func (s *server) postChange(w http.ResponseWriter, r *http.Request, caller Caller, deploymentID string) {
	var body struct {
		Day         int64 `json:"day"`
		Criticality *int  `json:"criticality"`
		Windows     []int `json:"windows"`
	}
	raw, err := decodeBody(r, &body, []string{"day", "criticality", "windows"}, []string{"day"})
	if err != nil || !validDay(body.Day) || (body.Criticality == nil && body.Windows == nil) ||
		bodyFieldIsNull(raw, "criticality") || bodyFieldIsNull(raw, "windows") ||
		(body.Criticality != nil && (*body.Criticality < 1 || *body.Criticality > 5)) ||
		(body.Windows != nil && !validateWindows(body.Windows)) {
		writeValidation(w)
		return
	}
	s.mutate(w, caller, r, r.URL.Path, raw, body.Day, func(state *State) response {
		d := state.Deployments[deploymentID]
		if body.Criticality != nil {
			d.Criticality = *body.Criticality
		}
		if body.Windows != nil {
			d.Windows = append([]int{}, body.Windows...)
		}
		state.Deployments[deploymentID] = d
		state.Changes = append(state.Changes, ChangeRecord{
			DeploymentID: deploymentID, Day: body.Day,
			Criticality: body.Criticality, Windows: body.Windows,
		})
		return jsonResponse(200, map[string]any{"deployment": deploymentJSON(d)})
	})
}

func (s *server) getExposures(w http.ResponseWriter, r *http.Request, caller Caller) {
	query := r.URL.Query()
	for key, values := range query {
		if key != "deployment_id" && key != "limit" && key != "after" && key != "ecosystem" || len(values) != 1 {
			writeValidation(w)
			return
		}
	}
	limit := 100
	if values, exists := query["limit"]; exists {
		text := values[0]
		n, err := strconv.Atoi(text)
		if err != nil || n < 1 || n > 500 {
			writeValidation(w)
			return
		}
		limit = n
	}
	deploymentFilter := ""
	if values, exists := query["deployment_id"]; exists {
		deploymentFilter = values[0]
		if !validateID(deploymentFilter) {
			writeValidation(w)
			return
		}
		d, exists := s.store.data.Deployments[deploymentFilter]
		if !exists || caller.Kind == "team" && d.TeamID != caller.TeamID {
			writeError(w, 404, "not_found", "deployment not found")
			return
		}
	}
	after := ""
	if values, exists := query["after"]; exists {
		after = values[0]
		if after == "" {
			writeValidation(w)
			return
		}
	}
	ecosystemFilter := ""
	if values, exists := query["ecosystem"]; exists {
		ecosystemFilter = values[0]
		if !validEcosystem(ecosystemFilter) {
			writeValidation(w)
			return
		}
	}
	var afterDeployment, afterAdvisory string
	if after != "" {
		parts := strings.Split(after, "/")
		if len(parts) != 2 || !validateID(parts[0]) || !validateID(parts[1]) {
			writeValidation(w)
			return
		}
		afterDeployment, afterAdvisory = parts[0], parts[1]
	}
	items := make([]Exposure, 0)
	for _, e := range s.store.data.Exposures {
		if e.ClosedDay != nil || deploymentFilter != "" && e.DeploymentID != deploymentFilter ||
			ecosystemFilter != "" && e.Ecosystem != ecosystemFilter {
			continue
		}
		d := s.store.data.Deployments[e.DeploymentID]
		if caller.Kind == "team" && d.TeamID != caller.TeamID {
			continue
		}
		if after != "" && (e.DeploymentID < afterDeployment || e.DeploymentID == afterDeployment && e.AdvisoryID <= afterAdvisory) {
			continue
		}
		items = append(items, e)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].DeploymentID != items[j].DeploymentID {
			return items[i].DeploymentID < items[j].DeploymentID
		}
		return items[i].AdvisoryID < items[j].AdvisoryID
	})
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	out := make([]map[string]any, 0, len(items))
	for _, e := range items {
		a := s.store.data.Advisories[e.AdvisoryID]
		out = append(out, map[string]any{
			"deployment_id": e.DeploymentID, "advisory_id": e.AdvisoryID,
			"ecosystem": e.Ecosystem, "package": e.Package, "version": e.Version, "opened_day": e.OpenedDay,
			"fix_by": e.FixBy, "exploited": a.ExploitedDay != nil,
			"overdue": s.store.data.HighestDay > e.FixBy,
		})
	}
	writeJSON(w, 200, map[string]any{"exposures": out, "has_more": hasMore})
}

func (s *server) postPlan(w http.ResponseWriter, r *http.Request, caller Caller) {
	var body struct {
		Day   int64 `json:"day"`
		Slots int   `json:"slots"`
	}
	raw, err := decodeBody(r, &body, []string{"day", "slots"}, []string{"day", "slots"})
	if err != nil || !validDay(body.Day) || body.Slots < 0 || body.Slots > 1000 {
		writeValidation(w)
		return
	}
	s.mutate(w, caller, r, "/plans", raw, body.Day, func(state *State) response {
		key := strconv.FormatInt(body.Day, 10)
		if _, exists := state.Plans[key]; exists {
			return errorResponse(409, "already_planned", "a plan already exists for this day")
		}
		plan := planFor(state, body.Day, body.Slots)
		state.Plans[key] = plan
		return jsonResponse(201, map[string]any{"plan": plan})
	})
}

func (s *server) getSummary(w http.ResponseWriter) {
	state := s.store.data
	var open, overdue, exploited int
	var risk int64
	for _, e := range state.Exposures {
		if e.ClosedDay != nil {
			continue
		}
		open++
		if state.HighestDay > e.FixBy {
			overdue++
		}
		a := state.Advisories[e.AdvisoryID]
		d := state.Deployments[e.DeploymentID]
		weight := int64(criticalityOn(d, state.HighestDay) * a.Severity)
		if a.ExploitedDay != nil {
			exploited++
			if *a.ExploitedDay <= state.HighestDay {
				weight *= 10
			}
		}
		if state.HighestDay > e.FixBy {
			weight *= 5
		}
		risk += weight
	}
	writeJSON(w, 200, map[string]any{
		"day": state.HighestDay, "open_exposures": open,
		"overdue": overdue, "exploited_open": exploited, "risk": risk,
	})
}

func (s *server) postToken(w http.ResponseWriter, r *http.Request, caller Caller) {
	var body struct {
		Role    *string `json:"role"`
		Feed    *bool   `json:"feed"`
		Scanner *bool   `json:"scanner"`
		TeamID  *string `json:"team_id"`
		Token   string  `json:"token"`
		Day     int64   `json:"day"`
	}
	raw, err := decodeBody(r, &body, []string{"role", "feed", "scanner", "team_id", "token", "day"}, []string{"token", "day"})
	if err != nil || body.Token == "" || !validDay(body.Day) {
		writeValidation(w)
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		writeValidation(w)
		return
	}
	targets := 0
	kind, teamID := "", ""
	if value, exists := fields["role"]; exists {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || body.Role == nil {
			writeValidation(w)
			return
		}
		targets++
		kind = *body.Role
	}
	if value, exists := fields["feed"]; exists {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || body.Feed == nil {
			writeValidation(w)
			return
		}
		targets++
		if !*body.Feed {
			writeValidation(w)
			return
		}
		kind = "feed"
	}
	if value, exists := fields["scanner"]; exists {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || body.Scanner == nil {
			writeValidation(w)
			return
		}
		targets++
		if !*body.Scanner {
			writeValidation(w)
			return
		}
		kind = "scanner"
	}
	if targets != 1 || kind != "feed" && kind != "scanner" && kind != "team" {
		writeValidation(w)
		return
	}
	_, hasTeamID := fields["team_id"]
	if value, exists := fields["team_id"]; exists && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		writeValidation(w)
		return
	}
	if body.TeamID != nil {
		teamID = *body.TeamID
	}
	if kind == "team" {
		if !hasTeamID || body.TeamID == nil || !validateID(teamID) {
			writeValidation(w)
			return
		}
	} else if hasTeamID {
		writeValidation(w)
		return
	}
	s.mutate(w, caller, r, "/tokens", raw, body.Day, func(state *State) response {
		newCaller := Caller{Kind: kind, TeamID: teamID}
		if kind == "team" {
			if _, exists := state.Teams[teamID]; !exists {
				return errorResponse(404, "not_found", "team not found")
			}
		}
		if state.UsedTokens[body.Token] {
			return errorResponse(409, "token_taken", "token has already been used")
		}
		for existing, current := range state.Tokens {
			if current.key() == newCaller.key() {
				delete(state.Tokens, existing)
			}
		}
		state.Tokens[body.Token] = newCaller
		state.UsedTokens[body.Token] = true
		state.TokenChanges = append(state.TokenChanges, TokenRecord{Caller: newCaller, Token: body.Token, Day: body.Day})
		return jsonResponse(200, map[string]any{"token": map[string]any{"team_id": teamIDOrNil(newCaller), "day": body.Day}})
	})
}

func teamIDOrNil(c Caller) any {
	if c.Kind == "team" {
		return c.TeamID
	}
	return nil
}

func (s *server) mutate(w http.ResponseWriter, caller Caller, r *http.Request, path string, raw []byte, day int64, operation func(*State) response) {
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 1 || len(key) > 200 {
		writeValidation(w)
		return
	}
	canonical, err := canonicalJSON(raw)
	if err != nil {
		writeValidation(w)
		return
	}
	next, err := cloneState(s.store.data)
	if err != nil {
		writeError(w, 500, "internal_error", "could not prepare state")
		return
	}
	callerKey := caller.key()
	if prior, ok := next.Idempotency[callerKey][key]; ok {
		if prior.Path != path || !bytes.Equal(prior.Body, canonical) {
			writeError(w, 409, "idempotency_key_reuse", "idempotency key was already used for a different request")
			return
		}
		writeResponse(w, response{prior.Status, prior.Result})
		return
	}
	var result response
	if day < next.HighestDay {
		result = errorResponse(409, "stale_time", "request day is lower than the highest accepted day")
	} else {
		result = operation(&next)
		if result.status == 200 || result.status == 201 {
			if day > next.HighestDay {
				next.HighestDay = day
			}
		}
	}
	if next.Idempotency[callerKey] == nil {
		next.Idempotency[callerKey] = map[string]IdempotentResponse{}
	}
	next.Idempotency[callerKey][key] = IdempotentResponse{
		Path: path, Body: canonical, Status: result.status, Result: result.body,
	}
	if err := s.store.persist(next); err != nil {
		writeError(w, 500, "internal_error", "could not persist state")
		return
	}
	s.store.data = next
	writeResponse(w, result)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	result := jsonResponse(status, value)
	writeResponse(w, result)
}

func jsonResponse(status int, value any) response {
	b, err := json.Marshal(value)
	if err != nil {
		return errorResponse(500, "internal_error", "could not encode response")
	}
	return response{status: status, body: b}
}

func errorResponse(status int, code, message string) response {
	return jsonResponse(status, map[string]any{"error": apiError{Code: code, Message: message}})
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeResponse(w, errorResponse(status, code, message))
}

func writeValidation(w http.ResponseWriter) {
	writeError(w, 422, "validation_failed", "request body or parameters are invalid")
}

func writeResponse(w http.ResponseWriter, result response) {
	w.WriteHeader(result.status)
	if result.status != 204 && len(result.body) > 0 {
		_, _ = w.Write(result.body)
	}
}

func hydrateState(s *State) error {
	if s.Format != "exposure-stage-2-v1" {
		return errors.New("unsupported state format")
	}
	for id, d := range s.Deployments {
		for i := range d.Packages {
			v, err := parseVersion(d.Packages[i].Ecosystem, d.Packages[i].Text)
			if err != nil {
				return err
			}
			d.Packages[i].Version = v
		}
		s.Deployments[id] = d
	}
	for i := range s.Releases {
		v, err := parseVersion(s.Releases[i].Ecosystem, s.Releases[i].Text)
		if err != nil {
			return err
		}
		s.Releases[i].Version = v
	}
	for id, a := range s.Advisories {
		a.Ranges = append([]Range{}, a.RangesJSON...)
		for i := range a.Ranges {
			r := &a.Ranges[i]
			if r.IntroText != nil {
				v, err := parseVersion(a.Ecosystem, *r.IntroText)
				if err != nil {
					return err
				}
				r.Introduced = &v
			}
			if r.FixedText != nil {
				v, err := parseVersion(a.Ecosystem, *r.FixedText)
				if err != nil {
					return err
				}
				r.Fixed = &v
			}
		}
		s.Advisories[id] = a
	}
	s.ActiveExposures = map[string]int{}
	for i := range s.Exposures {
		e := s.Exposures[i]
		if e.ClosedDay == nil {
			s.ActiveExposures[exposureKey(e.DeploymentID, e.AdvisoryID)] = i
		}
	}
	return nil
}

func isJSONNull(raw []byte, key string) bool {
	return bodyFieldIsNull(raw, key)
}

func nestedEcosystems(raw []byte, key string) ([]string, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(object[key], &entries); err != nil {
		return nil, err
	}
	out := make([]string, len(entries))
	for i, entry := range entries {
		ecosystem, err := parseEcosystem(entry, "ecosystem")
		if err != nil {
			return nil, err
		}
		out[i] = ecosystem
	}
	return out, nil
}

func bodyFieldIsNull(raw []byte, key string) bool {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return false
	}
	value, exists := object[key]
	return exists && bytes.Equal(bytes.TrimSpace(value), []byte("null"))
}

func validateRangeFields(raw []byte) error {
	var object struct {
		Ranges []json.RawMessage `json:"ranges"`
	}
	if err := json.Unmarshal(raw, &object); err != nil {
		return err
	}
	for _, rawRange := range object.Ranges {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(rawRange, &fields); err != nil || fields == nil {
			return errors.New("invalid range")
		}
		if len(fields) != 2 {
			return errors.New("range needs introduced and fixed")
		}
		if _, ok := fields["introduced"]; !ok {
			return errors.New("range needs introduced")
		}
		if _, ok := fields["fixed"]; !ok {
			return errors.New("range needs fixed")
		}
	}
	return nil
}
