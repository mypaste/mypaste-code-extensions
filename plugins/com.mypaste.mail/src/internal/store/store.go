// Package store owns the three small documents this extension keeps in its
// private storage: accounts (including the app password), the reader's
// preferences, and the local marks the page keeps beside the server's flags.
//
// The boundary is the same for all three: the page sends JSON, this package
// validates it against a closed shape and bounded sizes, and only then does the
// runtime write it. A password never leaves this package again — the page reads
// an account view that says whether one is stored, never the value.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/translate"
)

const (
	// MaxAccounts bounds one machine's account list. Eight mailboxes is far
	// beyond what a settings page can show at once, and keeps the document
	// small enough for the host's storage item.
	MaxAccounts = 8
	// MaxPasswordBytes is the most an app password or authorization code may
	// carry. QQ and 163 issue 16-character codes; Gmail's are 16 letters.
	MaxPasswordBytes = 512
	// MaxLocalEntries bounds the read marks. A reader that keeps an entry for
	// every message it ever saw would grow without a ceiling.
	MaxLocalEntries = 5000
	// MaxLocalBytes bounds the local document the page saves.
	MaxLocalBytes = 128 << 10
	// MinLimit and MaxLimit bound one sync.
	MinLimit = 10
	MaxLimit = 100
	// DefaultSyncEvery is the interval a reader starts with, in minutes.
	DefaultSyncEvery = 15
	// DefaultSwitchChord opens the account picker. It is a page-level chord,
	// not a system shortcut: it only works while the panel has the keyboard.
	DefaultSwitchChord = "meta+p"
	// MaxTokenBytes bounds one OAuth token. Access tokens are around a
	// kilobyte; a refresh token from any of these providers is not longer.
	MaxTokenBytes = 8 << 10
	// MaxClientIDBytes bounds one app registration ID.
	MaxClientIDBytes = 200
)

// The two ways an account logs in. A password (app password or authorization
// code) is the default and the only way for QQ, 163, iCloud and a custom
// server; Gmail and Outlook may also use the browser.
const (
	AuthPassword = "password"
	AuthOAuth    = "oauth"
)

// Account is one stored mailbox. Password is written to storage and never
// projected to the page.
type Account struct {
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	Address  string `json:"address"`
	Provider string `json:"provider"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	// Auth is "password" or "oauth". Tokens exist only for oauth accounts;
	// they are written to storage and never projected to the page.
	Auth         string `json:"auth,omitempty"`
	ClientID     string `json:"clientId,omitempty"`
	RefreshToken string `json:"refreshToken,omitempty"`
	AccessToken  string `json:"accessToken,omitempty"`
	// AccessExpiry is a Unix second; the access token is refreshed before it.
	AccessExpiry int64  `json:"accessExpiry,omitempty"`
	AddedAt      string `json:"addedAt,omitempty"`
}

// AuthWord is the account's login kind, with the stored default spelled out.
func (a Account) AuthWord() string {
	if a.Auth == AuthOAuth {
		return AuthOAuth
	}
	return AuthPassword
}

// View is the account as the page sees it: no password, only the fact that one
// is stored.
type View struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Address     string `json:"address"`
	Provider    string `json:"provider"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	HasPassword bool   `json:"hasPassword"`
	// Auth and Authorized tell the page which sign-in the account uses and
	// whether the browser grant is still held; the tokens themselves never
	// leave private storage.
	Auth       string `json:"auth"`
	Authorized bool   `json:"authorized"`
	AddedAt    string `json:"addedAt,omitempty"`
}

// SyncIntervals are the only automatic fetch intervals, in minutes. Zero
// means the panel fetches only when the person asks (opening it, or R).
var SyncIntervals = []int{0, 5, 15, 30, 60}

// BodyCacheTerms are the only lifetimes a cached letter body may have, in
// days. Zero turns the cache off and clears what it held: a reader who does
// not want copies of their mail on disk keeps none.
var BodyCacheTerms = []int{0, 7, 30, 90, 365}

// DefaultBodyCacheDays is how long a read letter's body is kept when the
// person never changes it.
const DefaultBodyCacheDays = 30

