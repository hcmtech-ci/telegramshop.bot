package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	errPanelAuth        = errors.New("panel authentication failed or expired")
	errPanelProtocol    = errors.New("unsupported panel response or API capability")
	errPanelTransport   = errors.New("panel connection failed")
	errPanelRateLimited = errors.New("panel API rate limited")
	errPanelUnknown     = errors.New("remote outcome unknown; check current panel state before another action")
)

const maxPanelResponse = 4 << 20

type panelAccess struct {
	URL, Mode, Username, Password, Token string
	Private                              netip.Prefix
}

type xuiClient struct {
	base       *url.URL
	access     panelAccess
	http       *http.Client
	requests   chan struct{}
	login      sync.Mutex
	generation uint64
	readMu     sync.Mutex
	readAt     time.Time
	readRows   []panelInbound
	readOnline *int
}

func panelBase(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || strings.Contains(u.Path, "\\") {
		return nil, errPanelProtocol
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return nil, errPanelProtocol
		}
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u, nil
}

var blockedPanelNetworks = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2001::/32"),
}

var publicIPv6 = netip.MustParsePrefix("2000::/3")

func panelAddressAllowed(ip netip.Addr, private netip.Prefix) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.Zone() != "" || ip.IsLoopback() {
		return false
	}
	for _, network := range blockedPanelNetworks {
		if network.Contains(ip) {
			return false
		}
	}
	if private.IsValid() {
		return ip.IsPrivate() && private.Contains(ip)
	}
	if ip.Is6() && !publicIPv6.Contains(ip) {
		return false
	}
	return !ip.IsPrivate()
}

func panelTransport(private netip.Prefix) *http.Transport {
	dialer := net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ForceAttemptHTTP2: true,
		TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 4 * time.Second, IdleConnTimeout: 45 * time.Second,
		MaxIdleConns: 4, MaxConnsPerHost: 4, MaxIdleConnsPerHost: 4,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, errPanelTransport
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil || len(ips) == 0 {
				return nil, errPanelTransport
			}
			for _, ip := range ips {
				if !panelAddressAllowed(ip, private) {
					return nil, errPanelTransport
				}
			}
			for _, ip := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
			}
			return nil, errPanelTransport
		},
	}
}

func newXUIClient(access panelAccess) (*xuiClient, error) {
	return xuiWithTransport(access, panelTransport(access.Private))
}

