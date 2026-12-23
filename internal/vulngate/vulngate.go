// Package vulngate decides whether a grype report lets a release through.
//
// Every High or Critical finding fails the gate unless an entry of
// security/vulnerability-exceptions.json covers it. An entry says why, how that
// was checked and until when, and where possible names a condition the gate
// checks again on every run, so it stops counting when the image changes.
package vulngate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// Status is the claim an exception makes.
type Status string

const (
	// NotAffected: the vulnerable code is not in the image, is not reachable, or
	// is already fixed in the installed version whatever the report says.
	NotAffected Status = "not-affected"
	// AcceptedRisk: the finding is real, no update fixes it, and a named person
	// decided to ship anyway for a while.
	AcceptedRisk Status = "accepted-risk"
)

// The longest an exception may last before somebody looks again.
const (
	maxNotAffected  = 180 * 24 * time.Hour
	maxAcceptedRisk = 60 * 24 * time.Hour
)

// Exception is one reviewed entry.
type Exception struct {
	// Vulnerabilities are CVE, GO or GHSA IDs; an alias of the finding will do.
	Vulnerabilities []string `json:"vulnerabilities"`
	// Packages are names as the report has them (RPM or Go module).
	Packages []string `json:"packages"`
	// Paths are the binaries a Go module entry is about. Required for those:
	// the same module may be reachable in one binary and not in another.
	Paths  []string `json:"paths,omitempty"`
	Status Status   `json:"status"`
	Reason string   `json:"reason"`
	// Evidence is how to check the reason: a command, a file or a link.
	Evidence string `json:"evidence"`
	Added    string `json:"added"`
	Expires  string `json:"expires"`
	// ApprovedBy names who accepted a risk.
	ApprovedBy string `json:"approved_by,omitempty"`

	// A not-affected entry needs at least one of these.

	// Version is the exact installed version (without epoch) that was examined.
	Version string `json:"version,omitempty"`
	// AbsentModules are the kernel modules holding the vulnerable code. The entry
	// counts only while the image has none of them, loadable or built in.
	AbsentModules []string `json:"absent_modules,omitempty"`
	// OnlyOnArch: the vulnerable code exists only on this architecture.
	OnlyOnArch string `json:"only_on_arch,omitempty"`
	// Requires are texts this repository must contain, such as a setting that
	// switches the vulnerable feature off.
	Requires []Requirement `json:"requires,omitempty"`

	added, expires time.Time
	used           bool
}

// Requirement is a text a file of this repository must contain.
type Requirement struct {
	File     string `json:"file"`
	Contains string `json:"contains"`
}

func (e *Exception) label() string {
	return strings.Join(e.Packages, ",") + " " + strings.Join(e.Vulnerabilities, ",")
}

