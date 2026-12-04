// Package extract owns the recognition rules of the content-parse extension.
//
// The rules live here and nowhere else: the settings page, the dock preview
// surface and the card action all ask this package through the package's own
// internal commands, so one scan decides what gets highlighted, what a
// template extracts and what the quick action copies. The engine works on the
// text alone: it opens no file, reaches no network and keeps no state.
//
// Offsets are reported in UTF-16 code units, the unit the page's JavaScript
// string indexes use. A rule that matched a surrogate pair (an emoji before
// the value, say) would otherwise shift every mark after it.
package extract

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Match is one recognized span. Start and End are UTF-16 offsets into the
// scanned text, so the page can slice its own string with them.
type Match struct {
	RuleID string `json:"ruleId"`
	Name   string `json:"name"`
	Group  string `json:"group"`
	Color  string `json:"color"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
	Value  string `json:"value"`
}

// RuleMeta is what a page needs to draw one rule: its label, the group it
// belongs to and the style token its mark uses. The page owns the token
// values; the rule set owns which token a rule names.
type RuleMeta struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Group string `json:"group"`
	Color string `json:"color"`
}

// Group is one section of the page's result column.
type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ScanResult is one answer to the page, the quick action and the tests.
type ScanResult struct {
	Rules   []RuleMeta `json:"rules"`
	Groups  []Group    `json:"groups"`
	Matches []Match    `json:"matches"`
}

// The built-in groups, in the order the page shows them. Custom templates
// follow them, each one a group named after the template.
var builtinGroups = []Group{
	{ID: "contact", Name: "联系方式"},
	{ID: "address", Name: "地址"},
	{ID: "account", Name: "账号与身份"},
	{ID: "network", Name: "网络"},
	{ID: "time", Name: "日期与金额"},
	{ID: "code", Name: "验证码"},
}

// customGroupColor is the style token every custom-template mark uses.
const customGroupColor = "--c-custom"

// maxMatchesPerRule bounds one run so a pathological pattern or text cannot
// turn a keystroke into an unbounded answer. Its size is the page's business,
// not the protocol's.
const maxMatchesPerRule = 5000

// rule is one compiled recognition rule. accept receives the full match and
// the submatches and decides whether the candidate is real; it may trim the
// span (an address loses its leading colon) and may normalize the value (a
// phone number loses its separators).
type rule struct {
	meta    RuleMeta
	pattern *regexp.Regexp
	accept  func(s *scanner, match []int) (span []int, value string, ok bool)
}

// scanner carries the text one scan runs over, plus the per-rule accept
// helpers that need the characters around a match.
type scanner struct {
	text string
}

// Scan recognizes every value the built-in rules and the custom templates
// find, resolving overlaps the same way the page always has: earliest first,
// the longer candidate at one offset wins, then declaration order.
func Scan(text string, templates []Template) ScanResult {
	s := &scanner{text: text}
	compiled := builtinRules()
	metas := make([]RuleMeta, 0, len(compiled)+8)
	valid := make([]Template, 0, len(templates))
	for _, template := range templates {
		fields, err := compileTemplate(template)
		if err != nil {
			continue
		}
		valid = append(valid, template)
		for index, field := range fields {
			compiled = append(compiled, rule{
				meta: RuleMeta{
					ID:    templateFieldID(template.ID, index),
					Name:  field.Name,
					Group: template.ID,
					Color: customGroupColor,
				},
				pattern: field.pattern,
				accept:  field.accept,
			})
		}
	}
	groups := make([]Group, 0, len(builtinGroups)+len(valid))
	groups = append(groups, builtinGroups...)
	for _, template := range valid {
		groups = append(groups, Group{ID: template.ID, Name: template.Name})
	}
	for _, r := range compiled {
		metas = append(metas, r.meta)
	}

	type candidate struct {
		Match
		order int
	}
	found := make([]candidate, 0, 32)
	for order, r := range compiled {
		for _, match := range r.pattern.FindAllStringSubmatchIndex(text, maxMatchesPerRule) {
			if match[0] == match[1] {
				continue
			}
			span, value, ok := r.accept(s, match)
			if !ok {
				continue
			}
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			found = append(found, candidate{
				Match: Match{
					RuleID: r.meta.ID,
					Name:   r.meta.Name,
					Group:  r.meta.Group,
					Color:  r.meta.Color,
					Start:  span[0],
					End:    span[1],
					Value:  value,
				},
				order: order,
			})
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].Start != found[j].Start {
			return found[i].Start < found[j].Start
		}
		if found[i].End != found[j].End {
			return found[i].End > found[j].End
		}
		return found[i].order < found[j].order
	})
	matches := make([]Match, 0, len(found))
	cursor := -1
	for _, item := range found {
		if item.Start < cursor {
			continue
		}
		cursor = item.End
		matches = append(matches, item.Match)
	}
	return ScanResult{Rules: metas, Groups: groups, Matches: matches}
}

// byteSpan converts a byte span of the scanned text to UTF-16 offsets.
func (s *scanner) byteSpan(start, end int) []int {
	return []int{s.utf16Index(start), s.utf16Index(end)}
}

// utf16Index counts the UTF-16 code units in text[:offset].
func (s *scanner) utf16Index(offset int) int {
	units := 0
	for index := 0; index < offset && index < len(s.text); {
		r, size := utf8.DecodeRuneInString(s.text[index:])
		if r > 0xFFFF {
			units += 2
		} else {
			units++
		}
		index += size
	}
	return units
}

// runeBefore returns the rune ending right before byte offset, or 0 at the
// start of the text.
func (s *scanner) runeBefore(offset int) rune {
	if offset <= 0 {
		return 0
	}
	r, _ := utf8.DecodeLastRuneInString(s.text[:offset])
	return r
}

// runeAt returns the rune starting at byte offset, or 0 at the end.
func (s *scanner) runeAt(offset int) rune {
	if offset >= len(s.text) {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(s.text[offset:])
	return r
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

func isASCIISpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r', '\f', '\v', ' ', '　':
		return true
	}
	return false
}

func utf16Length(value string) int {
	return len(utf16.Encode([]rune(value)))
}

func digitsOf(value string) string {
	var builder strings.Builder
	for _, r := range value {
		if r >= '0' && r <= '9' {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

// --- validity helpers shared by the rules --------------------------------

var idWeights = [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}

const idCheck = "10X98765432"

func idChecksum(value string) bool {
	if len(value) != 18 {
		return false
	}
	sum := 0
	for index := 0; index < 17; index++ {
		sum += int(value[index]-'0') * idWeights[index]
	}
	return idCheck[sum%11] == value[17]
}

// IDCheckDigit returns the identity-number check character for its first 17
// digits. The page builds its sample with it, so the sample passes the same
// check a pasted number does without carrying anyone's real number.
func IDCheckDigit(base17 string) (string, bool) {
	if len(base17) != 17 {
		return "", false
	}
	for index := 0; index < 17; index++ {
		if !isDigit(rune(base17[index])) {
			return "", false
		}
	}
	sum := 0
	for index := 0; index < 17; index++ {
		sum += int(base17[index]-'0') * idWeights[index]
	}
	return string(idCheck[sum%11]), true
}

func luhn(digits string) bool {
	sum := 0
	doubled := false
	for index := len(digits) - 1; index >= 0; index-- {
		digit := int(digits[index] - '0')
		if doubled {
			digit *= 2
			if digit > 9 {
				digit -= 9
			}
		}
		sum += digit
		doubled = !doubled
	}
	return sum%10 == 0
}

// LuhnCheckDigit returns the check digit that makes base pass the Luhn test.
func LuhnCheckDigit(base string) string {
	for digit := 0; digit < 10; digit++ {
		if luhn(base + strconv.Itoa(digit)) {
			return strconv.Itoa(digit)
		}
	}
	return "0"
}

func validDate(year, month, day int) bool {
	if year < 1800 || year > 2200 {
		return false
	}
	if month < 1 || month > 12 || day < 1 {
		return false
	}
	days := [...]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	limit := days[month-1]
	if month == 2 && (year%4 == 0 && (year%100 != 0 || year%400 == 0)) {
		limit = 29
	}
	return day <= limit
}

// --- the built-in rules ---------------------------------------------------

const (
	provinces = "北京|天津|上海|重庆|河北|山西|辽宁|吉林|黑龙江|江苏|浙江|安徽|福建|江西|山东|河南|湖北|湖南|广东|海南|四川|贵州|云南|陕西|甘肃|青海|台湾|内蒙古|广西|西藏|宁夏|新疆|香港|澳门"
	// A Chinese address has no single grammar, so the pattern asks for the
	// shape most shipping addresses share: an optional province / city /
	// district chain followed by a street word and a house number. Each level
	// excludes the characters of the levels around it, so the match cannot
	// swallow a preceding sentence ending in 市 or 区.
	adminUnit   = `[^\s省市县区旗,，。;；:：、]`
	cityPart    = adminUnit + `{2,8}(?:市|自治州|地区|盟)`
	district    = adminUnit + `{2,8}(?:区|县|旗)`
	streetPart  = `[^\s,，。;；:：、0-9]{2,12}(?:街道|大道|路|街|巷|弄|胡同|镇|乡|村)`
	addressTail = `[0-9A-Za-z\-#\x{4e00}-\x{9fa5}]{0,30}`
	addressExpr = `(?:` + provinces + `)(?:省|市|自治区|特别行政区)?\s?` +
		`(?:` + cityPart + `\s?)?(?:` + district + `\s?)?` +
		streetPart + addressTail
)

var (
	streetWord = regexp.MustCompile(`(?:街道|大道|路|街|巷|弄|胡同|镇|乡|村)`)
	adminWord  = regexp.MustCompile(`(?:省|市|自治区|特别行政区|区|县|旗|镇|乡|村)`)
	houseWord  = regexp.MustCompile(`(?:号|栋|幢|座|单元|室|楼)|[0-9]`)
)

// builtinRules returns the rules in declaration order. The order settles which
// overlapping candidate survives.
func builtinRules() []rule {
	return []rule{
		{
			meta:    RuleMeta{ID: "mobile", Name: "手机号", Group: "contact", Color: "--c-mobile"},
			pattern: regexp.MustCompile(`(?:\+?86[\s-]?)?1[3-9](?:[\s-]?[0-9]){9}`),
			accept:  acceptMobile,
		},
		{
			meta:    RuleMeta{ID: "email", Name: "邮箱", Group: "contact", Color: "--c-email"},
			pattern: regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`),
			accept:  acceptEmail,
		},
		{
			meta:    RuleMeta{ID: "address", Name: "收货地址", Group: "address", Color: "--c-address"},
			pattern: regexp.MustCompile(addressExpr),
			accept:  acceptAddress,
		},
		{
			meta:    RuleMeta{ID: "idcard", Name: "身份证号", Group: "account", Color: "--c-idcard"},
			pattern: regexp.MustCompile(`[1-9][0-9]{5}(?:18|19|20)[0-9]{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12][0-9]|3[01])[0-9]{3}[0-9Xx]`),
			accept:  acceptIDCard,
		},
		{
			meta:    RuleMeta{ID: "bankcard", Name: "银行卡号", Group: "account", Color: "--c-bankcard"},
			pattern: regexp.MustCompile(`[0-9](?:[ -]?[0-9]){15,18}`),
			accept:  acceptBankCard,
		},
		{
			meta:    RuleMeta{ID: "url", Name: "链接", Group: "network", Color: "--c-url"},
			pattern: regexp.MustCompile(`https?://[^\s<>"'，。；、）】]+`),
			accept:  acceptURL,
		},
		{
			meta:    RuleMeta{ID: "ipv4", Name: "IPv4", Group: "network", Color: "--c-ipv4"},
			pattern: regexp.MustCompile(`(?:[0-9]{1,3}\.){3}[0-9]{1,3}`),
			accept:  acceptIPv4,
		},
		{
			meta:    RuleMeta{ID: "date", Name: "日期", Group: "time", Color: "--c-date"},
			pattern: regexp.MustCompile(`(?:19|20)[0-9]{2}(?:[-/.年])(?:1[0-2]|0?[1-9])(?:[-/.月])(?:3[01]|[12][0-9]|0?[1-9])日?(?:\s+(?:2[0-3]|[01]?[0-9]):[0-5][0-9](?::[0-5][0-9])?)?`),
			accept:  acceptDate,
		},
		{
			meta:    RuleMeta{ID: "amount", Name: "金额", Group: "time", Color: "--c-amount"},
			pattern: regexp.MustCompile(`(?:US\$|USD|CNY|RMB|[¥￥$])\s?[0-9]{1,3}(?:,[0-9]{3})*(?:\.[0-9]{1,2})?|[0-9]{1,3}(?:,[0-9]{3})*(?:\.[0-9]{1,2})?\s?(?:元|块)`),
			accept:  acceptAmount,
		},
		{
			meta:    RuleMeta{ID: "code", Name: "验证码", Group: "code", Color: "--c-code"},
			pattern: regexp.MustCompile(`(?:验证码|校验码|确认码|动态码|动态密码|短信码|(?i:verification\s*code|security\s*code))[^\d\n]{0,12}?([0-9](?:[ -]?[0-9]){3,7})|([0-9](?:[ -]?[0-9]){3,7})[^\d\n]{0,6}?(?:是|为)?\s*(?:您的|你的)?\s*(?:验证码|校验码|确认码|动态码|动态密码)`),
			accept:  acceptCode,
		},
	}
}

