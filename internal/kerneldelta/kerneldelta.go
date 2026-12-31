package kerneldelta

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var upstreamVersionRe = regexp.MustCompile("^([0-9]+\\.[0-9]+\\.[0-9]+)")

// PrepareResult summarizes the changes made to an upstream Syft SBOM so Grype
// matches the custom upstream Linux kernel against NVD CPEs without disabling
// ownership-overlap filtering for Rocky userspace RPMs.
type PrepareResult struct {
	KernelRPMCount       int
	LinuxKernelCount     int
	RemovedRelationships int
	NormalizedVersions   []string
}

// PrepareUpstreamSBOM reads a Syft JSON SBOM at inPath, removes only the
// ownership-by-file-overlap relationship between artisan-kernel-core and
// linux-kernel, normalizes the linux-kernel version/CPE/purl to the clean
// upstream X.Y.Z version, and writes the result to outPath.
func PrepareUpstreamSBOM(inPath, outPath string) (PrepareResult, error) {
	var res PrepareResult
	raw, err := os.ReadFile(inPath)
	if err != nil {
		return res, fmt.Errorf("read syft sbom: %w", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return res, fmt.Errorf("parse syft sbom: %w", err)
	}
	artifactsAny, ok := doc["artifacts"].([]any)
	if !ok {
		return res, errors.New("syft sbom missing artifacts array")
	}

	kcoreIDs := make(map[string]bool)
	lkIDs := make(map[string]bool)
	for _, item := range artifactsAny {
		art, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := art["id"].(string)
		name, _ := art["name"].(string)
		typ, _ := art["type"].(string)
		if id == "" {
			continue
		}
		if name == "artisan-kernel-core" && typ == "rpm" {
			kcoreIDs[id] = true
		}
		if typ == "linux-kernel" {
			lkIDs[id] = true
			ver, _ := art["version"].(string)
			m := upstreamVersionRe.FindStringSubmatch(ver)
			if m == nil {
				return res, fmt.Errorf("linux-kernel version %q does not start with X.Y.Z", ver)
			}
			clean := m[1]
			art["version"] = clean
			art["cpes"] = []map[string]string{
				{
					"cpe":    fmt.Sprintf("cpe:2.3:o:linux:linux_kernel:%s:*:*:*:*:*:*:*", clean),
					"source": "artisan-upstream-kernel",
				},
			}
			art["purl"] = fmt.Sprintf("pkg:generic/linux-kernel@%s", clean)
			res.NormalizedVersions = append(res.NormalizedVersions, clean)
		}
	}
	res.KernelRPMCount = len(kcoreIDs)
	res.LinuxKernelCount = len(lkIDs)
	if res.KernelRPMCount == 0 {
		return res, errors.New("syft sbom contains no artisan-kernel-core rpm artifact")
	}
	if res.LinuxKernelCount == 0 {
		return res, errors.New("syft sbom contains no linux-kernel artifact")
	}

	if relsAny, ok := doc["artifactRelationships"].([]any); ok {
		kept := make([]any, 0, len(relsAny))
		for _, item := range relsAny {
			rel, ok := item.(map[string]any)
			if ok {
				rtype, _ := rel["type"].(string)
				parent, _ := rel["parent"].(string)
				child, _ := rel["child"].(string)
				if rtype == "ownership-by-file-overlap" && kcoreIDs[parent] && lkIDs[child] {
					res.RemovedRelationships++
					continue
				}
			}
			kept = append(kept, item)
		}
		doc["artifactRelationships"] = kept
	}

	outBytes, err := json.Marshal(doc)
	if err != nil {
		return res, fmt.Errorf("marshal prepared sbom: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return res, fmt.Errorf("mkdir for prepared sbom: %w", err)
	}
	tmp := outPath + ".tmp"
	if err := os.WriteFile(tmp, outBytes, 0o644); err != nil {
		return res, fmt.Errorf("write prepared sbom: %w", err)
	}
	if err := os.Rename(tmp, outPath); err != nil {
		return res, fmt.Errorf("rename prepared sbom: %w", err)
	}
	return res, nil
}

type grypeReport struct {
	Matches []grypeMatch `json:"matches"`
}

type grypeMatch struct {
	Vulnerability struct {
		ID       string `json:"id"`
		Severity string `json:"severity"`
		Fix      struct {
			State    string   `json:"state"`
			Versions []string `json:"versions"`
		} `json:"fix"`
	} `json:"vulnerability"`
	Artifact struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Type    string `json:"type"`
	} `json:"artifact"`
}

// Finding represents a unique High or Critical vulnerability finding.
type Finding struct {
	ID          string   `json:"id"`
	Severity    string   `json:"severity"`
	Package     string   `json:"package"`
	Version     string   `json:"version"`
	Type        string   `json:"type"`
	FixState    string   `json:"fix_state"`
	FixVersions []string `json:"fix_versions,omitempty"`
	IsKernel    bool     `json:"is_kernel"`
}

// SeverityCounts holds total match counts by severity.
type SeverityCounts struct {
	Total      int `json:"total"`
	Critical   int `json:"critical"`
	High       int `json:"high"`
	Medium     int `json:"medium"`
	Low        int `json:"low"`
	Negligible int `json:"negligible"`
	Unknown    int `json:"unknown"`
}

// DeltaReport compares Rocky and Upstream Grype vulnerability reports.
type DeltaReport struct {
	RockyTotals            SeverityCounts `json:"rocky_totals"`
	UpstreamTotals         SeverityCounts `json:"upstream_totals"`
	RockyKernelMatches     int            `json:"rocky_kernel_matches"`
	UpstreamKernelMatches  int            `json:"upstream_kernel_matches"`
	RockyHighCritUnique    int            `json:"rocky_high_crit_unique"`
	UpstreamHighCritUnique int            `json:"upstream_high_crit_unique"`
	AddedHighCrit          []Finding      `json:"added_high_crit"`
	RemovedHighCrit        []Finding      `json:"removed_high_crit"`
	CommonHighCrit         []Finding      `json:"common_high_crit"`
}

func isKernelArtifact(name, typ string) bool {
	if typ == "linux-kernel" {
		return true
	}
	lower := strings.ToLower(name)
	return lower == "kernel" || strings.HasPrefix(lower, "kernel-") || strings.HasPrefix(lower, "artisan-kernel")
}

func severityRank(sev string) int {
	switch strings.ToLower(sev) {
	case "critical":
		return 0
	case "high":
		return 1
	default:
		return 2
	}
}

func parseReport(path string) (SeverityCounts, int, map[string]Finding, error) {
	var counts SeverityCounts
	raw, err := os.ReadFile(path)
	if err != nil {
		return counts, 0, nil, fmt.Errorf("read report %s: %w", path, err)
	}
	var rep grypeReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		return counts, 0, nil, fmt.Errorf("parse report %s: %w", path, err)
	}
	hc := make(map[string]Finding)
	kernelMatches := 0
	for _, m := range rep.Matches {
		counts.Total++
		sev := m.Vulnerability.Severity
		switch strings.ToLower(sev) {
		case "critical":
			counts.Critical++
		case "high":
			counts.High++
		case "medium":
			counts.Medium++
		case "low":
			counts.Low++
		case "negligible":
			counts.Negligible++
		default:
			counts.Unknown++
		}
		isK := isKernelArtifact(m.Artifact.Name, m.Artifact.Type)
		if isK {
			kernelMatches++
		}
		if strings.EqualFold(sev, "critical") || strings.EqualFold(sev, "high") {
			key := m.Vulnerability.ID + "|" + m.Artifact.Name + "|" + m.Artifact.Type
			f := Finding{
				ID:          m.Vulnerability.ID,
				Severity:    sev,
				Package:     m.Artifact.Name,
				Version:     m.Artifact.Version,
				Type:        m.Artifact.Type,
				FixState:    m.Vulnerability.Fix.State,
				FixVersions: m.Vulnerability.Fix.Versions,
				IsKernel:    isK,
			}
			if prev, exists := hc[key]; !exists || severityRank(f.Severity) < severityRank(prev.Severity) {
				hc[key] = f
			}
		}
	}
	return counts, kernelMatches, hc, nil
}

