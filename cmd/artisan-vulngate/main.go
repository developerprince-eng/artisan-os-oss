// Command artisan-vulngate is the release's vulnerability gate. It reads what
// `make scan` made of the image and fails when a High or Critical finding has no
// valid entry in security/vulnerability-exceptions.json. It is a build tool and
// not part of the image.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"artisan-os/internal/vulngate"
)

func main() {
	os.Exit(cli(os.Args[1:], os.Stdout, os.Stderr, time.Now().UTC()))
}

// cli parses the command line and returns the exit code: 0 when the gate
// passes, 1 when it fails, 2 on a usage or input error.
func cli(args []string, stdout, stderr io.Writer, now time.Time) int {
	fs := flag.NewFlagSet("artisan-vulngate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "this repository")
	out := fs.String("out", "build", "directory with vulnerabilities.json and kernel-modules.txt")
	arch := fs.String("arch", "x86_64", "architecture of the image")
	exceptions := fs.String("exceptions", "", "path to vulnerability exceptions JSON (defaults to <root>/security/vulnerability-exceptions.json)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	passed, err := run(*root, *out, *arch, *exceptions, now, stdout)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	if !passed {
		return 1
	}
	return 0
}

func resolveExceptionsPath(root, override string) string {
	if strings.TrimSpace(override) != "" {
		return override
	}
	return filepath.Join(root, "security", "vulnerability-exceptions.json")
}

func run(root, out, arch, exceptionsPath string, now time.Time, w io.Writer) (bool, error) {
	data, err := os.ReadFile(resolveExceptionsPath(root, exceptionsPath))
	if err != nil {
		return false, err
	}
	exceptions, err := vulngate.ParseExceptions(data)
	if err != nil {
		return false, err
	}
	if data, err = os.ReadFile(filepath.Join(out, "kernel-modules.txt")); err != nil {
		return false, err
	}
	modules, err := vulngate.ParseModules(data)
	if err != nil {
		return false, err
	}
	if data, err = os.ReadFile(filepath.Join(out, "vulnerabilities.json")); err != nil {
		return false, err
	}
	report, err := vulngate.ParseReport(data)
	if err != nil {
		return false, err
	}
	res := vulngate.Evaluate(report, exceptions, vulngate.Image{Arch: arch, Modules: modules, Root: root, Now: now})

	proposal, err := res.Proposal(now)
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(filepath.Join(out, "accepted-risk-proposal.json"), append(proposal, '\n'), 0o644); err != nil {
		return false, err
	}
	summary, err := os.Create(filepath.Join(out, "vulnerability-gate.txt"))
	if err != nil {
		return false, err
	}
	defer summary.Close()
	write(io.MultiWriter(w, summary), res)
	return res.Passed(), nil
}

// group is the findings of one source package or Go binary, each once.
type group struct {
	name string
	ids  map[string]string // ID: note
}

func groups[T any](items []T, key func(T) (source, id, note string)) []group {
	index := map[string]int{}
	var gs []group
	for _, it := range items {
		source, id, note := key(it)
		i, ok := index[source]
		if !ok {
			i = len(gs)
			index[source] = i
			gs = append(gs, group{source, map[string]string{}})
		}
		gs[i].ids[id] = note
	}
	sort.Slice(gs, func(i, j int) bool { return gs[i].name < gs[j].name })
	return gs
}

func (g group) print(w io.Writer) {
	ids := make([]string, 0, len(g.ids))
	for id := range g.ids {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	fmt.Fprintf(w, "  %s (%d)\n", g.name, len(ids))
	// The kernel alone can have hundreds: those without a note share lines.
	const perLine = 5
	var plain []string
	for _, id := range ids {
		if note := g.ids[id]; note != "" {
			fmt.Fprintf(w, "    %s%s\n", id, note)
		} else {
			plain = append(plain, id)
		}
	}
	for len(plain) > 0 {
		n := min(perLine, len(plain))
		fmt.Fprintf(w, "    %s\n", strings.Join(plain[:n], " "))
		plain = plain[n:]
	}
}

func write(w io.Writer, res vulngate.Result) {
	fmt.Fprintf(w, "Vulnerability gate: %s, %d findings of any severity\n", res.Report.Distro, res.Report.Total)
	var fixable, unfixed []vulngate.Open
	for _, o := range res.Open {
		if o.FixState == "fixed" {
			fixable = append(fixable, o)
		} else {
			unfixed = append(unfixed, o)
		}
	}
	key := func(o vulngate.Open) (string, string, string) {
		id, note := o.ID, ""
		if o.Type == "go-module" {
			// One advisory can cover two modules of a binary: stdlib and x/net.
			id += " " + o.Package + " " + o.Version
		}
		if o.Severity == "Critical" {
			note += " CRITICAL"
		}
		if o.KnownExploited {
			note += " KNOWN EXPLOITED"
		}
		if len(o.FixVersions) > 0 {
			note += ", fixed in " + strings.Join(o.FixVersions, " or ")
		}
		if o.Why != "" {
			note += " (" + o.Why + ")"
		}
		return o.Source, id, note
	}
	for _, part := range []struct {
		title string
		open  []vulngate.Open
	}{
		{"OPEN, a fix exists (rebuild; for a Go module, once its package has it):", fixable},
		{"OPEN, no fix published:", unfixed},
	} {
		if len(part.open) > 0 {
			fmt.Fprintf(w, "\n%s\n", part.title)
			for _, g := range groups(part.open, key) {
				g.print(w)
			}
		}
	}
	if len(res.Excused) > 0 {
		fmt.Fprintf(w, "\nExcused by security/vulnerability-exceptions.json:\n")
		for _, g := range groups(res.Excused, func(x vulngate.Excused) (string, string, string) {
			return x.Source, x.ID, fmt.Sprintf(" %s until %s", x.By.Status, x.By.Expires)
		}) {
			g.print(w)
		}
	}
	for _, e := range res.Unused {
		fmt.Fprintf(w, "\nUnused exception, delete it: %s %s\n", strings.Join(e.Packages, ","), strings.Join(e.Vulnerabilities, ","))
	}
	ids := map[string]bool{}
	for _, o := range res.Open {
		source, id, _ := key(o)
		ids[source+" "+id] = true
	}
	if res.Passed() {
		fmt.Fprintln(w, "\nPASSED: every High and Critical finding is fixed or excused")
	} else {
		fmt.Fprintf(w, "\nFAILED: %d open High or Critical findings\n", len(ids))
	}
}
