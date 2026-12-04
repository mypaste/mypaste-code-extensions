// Package oauth is the browser-login side of the mail reader: the OAuth 2.0
// authorization-code flow with PKCE over a loopback redirect, for the two
// providers whose IMAP accepts XOAUTH2 — Gmail and Outlook. Nothing here is
// reachable from the page; the page only learns whether an account is
// authorized, and the tokens live in the same private document as a password
// would.
//
// The flow is the one a desktop app uses: the runtime listens on a loopback
// port, opens the person's browser at the provider's consent page, and waits
// for the single redirect that carries an authorization code. No code is ever
// typed, nothing is proxied, and the only server spoken to beyond IMAP is the
// provider's own token endpoint.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Provider is one closed provider the browser flow knows. The endpoints and
// the scope are protocol constants; only the client ID is configuration.
type Provider struct {
	Label string
	// Authorize is the consent page; Token is where a code or a refresh token
	// is exchanged for an access token.
	Authorize string
	Token     string
	// Scope is what the provider must grant: IMAP access, plus a refresh
	// token where the provider makes it a separate scope.
	Scope string
	// RedirectHost is the loopback name the provider accepts in a redirect
	// URI. Google documents the IP literal; Microsoft documents localhost.
	RedirectHost string
	// Extra are fixed authorize-query parameters (offline access, prompt).
	Extra map[string]string
}

var providers = map[string]Provider{
	"gmail": {
		Label:        "Gmail",
		Authorize:    "https://accounts.google.com/o/oauth2/v2/auth",
		Token:        "https://oauth2.googleapis.com/token",
		Scope:        "https://mail.google.com/",
		RedirectHost: "127.0.0.1",
		Extra: map[string]string{
			"access_type":            "offline",
			"prompt":                 "consent",
			"include_granted_scopes": "true",
		},
	},
	"outlook": {
		Label:        "Outlook",
		Authorize:    "https://login.microsoftonline.com/common/oauth2/v2.0/authorize",
		Token:        "https://login.microsoftonline.com/common/oauth2/v2.0/token",
		Scope:        "https://outlook.office.com/IMAP.AccessAsUser.All offline_access",
		RedirectHost: "localhost",
		Extra: map[string]string{
			"prompt": "select_account",
		},
	},
}

// Supports reports whether one provider word may log in through the browser.
func Supports(provider string) bool {
	_, ok := providers[provider]
	return ok
}

// Label is the provider's name for messages, empty when it is not a
// browser-login provider.
func Label(provider string) string {
	return providers[provider].Label
}

func providerFor(provider string) (Provider, error) {
	known, ok := providers[provider]
	if !ok {
		return Provider{}, errors.New("这个邮箱服务商不支持浏览器登录")
	}
	return known, nil
}

// Tokens is what one finished flow (or refresh) yields. Refresh is empty when
// the provider did not issue a new one; the caller keeps the old value.
type Tokens struct {
	Refresh string
	Access  string
	Expiry  time.Time
}

// OpenError says the browser could not be started, and carries the address the
// person can open by hand.
type OpenError struct {
	URL string
	Err error
}

func (e *OpenError) Error() string {
	return "没能打开浏览器，请手动访问这个地址完成登录：" + e.URL
}

func (e *OpenError) Unwrap() error { return e.Err }

// ProviderError is the provider refusing the exchange or the refresh.
type ProviderError struct{ Message string }

func (e *ProviderError) Error() string { return e.Message }

const (
	// maxResponse bounds one token endpoint answer.
	maxResponse = 64 << 10
	// waiting is how long one browser login may take before the runtime gives
	// up and tells the page to start again.
	waiting = 5 * time.Minute
)

// ErrNoCallback says the browser never reached the loopback address in time.
// The login is not lost: the runtime keeps what Resume needs, and the address
// the browser ended on can finish it.
var ErrNoCallback = errors.New("没有等到浏览器的登录结果")

// httpClient is the test seam for the token endpoints.
var httpClient = &http.Client{Timeout: 20 * time.Second}

// Flow is one pending browser login: a loopback listener, the address that
// carries the code back, and the PKCE secret that finishes the exchange.
type Flow struct {
	// name is the provider word ("gmail", "outlook"), which is what Pending
	// stores and Resume looks up.
	name         string
	provider     Provider
	clientID     string
	clientSecret string
	listener     net.Listener
	redirectURI  string
	state        string
	verifier     string
	url          string
}

