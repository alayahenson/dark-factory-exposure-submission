package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

type preIdentifier struct {
	text    string
	numeric bool
	number  uint64
}

type Version struct {
	Ecosystem string
	Text      string
	Core      [3]uint64
	Pre       []preIdentifier
	Epoch     uint64
	Release   []uint64
	Suffix    int
	SuffixNum uint64
	Upstream  string
	Revision  string
}

type Caller struct {
	Kind   string `json:"kind"`
	TeamID string `json:"team_id,omitempty"`
}

func (c Caller) key() string {
	if c.Kind == "team" {
		return "team:" + c.TeamID
	}
	return c.Kind
}

type Team struct {
	TeamID string `json:"team_id"`
}

type PackageVersion struct {
	Ecosystem string  `json:"ecosystem"`
	Package   string  `json:"package"`
	Version   Version `json:"-"`
	Text      string  `json:"version"`
}

type Deployment struct {
	DeploymentID string           `json:"deployment_id"`
	TeamID       string           `json:"team_id"`
	Criticality  int              `json:"criticality"`
	Windows      []int            `json:"windows"`
	Packages     []PackageVersion `json:"packages"`
	LastScanDay  *int64           `json:"last_scan_day"`
}

type Release struct {
	Ecosystem string  `json:"ecosystem"`
	Package   string  `json:"package"`
	Version   Version `json:"-"`
	Text      string  `json:"version"`
	Day       int64   `json:"day"`
	Yanked    bool    `json:"yanked"`
}

type Range struct {
	Introduced *Version `json:"-"`
	Fixed      *Version `json:"-"`
	IntroText  *string  `json:"introduced"`
	FixedText  *string  `json:"fixed"`
}

type Advisory struct {
	AdvisoryID   string  `json:"advisory_id"`
	Ecosystem    string  `json:"ecosystem"`
	Package      string  `json:"package"`
	Ranges       []Range `json:"-"`
	RangesJSON   []Range `json:"ranges"`
	Severity     int     `json:"severity"`
	Likelihood   int     `json:"likelihood"`
	PublishedDay int64   `json:"published_day"`
	ExploitedDay *int64  `json:"exploited_day"`
}

type Exposure struct {
	DeploymentID string `json:"deployment_id"`
	AdvisoryID   string `json:"advisory_id"`
	Ecosystem    string `json:"ecosystem"`
	Package      string `json:"package"`
	Version      string `json:"version"`
	OpenedDay    int64  `json:"opened_day"`
	FixBy        int64  `json:"fix_by"`
	ClosedDay    *int64 `json:"closed_day"`
}

type Upgrade struct {
	DeploymentID string `json:"deployment_id"`
	Ecosystem    string `json:"ecosystem"`
	Package      string `json:"package"`
	Version      string `json:"version"`
}

type Plan struct {
	Day      int64     `json:"day"`
	Slots    int       `json:"slots"`
	Upgrades []Upgrade `json:"upgrades"`
}

type ScanRecord struct {
	DeploymentID string           `json:"deployment_id"`
	Day          int64            `json:"day"`
	Packages     []PackageVersion `json:"packages"`
}

type Freeze struct {
	DeploymentID string `json:"deployment_id"`
	From         int64  `json:"from"`
	Until        int64  `json:"until"`
	Day          int64  `json:"day"`
}

type ChangeRecord struct {
	DeploymentID string `json:"deployment_id"`
	Day          int64  `json:"day"`
	Criticality  *int   `json:"criticality,omitempty"`
	Windows      []int  `json:"windows,omitempty"`
}

type TokenRecord struct {
	Caller Caller `json:"caller"`
	Token  string `json:"token"`
	Day    int64  `json:"day"`
}

type IdempotentResponse struct {
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body"`
	Status int             `json:"status"`
	Result json.RawMessage `json:"result"`
}

type ResetInput struct {
	Teams        []ResetTeam       `json:"teams"`
	Deployments  []ResetDeployment `json:"deployments"`
	FeedToken    string            `json:"feed_token"`
	ScannerToken string            `json:"scanner_token"`
	OpsToken     string            `json:"ops_token"`
}

type ResetTeam struct {
	TeamID string `json:"team_id"`
	Token  string `json:"token"`
}

