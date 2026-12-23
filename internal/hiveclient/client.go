// Package hiveclient talks to the Hive (Podraft) HTTP API on behalf of the
// node: enrollment, status reports and maintenance requests. Any daemon's
// API works, because followers forward requests to the elected leader.
package hiveclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"artisan-os/api/v1alpha1"
)

// ErrUnauthorized means Hive rejected the node's credentials (revoked or
// decommissioned node, or a used enrollment token).
var ErrUnauthorized = errors.New("hive rejected the node credentials")

// ErrUnavailable means this Hive did not answer, or could not: it is down, has
// no etcd, or knows no leader. Another one may.
var ErrUnavailable = errors.New("hive is unavailable")

// Client is a Hive API client.
type Client struct {
	// BaseURL is e.g. https://hive.example:7480.
	BaseURL string
	// Token is the node's bearer token; empty for enrollment.
	Token string
	HTTP  *http.Client
}

// Options configures New.
type Options struct {
	BaseURL   string
	TokenFile string
	// CAFile pins the CA that signs Hive's TLS certificate. Trust is
	// established out of band: never trust-on-first-use.
	CAFile string
	// AllowInsecure permits plain http to a non-loopback address
	// (development only).
	AllowInsecure bool
	Timeout       time.Duration
}

// New builds a client from options.
func New(o Options) (*Client, error) {
	u, err := url.Parse(o.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("hive url %q must be http(s)://host:port", o.BaseURL)
	}
	if u.Scheme == "http" && !o.AllowInsecure && !loopback(u.Hostname()) {
		return nil, fmt.Errorf("refusing plaintext http to %s; use https or allow insecure for development", u.Host)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if o.CAFile != "" {
		pem, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read hive CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("hive CA %s holds no certificates", o.CAFile)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	c := &Client{BaseURL: strings.TrimSuffix(o.BaseURL, "/"), HTTP: &http.Client{Transport: transport, Timeout: o.Timeout}}
	if c.HTTP.Timeout <= 0 {
		c.HTTP.Timeout = 30 * time.Second
	}
	if o.TokenFile != "" {
		data, err := os.ReadFile(o.TokenFile)
		if err != nil {
			return nil, fmt.Errorf("read node token: %w", err)
		}
		c.Token = strings.TrimSpace(string(data))
	}
	return c, nil
}

func loopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return 0, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	httpc := c.HTTP
	if httpc == nil {
		httpc = http.DefaultClient
	}
	resp, err := httpc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%w: %s %s: %w", ErrUnavailable, method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return resp.StatusCode, fmt.Errorf("%w: %s %s: %s", ErrUnauthorized, method, path, apiError(data))
	case resp.StatusCode >= 500:
		return resp.StatusCode, fmt.Errorf("%w: %s %s: %s: %s", ErrUnavailable, method, path, resp.Status, apiError(data))
	case resp.StatusCode >= 300:
		return resp.StatusCode, fmt.Errorf("%s %s: %s: %s", method, path, resp.Status, apiError(data))
	}
	if out != nil && resp.StatusCode != http.StatusNoContent && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return resp.StatusCode, fmt.Errorf("decode %s %s: %w", method, path, err)
		}
	}
	return resp.StatusCode, nil
}

func apiError(data []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &e) == nil && e.Error != "" {
		return e.Error
	}
	s := strings.TrimSpace(string(data))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func nodePath(node, sub string) string {
	return "/api/v1/os/nodes/" + url.PathEscape(node) + "/" + sub
}

// GetMaintenance returns the node's pending maintenance request, or nil.
func (c *Client) GetMaintenance(ctx context.Context, node string) (*v1alpha1.MaintenanceRequest, error) {
	var req v1alpha1.MaintenanceRequest
	code, err := c.do(ctx, http.MethodGet, nodePath(node, "maintenance"), nil, &req)
	if err != nil {
		return nil, err
	}
	if code == http.StatusNoContent || req.OperationID == "" {
		return nil, nil
	}
	return &req, nil
}

// PutStatus publishes the node's OS status.
func (c *Client) PutStatus(ctx context.Context, st v1alpha1.NodeOSStatus) error {
	_, err := c.do(ctx, http.MethodPut, nodePath(st.Node, "status"), st, nil)
	return err
}