// Prefs are the reader's choices.
type Prefs struct {
	Limit     int  `json:"limit"`
	MarkSeen  bool `json:"markSeen"`
	Preview   bool `json:"preview"`
	SyncEvery int  `json:"syncEvery"`
	// SwitchChord is the key chord that lists the other mailboxes, in the
	// canonical form NormalizeChord returns; empty means the shortcut is off.
	SwitchChord string `json:"switchChord"`
	// TranslateService is the preferred translation service; the other one
	// answers when it fails. Translation itself is asked for per letter from
	// the reader's toolbar, never applied in bulk.
	TranslateService string `json:"translateService"`
	// ActiveAccount is the mailbox the window opens with. The page writes the
	// id on every switch; one that no longer names an account is ignored and
	// the first mailbox is used instead.
	ActiveAccount string `json:"activeAccount"`
	// BodyCacheDays is how long a read letter's body is kept in private
	// storage, in days. Zero means no copy is kept.
	BodyCacheDays int `json:"bodyCacheDays"`
}

// Local holds the marks that belong to this machine, not to the server. Keys
// are "<account id>|<uid>".
type Local struct {
	Flagged map[string]bool  `json:"flagged"`
	Snoozed map[string]int64 `json:"snoozed"`
	// ReadAt remembers when this machine last saw a letter become read, in
	// milliseconds since the epoch. IMAP carries no read time, so this is the
	// only "when" there is: the click that marked a letter, or the sync that
	// first observed the server's flag. The page keeps it to the local day;
	// the runtime only bounds it and clears the keys of a removed mailbox.
	ReadAt map[string]int64 `json:"readAt"`
}

// DefaultPrefs is the reader before the person changes anything.
func DefaultPrefs() Prefs {
	return Prefs{Limit: 40, MarkSeen: true, Preview: true, SyncEvery: DefaultSyncEvery,
		SwitchChord: DefaultSwitchChord, TranslateService: translate.DefaultService,
		BodyCacheDays: DefaultBodyCacheDays}
}

// DefaultLocal is an empty set of marks.
func DefaultLocal() Local {
	return Local{
		Flagged: map[string]bool{}, Snoozed: map[string]int64{},
		ReadAt: map[string]int64{},
	}
}

// Key names one message in the local marks.
func Key(accountID string, uid uint32) string {
	return fmt.Sprintf("%s|%d", accountID, uid)
}