func acceptMobile(s *scanner, match []int) ([]int, string, bool) {
	if isDigit(s.runeBefore(match[0])) || isDigit(s.runeAt(match[1])) {
		return nil, "", false
	}
	digits := digitsOf(s.text[match[0]:match[1]])
	switch {
	case len(digits) == 11:
		return s.byteSpan(match[0], match[1]), digits, true
	case len(digits) == 13 && strings.HasPrefix(digits, "86"):
		return s.byteSpan(match[0], match[1]), "+" + digits, true
	}
	return nil, "", false
}

func acceptEmail(s *scanner, match []int) ([]int, string, bool) {
	if r := s.runeBefore(match[0]); r != 0 && (isEmailChar(r) || r == '@') {
		return nil, "", false
	}
	if r := s.runeAt(match[1]); r != 0 && (isEmailChar(r) || r == '-') {
		return nil, "", false
	}
	value := s.text[match[0]:match[1]]
	at := strings.LastIndex(value, "@")
	if at <= 0 || at > 64 {
		return nil, "", false
	}
	domain := value[at+1:]
	if len(domain) > 253 {
		return nil, "", false
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return nil, "", false
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return nil, "", false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return nil, "", false
		}
	}
	return s.byteSpan(match[0], match[1]), value, true
}

func isEmailChar(r rune) bool {
	if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
		return true
	}
	return strings.ContainsRune("._%+-", r)
}

