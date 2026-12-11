// Command mypaste-mail is the mail reader's runtime. The host starts it for one
// page call, writes one invocation line, answers the storage calls it makes,
// and reads one response line (PLUGINS.md §4). This binary owns the IMAP
// conversation, the account list (including the app passwords, which never
// travel back to the page) and the two small documents beside it. The page owns
// the reading surface and the local marks it sends back.
package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/classify"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/hook"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/imap"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/mailparse"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/oauth"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/store"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/translate"
)

// Version is the extension version written into the package manifest.
const Version = "1.6.0"

const (
	commandRequest = "mail.call"
	accountsKey    = "accounts.json"
	prefsKey       = "prefs.json"
	localKey       = "local.json"
	cacheKey       = "cache.json"
	// pendingKey holds one started browser login between its two calls. It
	// carries the state and PKCE verifier the exchange needs, never a code.
	pendingKey = "pending-auth.json"
	// pendingLife is how long a started login may wait to be finished: past it
	// the provider has expired the code anyway.
	pendingLife = 20 * time.Minute
	// previewBytes is how much of a body the list fetch reads for its snippet.
	previewBytes = 2048
	// bodyLimit is how much of one body the reading pane may request.
	bodyLimit = 2 << 20
	// mailbox is the only mailbox this reader opens in this version.
	mailbox = "INBOX"
	// searchPreviewBytes is the snippet a search row may carry. It is shorter
	// than a window's because one answer holds many mailboxes' hits.
	searchPreviewBytes = 512
	// searchPerMailbox bounds one mailbox's share of a search answer, and
	// searchTotal bounds the whole answer; both exist so a common word in a
	// large inbox cannot grow past the host's text ceiling.
	searchPerMailbox = 50
	searchTotal      = 200
)

// input is the text one invocation carries: the page's JSON request.
type input struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type invocation struct {
	ID        string `json:"id"`
	Method    string `json:"method"`
	CommandID string `json:"commandId"`
	Deadline  int64  `json:"deadlineUnixMs"`
	Input     *input `json:"input,omitempty"`
	// Settings are the declared non-secret settings the host attached to this
	// invocation (PLUGINS.md §4). Secrets never appear here: the host adds the
	// credential to the request itself (D-1177, D-1185).
	Settings map[string]any `json:"settings,omitempty"`
}

type failure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type result struct {
	Output string `json:"output,omitempty"`
}

type response struct {
	ID     string   `json:"id"`
	OK     bool     `json:"ok"`
	Result *result  `json:"result,omitempty"`
	Error  *failure `json:"error,omitempty"`
}