// Enroll exchanges a one-time token for the node's credentials.
func (c *Client) Enroll(ctx context.Context, req v1alpha1.EnrollmentRequest) (v1alpha1.EnrollmentResponse, error) {
	var resp v1alpha1.EnrollmentResponse
	_, err := c.do(ctx, http.MethodPost, "/api/v1/os/enroll", req, &resp)
	return resp, err
}

// RequestCertificate asks for this node's certificate, with its own identity.
func (c *Client) RequestCertificate(ctx context.Context, node, csr string) error {
	_, err := c.do(ctx, http.MethodPost, nodePath(node, "certificate"), map[string]string{"csr": csr}, nil)
	return err
}

// CollectCertificate returns what the signer and Hive answered, or nil while
// the request waits.
func (c *Client) CollectCertificate(ctx context.Context, node string) (*v1alpha1.NodeMaterial, error) {
	var m v1alpha1.NodeMaterial
	code, err := c.do(ctx, http.MethodGet, nodePath(node, "certificate"), nil, &m)
	if err != nil || code == http.StatusNoContent {
		return nil, err
	}
	return &m, nil
}

const certificateRequests = "/api/v1/os/certificate-requests"

// CertificateRequests lists the requests waiting for the signer.
func (c *Client) CertificateRequests(ctx context.Context) ([]v1alpha1.CertificateRequest, error) {
	var out []v1alpha1.CertificateRequest
	_, err := c.do(ctx, http.MethodGet, certificateRequests, nil, &out)
	return out, err
}

// AnswerCertificate sends the signer's answer for node.
func (c *Client) AnswerCertificate(ctx context.Context, node string, s v1alpha1.SignedCertificate) error {
	_, err := c.do(ctx, http.MethodPut, certificateRequests+"/"+url.PathEscape(node), s, nil)
	return err
}

// Healthy reports whether the daemon's API answers.
func (c *Client) Healthy(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, "/healthz", nil, nil)
	return err
}

// EnrolledNode is what Hive knows about an enrolled node's identity.
type EnrolledNode struct {
	Node      string `json:"node"`
	MachineID string `json:"machine_id"`
	PublicKey string `json:"public_key"`
}

// EnrolledNode returns a node's enrollment, or nil when it has none. It needs
// an administrator's token.
func (c *Client) EnrolledNode(ctx context.Context, node string) (*EnrolledNode, error) {
	var n EnrolledNode
	code, err := c.do(ctx, http.MethodGet, "/api/v1/os/nodes/"+url.PathEscape(node), nil, &n)
	if code == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// Decommission revokes a node's identity. It needs an administrator's token.
func (c *Client) Decommission(ctx context.Context, node string) error {
	_, err := c.do(ctx, http.MethodDelete, "/api/v1/os/nodes/"+url.PathEscape(node), nil, nil)
	return err
}

// CreateServiceAccount creates an account bound to role and returns its token.
// It needs an administrator's token.
func (c *Client) CreateServiceAccount(ctx context.Context, name, role, description string) (string, error) {
	// The binding first: an account without rights is harmless, but its token
	// is shown only once.
	binding := map[string]any{"role_ref": role, "subjects": []map[string]string{{"kind": "ServiceAccount", "name": name}}}
	if _, err := c.do(ctx, http.MethodPut, "/api/v1/rolebindings/"+url.PathEscape(name), binding, nil); err != nil {
		return "", err
	}
	var resp struct {
		Token string `json:"token"`
	}
	if _, err := c.do(ctx, http.MethodPost, "/api/v1/serviceaccounts", map[string]string{"name": name, "description": description}, &resp); err != nil {
		return "", err
	}
	if resp.Token == "" {
		return "", errors.New("hive returned no service account token")
	}
	return resp.Token, nil
}

// CreateEnrollmentToken issues a one-time token that enrolls only node, in
// role. It needs an administrator's token.
func (c *Client) CreateEnrollmentToken(ctx context.Context, node string, role v1alpha1.NodeRole, ttl time.Duration) (string, error) {
	var resp struct {
		Token string `json:"token"`
	}
	req := map[string]string{"node": node, "role": string(role), "ttl": ttl.String()}
	if _, err := c.do(ctx, http.MethodPost, "/api/v1/os/enrollment-tokens", req, &resp); err != nil {
		return "", err
	}
	if resp.Token == "" {
		return "", errors.New("hive returned no enrollment token")
	}
	return resp.Token, nil
}
