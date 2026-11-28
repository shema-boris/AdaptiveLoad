// Package backend validates upstream origins.
package backend

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var dnsLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
var decimalPort = regexp.MustCompile(`^[0-9]+$`)

func ValidHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Zone() == ""
	}
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func ValidPort(port string) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return decimalPort.MatchString(port) && err == nil && n != 0
}

func Parse(raw string) (url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Opaque != "" || u.User != nil || !ValidHost(u.Hostname()) ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") ||
		u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#") {
		return url.URL{}, fmt.Errorf("expected an HTTP or HTTPS origin without credentials, path, query, or fragment")
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		if !strings.Contains(host, ":") {
			return url.URL{}, fmt.Errorf("brackets require an IPv6 address")
		}
		host = "[" + host + "]"
	}
	if u.Host != host {
		_, port, err := net.SplitHostPort(u.Host)
		if err != nil || !ValidPort(port) {
			return url.URL{}, fmt.Errorf("invalid backend port")
		}
	}
	u.Path = ""
	return *u, nil
}
