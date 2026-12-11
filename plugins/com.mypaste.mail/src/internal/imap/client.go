// Package imap is the smallest IMAP reader the mail page needs: connect over
// TLS, log in, list the newest messages, read one message, set or clear the
// \Seen flag, list the mailbox's folders and move letters between them. It
// never deletes or sends anything — a move is a MOVE (or a copy followed by
// an expunge of exactly that copy), never a bare EXPUNGE — and it speaks to
// exactly the one server the person configured.
//
// The dialect is RFC 3501 with the two things real mailboxes require: partial
// fetches (a list row needs a snippet, not a 20 MB newsletter) and the ID
// command that 163 and 126 demand before IMAP will answer.
package imap

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// MaxLine bounds one response line. A SEARCH over a large mailbox is the
	// only long one this client reads.
	MaxLine = 8 << 20
	// MaxLiteral bounds any literal the server may send. The runtime asks for
	// at most two megabytes of a body; anything larger is a server that
	// ignored the partial request.
	MaxLiteral = 8 << 20
	// maxTextFetch is the most body bytes one message read asks for.
	maxTextFetch = 2 << 20
)

// Config is one connection.
type Config struct {
	Host     string
	Port     int
	Username string
	Password string
	Timeout  time.Duration
	// RootCAs is a test seam: nil means the system roots.
	RootCAs *x509.CertPool
}

// AuthError is the server refusing the username or app password.
type AuthError struct{ Server string }

func (e *AuthError) Error() string { return "登录被拒绝：" + e.Server }

// NetworkError is a failure before the IMAP conversation began.
type NetworkError struct {
	Address string
	Err     error
	// Attempts is how many dials were tried before giving up. A local proxy or
	// TUN stack can drop the first handshake while it opens the route, so one
	// dropped TLS session is retried before it becomes an error.
	Attempts int
}

func (e *NetworkError) Error() string { return e.Address + " 无法连接" }
func (e *NetworkError) Unwrap() error { return e.Err }

// CommandError is the server answering NO or BAD.
type CommandError struct {
	Command string
	Status  string
	Message string
}

func (e *CommandError) Error() string {
	if e.Message == "" {
		return e.Command + " 没有成功"
	}
	return e.Message
}

// Client is one IMAP connection.
type Client struct {
	conn     net.Conn
	reader   *bufio.Reader
	writer   *bufio.Writer
	timeout  time.Duration
	host     string
	username string
	password string
	tag      int
	caps     map[string]bool
}

// Dial opens the TLS connection and reads the greeting. It does not log in.
func Dial(ctx context.Context, cfg Config) (*Client, error) {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	port := cfg.Port
	if port == 0 {
		port = 993
	}
	address := net.JoinHostPort(cfg.Host, strconv.Itoa(port))
	client := &Client{
		timeout: timeout, host: cfg.Host,
		username: cfg.Username, password: cfg.Password, caps: map[string]bool{},
	}
	var lastErr error
	for attempt := 1; attempt <= dialAttempts; attempt++ {
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(dialBackoff * time.Duration(attempt-1)):
			}
		}
		greeting, err := client.handshake(ctx, address, cfg)
		if err == nil {
			upper := strings.ToUpper(greeting)
			if !strings.HasPrefix(upper, "* OK") && !strings.HasPrefix(upper, "* PREAUTH") {
				client.conn.Close()
				return nil, fmt.Errorf("服务器拒绝了连接：%s", summarise(greeting))
			}
			return client, nil
		}
		var networkFailure *NetworkError
		if !errors.As(err, &networkFailure) {
			return nil, err
		}
		networkFailure.Attempts = attempt
		if !retryableHandshake(networkFailure.Err) {
			return nil, networkFailure
		}
		lastErr = networkFailure
	}
	return nil, lastErr
}

// dialAttempts is how many TLS handshakes Dial tries. A proxy or TUN stack may
// drop the first one while it opens the route; the retry is only safe before
// any IMAP command is written, which is exactly what handshake covers.
const dialAttempts = 3

// dialBackoff spaces the retries out so a route can settle.
const dialBackoff = 400 * time.Millisecond

