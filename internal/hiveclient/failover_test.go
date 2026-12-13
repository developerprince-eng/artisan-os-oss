package hiveclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"artisan-os/api/v1alpha1"
)

func TestFailover(t *testing.T) {
	var asked []string
	status := map[string]int{}
	servers := map[string]string{}
	for _, name := range []string{"cp-1", "cp-2", "cp-3"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked = append(asked, name)
			if r.Header.Get("Authorization") != "Bearer psa.x" {
				t.Errorf("token not sent to %s", name)
			}
			if code := status[name]; code != 0 {
				http.Error(w, "no", code)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()
		servers[name] = srv.URL
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()

	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("psa.x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	urls := []string{servers["cp-1"]}
	f := &Failover{URLs: func() []string { return urls }, Options: Options{TokenFile: token}}
	call := func(wantErr error, want ...string) {
		t.Helper()
		asked = nil
		_, err := f.GetMaintenance(context.Background(), "w")
		if !errors.Is(err, wantErr) {
			t.Errorf("err = %v, want %v", err, wantErr)
		}
		if !reflect.DeepEqual(asked, want) {
			t.Errorf("asked %v, want %v", asked, want)
		}
	}
	call(nil, "cp-1")
	urls = []string{dead.URL, servers["cp-2"], servers["cp-3"]} // the cluster grew, cp-1 is gone
	call(nil, "cp-2")
	status["cp-2"] = http.StatusServiceUnavailable
	call(nil, "cp-2", "cp-3")
	call(nil, "cp-3") // stays there
	status["cp-2"] = 0
	status["cp-3"] = http.StatusUnauthorized // cut off from etcd
	call(nil, "cp-3", "cp-2")
	status["cp-2"], status["cp-3"] = http.StatusUnauthorized, http.StatusUnauthorized
	call(ErrUnauthorized, "cp-2", "cp-3")
	status["cp-2"] = http.StatusConflict // an answer
	asked = nil
	if err := f.PutStatus(context.Background(), v1alpha1.NodeOSStatus{Node: "w"}); err == nil || !strings.Contains(err.Error(), "409") || len(asked) != 1 {
		t.Errorf("conflict: %v, asked %v", err, asked)
	}
	urls = nil
	if err := f.PutStatus(context.Background(), v1alpha1.NodeOSStatus{Node: "w"}); err == nil {
		t.Error("want an error without addresses")
	}
	urls = []string{"http://192.0.2.1:7480"}
	if err := f.PutStatus(context.Background(), v1alpha1.NodeOSStatus{Node: "w"}); err == nil || !strings.Contains(err.Error(), "plaintext") {
		t.Errorf("plaintext: %v", err)
	}
}
