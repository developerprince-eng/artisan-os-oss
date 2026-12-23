package trust

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const template = `{"default":[{"type":"reject"}],"transports":{
 "docker":{
  "host18.example.internal/artisan":[{"type":"sigstoreSigned","keyPath":"x","signedIdentity":{"type":"matchRepository"}}],
  "blocked.example":[{"type":"reject"}],
  "docker.io/library":[{"type":"insecureAcceptAnything"}]},
 "containers-storage":{"":[{"type":"insecureAcceptAnything"}]}}}`

func build(t *testing.T, keys, registries []string) policy {
	t.Helper()
	data, err := Build([]byte(template), keys, registries)
	if err != nil {
		t.Fatal(err)
	}
	var p policy
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBuildTrustsEveryReleaseKey(t *testing.T) {
	p := build(t, []string{"/k/a.pub", "/k/b.pub"}, nil)
	req := p.Transports["docker"]["host18.example.internal/artisan"][0]
	keys, _ := req["keyPaths"].([]any)
	if req["type"] != signed || len(keys) != 2 || keys[1] != "/k/b.pub" || req["keyPath"] != nil {
		t.Fatalf("release scope = %v", req)
	}
	if id, _ := req["signedIdentity"].(map[string]any); id["type"] != "matchRepository" {
		t.Fatalf("signed identity lost: %v", req)
	}
	if p.Default[0]["type"] != "reject" || p.Transports["containers-storage"] == nil {
		t.Fatalf("template lost: %+v", p)
	}
}

func TestBuildWithoutKeysRejectsReleases(t *testing.T) {
	p := build(t, nil, nil)
	if reqs := p.Transports["docker"]["host18.example.internal/artisan"]; len(reqs) != 1 || reqs[0]["type"] != "reject" {
		t.Fatalf("release scope without keys = %v", reqs)
	}
}

func TestBuildAddsRegistries(t *testing.T) {
	p := build(t, []string{"/k/a.pub"}, []string{"registry.apps.example:5443", "host18.example.internal/tenants", "docker.io/library"})
	for _, s := range []string{"registry.apps.example:5443", "host18.example.internal/tenants"} {
		if reqs := p.Transports["docker"][s]; len(reqs) != 1 || reqs[0]["type"] != "insecureAcceptAnything" {
			t.Errorf("%s = %v", s, reqs)
		}
	}
}

func TestBuildRefusesRegistries(t *testing.T) {
	for _, r := range []string{
		"host18.example.internal/artisan", "host18.example.internal/artisan/os", "blocked.example", "blocked.example/x",
		"", "*", "*.example.com", "https://registry.example", "registry.example/app:latest", "Registry.example", "registry.example/", "registry.example/../x",
	} {
		// Without keys the release scope rejects, and must stay protected too.
		for _, keys := range [][]string{{"/k/a.pub"}, nil} {
			if _, err := Build([]byte(template), keys, []string{r}); err == nil {
				t.Errorf("%q accepted (keys %v)", r, keys)
			}
		}
	}
	for _, bad := range []string{`{`, `{}`, `{"default":[{"type":"insecureAcceptAnything"}],"transports":{"docker":{}}}`, `{"default":[{"type":"reject"}]}`} {
		if _, err := Build([]byte(bad), nil, nil); err == nil {
			t.Errorf("template %s accepted", bad)
		}
	}
}

func TestApply(t *testing.T) {
	dir := t.TempDir()
	p := Paths{Template: filepath.Join(dir, "t.json"), Keys: filepath.Join(dir, "keys"), Registries: filepath.Join(dir, "r.json"), Policy: filepath.Join(dir, "policy.json")}
	write := func(path, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	policyText := func() string { b, _ := os.ReadFile(p.Policy); return string(b) }

	if _, err := Apply(p); err == nil {
		t.Fatal("missing template accepted")
	}
	write(p.Template, template)
	write(filepath.Join(p.Keys, "b.pub"), "b")
	write(filepath.Join(p.Keys, "a.pub"), "a")
	write(filepath.Join(p.Keys, "README.md"), "no key")
	if got, err := Apply(p); err != nil || len(got) != 0 {
		t.Fatalf("no node file: %v %v", got, err)
	}
	if s := policyText(); !strings.Contains(s, "a.pub") || !strings.Contains(s, "b.pub") || strings.Contains(s, "README") {
		t.Fatalf("keys: %s", s)
	}
	write(p.Registries, `{"registries":["registry.apps.example"]}`)
	if got, err := Apply(p); err != nil || len(got) != 1 || !strings.Contains(policyText(), "registry.apps.example") {
		t.Fatalf("node registries: %v %v", got, err)
	}
	// A broken or forbidden node file leaves the image's policy, and is reported.
	for _, bad := range []string{`{`, `{"registries":["registry.apps.example","host18.example.internal/artisan/os"]}`} {
		write(p.Registries, bad)
		if got, err := Apply(p); err == nil || got != nil {
			t.Errorf("%s: %v %v", bad, got, err)
		}
		if s := policyText(); strings.Contains(s, "registry.apps.example") || !strings.Contains(s, signed) {
			t.Errorf("%s left %s", bad, s)
		}
	}
}

// The template that ships must be one Build accepts, with the release scope signed.
func TestShippedTemplate(t *testing.T) {
	data, err := os.ReadFile("../../security/containers/policy.json")
	if err != nil {
		t.Fatal(err)
	}
	out, err := Build(data, []string{"/k/a.pub"}, []string{"registry.apps.example"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), signed) {
		t.Fatal("the release scope is not signed")
	}
	if _, err := Build(data, nil, []string{"host18.example.internal/artisan/os"}); err == nil {
		t.Fatal("the release repository can be opened")
	}
}