// handshake dials and reads the greeting. Any failure here happens before the
// client has said anything, so the caller may safely try again.
func (c *Client) handshake(ctx context.Context, address string, cfg Config) (string, error) {
	if err := c.applyContext(ctx); err != nil {
		return "", &NetworkError{Address: address, Err: err, Attempts: 1}
	}
	dialer := &net.Dialer{Timeout: c.timeout}
	conn, err := tls.DialWithDialer(dialer, "tcp", address, &tls.Config{
		ServerName: cfg.Host,
		MinVersion: tls.VersionTLS12,
		RootCAs:    cfg.RootCAs,
	})
	if err != nil {
		return "", &NetworkError{Address: address, Err: err, Attempts: 1}
	}
	c.conn = conn
	c.reader = bufio.NewReaderSize(conn, 64<<10)
	c.writer = bufio.NewWriterSize(conn, 16<<10)
	line, err := c.readLine()
	if err != nil {
		conn.Close()
		return "", &NetworkError{Address: address, Err: err, Attempts: 1}
	}
	return line, nil
}

// retryableHandshake reports whether a failed handshake may simply be redone:
// the peer closed before the conversation, or the read ran out of time. A
// certificate or name failure will not change on a second try.
func retryableHandshake(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}
	var networkFailure net.Error
	if errors.As(err, &networkFailure) && networkFailure.Timeout() {
		return true
	}
	return false
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// Capability asks what the server supports.
func (c *Client) Capability(ctx context.Context) (map[string]bool, error) {
	tag := c.nextTag()
	if err := c.writeLine(tag + " CAPABILITY"); err != nil {
		return nil, err
	}
	caps := map[string]bool{}
	for {
		line, err := c.readLine()
		if err != nil {
			return nil, err
		}
		upper := strings.ToUpper(line)
		if strings.HasPrefix(line, tag+" ") {
			status, text := statusOf(line)
			if status != "OK" {
				return nil, &CommandError{Command: "CAPABILITY", Status: status, Message: text}
			}
			c.caps = caps
			return caps, nil
		}
		if strings.HasPrefix(upper, "* CAPABILITY ") {
			for _, word := range strings.Fields(line[len("* CAPABILITY "):]) {
				caps[strings.ToUpper(word)] = true
			}
		}
	}
}

// Login authenticates with LOGIN. Gmail app passwords and QQ/163 authorization
// codes both work this way.
func (c *Client) Login(ctx context.Context) error {
	if _, err := c.Capability(ctx); err != nil {
		return err
	}
	if c.caps["LOGINDISABLED"] {
		return errors.New("服务器禁止在这条连接上登录")
	}
	if strings.ContainsAny(c.username, "\r\n") || strings.ContainsAny(c.password, "\r\n") {
		return errors.New("登录名或授权码含有换行")
	}
	tag := c.nextTag()
	if err := c.writeLine(tag + " LOGIN " + quote(c.username) + " " + quote(c.password)); err != nil {
		return err
	}
	status, text, err := c.readTagged(tag, "LOGIN")
	if err != nil {
		return err
	}
	if status != "OK" {
		return &AuthError{Server: summarise(text)}
	}
	c.sendID(ctx)
	return nil
}

// AuthenticateXOAUTH2 logs in with an OAuth access token instead of a
// password. Gmail and Outlook accept this on IMAP once the person has granted
// mail access in the browser; the token is what travels on the wire and it
// expires on the provider's schedule.
func (c *Client) AuthenticateXOAUTH2(ctx context.Context, username, token string) error {
	if _, err := c.Capability(ctx); err != nil {
		return err
	}
	if !c.caps["AUTH=XOAUTH2"] {
		return errors.New("服务器没有提供浏览器登录的登录方式")
	}
	if token == "" {
		return &AuthError{Server: "访问令牌是空的"}
	}
	if strings.ContainsAny(username, "\r\n") || strings.ContainsAny(token, "\r\n") {
		return errors.New("登录名或访问令牌含有换行")
	}
	payload := base64.StdEncoding.EncodeToString(
		[]byte("user=" + username + "\x01auth=Bearer " + token + "\x01\x01"))
	tag := c.nextTag()
	if err := c.writeLine(tag + " AUTHENTICATE XOAUTH2 " + payload); err != nil {
		return err
	}
	for {
		line, err := c.readLine()
		if err != nil {
			return err
		}
		if strings.HasPrefix(line, tag+" ") {
			status, text := statusOf(line)
			if status != "OK" {
				return &AuthError{Server: summarise(text)}
			}
			c.sendID(ctx)
			return nil
		}
		if strings.HasPrefix(line, "+") {
			// A continuation carries the provider's reason as base64 JSON.
			// An empty line finishes the exchange so the tagged NO arrives.
			if err := c.writeLine(""); err != nil {
				return err
			}
		}
	}
}

