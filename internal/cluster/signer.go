package cluster

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/fsutil"
	"artisan-os/internal/pki"
)

// SignerAccount is the signer's service account in Hive, and SignerRole the
// built-in role it is bound to.
const (
	SignerAccount = "artisan-cert-signer"
	SignerRole    = "artisan-os-signer"
)

// SignerToken is the signer's credential for Hive. Without the file the signer
// does not run.
func (p Paths) SignerToken() string { return filepath.Join(p.clusterDir(), "signer.token") }

// SignerAdmin creates the signer's account; it needs an administrator's token.
type SignerAdmin interface {
	CreateServiceAccount(ctx context.Context, name, role, description string) (token string, err error)
}

// EnableSigner lets this node's certificate authority answer enrolled nodes.
// It is an operator's decision: without it only add-node uses the authority.
func EnableSigner(ctx context.Context, p Paths, admin SignerAdmin) error {
	if _, err := LoadRecord(p); errors.Is(err, os.ErrNotExist) {
		return errors.New("no cluster was created on this node; run this on the node that holds the cluster's certificate authority")
	} else if err != nil {
		return err
	}
	if err := Interrupted(p); err != nil {
		return err
	}
	if _, err := os.Stat(p.SignerToken()); err == nil {
		return nil
	}
	token, err := admin.CreateServiceAccount(ctx, SignerAccount, SignerRole, "Signs node certificates beside the cluster's certificate authority")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(p.SignerToken(), []byte(token+"\n"), 0o600)
}

// CertificateQueue is Hive as the signer sees it.
type CertificateQueue interface {
	CertificateRequests(ctx context.Context) ([]v1alpha1.CertificateRequest, error)
	AnswerCertificate(ctx context.Context, node string, s v1alpha1.SignedCertificate) error
}

// Signer answers the certificate requests of enrolled nodes.
type Signer struct {
	Paths Paths
	Hive  CertificateQueue
	Etcd  Etcd
	Now   func() time.Time
	Logf  func(format string, args ...any)
	said  map[string]string
}

// Once answers every waiting request. A request it refuses stays waiting and
// is reported once.
func (s *Signer) Once(ctx context.Context) error {
	reqs, err := s.Hive.CertificateRequests(ctx)
	if err != nil || len(reqs) == 0 {
		return err
	}
	rec, err := LoadRecord(s.Paths)
	if err != nil {
		return err
	}
	ca, err := readPair(s.Paths.authorities(), "cluster-ca")
	if err != nil {
		return err
	}
	members, err := s.Etcd.Members(ctx, []string{clientURL(rec.Address)})
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	if s.said == nil {
		s.said = map[string]string{}
	}
	for _, r := range reqs {
		err := s.answer(ctx, ca, members, r, now)
		if err == nil {
			delete(s.said, r.Node)
			s.Logf("signed the certificate of %s (%s)", r.Node, r.Address)
			continue
		}
		if s.said[r.Node] != err.Error() {
			s.said[r.Node] = err.Error()
			s.Logf("no certificate for %s: %v", r.Node, err)
		}
	}
	return nil
}

func (s *Signer) answer(ctx context.Context, ca pki.Pair, members []Member, r v1alpha1.CertificateRequest, now time.Time) error {
	if err := validateNode(r.Node); err != nil {
		return err
	}
	if m := controlPlaneMember(members, r.Node, r.Address); m != "" {
		return fmt.Errorf("its name or address is the one of control-plane node %s", m)
	}
	cert, err := pki.SignRequest(ca, []byte(r.CSR), r.Node, r.Address, now)
	if err != nil {
		return err
	}
	return s.Hive.AnswerCertificate(ctx, r.Node, v1alpha1.SignedCertificate{
		Certificate: string(cert), ClusterCA: string(ca.Cert), EtcdEndpoints: voterEndpoints(members, ""),
	})
}

// controlPlaneMember returns the etcd member that has node's name or address.
// A certificate with either would let the new node pass for it.
func controlPlaneMember(members []Member, node, address string) string {
	ip := net.ParseIP(address)
	for _, m := range members {
		if m.Name == node {
			return m.Name
		}
		for _, raw := range append(append([]string{}, m.PeerURLs...), m.ClientURLs...) {
			if u, err := url.Parse(raw); err == nil && ip.Equal(net.ParseIP(u.Hostname())) {
				return m.Name
			}
		}
	}
	return ""
}

func checkEndpoints(endpoints []string) error {
	if len(endpoints) == 0 {
		return errors.New("no etcd endpoints")
	}
	for _, e := range endpoints {
		if u, err := url.Parse(e); err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" {
			return fmt.Errorf("%q is not an https URL", e)
		}
	}
	return nil
}
