package config

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// HTTPOrigin is the connector's destination, never a public Access selector.
// HostHeader is empty for loopback to preserve the existing public Host behavior.
type HTTPOrigin struct {
	Service    string
	Name       string
	HostHeader string
}

var numericHost = regexp.MustCompile(`^(?:[0-9]+|0x[0-9a-f]+)(?:\.(?:[0-9]+|0x[0-9a-f]+))*$`)

// ParseHTTPOrigin accepts a DNS name or a unicast IP, with optional port.
// It never resolves the host or probes a service. No user-supplied URL (which
// could contain credentials) is included in errors.
func ParseHTTPOrigin(raw string) (HTTPOrigin, error) {
	invalid := errors.New("源站须为 http:// 或 https:// 加域名或 IP（IPv6 加方括号），可带端口，不含凭据、路径、查询或片段")
	if strings.ContainsAny(raw, "@?#%\\") || strings.TrimSpace(raw) != raw {
		return HTTPOrigin{}, invalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Opaque != "" ||
		u.User != nil || u.Host == "" || strings.HasSuffix(u.Host, ":") ||
		u.Path != "" && u.Path != "/" {
		return HTTPOrigin{}, invalid
	}
	for _, c := range u.Host {
		if c > 127 {
			return HTTPOrigin{}, errors.New("国际化源站域名请先转为 ASCII / Punycode")
		}
	}
	name := strings.ToLower(u.Hostname())
	authority := name
	loopback := false
	if ip, err := netip.ParseAddr(name); err == nil {
		addr := ip.Unmap()
		if ip.Is6() != strings.HasPrefix(u.Host, "[") || addr.IsUnspecified() || addr.IsMulticast() ||
			addr == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
			return HTTPOrigin{}, invalid
		}
		loopback = addr.IsLoopback()
		name, authority = ip.String(), ip.String()
		if ip.Is6() {
			authority = "[" + name + "]"
		}
	} else {
		// Reject bracketed names, unbracketed IPv6, non-canonical IP
		// spellings and invalid DNS labels instead of relying on a resolver.
		if strings.ContainsAny(u.Host, "[]") || name == "" || len(name) > 253 || numericHost.MatchString(name) {
			return HTTPOrigin{}, invalid
		}
		for _, label := range strings.Split(name, ".") {
			if !dnsLabel.MatchString(label) {
				return HTTPOrigin{}, invalid
			}
		}
		loopback = name == "localhost"
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != port {
			return HTTPOrigin{}, errors.New("源站端口必须为 1-65535 的十进制整数")
		}
		authority += ":" + port
	}
	origin := HTTPOrigin{Service: u.Scheme + "://" + authority, Name: name}
	if !loopback {
		origin.HostHeader = authority
	}
	return origin, nil
}
