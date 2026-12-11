package imap

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// --- a scripted IMAP server -----------------------------------------------

type fakeIMAP struct {
	listener net.Listener
	pool     *x509.CertPool
	port     int
	reject   bool
	// rejectCharset makes the box answer BAD to a SEARCH that names a charset,
	// as servers without CHARSET support do.
	rejectCharset bool
	// oversized makes the second record's body far larger than the octet range
	// asked for, as QQ answers BODY.PEEK[TEXT]<0.n> with the whole body.
	oversized bool
	commands  chan string
	text      []byte
	caps      string
}

func newFakeIMAP(t *testing.T) *fakeIMAP {
	t.Helper()
	certificate, pool := testCertificate(t)
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{certificate}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := &fakeIMAP{
		listener: listener,
		pool:     pool,
		commands: make(chan string, 64),
		text:     []byte("Hello from the fake box\r\n"),
		caps:     "IMAP4rev1 ID",
	}
	server.port = listener.Addr().(*net.TCPAddr).Port
	go server.serve()
	t.Cleanup(func() { listener.Close() })
	return server
}

func (s *fakeIMAP) config() Config {
	return Config{
		Host: "127.0.0.1", Port: s.port, Username: "writer@example.com",
		Password: "app-password", Timeout: 5 * time.Second, RootCAs: s.pool,
	}
}

func (s *fakeIMAP) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.serveConn(conn)
	}
}

func (s *fakeIMAP) serveConn(conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	writeLine(writer, "* OK fake IMAP ready")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		s.commands <- line
		fields := strings.SplitN(line, " ", 3)
		if len(fields) < 2 {
			continue
		}
		tag, command := fields[0], strings.ToUpper(fields[1])
		argument := ""
		if len(fields) == 3 {
			argument = fields[2]
		}
		switch {
		case command == "CAPABILITY":
			writeLine(writer, "* CAPABILITY "+s.caps)
			writeLine(writer, tag+" OK CAPABILITY done")
		case command == "LOGIN":
			if s.reject {
				writeLine(writer, tag+" NO [AUTHENTICATIONFAILED] Invalid credentials")
				continue
			}
			writeLine(writer, tag+" OK LOGIN done")
		case command == "SELECT":
			writeLine(writer, "* 3 EXISTS")
			writeLine(writer, "* OK [UIDVALIDITY 7] ok")
			writeLine(writer, tag+" OK [READ-WRITE] SELECT done")
		case command == "UID" && strings.HasPrefix(strings.ToUpper(argument), "SEARCH"):
			if s.rejectCharset && strings.Contains(strings.ToUpper(argument), "CHARSET") {
				writeLine(writer, tag+" BAD CHARSET not supported")
				continue
			}
			writeLine(writer, "* SEARCH 1 2 5")
			writeLine(writer, tag+" OK SEARCH done")
		case command == "UID" && strings.HasPrefix(strings.ToUpper(argument), "FETCH"):
			s.writeRecords(writer)
			writeLine(writer, tag+" OK FETCH done")
		case command == "UID" && strings.HasPrefix(strings.ToUpper(argument), "STORE"):
			writeLine(writer, tag+" OK STORE done")
		case command == "UID" && strings.HasPrefix(strings.ToUpper(argument), "MOVE"):
			writeLine(writer, tag+" OK MOVE done")
		case command == "UID" && strings.HasPrefix(strings.ToUpper(argument), "COPY"):
			writeLine(writer, tag+" OK COPY done")
		case command == "UID" && strings.HasPrefix(strings.ToUpper(argument), "EXPUNGE"):
			writeLine(writer, "* 3 EXPUNGE")
			writeLine(writer, tag+" OK EXPUNGE done")
		case command == "LIST":
			writeLine(writer, `* LIST (\HasNoChildren \Sent) "/" "[Gmail]/Sent Mail"`)
			writeLine(writer, `* LIST (\HasNoChildren \Noselect) "/" "Parent"`)
			writeLine(writer, `* LIST (\HasNoChildren) "/" {10}`)
			writeLine(writer, "&XfJT0ZAB-")
			writeLine(writer, tag+" OK LIST done")
		case command == "LOGOUT":
			writeLine(writer, "* BYE")
			writeLine(writer, tag+" OK LOGOUT done")
			return
		default:
			writeLine(writer, tag+" BAD unknown command")
		}
	}
}

func (s *fakeIMAP) writeRecords(writer *bufio.Writer) {
	header := []byte("From: Friend <friend@example.com>\r\n" +
		"To: writer@example.com\r\n" +
		"Subject: 一封测试来信\r\n" +
		"Date: Tue, 25 Nov 2025 10:00:00 +0800\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n")
	body := s.text
	if s.oversized {
		body = []byte(strings.Repeat("x", 600<<10))
	}
	s.writeRecord(writer, 1, 2, "", header, nil)
	s.writeRecord(writer, 2, 5, "\\Seen", header, body)
}

