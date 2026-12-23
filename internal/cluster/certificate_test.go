package cluster

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootstrap"
	"artisan-os/internal/hiveclient"
	"artisan-os/internal/pki"
)

// fakeQueue is Hive between an enrolled node and the signer.
type fakeQueue struct {
	secretsKey string
	requests   map[string]v1alpha1.CertificateRequest
	answers    map[string]v1alpha1.SignedCertificate
	address    string // what the node's token allowed
	closed     bool   // the node's time is up
	collected  int
	onWait     func()
}

func (q *fakeQueue) RequestCertificate(_ context.Context, node, csr string) error {
	if q.closed {
		return hiveclient.ErrUnauthorized
	}
	if old, ok := q.requests[node]; ok && old.CSR != csr {
		if _, signed := q.answers[node]; signed {
			return errors.New("409 for another key")
		}
	}
	q.requests[node] = v1alpha1.CertificateRequest{Node: node, Address: q.address, CSR: csr}
	return nil
}

func (q *fakeQueue) CollectCertificate(_ context.Context, node string) (*v1alpha1.NodeMaterial, error) {
	if q.closed {
		return nil, hiveclient.ErrUnauthorized
	}
	if a, ok := q.answers[node]; ok {
		q.collected++
		return &v1alpha1.NodeMaterial{SignedCertificate: a, SecretsKey: q.secretsKey}, nil
	}
	if q.onWait != nil {
		q.onWait()
	}
	return nil, nil
}

func (q *fakeQueue) CertificateRequests(context.Context) ([]v1alpha1.CertificateRequest, error) {
	var out []v1alpha1.CertificateRequest
	for n, r := range q.requests {
		if _, ok := q.answers[n]; !ok {
			out = append(out, r)
		}
	}
	return out, nil
}

func (q *fakeQueue) AnswerCertificate(_ context.Context, node string, s v1alpha1.SignedCertificate) error {
	q.answers[node] = s
	return nil
}

// poolNode is a worker that enrolled with an address, the cluster it joins, and
// Hive between them.
func poolNode(t *testing.T) (*CertificateCollector, *Signer, *fakeQueue, bootstrap.Enrollment) {
	t.Helper()
	h, _ := addWorker(t)
	q := &fakeQueue{secretsKey: read(t, h.c.Paths.secretsKey()), address: "198.19.7.31",
		requests: map[string]v1alpha1.CertificateRequest{}, answers: map[string]v1alpha1.SignedCertificate{}}
	s := &Signer{Paths: h.c.Paths, Hive: q, Etcd: h.etcd, Logf: t.Logf}
	p := testPaths(t.TempDir())
	c := &CertificateCollector{
		Paths: p, Hive: func(bootstrap.Enrollment) (CertificateSource, error) { return q, nil },
		LocalAddress: func(string) error { return nil }, OpenPorts: func(context.Context, string, ...string) error { return nil },
		Timeout: time.Second, Poll: time.Millisecond, Logf: t.Logf,
	}
	seedCA := p.ConfigDir + "/hive-ca.crt"
	write(t, seedCA, read(t, h.c.Paths.CAFile()))
	return c, s, q, bootstrap.Enrollment{Node: "pool-1", CertificateAddress: "198.19.7.31", CAFile: seedCA}
}