type ResetDeployment struct {
	DeploymentID string `json:"deployment_id"`
	TeamID       string `json:"team_id"`
	Criticality  int    `json:"criticality"`
	Windows      []int  `json:"windows"`
}

type State struct {
	Format          string                                   `json:"format"`
	HighestDay      int64                                    `json:"highest_day"`
	Reset           ResetInput                               `json:"reset"`
	Teams           map[string]Team                          `json:"teams"`
	Deployments     map[string]Deployment                    `json:"deployments"`
	Tokens          map[string]Caller                        `json:"tokens"`
	UsedTokens      map[string]bool                          `json:"used_tokens"`
	Releases        []Release                                `json:"releases"`
	Advisories      map[string]Advisory                      `json:"advisories"`
	Exposures       []Exposure                               `json:"exposures"`
	ActiveExposures map[string]int                           `json:"active_exposures"`
	Plans           map[string]Plan                          `json:"plans"`
	Freezes         []Freeze                                 `json:"freezes"`
	Scans           []ScanRecord                             `json:"scans"`
	Changes         []ChangeRecord                           `json:"changes"`
	TokenChanges    []TokenRecord                            `json:"token_changes"`
	Idempotency     map[string]map[string]IdempotentResponse `json:"idempotency"`
}

type exportDocument struct {
	State  State  `json:"state"`
	Digest string `json:"digest"`
}

type store struct {
	mu   sync.RWMutex
	path string
	key  []byte
	data State
}

func emptyState() State {
	return State{
		Format:          "exposure-stage-2-v1",
		Teams:           map[string]Team{},
		Deployments:     map[string]Deployment{},
		Tokens:          map[string]Caller{},
		UsedTokens:      map[string]bool{},
		Releases:        []Release{},
		Advisories:      map[string]Advisory{},
		Exposures:       []Exposure{},
		ActiveExposures: map[string]int{},
		Plans:           map[string]Plan{},
		Freezes:         []Freeze{},
		Scans:           []ScanRecord{},
		Changes:         []ChangeRecord{},
		TokenChanges:    []TokenRecord{},
		Idempotency:     map[string]map[string]IdempotentResponse{},
	}
}

func openStore(path string) (*store, error) {
	key, err := loadExportKey(path + ".key")
	if err != nil {
		return nil, err
	}
	s := &store{path: path, key: key, data: emptyState()}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, fmt.Errorf("read persisted state: %w", err)
	}
	if err := hydrateState(&s.data); err != nil {
		return nil, fmt.Errorf("hydrate persisted state: %w", err)
	}
	if err := validateState(s.data); err != nil {
		return nil, fmt.Errorf("invalid persisted state: %w", err)
	}
	return s, nil
}

func loadExportKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if err == nil {
		if len(key) != 32 {
			return nil, errors.New("invalid export signing key")
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return loadExportKey(path)
		}
		return nil, err
	}
	if _, err := file.Write(key); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return nil, err
	}
	return key, nil
}

func cloneState(in State) (State, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return State{}, err
	}
	var out State
	if err := json.Unmarshal(b, &out); err != nil {
		return State{}, err
	}
	if err := hydrateState(&out); err != nil {
		return State{}, err
	}
	return out, nil
}

func (s *store) persist(data State) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".state-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(b)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(tmpName, s.path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(s.path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func stateDigest(data State, key []byte) (string, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(append([]byte("exposure-stage-2:"), b...))
	sum := mac.Sum(nil)
	return hex.EncodeToString(sum[:]), nil
}

func makeExport(data State, key []byte) (exportDocument, error) {
	digest, err := stateDigest(data, key)
	if err != nil {
		return exportDocument{}, err
	}
	return exportDocument{State: data, Digest: digest}, nil
}

