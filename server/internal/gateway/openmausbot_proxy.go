package gateway

import (
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// OpenMausBotCapabilityHeader is the server-to-server credential used by the
// Morde bridge. Browser credentials are never forwarded to OpenMausBot.
const OpenMausBotCapabilityHeader = "X-Morde-OpenMausBot-Capability"

const openMausBotErrorBody = `{"error":{"code":"bot_engine_unavailable","message":"OpenMausBot is unavailable","details":{}}}`

// NewOpenMausBotProxy creates the only reverse-proxy adapter used to reach an
// OpenMausBot instance. The instance must be a loopback HTTP origin and the
// bridge capability must be an opaque URL-safe token of at least 32 bytes.
func NewOpenMausBotProxy(address, capability string) (http.Handler, error) {
	address = strings.TrimSpace(address)
	capability = strings.TrimSpace(capability)
	if address == "" {
		return nil, errors.New("OpenMausBot address is required")
	}
	if !validOpenMausBotCapability(capability) {
		return nil, errors.New("OpenMausBot bridge capability must be a URL-safe token of at least 32 characters")
	}
	target, err := url.Parse(address)
	if err != nil || target.Scheme != "http" || target.User != nil || target.RawQuery != "" || target.Fragment != "" ||
		(target.Path != "" && target.Path != "/") || target.Port() == "" {
		return nil, errors.New("OpenMausBot URL must be a loopback HTTP origin with an explicit port")
	}
	ip := net.ParseIP(target.Hostname())
	port, portErr := strconv.Atoi(target.Port())
	if ip == nil || !ip.IsLoopback() || portErr != nil || port < 1 || port > 65535 {
		return nil, errors.New("OpenMausBot URL must be a loopback HTTP origin with an explicit port")
	}

	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ResponseHeaderTimeout: 20 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	}
	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1, // OpenMausBot streams live updates over SSE.
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(target)
			request.Out.Host = target.Host
			request.Out.Header.Del("Authorization")
			request.Out.Header.Del("Cookie")
			request.Out.Header.Del("Referer")
			request.Out.Header.Del("Forwarded")
			request.Out.Header.Del("X-Real-IP")
			for name := range request.Out.Header {
				lower := strings.ToLower(name)
				if strings.HasPrefix(lower, "sec-fetch-") || strings.HasPrefix(lower, "x-forwarded-") {
					request.Out.Header.Del(name)
				}
			}
			if strings.EqualFold(request.In.Header.Get("Upgrade"), "websocket") {
				// The browser origin has already been checked by Morde. The
				// upstream sees an authenticated bridge request, not a browser.
				request.Out.Header.Del("Origin")
			} else {
				request.Out.Header.Set("Origin", target.Scheme+"://"+target.Host)
			}
			// Never trust a capability supplied by the browser or caller.
			request.Out.Header.Set(OpenMausBotCapabilityHeader, capability)
		},
		ModifyResponse: func(response *http.Response) error {
			response.Header.Del("Set-Cookie")
			response.Header.Set("Cache-Control", "private, no-store")
			return nil
		},
		ErrorHandler: func(writer http.ResponseWriter, _ *http.Request, _ error) {
			writer.Header().Set("Content-Type", "application/json")
			writer.Header().Set("Cache-Control", "private, no-store")
			writer.WriteHeader(http.StatusBadGateway)
			_, _ = writer.Write([]byte(openMausBotErrorBody))
		},
	}
	return proxy, nil
}

func validOpenMausBotCapability(value string) bool {
	if len(value) < 32 || len(value) > 256 {
		return false
	}
	for _, char := range value {
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') &&
			(char < '0' || char > '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}
