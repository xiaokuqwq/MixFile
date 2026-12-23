package endpoint

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

type clientKey struct {
	proxyURL    string
	insecureTLS bool
}

var (
	clientMu    sync.RWMutex
	clientCache = map[clientKey]*http.Client{}
)

// SharedHTTPClient returns a pooled, keep-alive HTTP/1.1+HTTP/2 client for the given proxy/TLS tuple.
// Reusing transports avoids per-request connection churn and prevents FD/goroutine leaks.
func SharedHTTPClient(proxyURL string, insecureTLS bool) *http.Client {
	key := clientKey{proxyURL: strings.TrimSpace(proxyURL), insecureTLS: insecureTLS}
	clientMu.RLock()
	if c, ok := clientCache[key]; ok {
		clientMu.RUnlock()
		return c
	}
	clientMu.RUnlock()

	clientMu.Lock()
	defer clientMu.Unlock()
	if c, ok := clientCache[key]; ok {
		return c
	}

	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 60 * time.Second,
	}

	tr := &http.Transport{
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          256,
		MaxIdleConnsPerHost:   64,
		MaxConnsPerHost:       128,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: insecureTLS,
		},
	}

	if key.proxyURL != "" {
		if u, err := url.Parse(key.proxyURL); err == nil {
			switch strings.ToLower(u.Scheme) {
			case "socks5", "socks5h":
				var auth *proxy.Auth
				if u.User != nil {
					p, _ := u.User.Password()
					auth = &proxy.Auth{User: u.User.Username(), Password: p}
				}
				if sd, err := proxy.SOCKS5("tcp", u.Host, auth, dialer); err == nil {
					tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
						if cd, ok := sd.(proxy.ContextDialer); ok {
							return cd.DialContext(ctx, network, addr)
						}
						return sd.Dial(network, addr)
					}
				}
			default:
				tr.Proxy = http.ProxyURL(u)
			}
		}
	}

	c := &http.Client{
		Transport: tr,
	}
	clientCache[key] = c
	return c
}
