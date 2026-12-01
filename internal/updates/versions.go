// Package updates reads the published versions.json and compares versions.
package updates

import (
	"encoding/json"
	"errors"
	"fmt"
)

type Release struct {
	Version    string   `json:"version"`
	Date       string   `json:"date"`
	Notes      string   `json:"notes"`
	Highlights []string `json:"highlights"`
}

type Planned struct {
	MinServerAPILevel int    `json:"minServerApiLevel"`
	From              string `json:"from"`
}

type Minimum struct {
	MinServerAPILevel int      `json:"minServerApiLevel"`
	Planned           *Planned `json:"planned"`
}

type Versions struct {
	Stable     *Release `json:"stable"`
	Prerelease *Release `json:"prerelease"`
	TV         Minimum  `json:"tv"`
	Connect    Minimum  `json:"connect"`
}

// Parse decodes versions.json. A missing stable release or any unparsable
// release version is an error.
func Parse(b []byte) (Versions, error) {
	var v Versions
	if err := json.Unmarshal(b, &v); err != nil {
		return Versions{}, err
	}
	if v.Stable == nil {
		return Versions{}, errors.New("versions.json: no stable release")
	}
	for name, r := range map[string]*Release{"stable": v.Stable, "prerelease": v.Prerelease} {
		if r == nil {
			continue
		}
		if _, err := parseSemver(r.Version); err != nil {
			return Versions{}, fmt.Errorf("versions.json: %s: %w", name, err)
		}
	}
	return v, nil
}

// Newer returns the release current should update to, or nil. A prerelease
// current sees both channels; a stable current sees only Stable. A current
// that is not a version (such as a dev build) never gets a result.
func (v Versions) Newer(current string) *Release {
	cur, err := parseSemver(current)
	if err != nil {
		return nil
	}
	var best *Release
	consider := func(r *Release) {
		if r == nil {
			return
		}
		if c, err := Compare(r.Version, current); err != nil || c <= 0 {
			return
		}
		if best != nil {
			if c, err := Compare(r.Version, best.Version); err != nil || c <= 0 {
				return
			}
		}
		best = r
	}
	consider(v.Stable)
	if len(cur.pre) > 0 {
		consider(v.Prerelease)
	}
	return best
}