// accountInput is one account as the page edits it. Password is empty when the
// person left it alone.
type accountInput struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	Address  string `json:"address"`
	Provider string `json:"provider,omitempty"`
	Host     string `json:"host"`
	Port     int    `json:"port,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	// Auth is "password" (the default) or "oauth"; ClientID overrides the
	// package's own app registration for the browser login.
	Auth     string `json:"auth,omitempty"`
	ClientID string `json:"clientId,omitempty"`
}

type request struct {
	Action  string        `json:"action"`
	Account *accountInput `json:"account,omitempty"`
	ID      string        `json:"id,omitempty"`
	UID     uint32        `json:"uid,omitempty"`
	Seen    *bool         `json:"seen,omitempty"`
	Prefs   *store.Prefs  `json:"prefs,omitempty"`
	Local   *store.Local  `json:"local,omitempty"`
	// UIDs is the selected letters a batch action works on; Folder is the
	// mailbox a move puts them into, spelled as the server listed it.
	UIDs   []uint32 `json:"uids,omitempty"`
	Folder string   `json:"folder,omitempty"`
	// Callback is the address the browser ended on, pasted by the person to
	// finish a login whose redirect never reached this runtime.
	Callback string `json:"callback,omitempty"`
	// Text and Target belong to the translate action: one block of an open
	// letter and the language to render it into.
	Text   string `json:"text,omitempty"`
	Target string `json:"target,omitempty"`
	// Query is the search action's one term; Scope narrows it to one mailbox,
	// and is empty when the search covers every mailbox.
	Query string `json:"query,omitempty"`
	Scope string `json:"scope,omitempty"`
}

// searchView is one mailbox's answer to the search action: the newest letters
// its inbox returned for the term, or why it could not be asked. A mailbox
// with neither is left out of the answer.
type searchView struct {
	Account  string        `json:"account"`
	Name     string        `json:"name,omitempty"`
	Address  string        `json:"address"`
	Messages []messageView `json:"messages,omitempty"`
	Error    string        `json:"error,omitempty"`
}

type messageView struct {
	UID     uint32              `json:"uid"`
	From    mailparse.Address   `json:"from"`
	To      []mailparse.Address `json:"to,omitempty"`
	Subject string              `json:"subject"`
	Date    string              `json:"date,omitempty"`
	Size    int                 `json:"size,omitempty"`
	Seen    bool                `json:"seen"`
	Notice  bool                `json:"notice"`
	Preview string              `json:"preview,omitempty"`
}

// unreadView is one mailbox's contribution to the merged view: the mailbox's
// identity for the row label, and the letters its last window saw unread.
type unreadView struct {
	Account string `json:"account"`
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
	// Total is the inbox size the mailbox's last select reported, so the page
	// can show a mailbox's real size beside the window it was given.
	Total    int           `json:"total,omitempty"`
	Messages []messageView `json:"messages"`
}

type bodyView struct {
	UID     uint32              `json:"uid"`
	From    mailparse.Address   `json:"from"`
	To      []mailparse.Address `json:"to,omitempty"`
	Subject string              `json:"subject"`
	Date    string              `json:"date,omitempty"`
	Seen    bool                `json:"seen"`
	Body    mailparse.Body      `json:"body"`
	Note    string              `json:"note,omitempty"`
}

type answer struct {
	OK       bool          `json:"ok"`
	Version  string        `json:"version,omitempty"`
	Accounts []store.View  `json:"accounts,omitempty"`
	Prefs    *store.Prefs  `json:"prefs,omitempty"`
	Local    *store.Local  `json:"local,omitempty"`
	Messages []messageView `json:"messages,omitempty"`
	Total    int           `json:"total,omitempty"`
	// Unread is the merged view: every mailbox that has a cached window, each
	// with the letters that window saw without the seen flag. Mailboxes with
	// nothing unread are left out.
	Unread []unreadView `json:"unread,omitempty"`
	// Windows is every mailbox's whole cached window. 今天已读 filters it by
	// the page's local read times; the page keeps it typed and never sees a
	// path. Mailboxes that have never been synced are left out.
	Windows []unreadView `json:"windows,omitempty"`
	// Search is the search action's answer: each mailbox's newest hits, or the
	// mailbox's own failure. It never touches the cached windows.
	Search []searchView `json:"search,omitempty"`
	// Fetched counts the messages this sync downloaded: zero means the window
	// was already current and only flags moved. Skipped counts the older ones
	// of a burst too wide for the window; they stay on the server.
	Fetched  int    `json:"fetched,omitempty"`
	Skipped  int    `json:"skipped,omitempty"`
	SyncedAt string `json:"syncedAt,omitempty"`
	// Folders is the move menu's list; Moved counts the letters a move took
	// out of the inbox.
	Folders []folderView `json:"folders,omitempty"`
	Moved   int          `json:"moved,omitempty"`
	// AtEnd belongs to the older action: it reports that the window below the
	// cached list is empty, so the page can say the list has reached the end
	// instead of asking again.
	AtEnd bool `json:"atEnd,omitempty"`
	// Translation is the translate action's answer for one block.
	Translation string    `json:"translation,omitempty"`
	Source      string    `json:"source,omitempty"`
	Target      string    `json:"target,omitempty"`
	Service     string    `json:"service,omitempty"`
	Message     *bodyView `json:"message,omitempty"`
	// Cached marks a letter answered from the body cache instead of the
	// server; CachedAt is when that copy was read, in Unix seconds.
	Cached   bool     `json:"cached,omitempty"`
	CachedAt int64    `json:"cachedAt,omitempty"`
	SavedID  string   `json:"savedId,omitempty"`
	Exists   int      `json:"exists,omitempty"`
	Error    *failure `json:"error,omitempty"`
}

func main() {
	client := hook.NewClient(os.Stdin, os.Stdout)
	line, err := client.ReadRequestLine()
	if err != nil {
		os.Exit(1)
	}
	var call invocation
	if err := json.Unmarshal(line, &call); err != nil || call.ID == "" {
		os.Exit(1)
	}
	ctx, cancel := deadline(call.Deadline)
	defer cancel()
	output, runErr := run(ctx, client, call)
	if runErr != nil {
		write(client, response{ID: call.ID, OK: false,
			Error: &failure{Code: "runtime", Message: runErr.Error()}})
		return
	}
	write(client, response{ID: call.ID, OK: true, Result: &result{Output: output}})
}

func run(ctx context.Context, client *hook.Client, call invocation) (string, error) {
	if call.Method != "invoke" || call.CommandID != commandRequest {
		return "", errors.New("这个扩展只提供邮件页面使用的一个操作")
	}
	if call.Input == nil || call.Input.Type != "text/plain" || strings.TrimSpace(call.Input.Text) == "" {
		return "", errors.New("请求内容为空")
	}
	var asked request
	if err := json.Unmarshal([]byte(call.Input.Text), &asked); err != nil {
		return "", errors.New("请求内容无法解析")
	}
	repo := &repository{client: client, settings: call.Settings}
	reply, err := dispatch(ctx, repo, asked)
	if err != nil {
		return encode(answer{OK: false, Error: failureOf(err)})
	}
	return encode(reply)
}

func dispatch(ctx context.Context, repo *repository, asked request) (answer, error) {
	switch asked.Action {
	case "load":
		return repo.load(ctx)
	case "account.save":
		return repo.saveAccount(ctx, asked.Account)
	case "account.remove":
		return repo.removeAccount(ctx, asked.ID)
	case "account.test":
		return testAccount(ctx, repo, asked.Account)
	case "auth.begin":
		return repo.beginAuth(ctx, asked.ID)
	case "auth.finish":
		return repo.finishAuth(ctx, asked.ID, asked.Callback)
	case "prefs.save":
		return repo.savePrefs(ctx, asked.Prefs)
	case "local.save":
		return repo.saveLocal(ctx, asked.Local)
	case "sync":
		return repo.sync(ctx, asked.ID)
	case "older":
		return repo.older(ctx, asked.ID)
	case "unread":
		return repo.unread(ctx)
	case "windows":
		return repo.windows(ctx)
	case "search":
		return repo.search(ctx, asked.Query, asked.Scope)
	case "message":
		return repo.message(ctx, asked.ID, asked.UID)
	case "translate":
		return repo.translate(ctx, asked.Text, asked.Target)
	case "mark":
		if asked.Seen == nil {
			return answer{}, errors.New("没有说明要标为已读还是未读")
		}
		return repo.mark(ctx, asked.ID, asked.UIDs, *asked.Seen)
	case "folders":
		return repo.folders(ctx, asked.ID)
	case "move":
		return repo.move(ctx, asked.ID, asked.UIDs, asked.Folder)
	default:
		return answer{}, errors.New("未知的操作")
	}
}

// translate renders one block of an open letter into another language, for
// the reader's side-by-side view. The page asks once per block, and only when
// the person turned translation on for that letter from the toolbar, so one
// invocation stays inside the host's per-call budget: one preferences read
// plus the proxied requests one block needs. The preferred service comes from
// the preferences; the runtime falls back to the other built-in service when
// it fails.
func (r *repository) translate(ctx context.Context, text, target string) (answer, error) {
	prefs, err := r.prefs(ctx)
	if err != nil {
		return answer{}, err
	}
	if target == "" {
		target = translate.AutoTarget
	}
	result, err := translate.Block(
		ctx, r.client, text, target, prefs.TranslateService, r.settings)
	if err != nil {
		return answer{}, err
	}
	return answer{OK: true, Translation: result.Translation,
		Source: result.Source, Target: result.Target, Service: result.Service}, nil
}

// --- repository -----------------------------------------------------------

// repository is one invocation's view: the host proxy it speaks through, and
// the settings the host attached to this call.
type repository struct {
	client   *hook.Client
	settings map[string]any
}

func (r *repository) load(ctx context.Context) (answer, error) {
	accounts, err := r.accounts(ctx)
	if err != nil {
		return answer{}, err
	}
	prefs, err := r.prefs(ctx)
	if err != nil {
		return answer{}, err
	}
	local, err := r.local(ctx)
	if err != nil {
		return answer{}, err
	}
	return answer{
		OK: true, Version: Version, Accounts: store.Views(accounts),
		Prefs: &prefs, Local: &local,
	}, nil
}

func (r *repository) accounts(ctx context.Context) ([]store.Account, error) {
	raw, present, err := r.client.Read(ctx, accountsKey)
	if err != nil {
		return nil, errors.New("读取账户失败：" + err.Error())
	}
	if !present {
		return []store.Account{}, nil
	}
	accounts, err := store.DecodeAccounts(raw)
	if err != nil {
		return nil, err
	}
	return accounts, nil
}

func (r *repository) prefs(ctx context.Context) (store.Prefs, error) {
	raw, present, err := r.client.Read(ctx, prefsKey)
	if err != nil {
		return store.Prefs{}, errors.New("读取偏好失败：" + err.Error())
	}
	if !present {
		return store.DefaultPrefs(), nil
	}
	return store.DecodePrefs(raw)
}

func (r *repository) local(ctx context.Context) (store.Local, error) {
	raw, present, err := r.client.Read(ctx, localKey)
	if err != nil {
		return store.Local{}, errors.New("读取本地标记失败：" + err.Error())
	}
	if !present {
		return store.DefaultLocal(), nil
	}
	return store.DecodeLocal(raw)
}

func (r *repository) caches(ctx context.Context) (map[string]store.Cache, error) {
	raw, present, err := r.client.Read(ctx, cacheKey)
	if err != nil {
		return nil, errors.New("读取收取缓存失败：" + err.Error())
	}
	if !present {
		return map[string]store.Cache{}, nil
	}
	return store.DecodeCaches(raw)
}

func (r *repository) saveCaches(ctx context.Context, caches map[string]store.Cache) error {
	raw, err := store.EncodeCaches(caches)
	if err != nil {
		return err
	}
	return r.client.Write(ctx, cacheKey, raw)
}

func (r *repository) saveAccounts(ctx context.Context, accounts []store.Account) error {
	if len(accounts) > store.MaxAccounts {
		return fmt.Errorf("最多保存 %d 个邮箱", store.MaxAccounts)
	}
	raw, err := store.EncodeAccounts(accounts)
	if err != nil {
		return err
	}
	return r.client.Write(ctx, accountsKey, raw)
}

func (r *repository) saveAccount(ctx context.Context, input *accountInput) (answer, error) {
	if input == nil {
		return answer{}, errors.New("没有要保存的账户")
	}
	accounts, err := r.accounts(ctx)
	if err != nil {
		return answer{}, err
	}
	existing := -1
	for index, account := range accounts {
		if input.ID != "" && account.ID == input.ID {
			existing = index
			break
		}
	}
	candidate := store.Account{
		ID: input.ID, Name: input.Name, Address: input.Address,
		Provider: input.Provider, Host: input.Host, Port: input.Port,
		Username: input.Username, Password: input.Password,
		Auth: input.Auth, ClientID: input.ClientID,
	}
	browser := strings.ToLower(strings.TrimSpace(input.Auth)) == store.AuthOAuth
	if existing >= 0 {
		candidate.AddedAt = accounts[existing].AddedAt
		if candidate.Username == "" {
			candidate.Username = accounts[existing].Username
		}
		if browser {
			// An edit keeps the grant the person already gave this mailbox;
			// the next sync reuses it instead of asking again.
			candidate.RefreshToken = accounts[existing].RefreshToken
			candidate.AccessToken = accounts[existing].AccessToken
			candidate.AccessExpiry = accounts[existing].AccessExpiry
			candidate.Password = ""
		} else if candidate.Password == "" {
			candidate.Password = accounts[existing].Password
		}
	} else if !browser && candidate.Password == "" {
		// A browser account is saved before it is authorized: the page adds
		// it and then opens the consent page for it.
		return answer{}, errors.New("请填写邮箱授权码")
	}
	normalized, err := store.NormalizeAccount(candidate)
	if err != nil {
		return answer{}, err
	}
	if normalized.AddedAt == "" {
		normalized.AddedAt = time.Now().UTC().Format(time.RFC3339)
	}
	// An edit that moved the mailbox to another server gets a new stable ID;
	// the old entry must not be left behind as a second account.
	replaced := -1
	for index, account := range accounts {
		if account.ID == normalized.ID {
			replaced = index
			break
		}
	}
	switch {
	case existing >= 0 && replaced >= 0 && existing != replaced:
		accounts[existing] = normalized
		accounts = append(accounts[:replaced], accounts[replaced+1:]...)
	case existing >= 0:
		accounts[existing] = normalized
	case replaced >= 0:
		accounts[replaced] = normalized
	default:
		if len(accounts) >= store.MaxAccounts {
			return answer{}, fmt.Errorf("最多保存 %d 个邮箱", store.MaxAccounts)
		}
		accounts = append(accounts, normalized)
	}
	if err := r.saveAccounts(ctx, accounts); err != nil {
		return answer{}, err
	}
	return answer{OK: true, Accounts: store.Views(accounts), SavedID: normalized.ID}, nil
}

func (r *repository) removeAccount(ctx context.Context, id string) (answer, error) {
	accounts, err := r.accounts(ctx)
	if err != nil {
		return answer{}, err
	}
	kept := make([]store.Account, 0, len(accounts))
	found := false
	for _, account := range accounts {
		if account.ID == id {
			found = true
			continue
		}
		kept = append(kept, account)
	}
	if !found {
		return answer{}, errors.New("这个账户已经不在了")
	}
	if err := r.saveAccounts(ctx, kept); err != nil {
		return answer{}, err
	}
	local, err := r.local(ctx)
	if err == nil {
		prefix := id + "|"
		for key := range local.Flagged {
			if strings.HasPrefix(key, prefix) {
				delete(local.Flagged, key)
			}
		}
		for key := range local.Snoozed {
			if strings.HasPrefix(key, prefix) {
				delete(local.Snoozed, key)
			}
		}
		// The read times belong to the mailbox just as the flags do; a removed
		// account must not leave rows in 今天已读.
		for key := range local.ReadAt {
			if strings.HasPrefix(key, prefix) {
				delete(local.ReadAt, key)
			}
		}
		if raw, encodeErr := store.EncodeLocal(local); encodeErr == nil {
			_ = r.client.Write(ctx, localKey, raw)
		}
	}
	// The cached window belongs to the account too; removing the mailbox
	// removes the mail list it left behind, and the letters it had on disk.
	if caches, err := r.caches(ctx); err == nil {
		if _, found := caches[id]; found {
			delete(caches, id)
			_ = r.saveCaches(ctx, caches)
		}
	}
	purgeBodies(ctx, r.client, id)
	return answer{OK: true, Accounts: store.Views(kept)}, nil
}

func (r *repository) savePrefs(ctx context.Context, prefs *store.Prefs) (answer, error) {
	if prefs == nil {
		return answer{}, errors.New("没有要保存的偏好")
	}
	normalized, err := store.NormalizePrefs(*prefs)
	if err != nil {
		return answer{}, err
	}
	raw, err := store.EncodePrefs(normalized)
	if err != nil {
		return answer{}, err
	}
	if err := r.client.Write(ctx, prefsKey, raw); err != nil {
		return answer{}, errors.New("保存偏好失败：" + err.Error())
	}
	// The stored letters follow the lifetime just chosen: switched off they
	// are deleted, shortened they are trimmed, lengthened they stay.
	if normalized.BodyCacheDays == 0 {
		purgeBodies(ctx, r.client, "")
	} else if listed, err := r.client.List(ctx); err == nil {
		sweepBodies(ctx, r.client, bodyEntries(listed.Entries),
			bodyTTL(normalized.BodyCacheDays), time.Now())
	}
	return answer{OK: true, Prefs: &normalized}, nil
}

func (r *repository) saveLocal(ctx context.Context, local *store.Local) (answer, error) {
	if local == nil {
		return answer{}, errors.New("没有要保存的本地标记")
	}
	normalized, err := store.NormalizeLocal(*local)
	if err != nil {
		return answer{}, err
	}
	raw, err := store.EncodeLocal(normalized)
	if err != nil {
		return answer{}, err
	}
	if err := r.client.Write(ctx, localKey, raw); err != nil {
		return answer{}, errors.New("保存本地标记失败：" + err.Error())
	}
	return answer{OK: true, Local: &normalized}, nil
}

func (r *repository) find(ctx context.Context, id string) (store.Account, error) {
	if id == "" {
		return store.Account{}, errors.New("没有指定邮箱")
	}
	accounts, err := r.accounts(ctx)
	if err != nil {
		return store.Account{}, err
	}
	for _, account := range accounts {
		if account.ID == id {
			return account, nil
		}
	}
	return store.Account{}, errors.New("这个邮箱已经不在了，请在设置里重新添加")
}

// connect opens, logs in and opens the inbox. Callers close it. An account
// that signs in through the browser gets its access token here — refreshed and
// saved when it is about to expire — and never holds a password.
func (r *repository) connect(ctx context.Context, account store.Account) (*imap.Client, int, uint32, error) {
	config := imap.Config{Host: account.Host, Port: account.Port, Username: account.Username}
	if account.AuthWord() == store.AuthOAuth {
		token, err := r.accessToken(ctx, account)
		if err != nil {
			return nil, 0, 0, err
		}
		client, err := imap.Dial(ctx, config)
		if err != nil {
			return nil, 0, 0, err
		}
		if err := client.AuthenticateXOAUTH2(ctx, account.Username, token); err != nil {
			client.Close()
			return nil, 0, 0, err
		}
		return openInbox(ctx, client)
	}
	config.Password = account.Password
	client, err := imap.Dial(ctx, config)
	if err != nil {
		return nil, 0, 0, err
	}
	if err := client.Login(ctx); err != nil {
		client.Close()
		return nil, 0, 0, err
	}
	return openInbox(ctx, client)
}

// openInbox selects INBOX and reports what a cache check needs: how many
// messages the mailbox holds, and its UIDVALIDITY generation — a change there
// makes every cached UID mean something else.
func openInbox(ctx context.Context, client *imap.Client) (*imap.Client, int, uint32, error) {
	exists, uidValidity, err := client.Select(ctx, mailbox)
	if err != nil {
		client.Logout()
		return nil, 0, 0, err
	}
	return client, exists, uidValidity, nil
}

// accessToken returns a usable OAuth access token, refreshing one that is
// about to expire. A rotated refresh token is written back to the account
// document; failing to write it does not throw the new grant away.
func (r *repository) accessToken(ctx context.Context, account store.Account) (string, error) {
	if account.AccessToken != "" && time.Now().Unix()+60 < account.AccessExpiry {
		return account.AccessToken, nil
	}
	tokens, err := oauth.Refresh(ctx, account.Provider, clientIDFor(account), account.RefreshToken)
	if err != nil {
		return "", err
	}
	refreshed := account
	refreshed.AccessToken = tokens.Access
	refreshed.AccessExpiry = tokens.Expiry.Unix()
	if tokens.Refresh != "" {
		refreshed.RefreshToken = tokens.Refresh
	}
	r.remember(ctx, refreshed)
	return tokens.Access, nil
}

// remember writes one updated account back, leaving the others alone.
func (r *repository) remember(ctx context.Context, account store.Account) {
	accounts, err := r.accounts(ctx)
	if err != nil {
		return
	}
	for index := range accounts {
		if accounts[index].ID == account.ID {
			accounts[index] = account
			_ = r.saveAccounts(ctx, accounts)
			return
		}
	}
}

// clientIDFor is the app registration an account signs in with: the person's
// own when they pasted one, the package's otherwise.
func clientIDFor(account store.Account) string {
	if account.ClientID != "" {
		return account.ClientID
	}
	return oauth.ConfiguredClientID(account.Provider)
}

// pendingLogin is one browser login waiting for its redirect. The runtime
// serves one call per process, so the listener dies with the call that opened
// the browser: what remains here is what a later auth.finish needs to exchange
// the code the browser ended on. It never holds the code itself.
type pendingLogin struct {
	AccountID string        `json:"accountId"`
	Flow      oauth.Pending `json:"flow"`
	StartedAt int64         `json:"startedAtUnix"`
}

var errNoPending = errors.New("还没有正在进行的登录，请先点「用浏览器登录」")

func (r *repository) savePending(ctx context.Context, pending pendingLogin) error {
	raw, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	return r.client.Write(ctx, pendingKey, raw)
}

func (r *repository) pending(ctx context.Context) (pendingLogin, error) {
	raw, present, err := r.client.Read(ctx, pendingKey)
	if err != nil {
		return pendingLogin{}, errors.New("读取登录记录失败：" + err.Error())
	}
	if !present || len(raw) == 0 {
		return pendingLogin{}, errNoPending
	}
	var pending pendingLogin
	if err := json.Unmarshal(raw, &pending); err != nil {
		return pendingLogin{}, errNoPending
	}
	return pending, nil
}

// beginAuth runs one browser login for an account that uses the browser and
// keeps the grant. The page shows nothing of it but the account view.
func (r *repository) beginAuth(ctx context.Context, id string) (answer, error) {
	account, err := r.find(ctx, id)
	if err != nil {
		return answer{}, err
	}
	if account.AuthWord() != store.AuthOAuth {
		return answer{}, errors.New("这个邮箱是用授权码登录的，不需要浏览器授权")
	}
	flow, err := oauth.Start(account.Provider, clientIDFor(account))
	if err != nil {
		return answer{}, err
	}
	defer flow.Close()
	// Keep what finishing the exchange needs before the browser is opened: the
	// redirect may land on a port this call no longer holds, and the person can
	// finish the login by pasting the address the browser ended on.
	if err := r.savePending(ctx, pendingLogin{
		AccountID: account.ID, Flow: flow.Pending(), StartedAt: time.Now().Unix(),
	}); err != nil {
		return answer{}, err
	}
	tokens, err := flow.Wait(ctx, oauth.Open)
	if err != nil {
		if errors.Is(err, oauth.ErrNoCallback) {
			return answer{}, errors.New("浏览器的登录没有回到 MyPaste。把浏览器地址栏里的整段地址粘贴到下面，再点「完成登录」")
		}
		return answer{}, err
	}
	return r.keepGrant(ctx, account, tokens)
}

// finishAuth completes a login from the address the browser ended on, for the
// case where the redirect never reached the runtime that opened the browser.
func (r *repository) finishAuth(ctx context.Context, id, callback string) (answer, error) {
	pending, err := r.pending(ctx)
	if err != nil {
		return answer{}, err
	}
	if pending.AccountID != id {
		return answer{}, errNoPending
	}
	if time.Since(time.Unix(pending.StartedAt, 0)) > pendingLife {
		_ = r.client.Delete(ctx, pendingKey)
		return answer{}, errors.New("这次登录已经过期，请重新点一次「用浏览器登录」")
	}
	account, err := r.find(ctx, id)
	if err != nil {
		return answer{}, err
	}
	flow, err := oauth.Resume(pending.Flow)
	if err != nil {
		return answer{}, err
	}
	tokens, err := flow.Finish(ctx, callback)
	if err != nil {
		return answer{}, err
	}
	return r.keepGrant(ctx, account, tokens)
}

// keepGrant writes the grant an exchange returned into the account, clears the
// pending login, and uses the grant the way a sync will, so the page can say
// the mailbox answered instead of hoping it will.
func (r *repository) keepGrant(ctx context.Context, account store.Account, tokens oauth.Tokens) (answer, error) {
	if tokens.Refresh == "" {
		return answer{}, errors.New("服务商没有发回长期授权，请重新登录一次")
	}
	accounts, err := r.accounts(ctx)
	if err != nil {
		return answer{}, err
	}
	granted := account
	granted.RefreshToken = tokens.Refresh
	granted.AccessToken = tokens.Access
	granted.AccessExpiry = tokens.Expiry.Unix()
	// The grant is used before it is kept: a browser that was signed in to a
	// different mailbox hands back a token for that mailbox, Gmail refuses it
	// for this address, and storing it would leave the account retrying a
	// grant that can never work.
	client, _, _, err := r.connect(ctx, granted)
	if err != nil {
		_ = r.client.Delete(ctx, pendingKey)
		var authFailure *imap.AuthError
		if errors.As(err, &authFailure) {
			return answer{}, errors.New("浏览器登录回来了，但服务器不认这次授权（" +
				authFailure.Error() + "）。授权时浏览器里登录的必须就是 " +
				granted.Address + " 这个邮箱；请先用这个地址登录网页版邮箱（或开一个无痕窗口），再点一次「用浏览器登录」")
		}
		return answer{}, err
	}
	client.Logout()
	for index := range accounts {
		if accounts[index].ID == granted.ID {
			accounts[index] = granted
			break
		}
	}
	if err := r.saveAccounts(ctx, accounts); err != nil {
		return answer{}, err
	}
	_ = r.client.Delete(ctx, pendingKey)
	return answer{OK: true, Accounts: store.Views(accounts)}, nil
}

func testAccount(ctx context.Context, repo *repository, input *accountInput) (answer, error) {
	if input == nil {
		return answer{}, errors.New("没有要测试的账户")
	}
	candidate := store.Account{
		ID: input.ID, Name: input.Name, Address: input.Address,
		Provider: input.Provider, Host: input.Host, Port: input.Port,
		Username: input.Username, Password: input.Password,
		Auth: input.Auth, ClientID: input.ClientID,
	}
	var stored store.Account
	storedOK := false
	if input.ID != "" {
		if found, err := repo.find(ctx, input.ID); err == nil {
			stored, storedOK = found, true
		}
	}
	if candidate.AuthWord() == store.AuthOAuth {
		// A browser account has no password to test; the stored grant is what
		// a sync would use.
		if storedOK {
			candidate.RefreshToken, candidate.AccessToken = stored.RefreshToken, stored.AccessToken
			candidate.AccessExpiry = stored.AccessExpiry
			if candidate.ClientID == "" {
				candidate.ClientID = stored.ClientID
			}
		}
		if candidate.RefreshToken == "" {
			return answer{}, errors.New("这个邮箱还没有授权，请先用浏览器登录一次")
		}
	} else if candidate.Password == "" && storedOK {
		candidate.Password = stored.Password
	}
	if candidate.AuthWord() == store.AuthPassword && candidate.Password == "" {
		return answer{}, errors.New("请填写邮箱授权码")
	}
	normalized, err := store.NormalizeAccount(candidate)
	if err != nil {
		return answer{}, err
	}
	client, exists, _, err := repo.connect(ctx, normalized)
	if err != nil {
		return answer{}, err
	}
	client.Logout()
	return answer{OK: true, Exists: exists}, nil
}

// sync reconciles one account's window of the inbox with the server and
// answers with that window. Headers are downloaded only for messages that
// arrived since the last fetch; the rest keep what is cached and take the
// flags the server reports now, so read state still follows another device.
func (r *repository) sync(ctx context.Context, id string) (answer, error) {
	account, err := r.find(ctx, id)
	if err != nil {
		return answer{}, err
	}
	prefs, err := r.prefs(ctx)
	if err != nil {
		return answer{}, err
	}
	client, exists, uidValidity, err := r.connect(ctx, account)
	if err != nil {
		return answer{}, err
	}
	defer client.Logout()
	preview := 0
	if prefs.Preview {
		preview = previewBytes
	}
	caches, err := r.caches(ctx)
	if err != nil {
		return answer{}, err
	}
	cache := caches[account.ID]
	fetched, skipped := 0, 0
	reused := cache.UIDValidity == uidValidity && cache.High > 0 && len(cache.Messages) > 0
	if reused {
		cache, fetched, skipped, err = reconcile(ctx, client, cache, prefs.Limit, preview)
		if err != nil {
			return answer{}, err
		}
	}
	// An empty or short window means there is nothing cached to build on, or
	// the person raised the limit: read the newest page the plain way.
	if !reused || len(cache.Messages) < minInt(prefs.Limit, exists) {
		cache, fetched, err = fillWindow(ctx, client, cache, prefs.Limit, preview)
		if err != nil {
			return answer{}, err
		}
		// A plain page is the newest limit messages by definition; nothing was
		// jumped over inside it.
		skipped = 0
	}
	cache.UIDValidity = uidValidity
	cache.SyncedAt = time.Now().UTC().Format(time.RFC3339)
	// The inbox's size at this select is what the list band shows; keeping it
	// in the window lets the statistics page report a mailbox's real size
	// without asking the server again.
	cache.Total = exists
	caches[account.ID] = cache
	// A cache that cannot be written costs a full fetch next time; it is not
	// a reason to fail the fetch the person asked for.
	_ = r.saveCaches(ctx, caches)
	messages := make([]messageView, 0, len(cache.Messages))
	for _, entry := range cache.Messages {
		messages = append(messages, viewOf(entry))
	}
	return answer{
		OK: true, Messages: messages, Total: exists, Fetched: fetched,
		Skipped: skipped, SyncedAt: cache.SyncedAt,
	}, nil
}

// older extends one account's cached window downward for the list's
// scroll-to-load: it downloads the newest page of messages below the window's
// lowest UID and answers with the whole window, so the page can append the new
// rows. Flags are not refreshed here — sync owns that — and atEnd says the
// window below is empty, either because the mailbox has no older letter or
// because the cache has reached its ceiling.
func (r *repository) older(ctx context.Context, id string) (answer, error) {
	account, err := r.find(ctx, id)
	if err != nil {
		return answer{}, err
	}
	prefs, err := r.prefs(ctx)
	if err != nil {
		return answer{}, err
	}
	client, exists, uidValidity, err := r.connect(ctx, account)
	if err != nil {
		return answer{}, err
	}
	defer client.Logout()
	caches, err := r.caches(ctx)
	if err != nil {
		return answer{}, err
	}
	cache := caches[account.ID]
	if len(cache.Messages) == 0 || cache.UIDValidity != uidValidity {
		// UIDs below a window from another UIDVALIDITY mean other messages;
		// the page's refresh starts a fresh window instead.
		return answer{}, errors.New("收件箱已经变化，请先刷新再读更早的信件")
	}
	preview := 0
	if prefs.Preview {
		preview = previewBytes
	}
	cache, fetched, atEnd, err := olderWindow(ctx, client, cache, prefs.Limit, preview)
	if err != nil {
		return answer{}, err
	}
	if fetched > 0 {
		cache.Total = exists
		caches[account.ID] = cache
		// As in sync, a cache that cannot be written only costs a refetch.
		_ = r.saveCaches(ctx, caches)
	}
	messages := make([]messageView, 0, len(cache.Messages))
	for _, entry := range cache.Messages {
		messages = append(messages, viewOf(entry))
	}
	return answer{
		OK: true, Messages: messages, Total: exists,
		Fetched: fetched, AtEnd: atEnd,
	}, nil
}

// unread answers the merged view from the windows the last syncs left. It
// reads no server, so it costs one private-storage read and can be asked
// whenever the page needs the count; what it reports is what each mailbox's
// window knows, not a server-side unread total. A mailbox that has never been
// synced contributes nothing, and one with nothing unread is left out.
func (r *repository) unread(ctx context.Context) (answer, error) {
	accounts, err := r.accounts(ctx)
	if err != nil {
		return answer{}, err
	}
	caches, err := r.caches(ctx)
	if err != nil {
		return answer{}, err
	}
	return answer{OK: true, Unread: cacheViews(accounts, caches, func(entry store.Message) bool {
		return !entry.Seen
	})}, nil
}

// windows answers 今天已读 with every mailbox's whole cached window. The page
// owns the read times — they are local marks — so the runtime cannot do the
// filtering; it only hands over the letters the last sync left, without
// opening a connection. This answer is larger than the unread one, which is
// why it has an action of its own instead of riding along on every merged
// view.
func (r *repository) windows(ctx context.Context) (answer, error) {
	accounts, err := r.accounts(ctx)
	if err != nil {
		return answer{}, err
	}
	caches, err := r.caches(ctx)
	if err != nil {
		return answer{}, err
	}
	return answer{OK: true, Windows: cacheViews(accounts, caches, nil)}, nil
}

// cacheViews groups the cached windows by mailbox, keeping the letters keep
// accepts and leaving out a mailbox that contributes none.
func cacheViews(accounts []store.Account, caches map[string]store.Cache, keep func(store.Message) bool) []unreadView {
	views := make([]unreadView, 0, len(accounts))
	for _, account := range accounts {
		cache := caches[account.ID]
		messages := make([]messageView, 0, len(cache.Messages))
		for _, entry := range cache.Messages {
			if keep != nil && !keep(entry) {
				continue
			}
			messages = append(messages, viewOf(entry))
		}
		if len(messages) == 0 {
			continue
		}
		views = append(views, unreadView{
			Account: account.ID, Name: account.Name, Address: account.Address,
			Total: cache.Total, Messages: messages,
		})
	}
	return views
}

// search asks every mailbox's inbox — or the one the page narrowed it to —
// for one term and answers each mailbox's newest hits. Nothing is written to
// the cached windows: these letters may be older than the window or outside
// it, and the reader opens one at a time. A mailbox that fails is reported on
// its own row instead of taking the whole search down, so one signed-out
// mailbox cannot hide every other hit.
func (r *repository) search(ctx context.Context, raw, scope string) (answer, error) {
	query, err := cleanSearchTerm(raw)
	if err != nil {
		return answer{}, err
	}
	accounts, err := r.accounts(ctx)
	if err != nil {
		return answer{}, err
	}
	accounts = scopedAccounts(accounts, scope)
	prefs, err := r.prefs(ctx)
	if err != nil {
		return answer{}, err
	}
	preview := 0
	if prefs.Preview {
		preview = searchPreviewBytes
	}
	groups := make([]searchView, 0, len(accounts))
	left := searchTotal
	for _, account := range accounts {
		if left <= 0 {
			break
		}
		group := searchView{Account: account.ID, Name: account.Name, Address: account.Address}
		messages, err := searchAccount(ctx, r, account, query, preview, minInt(searchPerMailbox, left))
		if err != nil {
			group.Error = failureOf(err).Message
			groups = append(groups, group)
			continue
		}
		if len(messages) == 0 {
			continue
		}
		left -= len(messages)
		group.Messages = messages
		groups = append(groups, group)
	}
	return answer{OK: true, Search: groups}, nil
}

func searchAccount(ctx context.Context, r *repository, account store.Account, query string, preview, limit int) ([]messageView, error) {
	client, _, _, err := r.connect(ctx, account)
	if err != nil {
		return nil, err
	}
	defer client.Logout()
	return searchMailbox(ctx, client, query, preview, limit)
}

// searcher is the part of the IMAP client a search reads: the matching UIDs
// and the headers of the newest ones. *imap.Client is the only implementation.
type searcher interface {
	Search(ctx context.Context, term string) ([]uint32, error)
	FetchSummaries(ctx context.Context, uids []uint32, preview int) ([]imap.Record, error)
}

// searchMailbox reads the newest limit hits from one open inbox.
func searchMailbox(ctx context.Context, client searcher, query string, preview, limit int) ([]messageView, error) {
	uids, err := client.Search(ctx, query)
	if err != nil {
		return nil, err
	}
	if len(uids) > limit {
		uids = uids[len(uids)-limit:]
	}
	records, err := client.FetchSummaries(ctx, uids, preview)
	if err != nil {
		return nil, err
	}
	entries := make([]store.Message, 0, len(records))
	for _, record := range records {
		entries = append(entries, cacheEntry(record, preview))
	}
	sortEntries(entries)
	views := make([]messageView, 0, len(entries))
	for _, entry := range entries {
		views = append(views, viewOf(entry))
	}
	return views, nil
}

// scopedAccounts narrows a search to the mailbox the page picked. An unknown
// id asks nobody: the page only ever sends one from its own account list, and
// answering no mailbox is safer than quietly widening to all of them.
func scopedAccounts(accounts []store.Account, scope string) []store.Account {
	if scope == "" {
		return accounts
	}
	for _, account := range accounts {
		if account.ID == scope {
			return []store.Account{account}
		}
	}
	return nil
}

// cleanSearchTerm rejects a term the IMAP grammar cannot carry: an empty one,
// one longer than a query line should hold, or one with control characters.
// The runtime quotes what is left; the page never builds IMAP itself.
func cleanSearchTerm(raw string) (string, error) {
	query := strings.TrimSpace(raw)
	if query == "" {
		return "", errors.New("搜索内容为空")
	}
	if utf8.RuneCountInString(query) > 128 {
		return "", errors.New("搜索内容最多 128 个字")
	}
	for _, r := range query {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("搜索内容不能包含控制字符")
		}
	}
	return query, nil
}

// folder is the part of the IMAP client a fetch reads: what the server lists,
// the flags of the entries it keeps, and the headers of the ones that arrived.
// *imap.Client is the only implementation; the interface is what lets the
// incremental fold be tested without a socket.
type folder interface {
	SearchSince(ctx context.Context, uid uint32) ([]uint32, error)
	SearchAll(ctx context.Context) ([]uint32, error)
	FetchFlags(ctx context.Context, uids []uint32) (map[uint32][]string, error)
	FetchSummaries(ctx context.Context, uids []uint32, preview int) ([]imap.Record, error)
}

// reconcile folds the server's current view into a cached window: only the
// UIDs above the window's high mark are downloaded, the window's own flags are
// refreshed, and messages the server no longer lists are dropped. It answers
// how many it downloaded and how many of a burst too wide for the window it
// left on the server.
func reconcile(ctx context.Context, client folder, cache store.Cache, limit, preview int) (store.Cache, int, int, error) {
	low := cache.Messages[len(cache.Messages)-1].UID
	uids, err := client.SearchSince(ctx, low)
	if err != nil {
		return cache, 0, 0, err
	}
	present := make(map[uint32]bool, len(uids))
	fresh := make([]uint32, 0, len(uids))
	for _, uid := range uids {
		present[uid] = true
		if uid > cache.High {
			fresh = append(fresh, uid)
		}
	}
	kept := make([]store.Message, 0, len(cache.Messages))
	for _, message := range cache.Messages {
		if present[message.UID] {
			kept = append(kept, message)
		}
	}
	flags, err := client.FetchFlags(ctx, entryUIDs(kept))
	if err != nil {
		return cache, 0, 0, err
	}
	for index := range kept {
		if set, ok := flags[kept[index].UID]; ok {
			kept[index].Seen = seenFlag(set)
		}
	}
	// The configured limit bounds a quiet sync, not a burst: when a hundred
	// letters land between two fetches, the newest MaxLimit are read whole so
	// none of them is jumped over silently, and trimWindow then keeps every
	// unread one. Only a burst wider than MaxLimit leaves messages behind, and
	// those are counted in the answer so the page can say where they went.
	skipped := 0
	if len(fresh) > store.MaxLimit {
		skipped = len(fresh) - store.MaxLimit
		fresh = fresh[len(fresh)-store.MaxLimit:]
	}
	records, err := client.FetchSummaries(ctx, fresh, preview)
	if err != nil {
		return cache, 0, 0, err
	}
	entries := kept
	for _, record := range records {
		entries = append(entries, cacheEntry(record, preview))
	}
	window := store.Cache{UIDValidity: cache.UIDValidity, High: cache.High,
		Extra: cache.Extra, Messages: entries}
	if len(fresh) > 0 {
		window.High = fresh[len(fresh)-1]
	}
	// The floor keeps the window as deep as the person already scrolled it:
	// a sync after paging further down must not throw those pages away.
	trimmed, err := trimWindow(window, limit, limit+cache.Extra)
	if err != nil {
		return cache, 0, 0, err
	}
	return trimmed, len(records), skipped, nil
}

// fillWindow reads the newest limit messages from scratch. It is the first
// fetch of a mailbox and the answer whenever the cache cannot be trusted —
// a changed UIDVALIDITY, a window that lost messages, a raised limit.
func fillWindow(ctx context.Context, client folder, cache store.Cache, limit, preview int) (store.Cache, int, error) {
	uids, err := client.SearchAll(ctx)
	if err != nil {
		return cache, 0, err
	}
	if len(uids) > limit {
		uids = uids[len(uids)-limit:]
	}
	records, err := client.FetchSummaries(ctx, uids, preview)
	if err != nil {
		return cache, 0, err
	}
	entries := make([]store.Message, 0, len(records))
	for _, record := range records {
		entries = append(entries, cacheEntry(record, preview))
	}
	trimmed, err := trimWindow(store.Cache{UIDValidity: cache.UIDValidity, Messages: entries}, limit, 0)
	if err != nil {
		return cache, 0, err
	}
	return trimmed, len(records), nil
}

// olderWindow appends the newest page of messages below a cached window. The
// search is by UID, not by date: the server lists arrival order, and the
// window's deepest edge is its lowest UID. atEnd says this answer left nothing
// more to load — the mailbox has no lower UID, or the window already holds
// MaxCacheMessages.
func olderWindow(ctx context.Context, client folder, cache store.Cache, limit, preview int) (store.Cache, int, bool, error) {
	if len(cache.Messages) == 0 {
		return cache, 0, true, nil
	}
	low := cache.Messages[0].UID
	for _, entry := range cache.Messages[1:] {
		if entry.UID < low {
			low = entry.UID
		}
	}
	uids, err := client.SearchAll(ctx)
	if err != nil {
		return cache, 0, false, err
	}
	below := make([]uint32, 0, len(uids))
	for _, uid := range uids {
		if uid < low {
			below = append(below, uid)
		}
	}
	room := store.MaxCacheMessages - len(cache.Messages)
	if len(below) == 0 || room <= 0 {
		return cache, 0, true, nil
	}
	page := below
	if len(page) > limit {
		page = page[len(page)-limit:]
	}
	if len(page) > room {
		page = page[len(page)-room:]
	}
	records, err := client.FetchSummaries(ctx, page, preview)
	if err != nil {
		return cache, 0, false, err
	}
	entries := make([]store.Message, 0, len(cache.Messages)+len(records))
	entries = append(entries, cache.Messages...)
	for _, record := range records {
		entries = append(entries, cacheEntry(record, preview))
	}
	extra := cache.Extra + len(records)
	if extra > store.MaxCacheMessages {
		extra = store.MaxCacheMessages
	}
	window := store.Cache{UIDValidity: cache.UIDValidity, High: cache.High,
		Extra: extra, Messages: entries}
	// The page just loaded these rows; the trim only enforces the hard
	// ceiling, never the configured limit.
	trimmed, err := trimWindow(window, limit, len(entries))
	if err != nil {
		return cache, 0, false, err
	}
	more := len(below) > len(page)
	return trimmed, len(records), !more || len(trimmed.Messages) >= store.MaxCacheMessages, nil
}

// trimWindow bounds a window the way the page draws it: newest first, at most
// limit entries — and never fewer than the newest unread message needs. A
// burst of mail therefore stays in the list in full (up to MaxLimit) while it
// is unread, and the window settles back to the configured limit once it has
// been read. That is what keeps a hundred new letters from silently losing
// sixty of themselves the moment they are fetched. floor is how deep the
// cached window already went — the pages the person loaded by scrolling — and
// no trim may cut below it; MaxCacheMessages stays the hard ceiling.
func trimWindow(window store.Cache, limit, floor int) (store.Cache, error) {
	normalized, err := store.NormalizeCache(window)
	if err != nil {
		return store.Cache{}, err
	}
	sortEntries(normalized.Messages)
	keep := limit
	for index, entry := range normalized.Messages {
		if !entry.Seen && index+1 > keep {
			keep = index + 1
		}
	}
	if keep > store.MaxLimit {
		keep = store.MaxLimit
	}
	if floor > keep {
		keep = floor
	}
	if keep > store.MaxCacheMessages {
		keep = store.MaxCacheMessages
	}
	if len(normalized.Messages) > keep {
		normalized.Messages = normalized.Messages[:keep]
	}
	return normalized, nil
}

// cacheEntry turns one FETCH answer into the list entry the cache keeps.
func cacheEntry(record imap.Record, preview int) store.Message {
	header, err := mailparse.DecodeHeader(record.Header)
	if err != nil {
		header = mailparse.Header{Subject: "（邮件头无法读取）"}
	}
	date := header.Date
	if date.IsZero() {
		date = record.InternalDate
	}
	entry := store.Message{
		UID: record.UID, From: header.From.Name, Sender: header.From.Address,
		Subject: header.Subject, Size: record.Size, Seen: record.Seen(),
		Notice: classify.Notice(header.From, header.Subject),
	}
	if !date.IsZero() {
		entry.Date = date.Format(time.RFC3339)
	}
	if preview > 0 && len(record.Text) > 0 {
		entry.Preview = mailparse.Preview(header.ContentType, header.Encoding, record.Text)
	}
	return entry
}

// viewOf is the list shape the page reads.
func viewOf(entry store.Message) messageView {
	return messageView{
		UID: entry.UID, From: mailparse.Address{Name: entry.From, Address: entry.Sender},
		Subject: entry.Subject, Date: entry.Date, Size: entry.Size, Seen: entry.Seen,
		Notice: entry.Notice, Preview: entry.Preview,
	}
}

func sortEntries(entries []store.Message) {
	sort.SliceStable(entries, func(left, right int) bool {
		leftDate, leftOK := parseDate(entries[left].Date)
		rightDate, rightOK := parseDate(entries[right].Date)
		if leftOK && rightOK && !leftDate.Equal(rightDate) {
			return leftDate.After(rightDate)
		}
		return entries[left].UID > entries[right].UID
	})
}

func entryUIDs(entries []store.Message) []uint32 {
	uids := make([]uint32, 0, len(entries))
	for _, entry := range entries {
		uids = append(uids, entry.UID)
	}
	sort.Slice(uids, func(left, right int) bool { return uids[left] < uids[right] })
	return uids
}

func seenFlag(flags []string) bool {
	for _, flag := range flags {
		if strings.EqualFold(flag, `\Seen`) {
			return true
		}
	}
	return false
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func (r *repository) message(ctx context.Context, id string, uid uint32) (answer, error) {
	if uid == 0 {
		return answer{}, errors.New("没有指定邮件")
	}
	account, err := r.find(ctx, id)
	if err != nil {
		return answer{}, err
	}
	prefs, err := r.prefs(ctx)
	if err != nil {
		return answer{}, err
	}
	// A letter already read is answered from its copy when the lifetime and
	// the mailbox generation still match. The generation comes from the
	// cached window, because a UID from another generation names another
	// letter; with no window known the server is asked instead.
	if prefs.BodyCacheDays > 0 {
		if caches, err := r.caches(ctx); err == nil {
			if validity := caches[account.ID].UIDValidity; validity != 0 {
				if view, savedAt, ok := loadCachedBody(ctx, r.client, account.ID, uid,
					validity, bodyTTL(prefs.BodyCacheDays), time.Now()); ok {
					return answer{OK: true, Message: view, Cached: true, CachedAt: savedAt}, nil
				}
			}
		}
	}
	client, _, uidValidity, err := r.connect(ctx, account)
	if err != nil {
		return answer{}, err
	}
	defer client.Logout()
	record, err := client.FetchMessage(ctx, uid, bodyLimit)
	if err != nil {
		return answer{}, err
	}
	header, err := mailparse.DecodeHeader(record.Header)
	if err != nil {
		header = mailparse.Header{Subject: "（邮件头无法读取）"}
	}
	body := mailparse.ExtractDocument(header.ContentType, header.Encoding, record.Text)
	seen := record.Seen()
	if prefs.MarkSeen && !seen {
		if err := client.StoreSeen(ctx, uid, true); err == nil {
			seen = true
		}
	}
	date := header.Date
	if date.IsZero() {
		date = record.InternalDate
	}
	view := bodyView{
		UID: uid, From: header.From, To: header.To, Subject: header.Subject,
		Seen: seen, Body: body,
	}
	if !date.IsZero() {
		view.Date = date.Format(time.RFC3339)
	}
	if record.Size > bodyLimit {
		view.Note = fmt.Sprintf("这封邮件有 %.1f MB，这一版只读取了前 %d MB。",
			float64(record.Size)/(1<<20), bodyLimit>>20)
	}
	if strings.TrimSpace(body.Text) == "" && len(body.Blocks) == 0 {
		if view.Note == "" {
			view.Note = "这封邮件没有可显示的内容。"
		}
	}
	// The copy is best effort: a storage that refuses it only costs the next
	// open its shortcut, never this answer.
	if prefs.BodyCacheDays > 0 {
		_ = saveCachedBody(ctx, r.client, account.ID, uid, uidValidity, &view,
			bodyTTL(prefs.BodyCacheDays), time.Now())
	}
	return answer{OK: true, Message: &view}, nil
}

// mark sets or clears \Seen on a batch of letters in one IMAP round trip. A
// failed cache write does not undo what the server already accepted.
func (r *repository) mark(ctx context.Context, id string, uids []uint32, seen bool) (answer, error) {
	if len(uids) == 0 {
		return answer{}, errors.New("没有指定邮件")
	}
	if len(uids) > store.MaxCacheMessages {
		return answer{}, fmt.Errorf("一次最多标记 %d 封", store.MaxCacheMessages)
	}
	account, err := r.find(ctx, id)
	if err != nil {
		return answer{}, err
	}
	client, _, _, err := r.connect(ctx, account)
	if err != nil {
		return answer{}, err
	}
	defer client.Logout()
	if err := client.StoreMany(ctx, uids, seen); err != nil {
		return answer{}, err
	}
	if caches, err := r.caches(ctx); err == nil {
		if cache, ok := caches[account.ID]; ok {
			markCached(cache.Messages, uids, seen)
			caches[account.ID] = cache
			_ = r.saveCaches(ctx, caches)
		}
	}
	return answer{OK: true}, nil
}

// markCached keeps the window's flags in step with what the server accepted.
func markCached(messages []store.Message, uids []uint32, seen bool) {
	wanted := make(map[uint32]bool, len(uids))
	for _, uid := range uids {
		wanted[uid] = true
	}
	for index := range messages {
		if wanted[messages[index].UID] {
			messages[index].Seen = seen
		}
	}
}

// folderView is one row of the move menu: Name travels back unchanged, Label
// is what the person reads.
type folderView struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// folders lists where a letter can be moved. INBOX is where letters already
// are, and a \Noselect container cannot hold one, so neither is offered.
func (r *repository) folders(ctx context.Context, id string) (answer, error) {
	account, err := r.find(ctx, id)
	if err != nil {
		return answer{}, err
	}
	client, _, _, err := r.connect(ctx, account)
	if err != nil {
		return answer{}, err
	}
	defer client.Logout()
	boxes, err := client.Mailboxes(ctx)
	if err != nil {
		return answer{}, err
	}
	return answer{OK: true, Folders: folderViews(boxes)}, nil
}

// folderViews turns LIST entries into menu rows, special-use folders first.
// The page never sees a raw server name in its text: only the decoded label.
func folderViews(boxes []imap.Mailbox) []folderView {
	ranks := map[string]int{
		`\Sent`: 0, `\Drafts`: 1, `\Archive`: 2, `\Trash`: 3, `\Junk`: 4, `\All`: 5,
	}
	type ranked struct {
		view folderView
		rank int
	}
	rows := make([]ranked, 0, len(boxes))
	for _, box := range boxes {
		if hasMailboxFlag(box.Flags, `\Noselect`) || strings.EqualFold(box.Name, mailbox) {
			continue
		}
		label := imap.DecodeMailbox(box.Name)
		if box.Delim != "" {
			if cut := strings.LastIndex(label, box.Delim); cut >= 0 {
				label = label[cut+len(box.Delim):]
			}
		}
		rank := len(ranks)
		for flag, value := range ranks {
			if hasMailboxFlag(box.Flags, flag) && value < rank {
				rank = value
			}
		}
		rows = append(rows, ranked{view: folderView{Name: box.Name, Label: label}, rank: rank})
	}
	sort.SliceStable(rows, func(left, right int) bool {
		if rows[left].rank != rows[right].rank {
			return rows[left].rank < rows[right].rank
		}
		return rows[left].view.Label < rows[right].view.Label
	})
	views := make([]folderView, len(rows))
	for index, row := range rows {
		views[index] = row.view
	}
	return views
}

func hasMailboxFlag(flags []string, want string) bool {
	for _, flag := range flags {
		if strings.EqualFold(flag, want) {
			return true
		}
	}
	return false
}

// move takes a batch of letters out of the inbox. The cached window forgets
// them and gives their paging room back, so the list neither shows a row the
// server no longer has nor counts a page it can no longer load.
func (r *repository) move(ctx context.Context, id string, uids []uint32, folder string) (answer, error) {
	if len(uids) == 0 {
		return answer{}, errors.New("没有指定邮件")
	}
	if strings.TrimSpace(folder) == "" {
		return answer{}, errors.New("没有指定要移动到哪里")
	}
	account, err := r.find(ctx, id)
	if err != nil {
		return answer{}, err
	}
	client, _, _, err := r.connect(ctx, account)
	if err != nil {
		return answer{}, err
	}
	defer client.Logout()
	if err := client.Move(ctx, uids, folder); err != nil {
		return answer{}, err
	}
	if caches, err := r.caches(ctx); err == nil {
		if cache, ok := caches[account.ID]; ok {
			kept, removed := forgetCached(cache.Messages, uids)
			cache.Messages = kept
			cache.Extra -= removed
			if cache.Extra < 0 {
				cache.Extra = 0
			}
			caches[account.ID] = cache
			_ = r.saveCaches(ctx, caches)
		}
	}
	return answer{OK: true, Moved: len(uids)}, nil
}

// forgetCached drops the moved letters and reports how many left.
func forgetCached(messages []store.Message, uids []uint32) ([]store.Message, int) {
	gone := make(map[uint32]bool, len(uids))
	for _, uid := range uids {
		gone[uid] = true
	}
	kept := make([]store.Message, 0, len(messages))
	for _, message := range messages {
		if !gone[message.UID] {
			kept = append(kept, message)
		}
	}
	return kept, len(messages) - len(kept)
}

func parseDate(value string) (time.Time, bool) {
	if value == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339, value)
	return parsed, err == nil
}

// --- errors ---------------------------------------------------------------

func failureOf(err error) *failure {
	var openFailure *oauth.OpenError
	if errors.As(err, &openFailure) {
		// The page can only help if it knows the address.
		return &failure{Code: "browser", Message: openFailure.Error()}
	}
	var providerFailure *oauth.ProviderError
	if errors.As(err, &providerFailure) {
		return &failure{Code: "auth", Message: providerFailure.Error()}
	}
	var authFailure *imap.AuthError
	if errors.As(err, &authFailure) {
		return &failure{Code: "auth", Message: authFailure.Error() +
			"。用浏览器登录的邮箱：点「重新授权」，并且浏览器里要登录这个邮箱本身。" +
			"用授权码的：Gmail 用 16 位应用专用密码（粘贴时带空格也可以），" +
			"QQ / 163 用授权码，并先在邮箱设置里开启 IMAP。"}
	}
	var networkFailure *imap.NetworkError
	if errors.As(err, &networkFailure) {
		return &failure{Code: "network", Message: describeNetwork(networkFailure)}
	}
	var commandFailure *imap.CommandError
	if errors.As(err, &commandFailure) {
		return &failure{Code: "server", Message: "邮件服务器说：" + commandFailure.Error()}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return &failure{Code: "timeout", Message: "这次操作超时了，邮件服务器没有及时回应。"}
	}
	var dnsFailure *net.DNSError
	if errors.As(err, &dnsFailure) {
		return &failure{Code: "network", Message: "找不到服务器地址 " + dnsFailure.Name + "。"}
	}
	return &failure{Code: "runtime", Message: err.Error()}
}

func describeNetwork(failure *imap.NetworkError) string {
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var hostname x509.HostnameError
	if errors.As(failure.Err, &unknown) || errors.As(failure.Err, &invalid) ||
		errors.As(failure.Err, &hostname) {
		return "服务器证书无法验证，连接已停止：" + failure.Address
	}
	var timeout net.Error
	if errors.As(failure.Err, &timeout) && timeout.Timeout() {
		return "连接 " + failure.Address + " 超时，请检查网络或代理。"
	}
	var dnsFailure *net.DNSError
	if errors.As(failure.Err, &dnsFailure) {
		return "找不到服务器地址 " + dnsFailure.Name + "。"
	}
	if isClosedConnection(failure.Err) {
		return "连接 " + failure.Address + " 时被对端中断了" + attemptsWord(failure.Attempts) +
			"。代理或网络在建立连接时断开了，请检查代理规则后重试。"
	}
	return "无法连接 " + failure.Address + "：" + failure.Err.Error()
}

// isClosedConnection reports a peer that hung up before the IMAP conversation
// began — the shape a TUN or proxy route takes when it drops the handshake.
func isClosedConnection(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE)
}

// attemptsWord says how many tries a closed connection took, so the sentence
// does not read like a single unlucky dial.
func attemptsWord(attempts int) string {
	if attempts <= 1 {
		return ""
	}
	return "（试了 " + strconv.Itoa(attempts) + " 次）"
}

func deadline(ms int64) (context.Context, context.CancelFunc) {
	if ms <= 0 {
		return context.WithTimeout(context.Background(), 10*time.Minute)
	}
	limit := time.Until(time.UnixMilli(ms)) - 2*time.Second
	if limit < time.Second {
		limit = time.Second
	}
	return context.WithTimeout(context.Background(), limit)
}

func encode(value answer) (string, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	// A letter's document is its own markup; escaping every tag would inflate
	// it several times over and spend the host's answer room on escapes. JSON
	// is not an HTML context, so the encoder writes it as it is.
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", errors.New("无法编码结果")
	}
	return strings.TrimSuffix(buffer.String(), "\n"), nil
}

func write(client *hook.Client, payload response) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		os.Exit(1)
	}
	if err := client.WriteLine(encoded); err != nil {
		os.Exit(1)
	}
}
