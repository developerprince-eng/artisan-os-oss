//go:build !linux

package broker

import (
	"errors"
	"net"
)

// PeerUID is only available on Linux; elsewhere every peer is refused.
func PeerUID(net.Conn) (uint32, error) {
	return 0, errors.New("peer credentials are only supported on linux")
}
