package hiveclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"artisan-os/api/v1alpha1"
)

func TestClient(t *testing.T) {
	var gotAuth string
	var status v1alpha1.NodeOSStatus
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/os/nodes/node-1/maintenance", func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		json.NewEncoder(w).Encode(v1alpha1.MaintenanceRequest{OperationID: "op-1", Action: v1alpha1.ActionStage})
	})
	mux.HandleFunc("GET /api/v1/os/nodes/node-2/maintenance", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/v1/os/nodes/node-3/maintenance", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"error":"not your node"}`))
	})
	mux.HandleFunc("GET /api/v1/os/nodes/node-4/maintenance", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("not json"))
	})
	mux.HandleFunc("PUT /api/v1/os/nodes/node-1/status", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&status)
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /api/v1/os/enroll", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("boom"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	tok := filepath.Join(t.TempDir(), "token")
	os.WriteFile(tok, []byte("secret\n"), 0o600)
	c, err := New(Options{BaseURL: srv.URL + "/", TokenFile: tok})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	req, err := c.GetMaintenance(ctx, "node-1")
	if err != nil || req == nil || req.OperationID != "op-1" || gotAuth != "Bearer secret" {
		t.Fatalf("req %+v err %v auth %q", req, err, gotAuth)
	}
	if req, err := c.GetMaintenance(ctx, "node-2"); err != nil || req != nil {
		t.Fatalf("no-content: %+v %v", req, err)
	}
	if _, err := c.GetMaintenance(ctx, "node-3"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v", err)
	}
	if _, err := c.GetMaintenance(ctx, "node-4"); err == nil {
		t.Fatal("bad json accepted")
	}
	if err := c.PutStatus(ctx, v1alpha1.NodeOSStatus{Node: "node-1", BootID: "b"}); err != nil || status.BootID != "b" {
		t.Fatalf("put status: %v %+v", err, status)
	}
	if _, err := c.Enroll(ctx, v1alpha1.EnrollmentRequest{}); err == nil {
		t.Fatal("want 500 error")
	}
	srv.Close()
	if err := c.PutStatus(ctx, v1alpha1.NodeOSStatus{Node: "node-1"}); err == nil {
		t.Fatal("want transport error")
	}
}

func TestNewValidation(t *testing.T) {
	for _, o := range []Options{
		{BaseURL: "ftp://x"}, {BaseURL: "http://198.19.7.1:7480"}, {BaseURL: "https://h", CAFile: "/missing"},
		{BaseURL: "https://h", TokenFile: "/missing"},
	} {
		if _, err := New(o); err == nil {
			t.Errorf("accepted %+v", o)
		}
	}
	bad := filepath.Join(t.TempDir(), "ca.pem")
	os.WriteFile(bad, []byte("nope"), 0o600)
	if _, err := New(Options{BaseURL: "https://h", CAFile: bad}); err == nil {
		t.Fatal("empty CA accepted")
	}
	if _, err := New(Options{BaseURL: "http://198.19.7.1:7480", AllowInsecure: true}); err != nil {
		t.Fatal(err)
	}
	if apiError([]byte(string(make([]byte, 300)))) == "" {
		t.Fatal("truncated error text")
	}
}