// sendID answers the ID command 163 and 126 require. A server that does not
// know ID answers BAD, which is fine and ignored.
func (c *Client) sendID(ctx context.Context) {
	host := strings.ToLower(c.host)
	if !strings.HasSuffix(host, "163.com") && !strings.HasSuffix(host, "126.com") &&
		!strings.HasSuffix(host, "yeah.net") {
		return
	}
	tag := c.nextTag()
	if err := c.writeLine(tag + ` ID ("name" "MyPaste Mail" "version" "1.0.0" "vendor" "MyPaste")`); err != nil {
		return
	}
	_, _, _ = c.readTagged(tag, "ID")
}

// Select opens a mailbox and returns its message count and UID validity.
func (c *Client) Select(ctx context.Context, mailbox string) (int, uint32, error) {
	tag := c.nextTag()
	if err := c.writeLine(tag + " SELECT " + quote(mailbox)); err != nil {
		return 0, 0, err
	}
	exists := 0
	var uidValidity uint32
	for {
		line, err := c.readLine()
		if err != nil {
			return 0, 0, err
		}
		upper := strings.ToUpper(line)
		if strings.HasPrefix(line, tag+" ") {
			status, text := statusOf(line)
			if status != "OK" {
				return 0, 0, &CommandError{Command: "SELECT", Status: status, Message: text}
			}
			return exists, uidValidity, nil
		}
		if strings.HasSuffix(upper, " EXISTS") {
			if count, err := strconv.Atoi(strings.Fields(line)[1]); err == nil {
				exists = count
			}
		}
		if strings.HasPrefix(upper, "* OK [UIDVALIDITY ") {
			rest := line[len("* OK [UIDVALIDITY "):]
			if end := strings.IndexByte(rest, ']'); end > 0 {
				value, _ := strconv.ParseUint(rest[:end], 10, 32)
				uidValidity = uint32(value)
			}
		}
	}
}

// SearchAll returns every UID in the selected mailbox, oldest first.
func (c *Client) SearchAll(ctx context.Context) ([]uint32, error) {
	tag := c.nextTag()
	if err := c.writeLine(tag + " UID SEARCH ALL"); err != nil {
		return nil, err
	}
	uids := []uint32{}
	for {
		line, err := c.readLine()
		if err != nil {
			return nil, err
		}
		upper := strings.ToUpper(line)
		if strings.HasPrefix(line, tag+" ") {
			status, text := statusOf(line)
			if status != "OK" {
				return nil, &CommandError{Command: "SEARCH", Status: status, Message: text}
			}
			return uids, nil
		}
		if strings.HasPrefix(upper, "* SEARCH") {
			for _, word := range strings.Fields(line[len("* SEARCH"):]) {
				value, err := strconv.ParseUint(word, 10, 32)
				if err == nil && value > 0 {
					uids = append(uids, uint32(value))
				}
			}
		}
	}
}

// SearchSince returns every UID from uid upwards, oldest first. It is what an
// incremental fetch asks after a cached window: the numbers only, so the
// answer stays small however long the mailbox has grown.
func (c *Client) SearchSince(ctx context.Context, uid uint32) ([]uint32, error) {
	tag := c.nextTag()
	if err := c.writeLine(fmt.Sprintf("%s UID SEARCH UID %d:*", tag, uid)); err != nil {
		return nil, err
	}
	uids := []uint32{}
	for {
		line, err := c.readLine()
		if err != nil {
			return nil, err
		}
		upper := strings.ToUpper(line)
		if strings.HasPrefix(line, tag+" ") {
			status, text := statusOf(line)
			if status != "OK" {
				return nil, &CommandError{Command: "SEARCH", Status: status, Message: text}
			}
			return uids, nil
		}
		if strings.HasPrefix(upper, "* SEARCH") {
			for _, word := range strings.Fields(line[len("* SEARCH"):]) {
				value, err := strconv.ParseUint(word, 10, 32)
				if err == nil && value >= uint64(uid) && value > 0 {
					uids = append(uids, uint32(value))
				}
			}
		}
	}
}

// Search returns the UIDs whose headers or body contain term, oldest first.
// The term is one quoted string, so spaces are part of it. UTF-8 is asked for
// explicitly: a Chinese term is not ASCII, and the server has to know how to
// read it. A server that refuses the charset is asked again without it.
func (c *Client) Search(ctx context.Context, term string) ([]uint32, error) {
	quoted := quoteSearchTerm(term)
	uids, err := c.search(ctx, "CHARSET UTF-8 TEXT "+quoted)
	if err == nil {
		return uids, nil
	}
	var command *CommandError
	if !errors.As(err, &command) {
		return nil, err
	}
	return c.search(ctx, "TEXT "+quoted)
}