func TestNodeGetsItsCertificateByEnrolling(t *testing.T) {
	c, s, q, e := poolNode(t)
	ctx := context.Background()
	q.onWait = func() {
		if len(q.requests) > 0 {
			if err := s.Once(ctx); err != nil {
				t.Error(err)
			}
		}
	}
	if err := c.Collect(ctx, e); err != nil {
		t.Fatal(err)
	}
	pair := pki.Pair{Cert: []byte(read(t, c.Paths.nodeCertFile())), Key: []byte(read(t, c.Paths.nodeKeyFile()))}
	if err := pki.VerifyNode([]byte(read(t, c.Paths.CAFile())), pair, "pool-1", "198.19.7.31", time.Now()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(q.requests["pool-1"].CSR, "PRIVATE") {
		t.Fatal("the private key left the node")
	}
	if read(t, c.Paths.secretsKey()) != q.secretsKey {
		t.Fatal("secrets key differs")
	}
	if env := read(t, c.Paths.clusterEnv()); !strings.Contains(env, "PODRAFT_ETCD_ENDPOINTS=https://198.19.7.11:2379\n") || !strings.Contains(env, "--node-ip=198.19.7.31 ") {
		t.Fatalf("cluster.env:\n%s", env)
	}
	if _, err := os.Stat(c.Paths.pendingKey()); !os.IsNotExist(err) {
		t.Fatal("the pending key was left behind")
	}
	// Later boots ask for nothing, even when Hive would refuse.
	q.closed = true
	if err := c.Collect(ctx, e); err != nil {
		t.Fatal(err)
	}
	// Nor do nodes that enrolled without an address.
	if err := c.Collect(ctx, bootstrap.Enrollment{Node: "plain"}); err != nil {
		t.Fatal(err)
	}
}

func TestCollectingSurvivesAnInterruption(t *testing.T) {
	c, s, q, e := poolNode(t)
	ctx := context.Background()
	c.Timeout = 20 * time.Millisecond
	if err := c.Collect(ctx, e); err == nil || !strings.Contains(err.Error(), "the signer has not answered") {
		t.Fatalf("no signer: %v", err)
	}
	first := q.requests["pool-1"].CSR
	if err := s.Once(ctx); err != nil {
		t.Fatal(err)
	}
	// The next try uses the same key, so the answer still fits.
	if err := c.Collect(ctx, e); err != nil {
		t.Fatal(err)
	}
	if q.requests["pool-1"].CSR != first {
		t.Fatal("a signed request was replaced")
	}
}

func TestCollectingRefusesWhatDoesNotFit(t *testing.T) {
	ctx := context.Background()
	t.Run("time is up", func(t *testing.T) {
		c, _, q, e := poolNode(t)
		q.closed = true
		if err := c.Collect(ctx, e); !errors.Is(err, hiveclient.ErrUnauthorized) {
			t.Fatal(err)
		}
	})
	t.Run("another authority", func(t *testing.T) {
		c, s, q, e := poolNode(t)
		write(t, e.CAFile, "another CA")
		q.onWait = func() { _ = s.Once(ctx) }
		if err := c.Collect(ctx, e); err == nil || !strings.Contains(err.Error(), "another certificate authority") {
			t.Fatal(err)
		}
		if _, err := os.Stat(c.Paths.secretsKey()); err == nil {
			t.Fatal("material of another cluster was installed")
		}
	})
	t.Run("address not here", func(t *testing.T) {
		c, _, q, e := poolNode(t)
		c.LocalAddress = func(string) error { return errors.New("no address yet") }
		if err := c.Collect(ctx, e); err == nil || len(q.requests) != 0 {
			t.Fatal(err, q.requests)
		}
	})
}

// A node must not get a certificate that lets it pass for the control plane.
func TestSignerProtectsTheControlPlane(t *testing.T) {
	_, s, q, _ := poolNode(t)
	csr := func(node string) string {
		c, _, err := pki.NewRequest(node)
		if err != nil {
			t.Fatal(err)
		}
		return string(c)
	}
	q.requests = map[string]v1alpha1.CertificateRequest{
		"cp-1":      {Node: "cp-1", Address: "198.19.7.50", CSR: csr("cp-1")},
		"pool-2":    {Node: "pool-2", Address: "198.19.7.11", CSR: csr("pool-2")},
		"pool-3":    {Node: "pool-3", Address: "198.19.7.53", CSR: csr("pool-9")},
		"pool-4":    {Node: "pool-4", Address: "198.19.7.54", CSR: "junk"},
		"localhost": {Node: "localhost", Address: "198.19.7.55", CSR: csr("localhost")},
		"pool-5":    {Node: "pool-5", Address: "198.19.7.56", CSR: csr("pool-5")},
	}
	if err := s.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := q.answers["pool-5"]; !ok || len(q.answers) != 1 {
		t.Fatalf("signed %d requests", len(q.answers))
	}
}

type fakeSignerAdmin struct{ calls int }

func (f *fakeSignerAdmin) CreateServiceAccount(_ context.Context, name, role, _ string) (string, error) {
	f.calls++
	if name != SignerAccount || role != SignerRole {
		return "", errors.New("wrong account")
	}
	return "psa.signer", nil
}

func TestEnableSigner(t *testing.T) {
	_, s, _, _ := poolNode(t)
	admin := &fakeSignerAdmin{}
	for range 2 {
		if err := EnableSigner(context.Background(), s.Paths, admin); err != nil {
			t.Fatal(err)
		}
	}
	if admin.calls != 1 || read(t, s.Paths.SignerToken()) != "psa.signer\n" {
		t.Fatalf("calls %d", admin.calls)
	}
	if err := EnableSigner(context.Background(), testPaths(t.TempDir()), admin); err == nil {
		t.Fatal("enabled on a node without the authority")
	}
}