// URL is the consent page to open.
func (f *Flow) URL() string { return f.url }

// Close releases the loopback listener. Wait closes it too. A flow rebuilt by
// Resume has no listener and needs no closing.
func (f *Flow) Close() error {
	if f.listener == nil {
		return nil
	}
	return f.listener.Close()
}

// Pending is one started login without its listener: everything a later
// invocation needs to finish the exchange from the address the browser ended
// on. The state and the PKCE verifier belong to this login only; they live in
// the plugin's private storage and never reach the page.
type Pending struct {
	Provider    string `json:"provider"`
	ClientID    string `json:"clientId"`
	RedirectURI string `json:"redirectUri"`
	State       string `json:"state"`
	Verifier    string `json:"verifier"`
}

// Pending is the record a later invocation reads back to finish this login.
func (f *Flow) Pending() Pending {
	return Pending{
		Provider: f.name, ClientID: f.clientID,
		RedirectURI: f.redirectURI, State: f.state, Verifier: f.verifier,
	}
}

// Resume rebuilds a started login for the exchange. It has no listener: the
// browser is not coming back to this process — the person pastes the address
// it ended on, and Finish reads the code out of it.
func Resume(p Pending) (*Flow, error) {
	known, err := providerFor(p.Provider)
	if err != nil {
		return nil, err
	}
	if p.ClientID == "" || p.State == "" || p.Verifier == "" || p.RedirectURI == "" {
		return nil, errors.New("这次登录的记录不完整，请重新点一次「用浏览器登录」")
	}
	secret := ""
	if configured := Configured(p.Provider); configured.ClientID == p.ClientID {
		secret = configured.ClientSecret
	}
	flow := &Flow{
		name: p.Provider, provider: known, clientID: p.ClientID, clientSecret: secret,
		redirectURI: p.RedirectURI, state: p.State, verifier: p.Verifier,
	}
	flow.url = flow.authorizationURL()
	return flow, nil
}

// Start prepares one login for the provider. The client ID may come from the
// package's configuration or from the person's own app registration; a
// registration that also carries a client secret presents it only at the
// token endpoint, never in the consent address.
func Start(provider, clientID string) (*Flow, error) {
	known, err := providerFor(provider)
	if err != nil {
		return nil, err
	}
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return nil, errors.New("还没有 " + known.Label + " 的客户端 ID：在扩展的配置文件里填一个，或在这一栏贴上自己的")
	}
	secret := ""
	if configured := Configured(provider); configured.ClientID == clientID {
		secret = configured.ClientSecret
	}
	listener, err := netListen(known.RedirectHost)
	if err != nil {
		return nil, errors.New("无法在本地打开一个等待登录的端口")
	}
	port := listenerPort(listener)
	state, err := randomToken(24)
	if err != nil {
		listener.Close()
		return nil, err
	}
	verifier, err := randomToken(32)
	if err != nil {
		listener.Close()
		return nil, err
	}
	flow := &Flow{
		name: provider, provider: known, clientID: clientID, clientSecret: secret,
		listener:    listener,
		redirectURI: fmt.Sprintf("http://%s:%d/", known.RedirectHost, port),
		state:       state, verifier: verifier,
	}
	flow.url = flow.authorizationURL()
	return flow, nil
}

func (f *Flow) authorizationURL() string {
	query := url.Values{}
	query.Set("client_id", f.clientID)
	query.Set("response_type", "code")
	query.Set("redirect_uri", f.redirectURI)
	query.Set("scope", f.provider.Scope)
	query.Set("state", f.state)
	query.Set("code_challenge", challengeFor(f.verifier))
	query.Set("code_challenge_method", "S256")
	for key, value := range f.provider.Extra {
		query.Set(key, value)
	}
	return f.provider.Authorize + "?" + query.Encode()
}