func acceptAddress(s *scanner, match []int) ([]int, string, bool) {
	raw := s.text[match[0]:match[1]]
	trimmed := strings.TrimLeftFunc(raw, func(r rune) bool {
		return isASCIISpace(r) || r == ':' || r == '：'
	})
	trimmed = strings.TrimRightFunc(trimmed, func(r rune) bool {
		return isASCIISpace(r) || r == ',' || r == '，' || r == '。' ||
			r == ';' || r == '；'
	})
	if utf16Length(trimmed) < 5 {
		return nil, "", false
	}
	if !streetWord.MatchString(trimmed) {
		return nil, "", false
	}
	admin := adminWord.MatchString(trimmed)
	number := houseWord.MatchString(trimmed)
	if !admin && !number {
		return nil, "", false
	}
	lead := len(raw) - len(trimmed)
	return s.byteSpan(match[0]+lead, match[0]+lead+len(trimmed)), trimmed, true
}

func acceptIDCard(s *scanner, match []int) ([]int, string, bool) {
	if isIDChar(s.runeBefore(match[0])) || isIDChar(s.runeAt(match[1])) {
		return nil, "", false
	}
	value := strings.ToUpper(s.text[match[0]:match[1]])
	if !idChecksum(value) {
		return nil, "", false
	}
	year, _ := strconv.Atoi(value[6:10])
	month, _ := strconv.Atoi(value[10:12])
	day, _ := strconv.Atoi(value[12:14])
	if !validDate(year, month, day) {
		return nil, "", false
	}
	return s.byteSpan(match[0], match[1]), value, true
}