func sortFindings(in []Finding) {
	sort.Slice(in, func(i, j int) bool {
		ri, rj := severityRank(in[i].Severity), severityRank(in[j].Severity)
		if ri != rj {
			return ri < rj
		}
		if in[i].IsKernel != in[j].IsKernel {
			return in[i].IsKernel
		}
		if in[i].ID != in[j].ID {
			return in[i].ID < in[j].ID
		}
		if in[i].Package != in[j].Package {
			return in[i].Package < in[j].Package
		}
		return in[i].Type < in[j].Type
	})
}

// CompareReports computes the vulnerability delta between a default Rocky
// Grype report and an upstream Grype report.
func CompareReports(rockyPath, upstreamPath string) (DeltaReport, error) {
	var out DeltaReport
	rCounts, rKernel, rHC, err := parseReport(rockyPath)
	if err != nil {
		return out, err
	}
	uCounts, uKernel, uHC, err := parseReport(upstreamPath)
	if err != nil {
		return out, err
	}
	out.RockyTotals = rCounts
	out.UpstreamTotals = uCounts
	out.RockyKernelMatches = rKernel
	out.UpstreamKernelMatches = uKernel
	out.RockyHighCritUnique = len(rHC)
	out.UpstreamHighCritUnique = len(uHC)
	out.AddedHighCrit = []Finding{}
	out.RemovedHighCrit = []Finding{}
	out.CommonHighCrit = []Finding{}

	for k, f := range uHC {
		if _, exists := rHC[k]; exists {
			out.CommonHighCrit = append(out.CommonHighCrit, f)
		} else {
			out.AddedHighCrit = append(out.AddedHighCrit, f)
		}
	}
	for k, f := range rHC {
		if _, exists := uHC[k]; !exists {
			out.RemovedHighCrit = append(out.RemovedHighCrit, f)
		}
	}
	sortFindings(out.AddedHighCrit)
	sortFindings(out.RemovedHighCrit)
	sortFindings(out.CommonHighCrit)
	return out, nil
}