var (
	accountIDPattern = regexp.MustCompile(`^[a-f0-9]{12}$`)
	localKeyPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}\|[0-9]{1,12}$`)
	hostPattern      = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
)

var providers = map[string]bool{
	"gmail": true, "qq": true, "163": true,
	"outlook": true, "icloud": true, "custom": true,
}

// Provider returns the closed provider word for a stored account.
func Provider(word string) string {
	word = strings.ToLower(strings.TrimSpace(word))
	if providers[word] {
		return word
	}
	return "custom"
}

// AccountID is stable for one mailbox on one server, so editing an address in
// place keeps its local marks.
func AccountID(host, username string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(host)) + "\n" +
		strings.ToLower(strings.TrimSpace(username))))
	return hex.EncodeToString(sum[:6])
}

// NormalizeAccount validates one account and returns the stored form. An empty
// ID is assigned; an existing ID is kept.
func NormalizeAccount(account Account) (Account, error) {
	address, err := cleanAddress(account.Address)
	if err != nil {
		return Account{}, err
	}
	account.Address = address
	account.Name = strings.TrimSpace(account.Name)
	if utf8.RuneCountInString(account.Name) > 40 {
		return Account{}, errors.New("账户名称最多 40 个字")
	}
	if hasControl(account.Name) {
		return Account{}, errors.New("账户名称含有不可显示的字符")
	}
	host := strings.ToLower(strings.TrimSpace(account.Host))
	if len(host) == 0 || len(host) > 253 || !hostPattern.MatchString(host) {
		return Account{}, errors.New("服务器地址不像一个域名")
	}
	account.Host = host
	if account.Port == 0 {
		account.Port = 993
	}
	if account.Port < 1 || account.Port > 65535 {
		return Account{}, errors.New("端口必须在 1 到 65535 之间")
	}
	account.Username = strings.TrimSpace(account.Username)
	if account.Username == "" {
		account.Username = account.Address
	}
	if len(account.Username) > 254 || hasControl(account.Username) {
		return Account{}, errors.New("登录名过长或含有不可显示的字符")
	}
	account.Provider = Provider(account.Provider)
	switch strings.ToLower(strings.TrimSpace(account.Auth)) {
	case "", AuthPassword:
		account.Auth = AuthPassword
	case AuthOAuth:
		account.Auth = AuthOAuth
	default:
		return Account{}, errors.New("登录方式无法识别")
	}
	if account.Auth == AuthOAuth {
		if account.Provider != "gmail" && account.Provider != "outlook" {
			return Account{}, errors.New("只有 Gmail 和 Outlook 可以用浏览器登录，其他邮箱请用授权码")
		}
		// A browser grant replaces the password; the account document keeps
		// only the tokens.
		account.Password = ""
		account.ClientID = strings.TrimSpace(account.ClientID)
		if len(account.ClientID) > MaxClientIDBytes || hasControl(account.ClientID) {
			return Account{}, errors.New("客户端 ID 过长或含有不可显示的字符")
		}
		if len(account.RefreshToken) > MaxTokenBytes || len(account.AccessToken) > MaxTokenBytes {
			return Account{}, errors.New("授权令牌过长")
		}
	} else {
		// Going back to a password drops whatever grant was held.
		account.ClientID, account.RefreshToken = "", ""
		account.AccessToken, account.AccessExpiry = "", 0
		// Mail providers print an app password in groups of four and people
		// paste it the way it is shown. The spaces are typography, not part of
		// the code — Gmail rejects the spaced form — so they are dropped here
		// for every provider whose code has none. A custom server keeps its
		// password exactly as typed.
		if account.Provider != "custom" {
			account.Password = withoutSpaces(account.Password)
		}
		if len(account.Password) > MaxPasswordBytes || strings.Contains(account.Password, "\x00") {
			return Account{}, errors.New("授权码过长")
		}
	}
	if account.ID == "" {
		account.ID = AccountID(account.Host, account.Username)
	}
	if !accountIDPattern.MatchString(account.ID) {
		return Account{}, errors.New("账户 ID 无效")
	}
	return account, nil
}

// withoutSpaces drops the white space a pasted app password carries, half-width
// or full-width, so the code survives however it was copied.
func withoutSpaces(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, value)
}

func cleanAddress(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("请填写邮箱地址")
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil {
		return "", errors.New("邮箱地址无法识别")
	}
	address := parsed.Address
	if len(address) == 0 || len(address) > 254 || !strings.Contains(address, "@") {
		return "", errors.New("邮箱地址无法识别")
	}
	return address, nil
}

func hasControl(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// DecodeAccounts reads the stored list. A missing document is an empty list.
func DecodeAccounts(raw []byte) ([]Account, error) {
	if len(raw) == 0 {
		return []Account{}, nil
	}
	var accounts []Account
	if err := json.Unmarshal(raw, &accounts); err != nil {
		return nil, errors.New("账户数据无法读取")
	}
	if len(accounts) > MaxAccounts {
		return nil, fmt.Errorf("最多保存 %d 个邮箱", MaxAccounts)
	}
	for index, account := range accounts {
		normalized, err := NormalizeAccount(account)
		if err != nil {
			return nil, fmt.Errorf("第 %d 个邮箱无效：%w", index+1, err)
		}
		accounts[index] = normalized
	}
	return accounts, nil
}

// EncodeAccounts writes the stored list. Passwords are included: this is the
// only document that carries them, and it never leaves private storage.
func EncodeAccounts(accounts []Account) ([]byte, error) {
	if accounts == nil {
		accounts = []Account{}
	}
	return json.Marshal(accounts)
}

// Views projects accounts for the page.
func Views(accounts []Account) []View {
	views := make([]View, 0, len(accounts))
	for _, account := range accounts {
		views = append(views, View{
			ID: account.ID, Name: account.Name, Address: account.Address,
			Provider: account.Provider, Host: account.Host, Port: account.Port,
			Username: account.Username, HasPassword: account.Password != "",
			Auth: account.AuthWord(), Authorized: account.RefreshToken != "",
			AddedAt: account.AddedAt,
		})
	}
	return views
}

type prefsJSON struct {
	Limit            *int    `json:"limit"`
	MarkSeen         *bool   `json:"markSeen"`
	Preview          *bool   `json:"preview"`
	SyncEvery        *int    `json:"syncEvery"`
	SwitchChord      *string `json:"switchChord"`
	TranslateService *string `json:"translateService"`
	ActiveAccount    *string `json:"activeAccount"`
	BodyCacheDays    *int    `json:"bodyCacheDays"`
}

// DecodePrefs reads the stored preferences, applying defaults for keys a
// previous version did not write.
func DecodePrefs(raw []byte) (Prefs, error) {
	prefs := DefaultPrefs()
	if len(raw) == 0 {
		return prefs, nil
	}
	var decoded prefsJSON
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return Prefs{}, errors.New("读取偏好无法解析")
	}
	if decoded.Limit != nil {
		prefs.Limit = *decoded.Limit
	}
	if decoded.MarkSeen != nil {
		prefs.MarkSeen = *decoded.MarkSeen
	}
	if decoded.Preview != nil {
		prefs.Preview = *decoded.Preview
	}
	if decoded.SyncEvery != nil {
		prefs.SyncEvery = *decoded.SyncEvery
	}
	if decoded.SwitchChord != nil {
		prefs.SwitchChord = *decoded.SwitchChord
	}
	if decoded.TranslateService != nil {
		prefs.TranslateService = *decoded.TranslateService
	}
	if decoded.ActiveAccount != nil {
		prefs.ActiveAccount = *decoded.ActiveAccount
	}
	if decoded.BodyCacheDays != nil {
		prefs.BodyCacheDays = *decoded.BodyCacheDays
	}
	return NormalizePrefs(prefs)
}

// NormalizePrefs validates the page's preferences.
func NormalizePrefs(prefs Prefs) (Prefs, error) {
	if prefs.Limit < MinLimit || prefs.Limit > MaxLimit {
		return Prefs{}, fmt.Errorf("每次载入的封数必须在 %d 到 %d 之间", MinLimit, MaxLimit)
	}
	valid := false
	for _, every := range SyncIntervals {
		if prefs.SyncEvery == every {
			valid = true
			break
		}
	}
	if !valid {
		return Prefs{}, errors.New("自动收取的间隔只能是 0、5、15、30 或 60 分钟")
	}
	valid = false
	for _, days := range BodyCacheTerms {
		if prefs.BodyCacheDays == days {
			valid = true
			break
		}
	}
	if !valid {
		return Prefs{}, errors.New("正文缓存的期限只能是 0、7、30、90 或 365 天")
	}
	chord, err := NormalizeChord(prefs.SwitchChord)
	if err != nil {
		return Prefs{}, err
	}
	prefs.SwitchChord = chord
	prefs.TranslateService = translate.NormalizeService(prefs.TranslateService)
	// An id of another shape names no mailbox this runtime writes, so keep the
	// document clean rather than remembering something the boot cannot use.
	prefs.ActiveAccount = strings.TrimSpace(prefs.ActiveAccount)
	if !accountIDPattern.MatchString(prefs.ActiveAccount) {
		prefs.ActiveAccount = ""
	}
	return prefs, nil
}

// chordModifiers is the order a chord is written in, so the page and the
// stored document spell the same three keys the same way.
var chordModifiers = []string{"meta", "ctrl", "alt", "shift"}

// NormalizeChord checks a key chord and returns its canonical form: lower
// case, modifiers in one fixed order, the key last. An empty chord is the
// shortcut switched off. A chord needs a primary modifier (meta, ctrl or alt)
// so it can never shadow a plain key the reader types; shift alone is not
// enough.
func NormalizeChord(chord string) (string, error) {
	chord = strings.ToLower(strings.TrimSpace(chord))
	if chord == "" {
		return "", nil
	}
	parts := strings.Split(chord, "+")
	for index := range parts {
		parts[index] = strings.TrimSpace(parts[index])
	}
	if len(parts) < 2 || len(parts) > len(chordModifiers)+1 {
		return "", errors.New("快捷键需要至少一个修饰键和一个字母或数字")
	}
	key := parts[len(parts)-1]
	if len(key) != 1 || !((key >= "a" && key <= "z") || (key >= "0" && key <= "9")) {
		return "", errors.New("快捷键的最后一个键只能是字母或数字")
	}
	held := map[string]bool{}
	primary := false
	for _, part := range parts[:len(parts)-1] {
		known := false
		for _, modifier := range chordModifiers {
			if part == modifier {
				known = true
				break
			}
		}
		if !known {
			return "", errors.New("快捷键的修饰键只能是 Meta、Ctrl、Alt 或 Shift")
		}
		if held[part] {
			return "", errors.New("快捷键里的修饰键重复了")
		}
		held[part] = true
		if part != "shift" {
			primary = true
		}
	}
	if !primary {
		return "", errors.New("快捷键至少要有 Meta、Ctrl 或 Alt")
	}
	ordered := make([]string, 0, len(parts))
	for _, modifier := range chordModifiers {
		if held[modifier] {
			ordered = append(ordered, modifier)
		}
	}
	return strings.Join(append(ordered, key), "+"), nil
}

// EncodePrefs writes every key explicitly, so a later default change does not
// silently reinterpret a saved document.
func EncodePrefs(prefs Prefs) ([]byte, error) {
	return json.Marshal(map[string]any{
		"limit": prefs.Limit, "markSeen": prefs.MarkSeen, "preview": prefs.Preview,
		"syncEvery": prefs.SyncEvery, "switchChord": prefs.SwitchChord,
		"translateService": prefs.TranslateService,
		"activeAccount":    prefs.ActiveAccount,
		"bodyCacheDays":    prefs.BodyCacheDays,
	})
}

type localJSON struct {
	Flagged map[string]bool  `json:"flagged"`
	Snoozed map[string]int64 `json:"snoozed"`
	ReadAt  map[string]int64 `json:"readAt"`
}

// DecodeLocal reads the stored marks.
func DecodeLocal(raw []byte) (Local, error) {
	local := DefaultLocal()
	if len(raw) == 0 {
		return local, nil
	}
	var decoded localJSON
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return Local{}, errors.New("本地标记无法读取")
	}
	if decoded.Flagged != nil {
		local.Flagged = decoded.Flagged
	}
	if decoded.Snoozed != nil {
		local.Snoozed = decoded.Snoozed
	}
	if decoded.ReadAt != nil {
		local.ReadAt = decoded.ReadAt
	}
	return NormalizeLocal(local)
}

// NormalizeLocal validates and copies the page's marks.
func NormalizeLocal(local Local) (Local, error) {
	clean := DefaultLocal()
	if len(local.Flagged)+len(local.Snoozed)+len(local.ReadAt) > MaxLocalEntries {
		return Local{}, fmt.Errorf("本地标记最多 %d 条", MaxLocalEntries)
	}
	for key, value := range local.Flagged {
		if !validLocalKey(key) {
			return Local{}, errors.New("本地标记的键无效")
		}
		if value {
			clean.Flagged[key] = true
		}
	}
	for key, value := range local.Snoozed {
		if !validLocalKey(key) {
			return Local{}, errors.New("本地标记的键无效")
		}
		// Milliseconds since the epoch, bounded to years this reader can
		// plausibly be asked to wait for.
		if value < 1_000_000_000_000 || value > 4_000_000_000_000 {
			return Local{}, errors.New("稍后提醒的时间无效")
		}
		clean.Snoozed[key] = value
	}
	for key, value := range local.ReadAt {
		if !validLocalKey(key) {
			return Local{}, errors.New("本地标记的键无效")
		}
		// A read time is a past moment, but a clock that is a little ahead is
		// no reason to refuse the mark; the page prunes it at the local day.
		if value < 1_000_000_000_000 || value > 4_000_000_000_000 {
			return Local{}, errors.New("已读时间无效")
		}
		clean.ReadAt[key] = value
	}
	encoded, err := EncodeLocal(clean)
	if err != nil {
		return Local{}, err
	}
	if len(encoded) > MaxLocalBytes {
		return Local{}, errors.New("本地标记过多")
	}
	return clean, nil
}

func validLocalKey(key string) bool {
	if !localKeyPattern.MatchString(key) {
		return false
	}
	parts := strings.SplitN(key, "|", 2)
	if len(parts) != 2 || !accountIDPattern.MatchString(parts[0]) {
		return false
	}
	var uid uint64
	for _, r := range parts[1] {
		uid = uid*10 + uint64(r-'0')
		if uid > 4294967295 {
			return false
		}
	}
	return uid > 0
}

// EncodeLocal writes the three maps.
func EncodeLocal(local Local) ([]byte, error) {
	if local.Flagged == nil {
		local.Flagged = map[string]bool{}
	}
	if local.Snoozed == nil {
		local.Snoozed = map[string]int64{}
	}
	if local.ReadAt == nil {
		local.ReadAt = map[string]int64{}
	}
	return json.Marshal(local)
}