func isIDChar(r rune) bool {
	return isDigit(r) || r == 'X' || r == 'x'
}

func acceptBankCard(s *scanner, match []int) ([]int, string, bool) {
	if isDigit(s.runeBefore(match[0])) || isDigit(s.runeAt(match[1])) {
		return nil, "", false
	}
	digits := digitsOf(s.text[match[0]:match[1]])
	if len(digits) < 16 || len(digits) > 19 || !luhn(digits) {
		return nil, "", false
	}
	return s.byteSpan(match[0], match[1]), digits, true
}

func acceptURL(s *scanner, match []int) ([]int, string, bool) {
	value := strings.TrimRight(s.text[match[0]:match[1]],
		".,;:!?)]}>\"'，。；、）】")
	if !strings.HasPrefix(value, "http://") && !strings.HasPrefix(value, "https://") {
		return nil, "", false
	}
	rest := value[strings.Index(value, "://")+3:]
	if rest == "" {
		return nil, "", false
	}
	if index := strings.IndexAny(rest, "/?#"); index == 0 {
		return nil, "", false
	} else if index > 0 {
		rest = rest[:index]
	}
	if strings.TrimSpace(rest) == "" {
		return nil, "", false
	}
	return s.byteSpan(match[0], match[0]+len(value)), value, true
}

