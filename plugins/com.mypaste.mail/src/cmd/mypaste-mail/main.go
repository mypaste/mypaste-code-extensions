// Command mypaste-mail is the mail reader's runtime. The host starts it for one
// page call, writes one invocation line, answers the storage calls it makes,
// and reads one response line (PLUGINS.md §4). This binary owns the IMAP
// conversation, the account list (including the app passwords, which never
// travel back to the page) and the two small documents beside it. The page owns
// the reading surface and the local marks it sends back.
package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/classify"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/hook"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/imap"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/mailparse"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/oauth"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/store"
)

// Version is the extension version written into the package manifest.
const Version = "1.1.6"

const (
	commandRequest = "mail.call"
	accountsKey    = "accounts.json"
	prefsKey       = "prefs.json"
	localKey       = "local.json"
	// previewBytes is how much of a body the list fetch reads for its snippet.
	previewBytes = 2048
	// bodyLimit is how much of one body the reading pane may request.
	bodyLimit = 2 << 20
	// mailbox is the only mailbox this reader opens in this version.
	mailbox = "INBOX"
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
	SyncedAt string        `json:"syncedAt,omitempty"`
	Message  *bodyView     `json:"message,omitempty"`
	SavedID  string        `json:"savedId,omitempty"`
	Exists   int           `json:"exists,omitempty"`
	Error    *failure      `json:"error,omitempty"`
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
	repo := &repository{client: client}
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
	case "prefs.save":
		return repo.savePrefs(ctx, asked.Prefs)
	case "local.save":
		return repo.saveLocal(ctx, asked.Local)
	case "sync":
		return repo.sync(ctx, asked.ID)
	case "message":
		return repo.message(ctx, asked.ID, asked.UID)
	case "seen":
		if asked.Seen == nil {
			return answer{}, errors.New("没有说明要标为已读还是未读")
		}
		return repo.markSeen(ctx, asked.ID, asked.UID, *asked.Seen)
	default:
		return answer{}, errors.New("未知的操作")
	}
}

// --- repository -----------------------------------------------------------

type repository struct{ client *hook.Client }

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
		if raw, encodeErr := store.EncodeLocal(local); encodeErr == nil {
			_ = r.client.Write(ctx, localKey, raw)
		}
	}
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
func (r *repository) connect(ctx context.Context, account store.Account) (*imap.Client, int, error) {
	config := imap.Config{Host: account.Host, Port: account.Port, Username: account.Username}
	if account.AuthWord() == store.AuthOAuth {
		token, err := r.accessToken(ctx, account)
		if err != nil {
			return nil, 0, err
		}
		client, err := imap.Dial(ctx, config)
		if err != nil {
			return nil, 0, err
		}
		if err := client.AuthenticateXOAUTH2(ctx, account.Username, token); err != nil {
			client.Close()
			return nil, 0, err
		}
		return openInbox(ctx, client)
	}
	config.Password = account.Password
	client, err := imap.Dial(ctx, config)
	if err != nil {
		return nil, 0, err
	}
	if err := client.Login(ctx); err != nil {
		client.Close()
		return nil, 0, err
	}
	return openInbox(ctx, client)
}

func openInbox(ctx context.Context, client *imap.Client) (*imap.Client, int, error) {
	exists, _, err := client.Select(ctx, mailbox)
	if err != nil {
		client.Logout()
		return nil, 0, err
	}
	return client, exists, nil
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
	tokens, err := flow.Wait(ctx, oauth.Open)
	if err != nil {
		return answer{}, err
	}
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
	for index := range accounts {
		if accounts[index].ID == granted.ID {
			accounts[index] = granted
			break
		}
	}
	if err := r.saveAccounts(ctx, accounts); err != nil {
		return answer{}, err
	}
	// Use the grant the way a sync will, so the page can say the mailbox
	// answered instead of hoping it will.
	client, _, err := r.connect(ctx, granted)
	if err != nil {
		return answer{}, err
	}
	client.Logout()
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
	client, exists, err := repo.connect(ctx, normalized)
	if err != nil {
		return answer{}, err
	}
	client.Logout()
	return answer{OK: true, Exists: exists}, nil
}

func (r *repository) sync(ctx context.Context, id string) (answer, error) {
	account, err := r.find(ctx, id)
	if err != nil {
		return answer{}, err
	}
	prefs, err := r.prefs(ctx)
	if err != nil {
		return answer{}, err
	}
	client, exists, err := r.connect(ctx, account)
	if err != nil {
		return answer{}, err
	}
	defer client.Logout()
	uids, err := client.SearchAll(ctx)
	if err != nil {
		return answer{}, err
	}
	if len(uids) > prefs.Limit {
		uids = uids[len(uids)-prefs.Limit:]
	}
	preview := 0
	if prefs.Preview {
		preview = previewBytes
	}
	records, err := client.FetchSummaries(ctx, uids, preview)
	if err != nil {
		return answer{}, err
	}
	messages := make([]messageView, 0, len(records))
	for _, record := range records {
		header, err := mailparse.DecodeHeader(record.Header)
		if err != nil {
			header = mailparse.Header{Subject: "（邮件头无法读取）"}
		}
		date := header.Date
		if date.IsZero() {
			date = record.InternalDate
		}
		view := messageView{
			UID: record.UID, From: header.From, To: header.To,
			Subject: header.Subject, Size: record.Size, Seen: record.Seen(),
			Notice: classify.Notice(header.From, header.Subject),
		}
		if !date.IsZero() {
			view.Date = date.Format(time.RFC3339)
		}
		if prefs.Preview && len(record.Text) > 0 {
			view.Preview = mailparse.Preview(header.ContentType, header.Encoding, record.Text)
		}
		messages = append(messages, view)
	}
	sort.SliceStable(messages, func(left, right int) bool {
		leftDate, leftOK := parseDate(messages[left].Date)
		rightDate, rightOK := parseDate(messages[right].Date)
		if leftOK && rightOK && !leftDate.Equal(rightDate) {
			return leftDate.After(rightDate)
		}
		return messages[left].UID > messages[right].UID
	})
	return answer{
		OK: true, Messages: messages, Total: exists,
		SyncedAt: time.Now().UTC().Format(time.RFC3339),
	}, nil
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
	client, _, err := r.connect(ctx, account)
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
	body := mailparse.Extract(header.ContentType, header.Encoding, record.Text)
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
	return answer{OK: true, Message: &view}, nil
}

func (r *repository) markSeen(ctx context.Context, id string, uid uint32, seen bool) (answer, error) {
	if uid == 0 {
		return answer{}, errors.New("没有指定邮件")
	}
	account, err := r.find(ctx, id)
	if err != nil {
		return answer{}, err
	}
	client, _, err := r.connect(ctx, account)
	if err != nil {
		return answer{}, err
	}
	defer client.Logout()
	if err := client.StoreSeen(ctx, uid, seen); err != nil {
		return answer{}, err
	}
	return answer{OK: true}, nil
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
			"。用浏览器登录的邮箱请在设置里点「重新授权」；用授权码的，Gmail 请使用应用专用密码，" +
			"QQ / 163 请使用授权码，并在邮箱设置里开启 IMAP 后再试。"}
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
	return "无法连接 " + failure.Address + "：" + failure.Err.Error()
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
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", errors.New("无法编码结果")
	}
	return string(encoded), nil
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