func validateState(s State) error {
	if s.Format != "exposure-stage-2-v1" || s.HighestDay < 0 ||
		s.Teams == nil || s.Deployments == nil || s.Tokens == nil ||
		s.UsedTokens == nil || s.Advisories == nil || s.Plans == nil ||
		s.Idempotency == nil || s.ActiveExposures == nil {
		return errors.New("invalid state structure")
	}
	for token, caller := range s.Tokens {
		if token == "" || !s.UsedTokens[token] {
			return errors.New("invalid token index")
		}
		if caller.Kind != "feed" && caller.Kind != "scanner" && caller.Kind != "ops" && caller.Kind != "team" {
			return errors.New("invalid caller")
		}
		if caller.Kind == "team" {
			if _, ok := s.Teams[caller.TeamID]; !ok {
				return errors.New("unknown token team")
			}
		}
	}
	for id, dep := range s.Deployments {
		if id != dep.DeploymentID {
			return errors.New("invalid deployment index")
		}
		if _, ok := s.Teams[dep.TeamID]; !ok {
			return errors.New("unknown deployment team")
		}
	}
	for id, advisory := range s.Advisories {
		if id != advisory.AdvisoryID {
			return errors.New("invalid advisory index")
		}
	}
	return nil
}

func inRange(v Version, r Range) bool {
	return (r.Introduced == nil || !versionLess(v, *r.Introduced)) &&
		(r.Fixed == nil || versionLess(v, *r.Fixed))
}

func advisoryContains(a Advisory, v Version) bool {
	for _, r := range a.Ranges {
		if inRange(v, r) {
			return true
		}
	}
	return false
}

func criticalityOn(d Deployment, _ int64) int {
	return d.Criticality
}

func exposureFixBy(opened int64, severity int) int64 {
	switch {
	case severity >= 90:
		return opened + 7
	case severity >= 70:
		return opened + 30
	case severity >= 40:
		return opened + 90
	default:
		return opened + 180
	}
}

func openExposureIndex(s *State, deploymentID, advisoryID string) int {
	if index, exists := s.ActiveExposures[exposureKey(deploymentID, advisoryID)]; exists &&
		index >= 0 && index < len(s.Exposures) && s.Exposures[index].ClosedDay == nil {
		return index
	}
	return -1
}

func exposureKey(deploymentID, advisoryID string) string {
	return deploymentID + "\x00" + advisoryID
}

func currentPackage(d Deployment, ecosystem, name string) (PackageVersion, bool) {
	i := sort.Search(len(d.Packages), func(i int) bool {
		return d.Packages[i].Ecosystem > ecosystem ||
			d.Packages[i].Ecosystem == ecosystem && d.Packages[i].Package >= name
	})
	if i < len(d.Packages) && d.Packages[i].Ecosystem == ecosystem && d.Packages[i].Package == name {
		return d.Packages[i], true
	}
	return PackageVersion{}, false
}

func openExposure(s *State, deploymentID string, advisory Advisory, pkg PackageVersion, day int64) {
	if openExposureIndex(s, deploymentID, advisory.AdvisoryID) >= 0 {
		return
	}
	s.Exposures = append(s.Exposures, Exposure{
		DeploymentID: deploymentID, AdvisoryID: advisory.AdvisoryID,
		Ecosystem: pkg.Ecosystem, Package: pkg.Package, Version: pkg.Text, OpenedDay: day,
		FixBy: exposureFixBy(day, advisory.Severity),
	})
	s.ActiveExposures[exposureKey(deploymentID, advisory.AdvisoryID)] = len(s.Exposures) - 1
}

func refreshDeploymentExposures(s *State, deploymentID string, day int64) {
	d := s.Deployments[deploymentID]
	for i := range s.Exposures {
		e := &s.Exposures[i]
		if e.DeploymentID != deploymentID || e.ClosedDay != nil {
			continue
		}
		a, exists := s.Advisories[e.AdvisoryID]
		pkg, hasPackage := currentPackage(d, e.Ecosystem, e.Package)
		if !exists || !hasPackage || !advisoryContains(a, pkg.Version) {
			closed := day
			e.ClosedDay = &closed
			delete(s.ActiveExposures, exposureKey(deploymentID, e.AdvisoryID))
			continue
		}
		e.Version = pkg.Text
	}
	for _, a := range s.Advisories {
		pkg, exists := currentPackage(d, a.Ecosystem, a.Package)
		if exists && advisoryContains(a, pkg.Version) {
			openExposure(s, deploymentID, a, pkg, day)
		}
	}
}