// FormatDeltaText formats a DeltaReport as a plain text summary.
func FormatDeltaText(d DeltaReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Rocky totals:    total=%d critical=%d high=%d medium=%d low=%d negligible=%d unknown=%d (kernel=%d, unique_hc=%d)\n",
		d.RockyTotals.Total, d.RockyTotals.Critical, d.RockyTotals.High, d.RockyTotals.Medium,
		d.RockyTotals.Low, d.RockyTotals.Negligible, d.RockyTotals.Unknown, d.RockyKernelMatches, d.RockyHighCritUnique)
	fmt.Fprintf(&b, "Upstream totals: total=%d critical=%d high=%d medium=%d low=%d negligible=%d unknown=%d (kernel=%d, unique_hc=%d)\n",
		d.UpstreamTotals.Total, d.UpstreamTotals.Critical, d.UpstreamTotals.High, d.UpstreamTotals.Medium,
		d.UpstreamTotals.Low, d.UpstreamTotals.Negligible, d.UpstreamTotals.Unknown, d.UpstreamKernelMatches, d.UpstreamHighCritUnique)
	fmt.Fprintf(&b, "High/Critical delta: added=%d removed=%d common=%d\n",
		len(d.AddedHighCrit), len(d.RemovedHighCrit), len(d.CommonHighCrit))

	writeList := func(title string, list []Finding) {
		fmt.Fprintf(&b, "\n%s (%d):\n", title, len(list))
		if len(list) == 0 {
			b.WriteString("  (none)\n")
			return
		}
		for _, f := range list {
			ktag := ""
			if f.IsKernel {
				ktag = " [kernel]"
			}
			fix := f.FixState
			if len(f.FixVersions) > 0 {
				fix += ":" + strings.Join(f.FixVersions, ",")
			}
			fmt.Fprintf(&b, "  - %-8s %-20s %-28s %-22s (%s, fix=%s)%s\n",
				f.Severity, f.ID, f.Package, f.Version, f.Type, fix, ktag)
		}
	}
	writeList("Added High/Critical in Upstream", d.AddedHighCrit)
	writeList("Removed High/Critical in Upstream", d.RemovedHighCrit)
	return b.String()
}
