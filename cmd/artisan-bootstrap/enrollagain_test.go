package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootstrap"
)

type host struct{}

func (host) MachineID() (string, error) { return strings.Repeat("a", 32), nil }
func (host) SystemUUID() string         { return "" }
func (host) OSVersion() string          { return "0.2.0" }
func (host) SELinuxEnforcing() bool     { return true }
func (host) CPUFlags() map[string]bool  { return nil }

// hive is one control-plane node of a restored cluster: it knows neither the
// identity "old" nor any other but what it hands out.
type hive struct {
	accepts  string // the identity it knows
	conflict bool   // the node was not decommissioned
	down     bool
	enrolled int
}

func (h *hive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	switch {
	case h.down:
		http.Error(w, "no leader", http.StatusServiceUnavailable)
	case auth != "" && auth != "Bearer "+h.accepts: // on any path, like Hive
		http.Error(w, `{"error":"invalid bearer token"}`, http.StatusUnauthorized)
	case r.URL.Path == "/api/v1/os/nodes/node-1/maintenance":
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == "/api/v1/os/enroll" && h.conflict:
		http.Error(w, `{"error":"machine is already enrolled"}`, http.StatusConflict)
	case r.URL.Path == "/api/v1/os/enroll":
		h.enrolled++
		h.accepts = "new"
		_ = json.NewEncoder(w).Encode(v1alpha1.EnrollmentResponse{Node: "node-1", Role: v1alpha1.RoleCombined, Token: "new", EnrolledAt: time.Now()})
	default:
		http.NotFound(w, r)
	}
}

func TestEnrollAgain(t *testing.T) {
	for name, c := range map[string]struct {
		first, second hive
		want          string // of the error; empty is success
	}{
		"after a restore":         {},
		"the first Hive is away":  {first: hive{down: true}},
		"no Hive answers":         {first: hive{down: true}, second: hive{down: true}, want: "cannot tell"},
		"still accepted":          {first: hive{accepts: "old"}, want: "still accepts"},
		"was not decommissioned":  {first: hive{conflict: true}, want: "decommission node-1 in Hive and issue a new token for it as combined"},
		"the agent won't restart": {want: "still uses the old identity"},
	} {
		t.Run(name, func(t *testing.T) {
			one, two := httptest.NewServer(&c.first), httptest.NewServer(&c.second)
			defer one.Close()
			defer two.Close()
			dir := t.TempDir()
			put := func(file, data string) {
				t.Helper()
				path := filepath.Join(dir, filepath.FromSlash(file))
				if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(data), 0o600)); err != nil {
					t.Fatal(err)
				}
			}
			b := &bootstrap.Bootstrapper{StateDir: dir, TokenFile: filepath.Join(dir, "token"), Info: host{}}
			pub, err := b.EnsureKey()
			if err != nil {
				t.Fatal(err)
			}
			mid, _ := host{}.MachineID()
			record, _ := json.Marshal(bootstrap.Enrollment{Node: "node-1", Role: v1alpha1.RoleCombined, MachineID: mid, PublicKey: pub, HiveURL: "http://127.0.0.1:1"})
			put("enrollment.json", string(record))
			put("credentials/hive.token", "old\n")
			put("token", "aet.1.x\n")
			put("control-plane.json", `{"hive_urls": ["`+one.URL+`", "`+two.URL+`"]}`)

			restarts := 0
			err = again(context.Background(), b, func(context.Context) error {
				restarts++
				if strings.HasPrefix(name, "the agent") {
					return errors.New("no")
				}
				return nil
			})
			token, _ := os.ReadFile(bootstrap.NodeTokenFile(dir))
			if c.want == "" {
				if err != nil || string(token) != "new\n" || restarts != 1 || c.first.enrolled+c.second.enrolled != 1 {
					t.Fatalf("%v; token %q, %d restarts, enrolled %d and %d times", err, token, restarts, c.first.enrolled, c.second.enrolled)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if restarts == 0 && string(token) != "old\n" {
				t.Errorf("a failed attempt left token %q", token)
			}
		})
	}
}

func TestUnusedTokenIsAnError(t *testing.T) {
	if m := unusedToken("/etc/artisan/enrollment.token", "node-1"); !strings.HasPrefix(m, "<3>") || !strings.Contains(m, "NOT used") || !strings.Contains(m, againCommand) {
		t.Error(m)
	}
}
