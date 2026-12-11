package requestsecurity

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// IsSameOriginRequest compares an Origin header with the actual request origin.
// Forwarded protocol metadata is trusted only when the immediate peer is a
// configured reverse proxy.
func IsSameOriginRequest(r *http.Request, origin string, trustedProxies []*net.IPNet) bool {
	originURL, err := url.Parse(origin)
	if err != nil || originURL.Host == "" ||
		(originURL.Scheme != "http" && originURL.Scheme != "https") ||
		originURL.User != nil || originURL.Path != "" || originURL.RawQuery != "" ||
		originURL.ForceQuery || originURL.Fragment != "" {
		return false
	}

	requestHost, err := url.Parse("//" + r.Host)
	if err != nil || requestHost.Host == "" || requestHost.User != nil || requestHost.Path != "" {
		return false
	}

	requestScheme := "http"
	if r.TLS != nil {
		requestScheme = "https"
	}
	if isTrustedProxy(r.RemoteAddr, trustedProxies) {
		forwardedProto := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]))
		switch forwardedProto {
		case "http", "https":
			requestScheme = forwardedProto
		case "":
			// Use the connection scheme when the trusted proxy did not provide one.
		default:
			return false
		}
	}

	requestURL := &url.URL{Scheme: requestScheme, Host: requestHost.Host}
	return strings.EqualFold(originURL.Scheme, requestURL.Scheme) &&
		strings.EqualFold(originURL.Hostname(), requestURL.Hostname()) &&
		effectiveOriginPort(originURL) == effectiveOriginPort(requestURL)
}

func effectiveOriginPort(value *url.URL) string {
	if port := value.Port(); port != "" {
		return port
	}
	if strings.EqualFold(value.Scheme, "https") {
		return "443"
	}
	return "80"
}

func isTrustedProxy(remoteAddr string, trustedProxies []*net.IPNet) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = strings.Trim(remoteAddr, "[]")
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, network := range trustedProxies {
		if network != nil && network.Contains(ip) {
			return true
		}
	}
	return false
}
