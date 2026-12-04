package imap

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// oauthIMAP is a scripted server that speaks only what a browser-login
// conversation needs: CAPABILITY, AUTHENTICATE XOAUTH2, ID and LOGOUT. It
// records the payload the client sent so the test can read the bearer token.
type oauthIMAP struct {
	listener     net.Listener
	pool         *x509.CertPool
	port         int
	advertise    bool
	reject       bool
	mu           sync.Mutex
	payload      string
	continuation string
}

func newOAuthIMAP(t *testing.T, advertise, reject bool) *oauthIMAP {
	t.Helper()
	certificate, pool := testCertificate(t)
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{certificate}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := &oauthIMAP{listener: listener, pool: pool,
		port: listener.Addr().(*net.TCPAddr).Port, advertise: advertise, reject: reject}
	go server.serve()
	t.Cleanup(func() { listener.Close() })
	return server
}

func (s *oauthIMAP) config() Config {
	return Config{Host: "127.0.0.1", Port: s.port, Username: "writer@example.com",
		Timeout: 5 * time.Second, RootCAs: s.pool}
}

func (s *oauthIMAP) sent() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.payload
}

func (s *oauthIMAP) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.serveConn(conn)
	}
}

func (s *oauthIMAP) serveConn(conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	writeLine(writer, "* OK fake IMAP ready")
	caps := "IMAP4rev1 ID"
	if s.advertise {
		caps += " AUTH=XOAUTH2"
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		fields := strings.SplitN(line, " ", 3)
		if len(fields) < 2 {
			continue
		}
		tag, command := fields[0], strings.ToUpper(fields[1])
		argument := ""
		if len(fields) == 3 {
			argument = fields[2]
		}
		switch command {
		case "CAPABILITY":
			writeLine(writer, "* CAPABILITY "+caps)
			writeLine(writer, tag+" OK CAPABILITY done")
		case "AUTHENTICATE":
			s.mu.Lock()
			s.payload = argument
			s.mu.Unlock()
			if s.reject {
				reason := base64.StdEncoding.EncodeToString([]byte(`{"status":"400"}`))
				s.mu.Lock()
				s.continuation = reason
				s.mu.Unlock()
				writeLine(writer, "+ "+reason)
				// The client has to answer the continuation with an empty
				// line before the tagged NO arrives.
				if _, err := reader.ReadString('\n'); err != nil {
					return
				}
				writeLine(writer, tag+" NO [AUTHENTICATIONFAILED] Invalid credentials (Failure)")
				continue
			}
			writeLine(writer, tag+" OK AUTHENTICATE done")
		case "ID":
			writeLine(writer, tag+" OK ID done")
		case "LOGOUT":
			writeLine(writer, "* BYE")
			writeLine(writer, tag+" OK LOGOUT done")
			return
		default:
			writeLine(writer, tag+" BAD unknown command")
		}
	}
}

func TestXOAUTH2SendsTheBearerToken(t *testing.T) {
	server := newOAuthIMAP(t, true, false)
	client, err := Dial(context.Background(), server.config())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	if err := client.AuthenticateXOAUTH2(context.Background(),
		"writer@example.com", "access-token-1"); err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	sent := server.sent()
	if !strings.HasPrefix(sent, "XOAUTH2 ") {
		t.Fatalf("mechanism = %q, want XOAUTH2", sent)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sent, "XOAUTH2 "))
	if err != nil {
		t.Fatalf("the payload was not base64: %v", err)
	}
	want := "user=writer@example.com\x01auth=Bearer access-token-1\x01\x01"
	if string(raw) != want {
		t.Fatalf("payload = %q, want %q", raw, want)
	}
}

func TestXOAUTH2RejectionIsAnAuthError(t *testing.T) {
	server := newOAuthIMAP(t, true, true)
	client, err := Dial(context.Background(), server.config())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	err = client.AuthenticateXOAUTH2(context.Background(),
		"writer@example.com", "stale-token")
	if err == nil {
		t.Fatal("a rejected token logged in")
	}
	var authFailure *AuthError
	if !errors.As(err, &authFailure) {
		t.Fatalf("error = %v, want an AuthError", err)
	}
}

func TestXOAUTH2NeedsTheServerToOfferIt(t *testing.T) {
	server := newOAuthIMAP(t, false, false)
	client, err := Dial(context.Background(), server.config())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	err = client.AuthenticateXOAUTH2(context.Background(),
		"writer@example.com", "access-token-1")
	if err == nil || !strings.Contains(err.Error(), "浏览器登录") {
		t.Fatalf("error = %v, want a missing-mechanism message", err)
	}
}
