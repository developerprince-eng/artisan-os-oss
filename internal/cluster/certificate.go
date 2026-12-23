package cluster

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"artisan-os/api/v1alpha1"
	"artisan-os/internal/bootstrap"
	"artisan-os/internal/fsutil"
	"artisan-os/internal/hiveclient"
	"artisan-os/internal/pki"
)

// CertificateSource is Hive as an enrolled node sees it.
type CertificateSource interface {
	RequestCertificate(ctx context.Context, node, csr string) error
	// CollectCertificate returns nil while the request waits for the signer.
	CollectCertificate(ctx context.Context, node string) (*v1alpha1.NodeMaterial, error)
}

// CertificateCollector gets an enrolled node its certificate and the cluster's
// secrets key through its own identity, instead of from a join file (ADR 0007).
type CertificateCollector struct {
	Paths        Paths
	Hive         func(e bootstrap.Enrollment) (CertificateSource, error)
	LocalAddress func(address string) error
	OpenPorts    func(ctx context.Context, address string, ports ...string) error
	// Timeout bounds one run; Poll is the retry interval.
	Timeout, Poll time.Duration
	Now           func() time.Time
	Logf          func(format string, args ...any)
}

// pendingKey is the key of a request that is not answered yet, so that an
// interrupted node goes on with the same one.
func (p Paths) pendingKey() string { return filepath.Join(p.StateDir, "identity", "certificate.key") }

// Collect returns once the node has what the Hive daemon needs. It does
// nothing on nodes that enrolled without a certificate address, or have their
// certificate. Every error is worth retrying.
func (c *CertificateCollector) Collect(ctx context.Context, e bootstrap.Enrollment) error {
	if e.CertificateAddress == "" {
		return nil
	}
	// The key goes last, after everything else is in place.
	key, err := os.ReadFile(c.Paths.pendingKey())
	if errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(c.Paths.clusterEnv()); err == nil {
			return nil
		}
		if _, key, err = pki.NewRequest(e.Node); err == nil {
			err = fsutil.WriteFileAtomic(c.Paths.pendingKey(), key, 0o600)
		}
	}
	if err != nil {
		return err
	}
	if err := c.LocalAddress(e.CertificateAddress); err != nil {
		return err
	}
	csr, err := pki.RequestFor(e.Node, key)
	if err != nil {
		return err
	}
	hive, err := c.Hive(e)
	if err != nil {
		return err
	}
	m, err := c.wait(ctx, hive, e, string(csr))
	if err != nil {
		return err
	}
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	pair := pki.Pair{Cert: []byte(m.Certificate), Key: key}
	if err := pki.VerifyNode([]byte(m.ClusterCA), pair, e.Node, e.CertificateAddress, now); err != nil {
		return err
	}
	// The authority this node was told to trust, not another one in its place.
	if e.CAFile != "" && e.CAFile != c.Paths.CAFile() {
		trusted, err := os.ReadFile(e.CAFile)
		if err != nil {
			return err
		}
		if !bytes.Equal(bytes.TrimSpace(trusted), bytes.TrimSpace([]byte(m.ClusterCA))) {
			return fmt.Errorf("hive answered with another certificate authority than %s", e.CAFile)
		}
	}
	if err := checkEndpoints(m.EtcdEndpoints); err != nil {
		return err
	}
	if err := c.Paths.install(nodeMaterial{
		ca: []byte(m.ClusterCA), secretsKey: []byte(m.SecretsKey), address: e.CertificateAddress, node: pair, etcdEndpoints: m.EtcdEndpoints,
	}); err != nil {
		return err
	}
	if err := c.OpenPorts(ctx, e.CertificateAddress, hivePort); err != nil {
		return fmt.Errorf("open the firewall: %w", err)
	}
	return os.Remove(c.Paths.pendingKey())
}

func (c *CertificateCollector) wait(ctx context.Context, hive CertificateSource, e bootstrap.Enrollment, csr string) (*v1alpha1.NodeMaterial, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	// A node that enrolled long ago gets no certificate any more: say so.
	explain := func(err error) error {
		if errors.Is(err, hiveclient.ErrUnauthorized) {
			return fmt.Errorf("hive gives this node no certificate; remove it and enroll a new machine: %w", err)
		}
		return err
	}
	// Collect first: an answer that got lost is still there, and a request that
	// was answered cannot be made again with another key.
	m, err := hive.CollectCertificate(ctx, e.Node)
	if m != nil && err == nil {
		return m, nil
	}
	if err := hive.RequestCertificate(ctx, e.Node, csr); err != nil {
		return nil, explain(err)
	}
	c.Logf("waiting for the certificate of %s (%s)", e.Node, e.CertificateAddress)
	for {
		m, err := hive.CollectCertificate(ctx, e.Node)
		if errors.Is(err, hiveclient.ErrUnauthorized) {
			return nil, explain(err)
		}
		if m != nil && err == nil {
			return m, nil
		}
		select {
		case <-ctx.Done():
			if err == nil {
				err = errors.New("the signer has not answered; see journalctl -u artisan-cert-signer on the cluster's first node")
			}
			return nil, fmt.Errorf("no certificate after %s (will retry): %w", c.Timeout, err)
		case <-time.After(c.Poll):
		}
	}
}