func (s *fakeIMAP) writeRecord(writer *bufio.Writer, sequence, uid int, flags string, header, text []byte) {
	size := len(header) + len(text)
	fmt.Fprintf(writer,
		"* %d FETCH (UID %d FLAGS (%s) INTERNALDATE \"01-Jan-2026 10:00:00 +0000\" RFC822.SIZE %d "+
			"BODY[HEADER.FIELDS (FROM TO CC SUBJECT DATE MESSAGE-ID CONTENT-TYPE CONTENT-TRANSFER-ENCODING)] {%d}\r\n",
		sequence, uid, flags, size, len(header))
	writer.Write(header)
	if text != nil {
		fmt.Fprintf(writer, " BODY[TEXT]<0.%d> {%d}\r\n", len(text), len(text))
		writer.Write(text)
	}
	writer.WriteString(")\r\n")
	writer.Flush()
}

func writeLine(writer *bufio.Writer, line string) {
	writer.WriteString(line + "\r\n")
	writer.Flush()
}

func testCertificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "fake imap"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("certificate: %v", err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

// --- tests ----------------------------------------------------------------

func TestReadMailbox(t *testing.T) {
	server := newFakeIMAP(t)
	ctx := context.Background()
	client, err := Dial(ctx, server.config())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	if err := client.Login(ctx); err != nil {
		t.Fatalf("Login: %v", err)
	}
	exists, validity, err := client.Select(ctx, "INBOX")
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if exists != 3 || validity != 7 {
		t.Errorf("mailbox = %d messages, validity %d", exists, validity)
	}
	uids, err := client.SearchAll(ctx)
	if err != nil {
		t.Fatalf("SearchAll: %v", err)
	}
	if len(uids) != 3 || uids[2] != 5 {
		t.Errorf("uids = %v", uids)
	}
	records, err := client.FetchSummaries(ctx, uids, 64)
	if err != nil {
		t.Fatalf("FetchSummaries: %v", err)
	}
	// The line goes to real servers byte for byte; Gmail rejects a doubled
	// space in the argument list instead of tolerating it.
	server.assertCommand(t, `A0005 UID FETCH 1:2,5 (UID FLAGS INTERNALDATE RFC822.SIZE `+
		`BODY.PEEK[HEADER.FIELDS (FROM TO CC SUBJECT DATE MESSAGE-ID CONTENT-TYPE `+
		`CONTENT-TRANSFER-ENCODING)] BODY.PEEK[TEXT]<0.64>)`)
	if len(records) != 2 {
		t.Fatalf("records = %d", len(records))
	}
	if records[1].UID != 5 || !records[1].Seen() {
		t.Errorf("second record = %+v", records[1])
	}
	if records[1].InternalDate.IsZero() || records[1].Size == 0 {
		t.Errorf("metadata missing: %+v", records[1])
	}
	if !strings.Contains(string(records[1].Header), "一封测试来信") {
		t.Errorf("header = %q", records[1].Header)
	}
	if string(records[1].Text) != string(server.text) {
		t.Errorf("text = %q", records[1].Text)
	}
	if records[0].Seen() {
		t.Error("first record should be unread")
	}
	if err := client.StoreSeen(ctx, 5, false); err != nil {
		t.Fatalf("StoreSeen: %v", err)
	}
	client.Logout()
	server.assertCommand(t, `A0006 UID STORE 5 -FLAGS.SILENT (\Seen)`)
}

func (s *fakeIMAP) assertCommand(t *testing.T, want string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case line := <-s.commands:
			if line == want || strings.HasSuffix(line, " "+want) {
				return
			}
		case <-deadline:
			t.Errorf("never saw command %q", want)
			return
		}
	}
}

func TestLoginRefused(t *testing.T) {
	server := newFakeIMAP(t)
	server.reject = true
	client, err := Dial(context.Background(), server.config())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	err = client.Login(context.Background())
	var authError *AuthError
	if !errors.As(err, &authError) {
		t.Fatalf("Login error = %v", err)
	}
	if !strings.Contains(authError.Error(), "Invalid credentials") {
		t.Errorf("message = %q", authError.Error())
	}
	client.Close()
}

func TestDialRefusedIsNetworkError(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	_, err = Dial(context.Background(), Config{
		Host: "127.0.0.1", Port: port, Timeout: 2 * time.Second,
	})
	var networkError *NetworkError
	if !errors.As(err, &networkError) {
		t.Fatalf("Dial error = %v", err)
	}
	if networkError.Address != net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) {
		t.Errorf("address = %q", networkError.Address)
	}
}

