// Package trust writes the node's image trust policy
// (/etc/containers/policy.json) from two sources: the policy template and
// release keys in the booted image, and the registries this node's operator
// allows for workloads.
//
// It is written again at every boot. bootc keeps a changed file in /etc as it
// is, so a policy edited by hand would never see the keys or rules of a later
// release; one that is generated always follows the booted image.
package trust

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"artisan-os/internal/fsutil"
)

// Registries is /etc/artisan/registries.json: where this node may pull
// workload images from besides the image's own list. Workload images are
// pinned by digest and checked before they are submitted; no signature is
// asked for here.
type Registries struct {
	Registries []string `json:"registries"`
}

// Paths are the files involved; Default holds the real ones.
type Paths struct {
	// Template and Keys belong to the image.
	Template, Keys string
	// Registries belongs to the node and may be absent.
	Registries string
	Policy     string
}

// Default returns the paths of an Artisan OS host.
func Default() Paths {
	return Paths{
		Template:   "/usr/lib/artisan/containers-policy.json",
		Keys:       "/usr/lib/artisan/release-keys",
		Registries: "/etc/artisan/registries.json",
		Policy:     "/etc/containers/policy.json",
	}
}

// scopePattern is a registry host with an optional port and repository path.
var scopePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?(/[a-z0-9]([a-z0-9._-]*[a-z0-9])?)*$`)

const signed = "sigstoreSigned"

type policy struct {
	Default    []map[string]any                       `json:"default"`
	Transports map[string]map[string][]map[string]any `json:"transports"`
}

// Build returns the policy for a template, the release keys and the node's
// registries. A release key is any of keys: an image that trusts both the
// current and the next one makes replacing a key possible. Without a key every
// signed scope rejects everything.
func Build(template []byte, keys, registries []string) ([]byte, error) {
	var p policy
	if err := json.Unmarshal(template, &p); err != nil {
		return nil, fmt.Errorf("decode the policy template: %w", err)
	}
	docker := p.Transports["docker"]
	if len(p.Default) != 1 || p.Default[0]["type"] != "reject" || docker == nil {
		return nil, errors.New("the policy template must reject by default and list docker scopes")
	}
	var protected []string
	for scope, reqs := range docker {
		for i, req := range reqs {
			switch req["type"] {
			case signed:
				protected = append(protected, scope)
				if len(keys) == 0 {
					reqs[i] = map[string]any{"type": "reject"}
					continue
				}
				delete(req, "keyPath")
				req["keyPaths"] = keys
			case "insecureAcceptAnything":
			default:
				protected = append(protected, scope)
			}
		}
	}
	for _, r := range registries {
		if !scopePattern.MatchString(r) {
			return nil, fmt.Errorf("registry %q must be host[:port][/path] without a tag or scheme", r)
		}
		// The most specific scope decides, so an entry at or below a signed one
		// would switch its signature check off.
		for _, s := range protected {
			if r == s || strings.HasPrefix(r, s+"/") {
				return nil, fmt.Errorf("registry %q is inside %s, which only accepts signed images", r, s)
			}
		}
		if _, exists := docker[r]; !exists {
			docker[r] = []map[string]any{{"type": "insecureAcceptAnything"}}
		}
	}
	out, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// Apply writes the policy and returns the registries it allows. When the
// node's file cannot be used, the image's own policy is written and the error
// returned: the node then pulls less, never more.
func Apply(p Paths) ([]string, error) {
	template, err := os.ReadFile(p.Template)
	if err != nil {
		return nil, err
	}
	keys, err := filepath.Glob(filepath.Join(p.Keys, "*.pub"))
	if err != nil {
		return nil, err
	}
	sort.Strings(keys)
	var node Registries
	problem := fsutil.ReadJSON(p.Registries, &node)
	if errors.Is(problem, os.ErrNotExist) {
		problem = nil
	}
	var data []byte
	if problem == nil {
		data, problem = Build(template, keys, node.Registries)
	}
	if problem != nil {
		node.Registries = nil
		if data, err = Build(template, keys, nil); err != nil {
			return nil, err
		}
		problem = fmt.Errorf("%s is not used: %w", p.Registries, problem)
	}
	if err := fsutil.WriteFileAtomic(p.Policy, data, 0o644); err != nil {
		return nil, err
	}
	return node.Registries, problem
}
