package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"artisan-os/internal/kerneldelta"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: artisan-kernel-delta <prepare-sbom|delta> [flags]")
		return 2
	}
	switch args[0] {
	case "prepare-sbom":
		return runPrepare(args[1:], stdout, stderr)
	case "delta":
		return runDelta(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown subcommand %q (expected prepare-sbom or delta)\n", args[0])
		return 2
	}
}

func runPrepare(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("prepare-sbom", flag.ContinueOnError)
	fs.SetOutput(stderr)
	inPath := fs.String("in", "", "input syft JSON SBOM path")
	outPath := fs.String("out", "", "output scan-ready syft JSON SBOM path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *inPath == "" || *outPath == "" {
		fmt.Fprintln(stderr, "prepare-sbom requires -in and -out")
		return 2
	}
	res, err := kerneldelta.PrepareUpstreamSBOM(*inPath, *outPath)
	if err != nil {
		fmt.Fprintf(stderr, "prepare-sbom failed: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "prepared upstream SBOM: removed %d ownership-by-file-overlap relationship(s), normalized linux-kernel to %v\n",
		res.RemovedRelationships, res.NormalizedVersions)
	return 0
}

func runDelta(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("delta", flag.ContinueOnError)
	fs.SetOutput(stderr)
	rockyPath := fs.String("rocky", "", "Rocky grype JSON report path")
	upstreamPath := fs.String("upstream", "", "Upstream grype JSON report path")
	outJSON := fs.String("out-json", "", "optional output JSON delta path")
	outTxt := fs.String("out-txt", "", "optional output text delta path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *rockyPath == "" || *upstreamPath == "" {
		fmt.Fprintln(stderr, "delta requires -rocky and -upstream")
		return 2
	}
	rep, err := kerneldelta.CompareReports(*rockyPath, *upstreamPath)
	if err != nil {
		fmt.Fprintf(stderr, "delta failed: %v\n", err)
		return 1
	}
	txt := kerneldelta.FormatDeltaText(rep)
	if *outTxt != "" {
		if err := os.WriteFile(*outTxt, []byte(txt), 0o644); err != nil {
			fmt.Fprintf(stderr, "write -out-txt: %v\n", err)
			return 1
		}
	}
	if *outJSON != "" {
		b, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "marshal delta json: %v\n", err)
			return 1
		}
		if err := os.WriteFile(*outJSON, append(b, '\n'), 0o644); err != nil {
			fmt.Fprintf(stderr, "write -out-json: %v\n", err)
			return 1
		}
	}
	fmt.Fprint(stdout, txt)
	return 0
}