// A proxy or TUN stack can drop the first TLS session while it opens the
// route. Dial retries a handshake that closed before the greeting, so one
// dropped session is not a permanent 「无法连接 …：EOF」.
func TestDialRetriesDroppedHandshake(t *testing.T) {
	certificate, pool := testCertificate(t)
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{certificate}})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })
	port := listener.Addr().(*net.TCPAddr).Port
	var served atomic.Int32
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			number := served.Add(1)
			if number == 1 {
				conn.Close() // the dropped handshake
				continue
			}
			conn.Write([]byte("* OK fake IMAP ready\r\n"))
			conn.Close()
		}
	}()
	client, err := Dial(context.Background(), Config{
		Host: "127.0.0.1", Port: port, Timeout: 2 * time.Second, RootCAs: pool,
	})
	if err != nil {
		t.Fatalf("Dial after a dropped handshake: %v", err)
	}
	client.Close()
	if served.Load() != 2 {
		t.Errorf("handshakes = %d, want 2", served.Load())
	}
}

// A failure that a second try cannot change is reported at once, with the
// count of attempts that were made.
func TestDialDoesNotRetryAClosedPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	started := time.Now()
	_, err = Dial(context.Background(), Config{
		Host: "127.0.0.1", Port: port, Timeout: 2 * time.Second,
	})
	var networkError *NetworkError
	if !errors.As(err, &networkError) {
		t.Fatalf("Dial error = %v", err)
	}
	if networkError.Attempts != 1 {
		t.Errorf("attempts = %d, want 1", networkError.Attempts)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("Dial waited %v for a refused port", elapsed)
	}
}

func TestUIDSetCompactsRanges(t *testing.T) {
	cases := map[string][]uint32{
		"1:3,5,7:9": {1, 2, 3, 5, 7, 8, 9},
		"4":         {4},
		"":          nil,
	}
	for want, uids := range cases {
		if got := uidSet(uids); got != want {
			t.Errorf("uidSet(%v) = %q, want %q", uids, got, want)
		}
	}
}

func TestSummariseStripsControlBytes(t *testing.T) {
	if got := summarise("bad\x00\x07 text"); got != "bad   text" {
		t.Errorf("summarise = %q", got)
	}
}

func TestQuoteEscapes(t *testing.T) {
	if got := quote(`a"b\c`); got != `"a\"b\\c"` {
		t.Errorf("quote = %q", got)
	}
}

func TestSearchSinceAndFlagRefresh(t *testing.T) {
	server := newFakeIMAP(t)
	ctx := context.Background()
	client, err := Dial(ctx, server.config())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	if err := client.Login(ctx); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if _, _, err := client.Select(ctx, "INBOX"); err != nil {
		t.Fatalf("Select: %v", err)
	}
	// The fake box lists 1, 2 and 5; the cached window ends at 3, so only 5
	// is above it. "*" answers with the highest UID even when it is lower,
	// which is why the client filters the answer itself.
	uids, err := client.SearchSince(ctx, 3)
	if err != nil {
		t.Fatalf("SearchSince: %v", err)
	}
	server.assertCommand(t, "A0004 UID SEARCH UID 3:*")
	if len(uids) != 1 || uids[0] != 5 {
		t.Fatalf("uids = %v", uids)
	}
	flags, err := client.FetchFlags(ctx, []uint32{1, 5})
	if err != nil {
		t.Fatalf("FetchFlags: %v", err)
	}
	server.assertCommand(t, "A0005 UID FETCH 1,5 (UID FLAGS)")
	if len(flags[1]) != 0 || len(flags[5]) != 1 || !strings.EqualFold(flags[5][0], `\Seen`) {
		t.Fatalf("flags = %+v", flags)
	}
	empty, err := client.FetchFlags(ctx, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty FetchFlags = %+v, %v", empty, err)
	}
	client.Logout()
}

