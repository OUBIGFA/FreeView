package update

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// NewHTTPClient returns an HTTP client that honors both environment proxy
// variables and the operating system's proxy configuration.
func NewHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = SystemProxy
	return &http.Client{Transport: transport}
}

// SystemProxy resolves the proxy URL for req from environment variables first,
// then from the platform's system proxy settings.
func SystemProxy(req *http.Request) (*url.URL, error) {
	if proxyURL, err := http.ProxyFromEnvironment(req); proxyURL != nil || err != nil {
		return proxyURL, err
	}
	if req != nil && req.URL != nil && isLoopbackHost(req.URL.Hostname()) {
		return nil, nil
	}
	return platformProxy(req)
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func parseWindowsProxyList(raw, scheme string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	scheme = strings.ToLower(strings.TrimSpace(scheme))
	var fallback string
	for _, entry := range strings.Split(raw, ";") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if key, val, ok := strings.Cut(entry, "="); ok {
			key = strings.ToLower(strings.TrimSpace(key))
			val = strings.TrimSpace(val)
			if val == "" {
				continue
			}
			if key == scheme {
				return parseProxyAddress(val, "http")
			}
			if key == "http" && fallback == "" {
				fallback = val
			}
			if (key == "socks" || key == "socks5") && fallback == "" {
				fallback = "socks5://" + strings.TrimPrefix(strings.TrimPrefix(val, "socks://"), "socks5://")
			}
			continue
		}
		if fallback == "" {
			fallback = entry
		}
	}
	if fallback == "" {
		return nil, nil
	}
	return parseProxyAddress(fallback, "http")
}

func parseWinHTTPProxyInfo(raw, scheme string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	for _, entry := range strings.Split(raw, ";") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		upper := strings.ToUpper(entry)
		if upper == "DIRECT" {
			return nil, nil
		}
		if strings.HasPrefix(upper, "PROXY ") {
			return parseProxyAddress(strings.TrimSpace(entry[6:]), "http")
		}
		if strings.HasPrefix(upper, "HTTPS ") {
			return parseProxyAddress(strings.TrimSpace(entry[6:]), "https")
		}
		if strings.HasPrefix(upper, "SOCKS ") {
			return parseProxyAddress(strings.TrimSpace(entry[6:]), "socks5")
		}
		if proxyURL, err := parseWindowsProxyList(entry, scheme); proxyURL != nil || err != nil {
			return proxyURL, err
		}
	}
	return nil, nil
}

func parseProxyAddress(addr, defaultScheme string) (*url.URL, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil, nil
	}
	if !strings.Contains(addr, "://") {
		addr = defaultScheme + "://" + addr
	}
	parsed, err := url.Parse(addr)
	if err != nil || parsed.Host == "" {
		return nil, err
	}
	return parsed, nil
}

func matchesProxyBypass(bypassList string, target *url.URL) bool {
	if target == nil || strings.TrimSpace(bypassList) == "" {
		return false
	}
	host := strings.ToLower(target.Hostname())
	scheme := strings.ToLower(target.Scheme)
	port := target.Port()
	for _, item := range strings.Split(bypassList, ";") {
		pattern := strings.ToLower(strings.TrimSpace(item))
		if pattern == "" {
			continue
		}
		if pattern == "<local>" {
			if !strings.Contains(host, ".") || host == "localhost" {
				return true
			}
			continue
		}
		if pScheme, rest, ok := strings.Cut(pattern, "://"); ok {
			if pScheme != scheme {
				continue
			}
			pattern = rest
		}
		if idx := strings.IndexByte(pattern, '/'); idx >= 0 {
			pattern = pattern[:idx]
		}
		if pHost, pPort, ok := strings.Cut(pattern, ":"); ok && !strings.Contains(pattern, "]") {
			if port != "" && pPort != "*" && pPort != port {
				continue
			}
			pattern = pHost
		}
		if wildcardMatch(pattern, host) {
			return true
		}
	}
	return false
}

func wildcardMatch(pattern, text string) bool {
	if pattern == "*" {
		return true
	}
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == text
	}
	if !strings.HasPrefix(text, parts[0]) {
		return false
	}
	text = text[len(parts[0]):]
	for _, part := range parts[1 : len(parts)-1] {
		if part == "" {
			continue
		}
		idx := strings.Index(text, part)
		if idx < 0 {
			return false
		}
		text = text[idx+len(part):]
	}
	last := parts[len(parts)-1]
	return last == "" || strings.HasSuffix(text, last)
}