// Wait serves the one redirect and exchanges its code. open is how the browser
// is started; a nil open leaves the person to open the URL themselves, which
// only tests do.
func (f *Flow) Wait(ctx context.Context, open func(string) error) (Tokens, error) {
	type answer struct{ code, failure, description string }
	answers := make(chan answer, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Get("state") != f.state {
			writePage(w, http.StatusBadRequest, "这次登录没有对上。请回到 MyPaste 重新开始。")
			return
		}
		select {
		case answers <- answer{
			code: query.Get("code"), failure: query.Get("error"),
			description: query.Get("error_description"),
		}:
		default:
		}
		if query.Get("error") != "" {
			writePage(w, http.StatusOK, "登录没有完成。请回到 MyPaste 看原因。")
			return
		}
		writePage(w, http.StatusOK, "登录完成，可以回到 MyPaste 了。")
	})
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(f.listener) }()
	defer server.Close()

	if open != nil {
		if err := open(f.url); err != nil {
			return Tokens{}, &OpenError{URL: f.url, Err: err}
		}
	}
	waitCtx, cancel := context.WithTimeout(ctx, waiting)
	defer cancel()
	select {
	case <-waitCtx.Done():
		return Tokens{}, ErrNoCallback
	case reply := <-answers:
		if reply.failure != "" {
			return Tokens{}, &ProviderError{Message: describeFailure(reply.failure, reply.description)}
		}
		if reply.code == "" {
			return Tokens{}, &ProviderError{Message: "服务商没有送回授权码"}
		}
		return f.exchange(waitCtx, reply.code)
	}
}

// Finish completes a login from the address the browser ended on: the one the
// person copies out of the address bar when the redirect cannot reach the
// loopback port (a proxy that swallows the address, or a login that outlived
// the call that started it). Only its state and code are read; neither is
// stored or echoed back.
func (f *Flow) Finish(ctx context.Context, pasted string) (Tokens, error) {
	query, err := callbackQuery(pasted)
	if err != nil {
		return Tokens{}, err
	}
	if state := query.Get("state"); state != "" && state != f.state {
		return Tokens{}, errors.New("这次登录没有对上。请回到 MyPaste 重新开始。")
	}
	if failure := query.Get("error"); failure != "" {
		return Tokens{}, &ProviderError{Message: describeFailure(failure, query.Get("error_description"))}
	}
	code := query.Get("code")
	if code == "" {
		return Tokens{}, &ProviderError{Message: "这个地址里没有授权码，请从浏览器地址栏整段复制"}
	}
	return f.exchange(ctx, code)
}

// callbackQuery reads the parameters out of a pasted callback address. People
// paste the whole address, sometimes only its query, and sometimes the bare
// code the consent page ended on; all three are accepted.
func callbackQuery(pasted string) (url.Values, error) {
	text := strings.TrimSpace(pasted)
	if text == "" {
		return nil, errors.New("还没有粘贴浏览器地址栏里的地址")
	}
	if strings.Contains(text, "://") {
		parsed, err := url.Parse(text)
		if err != nil {
			return nil, errors.New("这个地址无法解析，请从浏览器地址栏整段复制")
		}
		values := parsed.Query()
		if len(values) == 0 && parsed.Fragment != "" {
			values, _ = url.ParseQuery(parsed.Fragment)
		}
		return values, nil
	}
	if strings.Contains(text, "code=") {
		values, err := url.ParseQuery(text)
		if err != nil {
			return nil, errors.New("这个地址无法解析，请从浏览器地址栏整段复制")
		}
		return values, nil
	}
	if strings.ContainsAny(text, " \t\r\n") {
		return nil, errors.New("看起来不是登录后浏览器停下的地址，请整段复制地址栏里的内容")
	}
	return url.Values{"code": {text}}, nil
}

func (f *Flow) exchange(ctx context.Context, code string) (Tokens, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("client_id", f.clientID)
	form.Set("code_verifier", f.verifier)
	form.Set("redirect_uri", f.redirectURI)
	if f.clientSecret != "" {
		// Some providers accept only confidential clients at their token
		// endpoint even for a desktop registration; the secret is public
		// configuration, and PKCE stays the actual proof of the redirect.
		form.Set("client_secret", f.clientSecret)
	}
	return postToken(ctx, f.provider, form, false)
}