func acceptIPv4(s *scanner, match []int) ([]int, string, bool) {
	before, after := s.runeBefore(match[0]), s.runeAt(match[1])
	if isDigit(before) || before == '.' || isDigit(after) || after == '.' {
		return nil, "", false
	}
	value := s.text[match[0]:match[1]]
	parts := strings.Split(value, ".")
	for _, part := range parts {
		if len(part) > 1 && part[0] == '0' {
			return nil, "", false
		}
		number, err := strconv.Atoi(part)
		if err != nil || number > 255 {
			return nil, "", false
		}
	}
	return s.byteSpan(match[0], match[1]), value, true
}

func acceptDate(s *scanner, match []int) ([]int, string, bool) {
	if isDigit(s.runeBefore(match[0])) || isDigit(s.runeAt(match[1])) {
		return nil, "", false
	}
	value := s.text[match[0]:match[1]]
	day := strings.Fields(value)[0]
	numbers := regexp.MustCompile(`[0-9]+`).FindAllString(day, -1)
	if len(numbers) < 3 {
		return nil, "", false
	}
	year, _ := strconv.Atoi(numbers[0])
	month, _ := strconv.Atoi(numbers[1])
	date, _ := strconv.Atoi(numbers[2])
	if !validDate(year, month, date) {
		return nil, "", false
	}
	return s.byteSpan(match[0], match[1]), value, true
}

func acceptAmount(s *scanner, match []int) ([]int, string, bool) {
	if isDigit(s.runeBefore(match[0])) || isDigit(s.runeAt(match[1])) {
		return nil, "", false
	}
	return s.byteSpan(match[0], match[1]), s.text[match[0]:match[1]], true
}

// acceptCode keeps the digits of a verification code that sits beside its
// keyword, and refuses anything that is part of a longer number: a phone
// number after 验证码 is not a code.
func acceptCode(s *scanner, match []int) ([]int, string, bool) {
	group := match[2:4]
	if group[0] < 0 {
		group = match[4:6]
	}
	if group[0] < 0 {
		return nil, "", false
	}
	if isDigit(s.runeBefore(group[0])) || isDigit(s.runeAt(group[1])) {
		return nil, "", false
	}
	digits := digitsOf(s.text[group[0]:group[1]])
	if len(digits) < 4 || len(digits) > 8 {
		return nil, "", false
	}
	return s.byteSpan(group[0], group[1]), digits, true
}