func xuiWithTransport(access panelAccess, transport http.RoundTripper) (*xuiClient, error) {
	base, err := panelBase(access.URL)
	if err != nil {
		return nil, err
	}
	switch access.Mode {
	case "session":
		if access.Username == "" || access.Password == "" || access.Token != "" {
			return nil, errPanelAuth
		}
	case "bearer":
		if access.Token == "" || strings.ContainsAny(access.Token, "\r\n") || access.Password != "" || access.Username != "" {
			return nil, errPanelAuth
		}
	default:
		return nil, errPanelProtocol
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, errPanelTransport
	}
	return &xuiClient{base: base, access: access, requests: make(chan struct{}, 4), http: &http.Client{
		Transport: transport, Jar: jar, Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

type panelEnvelope struct {
	Success bool            `json:"success"`
	Object  json.RawMessage `json:"obj"`
}

func (c *xuiClient) call(ctx context.Context, method, path string, body []byte) (int, panelEnvelope, error) {
	return c.callWithHost(ctx, method, path, body, "", "")
}

func (c *xuiClient) callWithCSRF(ctx context.Context, method, path string, body []byte, csrf string) (int, panelEnvelope, error) {
	return c.callWithHost(ctx, method, path, body, csrf, "")
}

// The URL host continues to control DNS, TLS SNI, and certificate validation.
// A separate HTTP Host is used only by the upstream link renderer, which uses
// the customer-facing host to build protocol links.
func (c *xuiClient) callWithHost(ctx context.Context, method, path string, body []byte, csrf, host string) (int, panelEnvelope, error) {
	select {
	case c.requests <- struct{}{}:
		defer func() { <-c.requests }()
	case <-ctx.Done():
		return 0, panelEnvelope{}, errPanelTransport
	}
	endpoint := *c.base
	apiPath, query, _ := strings.Cut(path, "?")
	endpoint.Path += apiPath
	endpoint.RawQuery = query
	request, err := http.NewRequestWithContext(ctx, method, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return 0, panelEnvelope{}, errPanelTransport
	}
	if host != "" {
		request.Host = host
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("X-Requested-With", "XMLHttpRequest")
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.access.Mode == "bearer" {
		request.Header.Set("Authorization", "Bearer "+c.access.Token)
	}
	if csrf != "" {
		request.Header.Set("X-CSRF-Token", csrf)
	}
	response, err := c.http.Do(request)
	if err != nil {
		return 0, panelEnvelope{}, errPanelTransport
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return response.StatusCode, panelEnvelope{}, nil
	}
	var result panelEnvelope
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxPanelResponse+1))
	if err != nil || len(raw) > maxPanelResponse || json.Unmarshal(raw, &result) != nil {
		return response.StatusCode, result, errPanelProtocol
	}
	return response.StatusCode, result, nil
}

func (c *xuiClient) authenticate(ctx context.Context, failedGeneration uint64) (uint64, error) {
	c.login.Lock()
	defer c.login.Unlock()
	if c.generation != failedGeneration {
		return c.generation, nil
	}
	raw, err := json.Marshal(map[string]string{"username": c.access.Username, "password": c.access.Password})
	if err != nil {
		return 0, errPanelAuth
	}
	// Session login requires a CSRF token bound to the pre-login cookie.
	// Older panels may not expose the token endpoint.
	csrf := ""
	tokenStatus, tokenResponse, tokenErr := c.call(ctx, http.MethodGet, "/csrf-token", nil)
	if tokenErr != nil {
		return 0, tokenErr
	}
	if tokenStatus != http.StatusNotFound {
		if tokenStatus != http.StatusOK || !tokenResponse.Success ||
			json.Unmarshal(tokenResponse.Object, &csrf) != nil || csrf == "" || strings.ContainsAny(csrf, "\r\n") {
			return 0, errPanelProtocol
		}
	}
	status, result, err := c.callWithCSRF(ctx, http.MethodPost, "/login", raw, csrf)
	if err != nil {
		return 0, err
	}
	if status != http.StatusOK || !result.Success {
		return 0, errPanelAuth
	}
	c.generation++
	return c.generation, nil
}

type panelInbound struct {
	ID            int64  `json:"id"`
	Name          string `json:"remark"`
	Protocol      string `json:"protocol"`
	Port          int    `json:"port"`
	Enabled       bool   `json:"enable"`
	Up            *int64 `json:"up"`
	Down          *int64 `json:"down"`
	TotalClients  *int   `json:"total_clients"`
	OnlineClients *int   `json:"online_clients"`
	TotalTraffic  *int64 `json:"total_traffic_bytes"`
	clients       []panelClient
}

func (c *xuiClient) inbounds(ctx context.Context) ([]panelInbound, error) {
	rows, _, err := c.inboundsSnapshot(ctx)
	return rows, err
}

func (c *xuiClient) inboundsSnapshot(ctx context.Context) ([]panelInbound, time.Time, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if time.Since(c.readAt) < 5*time.Second && c.readRows != nil {
		return c.readRows, c.readAt, nil
	}
	var gen uint64
	if c.access.Mode == "session" {
		var err error
		gen, err = c.authenticate(ctx, 0)
		if err != nil {
			return nil, time.Time{}, err
		}
	}
	path := "/panel/api/inbounds/list"
	status, result, err := c.call(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, time.Time{}, err
	}
	if (status == 401 || status == 404) && c.access.Mode == "session" {
		if _, err := c.authenticate(ctx, gen); err != nil {
			return nil, time.Time{}, err
		}
		status, result, err = c.call(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, time.Time{}, err
		}
	}
	if status == 401 || status == 403 {
		return nil, time.Time{}, errPanelAuth
	}
	if status == http.StatusTooManyRequests {
		return nil, time.Time{}, errPanelRateLimited
	}
	if status != 200 || !result.Success {
		return nil, time.Time{}, errPanelProtocol
	}
	rows, err := normalizePanelInbounds(result.Object, time.Now())
	if err != nil {
		return nil, time.Time{}, err
	}
	known := c.onlineEmails(ctx)
	if known != nil {
		mapPanelOnline(rows, known)
	}
	count := panelOnlineCount(rows, known)
	c.readAt, c.readRows, c.readOnline = time.Now(), rows, count
	return rows, c.readAt, nil
}

func (c *xuiClient) onlineCount(ctx context.Context) *int {
	if _, err := c.inbounds(ctx); err != nil {
		return nil
	}
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if c.readOnline == nil {
		return nil
	}
	copy := *c.readOnline
	return &copy
}

func (c *xuiClient) onlineEmails(ctx context.Context) map[string]bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	path := "/panel/api/clients/onlines"
	var csrf string
	if c.access.Mode == "session" {
		status, response, err := c.call(ctx, http.MethodGet, "/csrf-token", nil)
		if err != nil {
			return nil
		}
		if status == 404 {
			path = "/panel/api/inbounds/onlines"
		} else if status != 200 || !response.Success || json.Unmarshal(response.Object, &csrf) != nil || csrf == "" || strings.ContainsAny(csrf, "\r\n") {
			return nil
		}
	}
	status, response, err := c.callWithCSRF(ctx, http.MethodPost, path, nil, csrf)
	if err != nil || status != 200 || !response.Success {
		return nil
	}
	var names []string
	if json.Unmarshal(response.Object, &names) != nil || names == nil {
		return nil
	}
	result := make(map[string]bool, len(names))
	for _, name := range names {
		if name == "" {
			return nil
		}
		result[strings.ToLower(name)] = true
	}
	return result
}

// v3.12.0 provides a narrow toggle without resending the inbound's clients.
func (c *xuiClient) setInboundEnabled(ctx context.Context, id int64, enabled bool) error {
	if id <= 0 {
		return errInvalid
	}
	csrf := ""
	if c.access.Mode == "session" {
		if _, err := c.authenticate(ctx, 0); err != nil {
			return err
		}
		status, response, err := c.call(ctx, http.MethodGet, "/csrf-token", nil)
		if err != nil {
			return err
		}
		if status != 200 || !response.Success || json.Unmarshal(response.Object, &csrf) != nil || csrf == "" || strings.ContainsAny(csrf, "\r\n") {
			return errPanelProtocol
		}
	}
	body := []byte(`{"enable":` + strconv.FormatBool(enabled) + `}`)
	status, response, err := c.callWithCSRF(ctx, http.MethodPost, "/panel/api/inbounds/setEnable/"+strconv.FormatInt(id, 10), body, csrf)
	c.readMu.Lock()
	c.readAt = time.Time{}
	c.readRows = nil
	c.readOnline = nil
	c.readMu.Unlock()
	if err != nil || status >= 500 {
		return errPanelUnknown
	}
	if status == 401 || status == 403 {
		return errPanelAuth
	}
	if status == 404 || status == 405 {
		return errPanelProtocol
	}
	if status != 200 || !response.Success {
		return errPanelUnknown
	}
	return nil
}
