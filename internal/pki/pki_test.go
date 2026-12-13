package pki

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"slices"
	"testing"
	"time"
)

func pair(t *testing.T) func(Pair, error) Pair {
	return func(p Pair, err error) Pair {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
}

func TestIssueNode(t *testing.T) {
	now := time.Now()
	must := pair(t)
	ca, other := must(NewCA("one", now)), must(NewCA("two", now))
	node := must(IssueNode(ca, "worker-1", "198.19.7.21", now))

	cert, err := Parse(node.Cert)
	if err != nil {
		t.Fatal(err)
	}
	if cert.Subject.CommonName != "worker-1" || cert.IsCA || !slices.Contains(cert.DNSNames, "worker-1") ||
		!slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageClientAuth) || !slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageServerAuth) {
		t.Errorf("certificate %+v", cert)
	}
	if got := cert.NotAfter.Sub(now); got > NodeLifetime || got < NodeLifetime-time.Minute {
		t.Errorf("lifetime %s", got)
	}
	for name, err := range map[string]error{
		"good":          nilUnlessWrong(VerifyNode(ca.Cert, node, "worker-1", "198.19.7.21", now), false),
		"other CA":      nilUnlessWrong(VerifyNode(other.Cert, node, "worker-1", "198.19.7.21", now), true),
		"other name":    nilUnlessWrong(VerifyNode(ca.Cert, node, "worker-2", "198.19.7.21", now), true),
		"other address": nilUnlessWrong(VerifyNode(ca.Cert, node, "worker-1", "198.19.7.22", now), true),
		"expired":       nilUnlessWrong(VerifyNode(ca.Cert, node, "worker-1", "198.19.7.21", now.Add(NodeLifetime+time.Hour)), true),
		"other key":     nilUnlessWrong(VerifyNode(ca.Cert, Pair{node.Cert, other.Key}, "worker-1", "198.19.7.21", now), true),
		"no CA":         nilUnlessWrong(VerifyNode(nil, node, "worker-1", "198.19.7.21", now), true),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A node certificate never outlives its authority.
	late := must(IssueNode(ca, "n", "198.19.7.1", now.Add(CALifetime-24*time.Hour)))
	leaf, _ := Parse(late.Cert)
	root, _ := Parse(ca.Cert)
	if leaf.NotAfter.After(root.NotAfter) {
		t.Error("certificate outlives its CA")
	}
	// A node cannot act as an authority.
	forged := must(IssueNode(node, "cp-1", "198.19.7.11", now))
	if VerifyNode(ca.Cert, Pair{append(forged.Cert, node.Cert...), forged.Key}, "cp-1", "198.19.7.11", now) == nil {
		t.Error("a node certificate signed another one")
	}

	for _, bad := range [][2]string{{"", "198.19.7.1"}, {"n", "host"}} {
		if _, err := IssueNode(ca, bad[0], bad[1], now); err == nil {
			t.Errorf("issued for %v", bad)
		}
	}
	if _, err := IssueNode(Pair{}, "n", "198.19.7.1", now); err == nil {
		t.Error("issued without a CA")
	}
	if _, err := Parse([]byte("x")); err == nil {
		t.Error("parsed garbage")
	}
}

type wrongResult struct{ err error }

func (w wrongResult) Error() string {
	if w.err == nil {
		return "accepted"
	}
	return w.err.Error()
}

func nilUnlessWrong(err error, wantErr bool) error {
	if (err != nil) == wantErr {
		return nil
	}
	return wrongResult{err}
}

// handshake connects with mutual TLS the way etcd peers do and returns what
// the server thinks of the client.
func handshake(t *testing.T, server, client Pair, ca []byte) error {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	sc, err := tls.X509KeyPair(server.Cert, server.Key)
	if err != nil {
		t.Fatal(err)
	}
	cc, err := tls.X509KeyPair(client.Cert, client.Key)
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() {
		c := tls.Client(b, &tls.Config{RootCAs: pool, ServerName: "198.19.7.11", GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return &cc, nil // present it whatever the server asks for
		}})
		_ = c.Handshake()
		_, _ = c.Read(make([]byte, 1))
	}()
	return tls.Server(a, &tls.Config{Certificates: []tls.Certificate{sc}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert}).Handshake()
}

func TestWorkerCannotBeAnEtcdPeer(t *testing.T) {
	now := time.Now()
	must := pair(t)
	clusterCA, peerCA := must(NewCA("cluster", now)), must(NewCA("peers", now))
	server := must(IssueNode(peerCA, "cp-1", "198.19.7.11", now))
	if err := handshake(t, server, must(IssueNode(peerCA, "cp-2", "198.19.7.12", now)), peerCA.Cert); err != nil {
		t.Errorf("peer refused: %v", err)
	}
	if handshake(t, server, must(IssueNode(clusterCA, "worker-1", "198.19.7.21", now)), peerCA.Cert) == nil {
		t.Error("a worker's certificate opened the peer port")
	}
}
