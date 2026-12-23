// Package netdefault finds the container's default gateway, replacing `ip route show | awk '/default/ {print $3}'`.
package netdefault

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
)

// ErrNoDefaultRoute is returned when /proc/net/route has no default route.
var ErrNoDefaultRoute = errors.New("no default route")

// Gateway returns the default gateway read from /proc/net/route.
func Gateway() (string, error) {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return "", err
	}
	defer f.Close()
	return ParseRoutes(f)
}

// ParseRoutes extracts the default gateway from /proc/net/route content. Addresses there are hex,
// little-endian on the host byte order of the kernel (little-endian on every platform we ship).
func ParseRoutes(r io.Reader) (string, error) {
	sc := bufio.NewScanner(r)
	first := true
	for sc.Scan() {
		if first { // header line
			first = false
			continue
		}
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 {
			continue
		}
		// Iface Destination Gateway Flags ...; the default route has destination 00000000.
		if fields[1] != "00000000" {
			continue
		}
		gw, err := strconv.ParseUint(fields[2], 16, 32)
		if err != nil {
			return "", fmt.Errorf("bad gateway %q: %w", fields[2], err)
		}
		if gw == 0 {
			continue
		}
		ip := net.IPv4(byte(gw), byte(gw>>8), byte(gw>>16), byte(gw>>24))
		return ip.String(), nil
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", ErrNoDefaultRoute
}