func (c *Client) search(ctx context.Context, criteria string) ([]uint32, error) {
	tag := c.nextTag()
	if err := c.writeLine(tag + " UID SEARCH " + criteria); err != nil {
		return nil, err
	}
	uids := []uint32{}
	for {
		line, err := c.readLine()
		if err != nil {
			return nil, err
		}
		upper := strings.ToUpper(line)
		if strings.HasPrefix(line, tag+" ") {
			status, text := statusOf(line)
			if status != "OK" {
				return nil, &CommandError{Command: "SEARCH", Status: status, Message: text}
			}
			return uids, nil
		}
		if strings.HasPrefix(upper, "* SEARCH") {
			for _, word := range strings.Fields(line[len("* SEARCH"):]) {
				value, err := strconv.ParseUint(word, 10, 32)
				if err == nil && value > 0 {
					uids = append(uids, uint32(value))
				}
			}
		}
	}
}

// quoteSearchTerm wraps one search term as an IMAP quoted string. A backslash
// or quote inside it is escaped; control characters never reach here.
func quoteSearchTerm(term string) string {
	var quoted strings.Builder
	quoted.WriteByte('"')
	for _, r := range term {
		if r == '\\' || r == '"' {
			quoted.WriteByte('\\')
		}
		quoted.WriteRune(r)
	}
	quoted.WriteByte('"')
	return quoted.String()
}

// Record is one FETCH answer.
type Record struct {
	UID          uint32
	Flags        []string
	InternalDate time.Time
	Size         int
	Header       []byte
	Text         []byte
}

// Seen reports whether the server marked this message read.
func (r Record) Seen() bool {
	for _, flag := range r.Flags {
		if strings.EqualFold(flag, `\Seen`) {
			return true
		}
	}
	return false
}

// FetchSummaries reads the headers of the given UIDs and, when previewBytes is
// positive, the first bytes of each body for the list snippet.
func (c *Client) FetchSummaries(ctx context.Context, uids []uint32, previewBytes int) ([]Record, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	fields := "(FROM TO CC SUBJECT DATE MESSAGE-ID CONTENT-TYPE CONTENT-TRANSFER-ENCODING)"
	// One space between arguments: Gmail answers BAD "Could not parse command"
	// to a doubled space after RFC822.SIZE instead of ignoring it.
	sections := "BODY.PEEK[HEADER.FIELDS " + fields + "]"
	command := "UID FETCH " + uidSet(uids) + " (UID FLAGS INTERNALDATE RFC822.SIZE " + sections
	if previewBytes > 0 {
		command += fmt.Sprintf(" BODY.PEEK[TEXT]<0.%d>", previewBytes)
	}
	command += ")"
	return c.fetch(ctx, command, 512<<10)
}

// FetchFlags reads the flags of the given UIDs without touching header or
// body. A cached window is refreshed this way: a letter read on another
// device changes the unread count, and nothing else in the window has to be
// downloaded again.
func (c *Client) FetchFlags(ctx context.Context, uids []uint32) (map[uint32][]string, error) {
	flags := map[uint32][]string{}
	if len(uids) == 0 {
		return flags, nil
	}
	records, err := c.fetch(ctx, "UID FETCH "+uidSet(uids)+" (UID FLAGS)", 64<<10)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if record.UID > 0 {
			flags[record.UID] = record.Flags
		}
	}
	return flags, nil
}

// FetchMessage reads one message's header and the first limit bytes of its
// body. The page names the limit; the host's answer is bounded separately.
func (c *Client) FetchMessage(ctx context.Context, uid uint32, limit int) (Record, error) {
	if limit <= 0 || limit > maxTextFetch {
		limit = maxTextFetch
	}
	fields := "(FROM TO CC SUBJECT DATE MESSAGE-ID CONTENT-TYPE CONTENT-TRANSFER-ENCODING)"
	command := fmt.Sprintf(
		"UID FETCH %d (UID FLAGS INTERNALDATE RFC822.SIZE BODY.PEEK[HEADER.FIELDS %s] BODY.PEEK[TEXT]<0.%d>)",
		uid, fields, limit)
	records, err := c.fetch(ctx, command, MaxLiteral)
	if err != nil {
		return Record{}, err
	}
	if len(records) == 0 {
		return Record{}, errors.New("这封邮件已经不在了")
	}
	return records[0], nil
}