// ParseExceptions reads and checks the exceptions file.
func ParseExceptions(data []byte) ([]*Exception, error) {
	var file struct {
		Exceptions []*Exception `json:"exceptions"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // a misspelled condition must not pass as none
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("decode exceptions: %w", err)
	}
	var errs []error
	for i, e := range file.Exceptions {
		if err := e.check(); err != nil {
			errs = append(errs, fmt.Errorf("exception %d (%s): %w", i+1, e.label(), err))
		}
	}
	return file.Exceptions, errors.Join(errs...)
}

func (e *Exception) check() error {
	if len(e.Vulnerabilities) == 0 || len(e.Packages) == 0 {
		return errors.New("vulnerabilities and packages are required")
	}
	for _, s := range slices.Concat(e.Vulnerabilities, e.Packages, e.Paths, e.AbsentModules) {
		if strings.TrimSpace(s) == "" || strings.ContainsAny(s, "*?") {
			return fmt.Errorf("%q: name each one, without wildcards", s)
		}
	}
	if len(strings.TrimSpace(e.Reason)) < 20 || strings.TrimSpace(e.Evidence) == "" {
		return errors.New("a reason and the evidence for it are required")
	}
	var err error
	if e.added, err = time.Parse(time.DateOnly, e.Added); err != nil {
		return fmt.Errorf("added: %w", err)
	}
	if e.expires, err = time.Parse(time.DateOnly, e.Expires); err != nil {
		return fmt.Errorf("expires: %w", err)
	}
	limit := maxNotAffected
	switch e.Status {
	case NotAffected:
		if e.Version == "" && len(e.AbsentModules) == 0 && e.OnlyOnArch == "" && len(e.Requires) == 0 {
			return errors.New("not-affected needs version, absent_modules, only_on_arch or requires")
		}
	case AcceptedRisk:
		limit = maxAcceptedRisk
		if strings.TrimSpace(e.ApprovedBy) == "" {
			return errors.New("accepted-risk needs approved_by")
		}
	default:
		return fmt.Errorf("status %q is neither %s nor %s", e.Status, NotAffected, AcceptedRisk)
	}
	if !e.expires.After(e.added) || e.expires.Sub(e.added) > limit {
		return fmt.Errorf("expires must be within %d days of added", int(limit.Hours()/24))
	}
	return nil
}

// Finding is one vulnerability in one installed package.
type Finding struct {
	ID, Severity     string
	Aliases          []string
	Package, Version string
	Type             string // rpm, go-module, …
	Source           string // source RPM or, for Go, the binary
	Paths            []string
	FixState         string
	FixVersions      []string
	KnownExploited   bool
}

// Report is what the gate needs of grype's JSON.
type Report struct {
	Findings []Finding // High and Critical only
	Total    int       // of any severity
	Distro   string
}

// ParseReport reads grype's JSON output.
func ParseReport(data []byte) (Report, error) {
	var raw struct {
		Matches []struct {
			Vulnerability struct {
				ID, Severity string
				Fix          struct {
					State    string
					Versions []string
				}
				KnownExploited []json.RawMessage
			}
			RelatedVulnerabilities []struct{ ID string }
			Artifact               struct {
				Name, Version, Type string
				Locations           []struct{ Path string }
				Upstreams           []struct{ Name string }
			}
		}
		Distro struct{ Name, Version string }
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return Report{}, fmt.Errorf("decode the grype report: %w", err)
	}
	if raw.Distro.Name == "" || len(raw.Matches) == 0 {
		// An image this size always has findings of some severity: a report
		// without any means the scan did not see the packages.
		return Report{}, errors.New("the report names no distribution or has no findings at all; the scan did not work")
	}
	r := Report{Total: len(raw.Matches), Distro: raw.Distro.Name + " " + raw.Distro.Version}
	for _, m := range raw.Matches {
		v, a := m.Vulnerability, m.Artifact
		switch strings.ToLower(v.Severity) {
		case "high", "critical":
		default:
			continue
		}
		f := Finding{
			ID: v.ID, Severity: v.Severity, Package: a.Name, Version: a.Version, Type: a.Type, Source: a.Name,
			FixState: v.Fix.State, FixVersions: v.Fix.Versions, KnownExploited: len(v.KnownExploited) > 0,
		}
		for _, rel := range m.RelatedVulnerabilities {
			f.Aliases = append(f.Aliases, rel.ID)
		}
		for _, l := range a.Locations {
			f.Paths = append(f.Paths, l.Path)
		}
		if a.Type == "go-module" && len(f.Paths) > 0 {
			f.Source = f.Paths[0]
		} else if len(a.Upstreams) > 0 && a.Upstreams[0].Name != "" {
			f.Source = a.Upstreams[0].Name
		}
		r.Findings = append(r.Findings, f)
	}
	return r, nil
}

// Image is what exceptions are checked against.
type Image struct {
	Arch    string
	Modules map[string]bool // see ParseModules
	Root    string          // this repository
	Now     time.Time
}

// ParseModules reads the image's kernel module list: paths of .ko files, and of
// built-in modules as modules.builtin has them, one per line.
func ParseModules(data []byte) (map[string]bool, error) {
	mods := map[string]bool{}
	for _, line := range strings.Fields(string(data)) {
		if name, _, ok := strings.Cut(filepath.Base(line), ".ko"); ok {
			mods[moduleName(name)] = true
		}
	}
	if len(mods) == 0 {
		return nil, errors.New("the kernel module list is empty")
	}
	return mods, nil
}

// moduleName: the kernel treats - and _ alike.
func moduleName(s string) string { return strings.ReplaceAll(s, "-", "_") }

func (e *Exception) names(f Finding) bool {
	if !slices.Contains(e.Packages, f.Package) {
		return false
	}
	if f.Type == "go-module" || len(e.Paths) > 0 {
		if len(f.Paths) == 0 || !slices.ContainsFunc(f.Paths, func(p string) bool { return slices.Contains(e.Paths, p) }) {
			return false
		}
	}
	return slices.ContainsFunc(append([]string{f.ID}, f.Aliases...), func(id string) bool {
		return slices.Contains(e.Vulnerabilities, id)
	})
}

// covers reports whether e, which names f, holds now; if not, why.
func (e *Exception) covers(f Finding, img Image) (bool, string) {
	if !img.Now.Before(e.expires.Add(24 * time.Hour)) {
		return false, "exception expired on " + e.Expires
	}
	if e.Status == AcceptedRisk {
		switch {
		// A Go module's fix does not help until the package holding the binary has
		// it; then the finding is gone by itself.
		case f.FixState == "fixed" && f.Type != "go-module":
			return false, "risk accepted while there was no fix, and now there is one"
		case f.KnownExploited:
			return false, "known to be exploited: that risk cannot be accepted here"
		}
		return true, ""
	}
	if e.Version != "" && e.Version != withoutEpoch(f.Version) {
		return false, "exception is for version " + e.Version
	}
	for _, m := range e.AbsentModules {
		if img.Modules[moduleName(m)] {
			return false, "exception assumes there is no kernel module " + m
		}
	}
	if e.OnlyOnArch != "" && e.OnlyOnArch == img.Arch {
		return false, "exception assumes another architecture than " + img.Arch
	}
	for _, r := range e.Requires {
		data, err := os.ReadFile(filepath.Join(img.Root, filepath.FromSlash(r.File)))
		if err != nil || !bytes.Contains(data, []byte(r.Contains)) {
			return false, fmt.Sprintf("exception needs %q in %s", r.Contains, r.File)
		}
	}
	return true, ""
}

func withoutEpoch(v string) string {
	if epoch, rest, ok := strings.Cut(v, ":"); ok && strings.Trim(epoch, "0123456789") == "" {
		return rest
	}
	return v
}

// Open is a finding that fails the gate.
type Open struct {
	Finding
	Why string // why an exception that names it does not count, if there is one
}

// Excused is a finding with the exception that covers it.
type Excused struct {
	Finding
	By *Exception
}

// Result is the gate's decision.
type Result struct {
	Report  Report
	Open    []Open
	Excused []Excused
	// Unused exceptions match nothing any more and can be deleted.
	Unused []*Exception
}

// Passed reports whether the release may go on.
func (r Result) Passed() bool { return len(r.Open) == 0 }

// Evaluate applies the exceptions to the report.
func Evaluate(rep Report, exceptions []*Exception, img Image) Result {
	res := Result{Report: rep}
	for _, f := range rep.Findings {
		open := Open{Finding: f}
		covered := false
		for _, e := range exceptions {
			if !e.names(f) {
				continue
			}
			e.used = true
			ok, why := e.covers(f, img)
			if ok {
				res.Excused = append(res.Excused, Excused{f, e})
				covered = true
				break
			}
			open.Why = why
		}
		if !covered {
			res.Open = append(res.Open, open)
		}
	}
	for _, e := range exceptions {
		if !e.used {
			res.Unused = append(res.Unused, e)
		}
	}
	return res
}

// Proposal returns accepted-risk entries for the open findings no update fixes,
// for somebody to review, sign with approved_by and copy, or not.
func (r Result) Proposal(now time.Time) ([]byte, error) {
	ids, packages, paths := map[string][]string{}, map[string][]string{}, map[string][]string{}
	add := func(m map[string][]string, k, v string) {
		if !slices.Contains(m[k], v) {
			m[k] = append(m[k], v)
		}
	}
	var sources []string
	for _, o := range r.Open {
		if o.FixState == "fixed" && o.Type != "go-module" || o.KnownExploited {
			continue
		}
		if ids[o.Source] == nil {
			sources = append(sources, o.Source)
		}
		add(ids, o.Source, o.ID)
		add(packages, o.Source, o.Package)
		if o.Type == "go-module" {
			add(paths, o.Source, o.Source)
		}
	}
	sort.Strings(sources)
	entries := []Exception{}
	for _, s := range sources {
		sort.Strings(ids[s])
		sort.Strings(packages[s])
		entries = append(entries, Exception{
			Vulnerabilities: ids[s], Packages: packages[s], Paths: paths[s], Status: AcceptedRisk,
			Added: now.Format(time.DateOnly), Expires: now.Add(30 * 24 * time.Hour).Format(time.DateOnly),
		})
	}
	return json.MarshalIndent(map[string]any{"exceptions": entries}, "", "  ")
}