// One letter the server inflates past what was asked for must not fail the
// whole batch: the field is dropped and every other record still arrives.
func TestAnOversizedLiteralDropsTheFieldNotTheBatch(t *testing.T) {
	server := newFakeIMAP(t)
	server.oversized = true
	client, ctx := dialInbox(t, server)
	records, err := client.FetchSummaries(ctx, []uint32{1, 2}, 64)
	if err != nil {
		t.Fatalf("FetchSummaries: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("records = %d", len(records))
	}
	if len(records[1].Text) != 0 {
		t.Errorf("oversized text kept %d bytes", len(records[1].Text))
	}
	if !strings.Contains(string(records[1].Header), "一封测试来信") {
		t.Errorf("header = %q", records[1].Header)
	}
	if len(records[0].Header) == 0 {
		t.Error("first record lost its header")
	}
}

func TestSearchQuotesTheTermAndParsesTheBox(t *testing.T) {
	server := newFakeIMAP(t)
	client, ctx := dialInbox(t, server)
	uids, err := client.Search(ctx, `rack "nerd"`)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	server.assertCommand(t, `UID SEARCH CHARSET UTF-8 TEXT "rack \"nerd\""`)
	if len(uids) != 3 || uids[0] != 1 || uids[2] != 5 {
		t.Fatalf("uids = %v", uids)
	}
}

func TestSearchRetriesWithoutCharsetWhenTheBoxRefusesIt(t *testing.T) {
	server := newFakeIMAP(t)
	server.rejectCharset = true
	client, ctx := dialInbox(t, server)
	uids, err := client.Search(ctx, "账单")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	server.assertCommand(t, `UID SEARCH CHARSET UTF-8 TEXT "账单"`)
	server.assertCommand(t, `UID SEARCH TEXT "账单"`)
	if len(uids) != 3 {
		t.Fatalf("uids = %v", uids)
	}
}

func dialInbox(t *testing.T, server *fakeIMAP) (*Client, context.Context) {
	t.Helper()
	ctx := context.Background()
	client, err := Dial(ctx, server.config())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	if err := client.Login(ctx); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if _, _, err := client.Select(ctx, "INBOX"); err != nil {
		t.Fatalf("Select: %v", err)
	}
	t.Cleanup(client.Logout)
	return client, ctx
}

func TestMailboxesKeepRawNamesAndReadLiterals(t *testing.T) {
	server := newFakeIMAP(t)
	client, ctx := dialInbox(t, server)
	boxes, err := client.Mailboxes(ctx)
	if err != nil {
		t.Fatalf("Mailboxes: %v", err)
	}
	if len(boxes) != 3 {
		t.Fatalf("mailboxes = %d", len(boxes))
	}
	if boxes[0].Name != "[Gmail]/Sent Mail" || boxes[0].Delim != "/" {
		t.Errorf("first = %+v", boxes[0])
	}
	if !containsWord(boxes[0].Flags, "\\Sent") || !containsWord(boxes[1].Flags, "\\Noselect") {
		t.Errorf("flags = %v / %v", boxes[0].Flags, boxes[1].Flags)
	}
	// The third name travels as a literal; it is 已发送 in modified UTF-7.
	if boxes[2].Name != "&XfJT0ZAB-" {
		t.Errorf("literal name = %q", boxes[2].Name)
	}
	server.assertCommand(t, `LIST "" "*"`)
}

func containsWord(words []string, want string) bool {
	for _, word := range words {
		if strings.EqualFold(word, want) {
			return true
		}
	}
	return false
}

func TestMoveIsOneRoundTripWhenTheServerOffersMove(t *testing.T) {
	server := newFakeIMAP(t)
	server.caps = "IMAP4rev1 MOVE UIDPLUS"
	client, ctx := dialInbox(t, server)
	if err := client.Move(ctx, []uint32{5, 3, 4}, "&XfJT0ZAB-"); err != nil {
		t.Fatalf("Move: %v", err)
	}
	server.assertCommand(t, `UID MOVE 3:5 "&XfJT0ZAB-"`)
}

func TestMoveCopiesAndExpungesOnlyItsOwnUIDs(t *testing.T) {
	server := newFakeIMAP(t)
	server.caps = "IMAP4rev1 UIDPLUS"
	client, ctx := dialInbox(t, server)
	if err := client.Move(ctx, []uint32{4}, "Archive"); err != nil {
		t.Fatalf("Move: %v", err)
	}
	server.assertCommand(t, `UID COPY 4 "Archive"`)
	server.assertCommand(t, `UID STORE 4 +FLAGS.SILENT (\Deleted)`)
	server.assertCommand(t, `UID EXPUNGE 4`)
}

func TestMoveRefusesAServerThatCannotExpungeOnlyItsOwnUIDs(t *testing.T) {
	server := newFakeIMAP(t)
	client, ctx := dialInbox(t, server)
	if err := client.Move(ctx, []uint32{4}, "Archive"); err == nil {
		t.Fatal("Move succeeded without MOVE or UIDPLUS")
	}
}

func TestStoreManySendsOneSet(t *testing.T) {
	server := newFakeIMAP(t)
	client, ctx := dialInbox(t, server)
	if err := client.StoreMany(ctx, []uint32{7, 2, 3}, true); err != nil {
		t.Fatalf("StoreMany: %v", err)
	}
	server.assertCommand(t, `UID STORE 2:3,7 +FLAGS.SILENT (\Seen)`)
}