// StoreSeen sets or clears \Seen on one message.
func (c *Client) StoreSeen(ctx context.Context, uid uint32, seen bool) error {
	return c.StoreMany(ctx, []uint32{uid}, seen)
}

// StoreMany sets or clears \Seen on a set of messages in one round trip.
func (c *Client) StoreMany(ctx context.Context, uids []uint32, seen bool) error {
	if len(uids) == 0 {
		return errors.New("没有指定邮件")
	}
	operation := "-FLAGS.SILENT"
	if seen {
		operation = "+FLAGS.SILENT"
	}
	return c.simple(ctx, "STORE", fmt.Sprintf("UID STORE %s %s (\\Seen)", uidSet(sortedUIDs(uids)), operation))
}

// Mailbox is one entry of a LIST answer, spelled the way the server spells it:
// names travel in modified UTF-7 and are decoded only for display.
type Mailbox struct {
	Name  string
	Delim string
	Flags []string
}

// Mailboxes lists the account's mailboxes.
func (c *Client) Mailboxes(ctx context.Context) ([]Mailbox, error) {
	tag := c.nextTag()
	if err := c.writeLine(tag + ` LIST "" "*"`); err != nil {
		return nil, err
	}
	boxes := []Mailbox{}
	for {
		line, err := c.readLine()
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(line, tag+" ") {
			status, text := statusOf(line)
			if status != "OK" {
				return nil, &CommandError{Command: "LIST", Status: status, Message: text}
			}
			return boxes, nil
		}
		if !strings.HasPrefix(strings.ToUpper(line), "* LIST ") {
			continue
		}
		box, err := c.readMailbox(line[len("* LIST "):])
		if err != nil {
			return nil, err
		}
		boxes = append(boxes, box)
	}
}

// readMailbox parses the part of a LIST line after the command: flags, the
// hierarchy delimiter and the name. A name may arrive as a literal, which is
// read from the connection after its announcing line.
func (c *Client) readMailbox(rest string) (Mailbox, error) {
	rest = strings.TrimLeft(rest, " ")
	if !strings.HasPrefix(rest, "(") {
		return Mailbox{}, errors.New("服务器的邮箱清单无法解析")
	}
	end := strings.IndexByte(rest, ')')
	if end < 0 {
		return Mailbox{}, errors.New("服务器的邮箱清单无法解析")
	}
	flags := strings.Fields(rest[1:end])
	rest = strings.TrimLeft(rest[end+1:], " ")
	delim, rest, err := readAString(rest)
	if err != nil {
		return Mailbox{}, err
	}
	rest = strings.TrimLeft(rest, " ")
	name, err := c.readMailboxName(rest)
	if err != nil {
		return Mailbox{}, err
	}
	return Mailbox{Name: name, Delim: delim, Flags: flags}, nil
}

// readMailboxName reads a quoted name or a literal. The literal's bytes come
// after the line that announces its length, followed by a line ending.
func (c *Client) readMailboxName(rest string) (string, error) {
	if strings.HasPrefix(rest, "{") {
		end := strings.IndexByte(rest, '}')
		if end < 0 {
			return "", errors.New("服务器的邮箱清单无法解析")
		}
		size, err := strconv.Atoi(strings.TrimSuffix(rest[1:end], "+"))
		if err != nil || size < 0 || size > MaxLine {
			return "", errors.New("服务器的邮箱清单无法解析")
		}
		buf := make([]byte, size)
		c.conn.SetDeadline(time.Now().Add(c.timeout))
		if _, err := io.ReadFull(c.reader, buf); err != nil {
			return "", err
		}
		if _, err := c.readLine(); err != nil {
			return "", err
		}
		return string(buf), nil
	}
	name, _, err := readAString(rest)
	return name, err
}

// readAString reads one atom or quoted string, returning it and the rest of
// the line. NIL reads as the empty string.
func readAString(value string) (string, string, error) {
	if strings.HasPrefix(value, "NIL") {
		return "", value[3:], nil
	}
	if !strings.HasPrefix(value, `"`) {
		return "", value, errors.New("服务器的邮箱清单无法解析")
	}
	var out strings.Builder
	for index := 1; index < len(value); index++ {
		switch value[index] {
		case '\\':
			index++
			if index >= len(value) {
				return "", "", errors.New("服务器的邮箱清单无法解析")
			}
			out.WriteByte(value[index])
		case '"':
			return out.String(), value[index+1:], nil
		default:
			out.WriteByte(value[index])
		}
	}
	return "", "", errors.New("服务器的邮箱清单无法解析")
}

