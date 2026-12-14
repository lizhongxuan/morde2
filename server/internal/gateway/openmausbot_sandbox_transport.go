package gateway

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"time"
)

var errUnverifiedBotPeer = errors.New("OpenMausBot runtime could not prove the active bridge binding")

// Verify on the very connection carrying the request, including after a port
// is rebound. A successful health check on a different connection is not proof.
// Bind both TCP ports so forwarding the challenge to another listener fails.
func verifyOpenMausBotPeer(conn net.Conn, capability string) error {
	local, ok := conn.LocalAddr().(*net.TCPAddr)
	remote, remoteOK := conn.RemoteAddr().(*net.TCPAddr)
	if !ok || !remoteOK || !local.IP.IsLoopback() || !remote.IP.IsLoopback() || !validOpenMausBotCapability(capability) {
		return errUnverifiedBotPeer
	}
	if err := conn.SetDeadline(time.Now().Add(openMausBotHealthTimeout)); err != nil {
		return err
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	challenge := hex.EncodeToString(nonce[:])
	if _, err := fmt.Fprintf(conn, "GET /api/health HTTP/1.1\r\nHost: %s\r\nX-Morde-Bridge-Challenge: %s\r\n\r\n", remote.String(), challenge); err != nil {
		return err
	}
	reader := bufio.NewReader(io.LimitReader(conn, 4096))
	reply, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		return errUnverifiedBotPeer
	}
	defer func() { _ = reply.Body.Close() }()
	mac := hmac.New(sha256.New, []byte(capability))
	_, _ = fmt.Fprintf(mac, "morde-bridge-v1:%d:%d:%s", remote.Port, local.Port, challenge)
	proof, err := hex.DecodeString(reply.Header.Get("X-Morde-Bridge-Proof"))
	if err != nil || reply.StatusCode != http.StatusNoContent || reply.Close || reader.Buffered() != 0 || !hmac.Equal(proof, mac.Sum(nil)) {
		_ = conn.Close()
		return errUnverifiedBotPeer
	}
	return conn.SetDeadline(time.Time{})
}

type openMausBotPeerTransport struct {
	headerTimeout time.Duration
}

func (t openMausBotPeerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	capability := req.Header.Get(OpenMausBotCapabilityHeader)
	transport := &http.Transport{
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: t.headerTimeout,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			dialer := net.Dialer{Timeout: openMausBotHealthTimeout}
			conn, err := dialer.DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			if err := verifyOpenMausBotPeer(conn, capability); err != nil {
				_ = conn.Close()
				return nil, err
			}
			return conn, nil
		},
	}
	return transport.RoundTrip(req)
}

func (m *OpenMausBotManager) managedProxy(state openMausBotInstanceState) (http.Handler, error) {
	handler, err := NewOpenMausBotProxy(openMausBotAddress(state.Port), state.Capability)
	if err != nil {
		return nil, err
	}
	proxy, ok := handler.(*httputil.ReverseProxy)
	if !ok {
		return nil, errUnverifiedBotPeer
	}
	if m.launcher != "" {
		proxy.Transport = openMausBotPeerTransport{headerTimeout: 20 * time.Second}
	}
	return proxy, nil
}
