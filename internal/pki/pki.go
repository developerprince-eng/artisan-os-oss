// Package pki issues the certificates of an Artisan Hive cluster (ADR 0004):
// a cluster authority for node certificates and a separate one for etcd peers.
package pki

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"time"
)

// Lifetimes of new certificates. Nothing renews node certificates yet.
const (
	CALifetime   = 10 * 365 * 24 * time.Hour
	NodeLifetime = 2 * 365 * 24 * time.Hour
	// backdate tolerates nodes whose clock is slightly behind.
	backdate = time.Hour
)

// Pair is a PEM certificate and its PEM private key.
type Pair struct{ Cert, Key []byte }

func serial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
}

func encode(der []byte, key *ecdsa.PrivateKey) (Pair, error) {
	kder, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return Pair{}, err
	}
	return Pair{
		Cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		Key:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder}),
	}, nil
}

// NewCA creates a self-signed authority that signs only leaf certificates.
func NewCA(name string, now time.Time) (Pair, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Pair{}, err
	}
	sn, err := serial()
	if err != nil {
		return Pair{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: sn, Subject: pkix.Name{CommonName: name},
		NotBefore: now.Add(-backdate), NotAfter: now.Add(CALifetime),
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		IsCA:     true, BasicConstraintsValid: true, MaxPathLenZero: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return Pair{}, err
	}
	return encode(der, key)
}

// IssueNode signs a certificate for node: CN is the node ID (Hive reads it
// from client certificates), valid for its name, address and loopback, as a
// server and as a client.
func IssueNode(ca Pair, node, address string, now time.Time) (Pair, error) {
	ip := net.ParseIP(address)
	if node == "" || ip == nil {
		return Pair{}, fmt.Errorf("node certificate needs a name and an IP address, got %q and %q", node, address)
	}
	signer, err := tls.X509KeyPair(ca.Cert, ca.Key)
	if err != nil {
		return Pair{}, fmt.Errorf("load certificate authority: %w", err)
	}
	caCert, err := x509.ParseCertificate(signer.Certificate[0])
	if err != nil {
		return Pair{}, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Pair{}, err
	}
	sn, err := serial()
	if err != nil {
		return Pair{}, err
	}
	notAfter := now.Add(NodeLifetime)
	if notAfter.After(caCert.NotAfter) {
		notAfter = caCert.NotAfter
	}
	tmpl := &x509.Certificate{
		SerialNumber: sn, Subject: pkix.Name{CommonName: node},
		NotBefore: now.Add(-backdate), NotAfter: notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{node, "localhost"},
		IPAddresses:           []net.IP{ip, net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, signer.PrivateKey)
	if err != nil {
		return Pair{}, err
	}
	return encode(der, key)
}

// Parse decodes the first PEM certificate.
func Parse(cert []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(bytes.TrimSpace(cert))
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("no PEM certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

// VerifyNode checks that pair belongs together, is signed by ca, is valid now
// and names node and address.
func VerifyNode(ca []byte, pair Pair, node, address string, now time.Time) error {
	if _, err := tls.X509KeyPair(pair.Cert, pair.Key); err != nil {
		return fmt.Errorf("node certificate and key: %w", err)
	}
	cert, err := Parse(pair.Cert)
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return errors.New("certificate authority holds no PEM certificate")
	}
	if _, err := cert.Verify(x509.VerifyOptions{
		Roots: pool, CurrentTime: now, DNSName: address, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	}); err != nil {
		return fmt.Errorf("node certificate: %w", err)
	}
	if cert.Subject.CommonName != node {
		return fmt.Errorf("node certificate is for %q, not %q", cert.Subject.CommonName, node)
	}
	return nil
}