// Move moves the given messages out of the selected mailbox into another one.
// UID MOVE is one round trip where the server offers it; otherwise the letters
// are copied, the originals marked deleted and only those UIDs expunged, which
// needs UIDPLUS. A server with neither is refused: a bare EXPUNGE could take
// letters the person deleted elsewhere with it.
func (c *Client) Move(ctx context.Context, uids []uint32, mailbox string) error {
	if len(uids) == 0 {
		return errors.New("没有指定邮件")
	}
	if strings.TrimSpace(mailbox) == "" {
		return errors.New("没有指定要移动到哪里")
	}
	set := uidSet(sortedUIDs(uids))
	target := quote(mailbox)
	if c.caps["MOVE"] {
		return c.simple(ctx, "MOVE", fmt.Sprintf("UID MOVE %s %s", set, target))
	}
	if !c.caps["UIDPLUS"] {
		return errors.New("服务器不支持移动邮件：既没有 MOVE，也不能只清除移动过的那几封")
	}
	if err := c.simple(ctx, "COPY", fmt.Sprintf("UID COPY %s %s", set, target)); err != nil {
		return err
	}
	if err := c.simple(ctx, "STORE", fmt.Sprintf("UID STORE %s +FLAGS.SILENT (\\Deleted)", set)); err != nil {
		return err
	}
	return c.simple(ctx, "EXPUNGE", fmt.Sprintf("UID EXPUNGE %s", set))
}

// simple runs one tagged command that answers with nothing but a status.
func (c *Client) simple(ctx context.Context, command, line string) error {
	tag := c.nextTag()
	if err := c.writeLine(tag + " " + line); err != nil {
		return err
	}
	status, text, err := c.readTagged(tag, command)
	if err != nil {
		return err
	}
	if status != "OK" {
		return &CommandError{Command: command, Status: status, Message: text}
	}
	return nil
}

// Logout says goodbye and closes. A server that closes first is not an error.
func (c *Client) Logout() {
	if c.conn == nil {
		return
	}
	tag := c.nextTag()
	if err := c.writeLine(tag + " LOGOUT"); err == nil {
		_, _, _ = c.readTagged(tag, "LOGOUT")
	}
	c.conn.Close()
}

// --- conversation ---------------------------------------------------------

func (c *Client) nextTag() string {
	c.tag++
	return fmt.Sprintf("A%04d", c.tag)
}

func (c *Client) writeLine(line string) error {
	c.conn.SetDeadline(time.Now().Add(c.timeout))
	if _, err := c.writer.WriteString(line + "\r\n"); err != nil {
		return err
	}
	return c.writer.Flush()
}

func (c *Client) readLine() (string, error) {
	c.conn.SetDeadline(time.Now().Add(c.timeout))
	line, err := c.reader.ReadString('\n')
	if err != nil {
		if len(line) == 0 {
			return "", err
		}
		return "", err
	}
	if len(line) > MaxLine {
		return "", errors.New("服务器的一行响应过长")
	}
	line = strings.TrimSuffix(line, "\n")
	line = strings.TrimSuffix(line, "\r")
	return line, nil
}

// readTagged reads until the tag answers, returning the status word and the
// server's sentence after it.
func (c *Client) readTagged(tag, command string) (string, string, error) {
	var lastNO string
	for {
		line, err := c.readLine()
		if err != nil {
			return "", "", err
		}
		if strings.HasPrefix(line, tag+" ") {
			status, text := statusOf(line)
			if status != "OK" && text == "" {
				text = lastNO
			}
			return status, text, nil
		}
		upper := strings.ToUpper(line)
		if strings.HasPrefix(upper, "* NO") || strings.HasPrefix(upper, "* BAD") {
			lastNO = summarise(line)
		}
	}
}

func statusOf(line string) (string, string) {
	fields := strings.SplitN(line, " ", 3)
	if len(fields) < 2 {
		return "", ""
	}
	status := strings.ToUpper(fields[1])
	if len(fields) == 3 {
		return status, summarise(fields[2])
	}
	return status, ""
}

// summarise keeps a server sentence short, plain and free of control bytes.
func summarise(text string) string {
	text = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, text)
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) > 200 {
		text = string(runes[:200]) + "…"
	}
	return text
}

func quote(value string) string {
	replacer := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\r", " ", "\n", " ")
	return "\"" + replacer.Replace(value) + "\""
}

