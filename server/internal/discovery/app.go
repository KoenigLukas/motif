package discovery

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/brutella/dnssd"
)

// AppServiceType is the DNS-SD service type of the App API (ADR 0161).
const AppServiceType = "_motif-app._tcp"

// AppTXTPath is the App API location, as announced in the TXT record.
const AppTXTPath = "/api/v1"

// maxTXTString is the longest string of a TXT record, "key=value" included.
const maxTXTString = 255

// AppService builds the DNS-SD service of the App API, under the same instance
// name, host and link as Service. Its port is that of Options.Origin, and its
// TXT record holds the path and that origin, nothing secret (FR-DISC-008).
func AppService(o Options) (dnssd.Service, error) {
	origin, port, err := ParseOrigin(o.Origin)
	if err != nil {
		return dnssd.Service{}, err
	}
	if n := len("origin=" + origin); n > maxTXTString {
		return dnssd.Service{}, fmt.Errorf("the origin does not fit in a TXT record: %d bytes, at most %d", n, maxTXTString)
	}
	return service(o, AppServiceType, port, map[string]string{"path": AppTXTPath, "origin": origin})
}

// ParseOrigin checks that raw is an https origin and returns it normalized
// (NormalizeOrigin) with its port, 443 when it names none.
func ParseOrigin(raw string) (origin string, port int, err error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", 0, errors.New("not an https origin such as https://motif.local")
	}
	port = 443
	if p := u.Port(); p != "" {
		if port, err = strconv.Atoi(p); err != nil || port < 1 || port > 65535 {
			return "", 0, fmt.Errorf("%q is not a port", p)
		}
	}
	return NormalizeOrigin(raw), port, nil
}

// NormalizeOrigin returns the configured public origin in the form browsers
// send in the Origin header (RFC 6454): lower-case scheme and host, no
// default port, no path. A value that does not parse is kept as it is.
func NormalizeOrigin(origin string) string {
	u, err := url.Parse(strings.TrimSuffix(origin, "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return origin
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") { // IPv6 literal
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}