func releasesFor(s State, ecosystem, pkg string) []Release {
	out := make([]Release, 0)
	for _, r := range s.Releases {
		if r.Ecosystem == ecosystem && r.Package == pkg && !r.Yanked {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return versionLess(out[i].Version, out[j].Version) })
	return out
}

func planFor(s *State, day int64, slots int) Plan {
	type candidate struct {
		exposure Exposure
		weight   int64
	}
	candidates := make([]candidate, 0)
	for _, e := range s.Exposures {
		if e.ClosedDay != nil {
			continue
		}
		d, ok := s.Deployments[e.DeploymentID]
		if !ok || !containsInt(d.Windows, int(day%7)) || deploymentFrozen(*s, e.DeploymentID, day) {
			continue
		}
		a, ok := s.Advisories[e.AdvisoryID]
		if !ok {
			continue
		}
		w := int64(criticalityOn(d, day) * a.Severity)
		if a.ExploitedDay != nil && *a.ExploitedDay <= day {
			w *= 10
		}
		if day > e.FixBy {
			w *= 5
		}
		candidates = append(candidates, candidate{exposure: e, weight: w})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].weight != candidates[j].weight {
			return candidates[i].weight > candidates[j].weight
		}
		if candidates[i].exposure.DeploymentID != candidates[j].exposure.DeploymentID {
			return candidates[i].exposure.DeploymentID < candidates[j].exposure.DeploymentID
		}
		return candidates[i].exposure.AdvisoryID < candidates[j].exposure.AdvisoryID
	})
	plan := Plan{Day: day, Slots: slots, Upgrades: []Upgrade{}}
	if slots == 0 {
		return plan
	}
	selected := map[string]bool{}
	releaseCache := map[string][]Release{}
	for _, c := range candidates {
		e := c.exposure
		key := e.DeploymentID + "\x00" + e.Ecosystem + "\x00" + e.Package
		if selected[key] {
			continue
		}
		d := s.Deployments[e.DeploymentID]
		current, exists := currentPackage(d, e.Ecosystem, e.Package)
		a := s.Advisories[e.AdvisoryID]
		if !exists {
			continue
		}
		packageKey := e.Ecosystem + "\x00" + e.Package
		releases, cached := releaseCache[packageKey]
		if !cached {
			releases = releasesFor(*s, e.Ecosystem, e.Package)
			releaseCache[packageKey] = releases
		}
		for _, r := range releases {
			if !versionLess(current.Version, r.Version) || advisoryContains(a, r.Version) {
				continue
			}
			upgrade := Upgrade{
				DeploymentID: e.DeploymentID, Ecosystem: e.Ecosystem, Package: e.Package, Version: r.Text,
			}
			plan.Upgrades = append(plan.Upgrades, upgrade)
			if usedSlots(plan.Upgrades) > slots {
				plan.Upgrades = plan.Upgrades[:len(plan.Upgrades)-1]
				continue
			}
			selected[key] = true
			break
		}
	}
	return plan
}

func usedSlots(upgrades []Upgrade) int {
	type group struct {
		ecosystem string
		pkg       string
		version   Version
	}
	groups := make([]group, 0)
	slots := 0
	for _, upgrade := range upgrades {
		if upgrade.Ecosystem == "plain" {
			slots++
			continue
		}
		version, err := parseVersion(upgrade.Ecosystem, upgrade.Version)
		if err != nil {
			continue
		}
		found := false
		for _, candidate := range groups {
			if candidate.ecosystem == upgrade.Ecosystem && candidate.pkg == upgrade.Package &&
				sameVersion(candidate.version, version) {
				found = true
				break
			}
		}
		if !found {
			groups = append(groups, group{upgrade.Ecosystem, upgrade.Package, version})
			slots++
		}
	}
	return slots
}

func deploymentFrozen(s State, deploymentID string, day int64) bool {
	for _, freeze := range s.Freezes {
		if freeze.DeploymentID == deploymentID && freeze.From <= day && day <= freeze.Until {
			return true
		}
	}
	return false
}

func containsInt(values []int, value int) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func sortedDeployments(s State) []Deployment {
	out := make([]Deployment, 0, len(s.Deployments))
	for _, d := range s.Deployments {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeploymentID < out[j].DeploymentID })
	return out
}