// sortedUIDs is a copy in ascending order: the page sends a selection in the
// order it was clicked, and a sorted set collapses runs into ranges.
func sortedUIDs(uids []uint32) []uint32 {
	ordered := append([]uint32(nil), uids...)
	sort.Slice(ordered, func(left, right int) bool { return ordered[left] < ordered[right] })
	return ordered
}

func uidSet(uids []uint32) string {
	var builder strings.Builder
	for index := 0; index < len(uids); {
		end := index
		for end+1 < len(uids) && uids[end+1] == uids[end]+1 {
			end++
		}
		if builder.Len() > 0 {
			builder.WriteByte(',')
		}
		if end == index {
			builder.WriteString(strconv.FormatUint(uint64(uids[index]), 10))
		} else {
			builder.WriteString(strconv.FormatUint(uint64(uids[index]), 10))
			builder.WriteByte(':')
			builder.WriteString(strconv.FormatUint(uint64(uids[end]), 10))
		}
		index = end + 1
	}
	return builder.String()
}

func (c *Client) applyContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return context.DeadlineExceeded
		}
		if remaining < c.timeout {
			c.timeout = remaining
		}
	}
	return nil
}

// --- FETCH parsing --------------------------------------------------------

func (c *Client) fetch(ctx context.Context, command string, literalLimit int) ([]Record, error) {
	if err := c.applyContext(ctx); err != nil {
		return nil, err
	}
	tag := c.nextTag()
	if err := c.writeLine(tag + " " + command); err != nil {
		return nil, err
	}
	var records []Record
	var lastNO string
	for {
		c.conn.SetDeadline(time.Now().Add(c.timeout))
		line, err := c.readLine()
		if err != nil {
			return nil, err
		}
		upper := strings.ToUpper(line)
		if strings.HasPrefix(line, tag+" ") {
			status, text := statusOf(line)
			if status != "OK" {
				if text == "" {
					text = lastNO
				}
				return nil, &CommandError{Command: "FETCH", Status: status, Message: text}
			}
			return records, nil
		}
		if strings.HasPrefix(upper, "* ") && strings.Contains(upper, " FETCH ") {
			record, err := c.parseFetch(line, literalLimit)
			if err != nil {
				return nil, err
			}
			records = append(records, record)
			continue
		}
		if strings.HasPrefix(upper, "* NO") || strings.HasPrefix(upper, "* BAD") {
			lastNO = summarise(line)
		}
	}
}

func (c *Client) parseFetch(line string, literalLimit int) (Record, error) {
	upper := strings.ToUpper(line)
	at := strings.Index(upper, "FETCH")
	if at < 0 {
		return Record{}, errors.New("服务器的 FETCH 响应无法理解")
	}
	parser := &fetchParser{client: c, buffer: line[at+len("FETCH"):], literalLimit: literalLimit}
	if err := parser.expect('('); err != nil {
		return Record{}, err
	}
	record := Record{}
	for {
		if err := parser.skipSpace(); err != nil {
			return Record{}, err
		}
		next, err := parser.current()
		if err != nil {
			return Record{}, err
		}
		if next == ')' {
			parser.pos++
			return record, nil
		}
		key, err := parser.atom()
		if err != nil {
			return Record{}, err
		}
		if err := parser.skipSpace(); err != nil {
			return Record{}, err
		}
		value, literal, err := parser.value()
		if err != nil {
			return Record{}, err
		}
		switch strings.ToUpper(key) {
		case "UID":
			record.UID, _ = parseUint32(value)
		case "FLAGS":
			record.Flags = strings.Fields(value)
		case "INTERNALDATE":
			record.InternalDate, _ = time.Parse("02-Jan-2006 15:04:05 -0700", value)
		case "RFC822.SIZE":
			record.Size, _ = strconv.Atoi(value)
		default:
			upperKey := strings.ToUpper(key)
			if strings.HasPrefix(upperKey, "BODY[HEADER") {
				record.Header = literal
			} else if strings.HasPrefix(upperKey, "BODY[TEXT") || upperKey == "BODY[]" {
				record.Text = literal
			}
		}
	}
}

func parseUint32(value string) (uint32, error) {
	parsed, err := strconv.ParseUint(value, 10, 32)
	return uint32(parsed), err
}

// fetchParser reads the tokens of one FETCH response, pulling more lines from
// the connection as literals and line ends demand.
type fetchParser struct {
	client       *Client
	buffer       string
	pos          int
	literalLimit int
}

