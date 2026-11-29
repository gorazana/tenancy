package domain

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

// PublicOriginConfig is trusted deployment configuration, never request headers.
// LocalPort is the development listener's port; it is not a public production
// port and can only fill an omitted port for loopback/localhost destinations.
type PublicOriginConfig struct {
	AppURL, Environment, LocalPort string
	Secure                         bool
}

// PublicOrigin is the shared origin policy for tenant navigation and delivery.
// Callers authorize the tenant and supply its registered host independently.
type PublicOrigin struct{ scheme, port, localPort string }

func NewPublicOrigin(config PublicOriginConfig) PublicOrigin {
	base, err := url.Parse(config.AppURL)
	if err != nil || base.Hostname() == "" || base.User != nil || (base.Scheme != "http" && base.Scheme != "https") || strings.HasSuffix(base.Host, ":") {
		return PublicOrigin{}
	}
	port := base.Port()
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return PublicOrigin{}
		}
	}
	if (base.Scheme == "http" && port == "80") || (base.Scheme == "https" && port == "443") {
		port = ""
	}
	origin := PublicOrigin{scheme: base.Scheme, port: port}
	if config.Secure {
		origin.scheme = "https"
	}
	environment := strings.ToLower(strings.TrimSpace(config.Environment))
	if (environment == "local" || environment == "development") && base.Port() == "" && localOriginHost(base.Hostname()) {
		if n, err := strconv.Atoi(config.LocalPort); err == nil && n > 0 && n <= 65535 {
			origin.localPort = config.LocalPort
		}
	}
	return origin
}

func (o PublicOrigin) Valid() bool { return o.scheme != "" }

func localOriginHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "localhost" || strings.HasSuffix(host, ".localhost")
}

func parseTenantPath(path string) (*url.URL, error) {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\\\r\n\x00") {
		return nil, ErrInvalid
	}
	relative, err := url.Parse(path)
	if err != nil || relative.IsAbs() || relative.Host != "" || relative.User != nil || relative.Opaque != "" || strings.HasPrefix(relative.Path, "//") || strings.ContainsAny(relative.Path, "\\\r\n\x00") {
		return nil, ErrInvalid
	}
	return relative, nil
}

// ValidTenantPath allows only safe root-relative application paths. Checking
// it before a metadata lookup keeps rejected origins away from persistence.
func ValidTenantPath(path string) bool { _, err := parseTenantPath(path); return err == nil }

// URL combines a registered tenant host and application path with the public
// scheme/port. The platform hostname, base path and query are never inherited.
func (o PublicOrigin) URL(host, path string) (string, error) {
	if !o.Valid() {
		return "", ErrInvalid
	}
	relative, err := parseTenantPath(path)
	if err != nil {
		return "", err
	}
	host, err = NormalizeHost(host)
	if err != nil {
		return "", err
	}
	port := o.port
	if port == "" && o.localPort != "" && localOriginHost(host) {
		port = o.localPort
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	relative.Scheme, relative.Host = o.scheme, host
	return relative.String(), nil
}
