package hiveclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"artisan-os/api/v1alpha1"
)

func TestAdminCalls(t *testing.T) {
	var body map[string]string
	var deleted string
	answer := `{"token":"aet.1.x"}`
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{"status":"ok"}`)) })
	mux.HandleFunc("GET /api/v1/os/nodes/{node}", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("node") {
		case "known":
			w.Write([]byte(`{"node":"known","machine_id":"m","public_key":"k","stale":true}`))
		case "broken":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":"not found"}`))
		}
	})
	mux.HandleFunc("DELETE /api/v1/os/nodes/{node}", func(_ http.ResponseWriter, r *http.Request) { deleted = r.PathValue("node") })
	mux.HandleFunc("POST /api/v1/os/enrollment-tokens", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(answer))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, err := New(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if err := c.Healthy(ctx); err != nil {
		t.Error(err)
	}
	if n, err := c.EnrolledNode(ctx, "known"); err != nil || n == nil || n.MachineID != "m" || n.PublicKey != "k" {
		t.Errorf("known: %+v %v", n, err)
	}
	if n, err := c.EnrolledNode(ctx, "unknown"); err != nil || n != nil {
		t.Errorf("unknown: %+v %v", n, err)
	}
	if _, err := c.EnrolledNode(ctx, "broken"); err == nil {
		t.Error("server error taken for an answer")
	}
	if err := c.Decommission(ctx, "known"); err != nil || deleted != "known" {
		t.Errorf("decommission: %q %v", deleted, err)
	}
	token, err := c.CreateEnrollmentToken(ctx, "worker-1", v1alpha1.RoleWorker, 90*time.Minute)
	if err != nil || token != "aet.1.x" || body["node"] != "worker-1" || body["role"] != "worker" || body["ttl"] != "1h30m0s" {
		t.Errorf("token %q body %v: %v", token, body, err)
	}
	answer = `{}`
	if _, err := c.CreateEnrollmentToken(ctx, "worker-1", v1alpha1.RoleWorker, time.Hour); err == nil {
		t.Error("empty token accepted")
	}
	srv.Close()
	if c.Healthy(ctx) == nil {
		t.Error("a stopped Hive is healthy")
	}
}