func (p *fetchParser) fill() error {
	if p.pos < len(p.buffer) {
		return nil
	}
	line, err := p.client.readLine()
	if err != nil {
		return err
	}
	p.buffer = line
	p.pos = 0
	return nil
}

func (p *fetchParser) current() (byte, error) {
	if err := p.fill(); err != nil {
		return 0, err
	}
	return p.buffer[p.pos], nil
}

func (p *fetchParser) skipSpace() error {
	for {
		current, err := p.current()
		if err != nil {
			return err
		}
		if current != ' ' && current != '\t' {
			return nil
		}
		p.pos++
	}
}

func (p *fetchParser) expect(want byte) error {
	if err := p.skipSpace(); err != nil {
		return err
	}
	current, err := p.current()
	if err != nil {
		return err
	}
	if current != want {
		return fmt.Errorf("服务器的 FETCH 响应缺少 %q", string(want))
	}
	p.pos++
	return nil
}

// atom reads one bare token. Bracketed section text (BODY[HEADER.FIELDS (…)] )
// may contain spaces and parentheses, so they are consumed inside brackets.
func (p *fetchParser) atom() (string, error) {
	var builder strings.Builder
	depth := 0
	for {
		current, err := p.current()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return builder.String(), nil
			}
			return "", err
		}
		if depth == 0 {
			switch current {
			case ' ', '\t', ')', '(':
				return builder.String(), nil
			case '[':
				depth = 1
			}
		} else {
			switch current {
			case '[':
				depth++
			case ']':
				depth--
			}
		}
		builder.WriteByte(current)
		p.pos++
	}
}

// value reads one value and returns it with the literal bytes when the value
// was a literal (the message header or body).
func (p *fetchParser) value() (string, []byte, error) {
	current, err := p.current()
	if err != nil {
		return "", nil, err
	}
	switch current {
	case '(':
		p.pos++
		parts := []string{}
		for {
			if err := p.skipSpace(); err != nil {
				return "", nil, err
			}
			next, err := p.current()
			if err != nil {
				return "", nil, err
			}
			if next == ')' {
				p.pos++
				return strings.Join(parts, " "), nil, nil
			}
			word, err := p.atom()
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, word)
		}
	case '"':
		text, err := p.quoted()
		return text, nil, err
	case '{':
		return p.literal()
	default:
		word, err := p.atom()
		return word, nil, err
	}
}

func (p *fetchParser) quoted() (string, error) {
	p.pos++ // opening quote
	var builder strings.Builder
	for {
		current, err := p.current()
		if err != nil {
			return "", err
		}
		p.pos++
		if current == '\\' {
			escaped, err := p.current()
			if err != nil {
				return "", err
			}
			builder.WriteByte(escaped)
			p.pos++
			continue
		}
		if current == '"' {
			return builder.String(), nil
		}
		builder.WriteByte(current)
	}
}

func (p *fetchParser) literal() (string, []byte, error) {
	p.pos++ // '{'
	digits := strings.Builder{}
	for {
		current, err := p.current()
		if err != nil {
			return "", nil, err
		}
		p.pos++
		if current == '}' {
			break
		}
		if current < '0' || current > '9' {
			return "", nil, errors.New("服务器的字面量长度无效")
		}
		digits.WriteByte(current)
	}
	size, err := strconv.Atoi(digits.String())
	if err != nil || size < 0 {
		return "", nil, errors.New("服务器的字面量长度无效")
	}
	if size > MaxLiteral {
		return "", nil, errors.New("服务器返回的邮件内容过大")
	}
	// The literal begins after this line's CRLF. Anything left on the line is
	// a server that did not follow the grammar.
	if p.pos < len(p.buffer) {
		return "", nil, errors.New("服务器的字面量格式无效")
	}
	p.buffer = ""
	p.pos = 0
	if p.literalLimit > 0 && size > p.literalLimit {
		// A server may ignore the octet range, or send a header it was asked
		// to narrow (QQ answers BODY.PEEK[TEXT]<0.512> with the whole body).
		// The field is dropped rather than the batch: one oversized letter
		// must not hide every other one in the mailbox.
		p.client.conn.SetDeadline(time.Now().Add(p.client.timeout))
		if _, err := io.CopyN(io.Discard, p.client.reader, int64(size)); err != nil {
			return "", nil, err
		}
		return "", nil, nil
	}
	data := make([]byte, size)
	p.client.conn.SetDeadline(time.Now().Add(p.client.timeout))
	if _, err := io.ReadFull(p.client.reader, data); err != nil {
		return "", nil, err
	}
	return "", data, nil
}