// Refresh trades a refresh token for a fresh access token. The provider may
// rotate the refresh token; the caller stores whatever comes back.
func Refresh(ctx context.Context, provider, clientID, refresh string) (Tokens, error) {
	known, err := providerFor(provider)
	if err != nil {
		return Tokens{}, err
	}
	if strings.TrimSpace(refresh) == "" {
		return Tokens{}, &ProviderError{Message: "这个邮箱还没有授权，请在设置里用浏览器登录一次"}
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refresh)
	form.Set("client_id", clientID)
	if configured := Configured(provider); configured.ClientID == clientID && configured.ClientSecret != "" {
		form.Set("client_secret", configured.ClientSecret)
	}
	return postToken(ctx, known, form, true)
}

type tokenAnswer struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int64  `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func postToken(ctx context.Context, provider Provider, form url.Values, refresh bool) (Tokens, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.Token,
		strings.NewReader(form.Encode()))
	if err != nil {
		return Tokens{}, &ProviderError{Message: "无法向 " + provider.Label + " 换取访问令牌"}
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	response, err := httpClient.Do(request)
	if err != nil {
		return Tokens{}, &ProviderError{Message: "连不上 " + provider.Label +
			" 的登录服务：" + err.Error()}
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponse))
	if err != nil {
		return Tokens{}, &ProviderError{Message: provider.Label + " 的登录服务没有回应完整的内容"}
	}
	var answer tokenAnswer
	if err := json.Unmarshal(raw, &answer); err != nil {
		return Tokens{}, &ProviderError{Message: provider.Label + " 的登录服务返回了无法读取的内容"}
	}
	if answer.Error != "" || response.StatusCode != http.StatusOK {
		if answer.Error == "" {
			return Tokens{}, &ProviderError{Message: fmt.Sprintf("%s 的登录服务返回了 %d",
				provider.Label, response.StatusCode)}
		}
		return Tokens{}, &ProviderError{Message: describeFailure(answer.Error, answer.ErrorDescription)}
	}
	if answer.AccessToken == "" {
		return Tokens{}, &ProviderError{Message: provider.Label + " 没有发回访问令牌"}
	}
	lifetime := time.Duration(answer.ExpiresIn) * time.Second
	if lifetime <= 0 {
		lifetime = time.Hour
	}
	tokens := Tokens{
		Refresh: answer.RefreshToken,
		Access:  answer.AccessToken,
		Expiry:  time.Now().Add(lifetime),
	}
	if refresh && tokens.Refresh == "" {
		tokens.Refresh = form.Get("refresh_token")
	}
	return tokens, nil
}

// describeFailure turns the provider's machine word into a sentence. The
// provider's own description follows when it has one, because it names the
// one fact the person has to change.
func describeFailure(code, description string) string {
	known := map[string]string{
		"access_denied":             "你在浏览器里取消了登录",
		"invalid_grant":             "授权已经失效，请重新登录一次",
		"invalid_client":            "客户端 ID 不被这个服务商接受",
		"unauthorized_client":       "这个客户端 ID 没有打开浏览器登录",
		"unsupported_response_type": "服务商不接受这种登录方式",
		"invalid_scope":             "这个客户端没有邮件读取的权限范围",
		"temporarily_unavailable":   "服务商暂时不可用，稍后再试",
	}
	message, ok := known[code]
	if !ok {
		message = "服务商没有完成授权（" + code + "）"
	}
	description = strings.TrimSpace(description)
	if description != "" && len(description) <= 200 {
		message += "：" + description
	}
	return message
}

// writePage answers the browser tab. It is the only page this package serves:
// a sentence, no scripts, no styles beyond the system's.
func writePage(w http.ResponseWriter, status int, sentence string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, "<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\">"+
		"<title>MyPaste</title></head><body style=\"font:16px/1.6 -apple-system,sans-serif;"+
		"margin:12vh auto;max-width:24em;color:#211e1a\"><p>"+escape(sentence)+"</p></body></html>")
}

func escape(value string) string {
	replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;",
		"\"", "&quot;", "'", "&#39;")
	return replacer.Replace(value)
}

// challengeFor is the S256 code challenge: base64url without padding of the
// SHA-256 of the verifier (RFC 7636 §4.2).
func challengeFor(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func randomToken(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return "", errors.New("无法生成登录用的随机串")
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

// netListen binds one loopback port. The provider decides the name in the
// redirect URI, so the listener uses the same name and family.
func netListen(host string) (net.Listener, error) {
	return net.Listen("tcp", net.JoinHostPort(host, "0"))
}

func listenerPort(listener net.Listener) int {
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return 0
	}
	return address.Port
}
