package models

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// SessionRecord is what a running interactive session leaves behind so a later
// invocation can find its status page: the serving port and the process that
// owns it. It is a claim, not a guarantee — the port may have been recycled and
// the process may be long gone, so a reader must verify both before trusting it.
type SessionRecord struct {
	PID  int    `json:"pid"`
	Port int    `json:"port"`
	Host string `json:"host,omitempty"`
}

// SessionLink is a status page URL that has been confirmed live: its process is
// running, its port is listening, and it answered with a status page.
type SessionLink struct {
	URL  string
	PID  int
	Port int
}

// URLFor returns the address browsers should open for this record. A record
// written by a specific-host session carries that host; a legacy record with
// no host, or one from a wildcard bind, falls back to localhost so the link
// remains usable on this machine.
func (r SessionRecord) URLFor() string {
	return fmt.Sprintf("http://%s/", net.JoinHostPort(URLHost(r.Host), strconv.Itoa(r.Port)))
}

// URLHost returns the host component to advertise for a listener bound to host.
// A specific bind address is preserved; an empty or wildcard bind falls back to
// localhost so the URL remains usable locally.
func URLHost(host string) string {
	trimmed := strings.Trim(strings.TrimSpace(host), "[]")
	if trimmed == "" {
		return "localhost"
	}
	if ip := net.ParseIP(trimmed); ip != nil && ip.IsUnspecified() {
		return "localhost"
	}
	return trimmed
}

// Valid reports whether the record carries a usable process and port. A record
// that fails this was truncated or corrupted and must not be probed.
func (r SessionRecord) Valid() bool {
	return r.PID > 0 && r.Port > 0 && r.Port <= 65535
}
