package hiveclient

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"artisan-os/api/v1alpha1"
)

// Failover is an enrolled node's view of a Hive with several control-plane nodes:
// it stays with the one that answered last and tries the others when that one
// stops answering. It is not safe for concurrent use.
type Failover struct {
	// URLs returns the Hives to choose from; it is asked anew for every call.
	URLs func() []string
	// Options are those of every client; BaseURL is filled in.
	Options Options

	clients map[string]*Client
	last    string
}

// GetMaintenance returns the node's pending maintenance request, or nil.
func (f *Failover) GetMaintenance(ctx context.Context, node string) (req *v1alpha1.MaintenanceRequest, err error) {
	err = f.each(ctx, func(c *Client) (err error) {
		req, err = c.GetMaintenance(ctx, node)
		return err
	})
	return req, err
}

// PutStatus publishes the node's OS status.
func (f *Failover) PutStatus(ctx context.Context, st v1alpha1.NodeOSStatus) error {
	return f.each(ctx, func(c *Client) error { return c.PutStatus(ctx, st) })
}

// Enroll exchanges a one-time token for the node's credentials. Options must
// hold no TokenFile: a node without an identity has none to send.
func (f *Failover) Enroll(ctx context.Context, req v1alpha1.EnrollmentRequest) (resp v1alpha1.EnrollmentResponse, err error) {
	err = f.each(ctx, func(c *Client) (err error) {
		resp, err = c.Enroll(ctx, req)
		return err
	})
	return resp, err
}

// each runs call against one Hive after another until one answers. Being
// unauthorized counts only when all say so: a Hive that cannot reach etcd
// cannot verify the token and answers 401 as well.
func (f *Failover) each(ctx context.Context, call func(*Client) error) error {
	urls := slices.Clone(f.URLs())
	if i := slices.Index(urls, f.last); i > 0 {
		urls = slices.Insert(slices.Delete(urls, i, i+1), 0, f.last)
	}
	var errs []error
	for _, u := range urls {
		c, err := f.client(u)
		if err != nil {
			return err
		}
		if err = call(c); !errors.Is(err, ErrUnavailable) && !errors.Is(err, ErrUnauthorized) {
			f.last = u
			return err
		}
		errs = append(errs, fmt.Errorf("%s: %w", u, err))
		if ctx.Err() != nil {
			break
		}
	}
	if len(errs) == 0 {
		return errors.New("no hive address is known")
	}
	return errors.Join(errs...)
}

func (f *Failover) client(url string) (*Client, error) {
	if c, ok := f.clients[url]; ok {
		return c, nil
	}
	o := f.Options
	o.BaseURL = url
	c, err := New(o)
	if err != nil {
		return nil, err
	}
	if f.clients == nil {
		f.clients = map[string]*Client{}
	}
	f.clients[url] = c
	return c, nil
}
