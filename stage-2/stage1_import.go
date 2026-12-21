package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
)

type stage1Package struct {
	Package string `json:"package"`
	Version string `json:"version"`
}

type stage1Deployment struct {
	DeploymentID string          `json:"deployment_id"`
	TeamID       string          `json:"team_id"`
	Criticality  int             `json:"criticality"`
	Windows      []int           `json:"windows"`
	Packages     []stage1Package `json:"packages"`
	LastScanDay  *int64          `json:"last_scan_day"`
}

type stage1Release struct {
	Package string `json:"package"`
	Version string `json:"version"`
	Day     int64  `json:"day"`
}

type stage1Advisory struct {
	AdvisoryID   string  `json:"advisory_id"`
	Package      string  `json:"package"`
	Ranges       []Range `json:"ranges"`
	Severity     int     `json:"severity"`
	Likelihood   int     `json:"likelihood"`
	PublishedDay int64   `json:"published_day"`
	ExploitedDay *int64  `json:"exploited_day"`
}

type stage1Scan struct {
	DeploymentID string          `json:"deployment_id"`
	Day          int64           `json:"day"`
	Packages     []stage1Package `json:"packages"`
}

type stage1State struct {
	Format          string                                   `json:"format"`
	HighestDay      int64                                    `json:"highest_day"`
	Reset           ResetInput                               `json:"reset"`
	Teams           map[string]Team                          `json:"teams"`
	Deployments     map[string]stage1Deployment              `json:"deployments"`
	Tokens          map[string]Caller                        `json:"tokens"`
	UsedTokens      map[string]bool                          `json:"used_tokens"`
	Releases        []stage1Release                          `json:"releases"`
	Advisories      map[string]stage1Advisory                `json:"advisories"`
	Exposures       []Exposure                               `json:"exposures"`
	ActiveExposures map[string]int                           `json:"active_exposures"`
	Plans           map[string]Plan                          `json:"plans"`
	Scans           []stage1Scan                             `json:"scans"`
	Changes         []ChangeRecord                           `json:"changes"`
	TokenChanges    []TokenRecord                            `json:"token_changes"`
	Idempotency     map[string]map[string]IdempotentResponse `json:"idempotency"`
}

func convertStage1State(raw []byte) (State, error) {
	var old stage1State
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&old); err != nil {
		return State{}, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return State{}, errors.New("trailing stage-1 state data")
	}
	if old.Format != "exposure-stage-1-v1" || old.HighestDay < 0 ||
		old.Teams == nil || old.Deployments == nil || old.Tokens == nil ||
		old.UsedTokens == nil || old.Advisories == nil || old.Plans == nil ||
		old.Idempotency == nil {
		return State{}, errors.New("invalid stage-1 state")
	}
	next := emptyState()
	next.HighestDay = old.HighestDay
	next.Reset = old.Reset
	next.Teams = old.Teams
	next.Tokens = old.Tokens
	next.UsedTokens = old.UsedTokens
	next.Changes = old.Changes
	next.TokenChanges = old.TokenChanges
	next.Idempotency = old.Idempotency
	for id, d := range old.Deployments {
		packages := make([]PackageVersion, 0, len(d.Packages))
		for _, p := range d.Packages {
			v, err := parseVersion("plain", p.Version)
			if err != nil {
				return State{}, err
			}
			packages = append(packages, PackageVersion{
				Ecosystem: "plain", Package: p.Package, Version: v, Text: p.Version,
			})
		}
		sort.Slice(packages, func(i, j int) bool { return packages[i].Package < packages[j].Package })
		next.Deployments[id] = Deployment{
			DeploymentID: d.DeploymentID, TeamID: d.TeamID, Criticality: d.Criticality,
			Windows: d.Windows, Packages: packages, LastScanDay: d.LastScanDay,
		}
	}
	for _, release := range old.Releases {
		v, err := parseVersion("plain", release.Version)
		if err != nil {
			return State{}, err
		}
		next.Releases = append(next.Releases, Release{
			Ecosystem: "plain", Package: release.Package, Version: v,
			Text: release.Version, Day: release.Day,
		})
	}
	for id, a := range old.Advisories {
		ranges := append([]Range{}, a.Ranges...)
		advisory := Advisory{
			AdvisoryID: a.AdvisoryID, Ecosystem: "plain", Package: a.Package,
			Ranges: ranges, RangesJSON: ranges, Severity: a.Severity,
			Likelihood: a.Likelihood, PublishedDay: a.PublishedDay,
			ExploitedDay: a.ExploitedDay,
		}
		next.Advisories[id] = advisory
	}
	for _, exposure := range old.Exposures {
		exposure.Ecosystem = "plain"
		next.Exposures = append(next.Exposures, exposure)
	}
	for day, plan := range old.Plans {
		for i := range plan.Upgrades {
			plan.Upgrades[i].Ecosystem = "plain"
		}
		next.Plans[day] = plan
	}
	for _, scan := range old.Scans {
		packages := make([]PackageVersion, 0, len(scan.Packages))
		for _, p := range scan.Packages {
			v, err := parseVersion("plain", p.Version)
			if err != nil {
				return State{}, err
			}
			packages = append(packages, PackageVersion{
				Ecosystem: "plain", Package: p.Package, Version: v, Text: p.Version,
			})
		}
		next.Scans = append(next.Scans, ScanRecord{
			DeploymentID: scan.DeploymentID, Day: scan.Day, Packages: packages,
		})
	}
	if err := hydrateState(&next); err != nil {
		return State{}, err
	}
	if err := validateState(next); err != nil {
		return State{}, err
	}
	return next, nil
}
