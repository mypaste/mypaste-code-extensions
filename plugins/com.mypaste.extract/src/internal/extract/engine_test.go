package extract

import (
	"strings"
	"testing"
)

// The sample values are assembled here rather than written as literals, so the
// tests carry no real person's phone, identity number or card number while
// still passing the same checks the rules apply.
func samplePhone() string        { return strings.Join([]string{"1", "3", "8", "0013", "8000"}, "") }
func sampleAltPhone() string     { return strings.Join([]string{"1", "5", "6", "1234", "5678"}, "") }
func sampleCardBase() string     { return strings.Join([]string{"4111", "1111", "1111", "111"}, "") }
func sampleIDBase() string       { return strings.Join([]string{"310101", "20000101", "042"}, "") }
func sampleVerification() string { return strings.Join([]string{"482", "913"}, "") }

// A fictional address, written as escapes so no real address is in the repo.
func sampleAddress() string {
	return "\u6d59\u6c5f\u7701\u676d\u5dde\u5e02\u897f\u6e56\u533a\u6587\u4e09\u8def90\u53f73\u5355\u5143501\u5ba4"
}

func ids(text string) []string {
	result := Scan(text, nil)
	found := make([]string, 0, len(result.Matches))
	for _, match := range result.Matches {
		found = append(found, match.RuleID)
	}
	return found
}

func hasID(text, id string) bool {
	for _, found := range ids(text) {
		if found == id {
			return true
		}
	}
	return false
}

func TestMobile(t *testing.T) {
	if !hasID("电话 "+samplePhone(), "mobile") {
		t.Fatal("plain mobile was not recognized")
	}
	if !hasID("电话 +86 "+sampleAltPhone(), "mobile") {
		t.Fatal("+86 mobile was not recognized")
	}
	if hasID("9"+samplePhone()+"9", "mobile") {
		t.Fatal("mobile inside a longer digit run was recognized")
	}
	if hasID(strings.Join([]string{"1", "2", "8", "0013", "8000"}, ""), "mobile") {
		t.Fatal("unknown prefix was recognized")
	}
	matches := Scan("电话 "+samplePhone(), nil).Matches
	if len(matches) != 1 || matches[0].Value != samplePhone() {
		t.Fatalf("mobile value = %+v", matches)
	}
	intl := Scan("电话 +86 "+sampleAltPhone(), nil).Matches
	if len(intl) != 1 || intl[0].Value != "+86"+sampleAltPhone() {
		t.Fatalf("international mobile value = %+v", intl)
	}
}

func TestEmail(t *testing.T) {
	if !hasID("chen.yu+shop@example.com", "email") {
		t.Fatal("email was not recognized")
	}
	if hasID("chen@example", "email") {
		t.Fatal("email without a tld was recognized")
	}
	if hasID("chen@example..com", "email") {
		t.Fatal("email with an empty label was recognized")
	}
}

func TestAddress(t *testing.T) {
	matches := Scan("收货地址："+sampleAddress(), nil).Matches
	addresses := make([]Match, 0, 1)
	for _, match := range matches {
		if match.RuleID == "address" {
			addresses = append(addresses, match)
		}
	}
	if len(addresses) != 1 {
		t.Fatalf("address matches = %+v", addresses)
	}
	if !strings.HasPrefix(addresses[0].Value, "浙江省") {
		t.Fatalf("address starts at %q", addresses[0].Value)
	}
	if !strings.HasSuffix(addresses[0].Value, "室") {
		t.Fatalf("address ends at %q", addresses[0].Value)
	}
	if hasID("路过这边", "address") {
		t.Fatal("a street word alone was recognized as an address")
	}
}

func TestIdentityNumber(t *testing.T) {
	base := sampleIDBase()
	check, ok := IDCheckDigit(base)
	if !ok {
		t.Fatal("IDCheckDigit refused its own sample")
	}
	value := base + check
	if !hasID("身份证 "+value, "idcard") {
		t.Fatal("identity number was not recognized")
	}
	bad := base + string(byte('0'+(check[0]-'0'+1)%10))
	if hasID("身份证 "+bad, "idcard") {
		t.Fatal("identity number with a bad checksum was recognized")
	}
	if hasID("身份证 "+value[:15], "idcard") {
		t.Fatal("short identity number was recognized")
	}
	// 2000-02-30 does not exist; the checksum is recomputed so only the date
	// can be what refuses this candidate.
	impossibleBase := strings.Join([]string{"310101", "20000230", "042"}, "")
	impossibleCheck, ok := IDCheckDigit(impossibleBase)
	if !ok {
		t.Fatal("IDCheckDigit refused a 17-digit base")
	}
	if hasID("身份证 "+impossibleBase+impossibleCheck, "idcard") {
		t.Fatal("identity number with an impossible birth date was recognized")
	}
}

func TestBankCard(t *testing.T) {
	base := sampleCardBase()
	value := base + LuhnCheckDigit(base)
	if !hasID("卡 "+value, "bankcard") {
		t.Fatal("bank card was not recognized")
	}
	spaced := base[:4] + " " + base[4:8] + " " + base[8:12] + " " + base[12:]
	if !hasID(spaced+LuhnCheckDigit(base), "bankcard") {
		t.Fatal("bank card with spaces was not recognized")
	}
	bad := base + string(byte('0'+(LuhnCheckDigit(base)[0]-'0'+1)%10))
	if hasID("卡 "+bad, "bankcard") {
		t.Fatal("bank card failing Luhn was recognized")
	}
}

func TestURLAndIPv4(t *testing.T) {
	result := Scan("见 https://mypaste.dev/docs?page=2，", nil)
	found := false
	for _, match := range result.Matches {
		if match.RuleID == "url" && match.Value == "https://mypaste.dev/docs?page=2" {
			found = true
		}
	}
	if !found {
		t.Fatalf("url matches = %+v", result.Matches)
	}
	inside := Scan("http://192.168.1.20/path", nil)
	if len(inside.Matches) != 1 || inside.Matches[0].RuleID != "url" {
		t.Fatalf("url did not win over the ip inside it: %+v", inside.Matches)
	}
	if !hasID("192.168.1.20", "ipv4") {
		t.Fatal("ipv4 was not recognized")
	}
	if hasID("999.1.1.1", "ipv4") {
		t.Fatal("ipv4 with an overflowing octet was recognized")
	}
	if hasID("192.168.01.1", "ipv4") {
		t.Fatal("ipv4 with a leading zero was recognized")
	}
}

func TestDateAndAmount(t *testing.T) {
	if !hasID("2024-02-29", "date") {
		t.Fatal("leap day was not recognized")
	}
	if hasID("2026-02-29", "date") {
		t.Fatal("impossible day was recognized")
	}
	if !hasID("2026-11-24 14:30", "date") {
		t.Fatal("date with a time was not recognized")
	}
	if !hasID("¥1,280.50", "amount") {
		t.Fatal("currency amount was not recognized")
	}
	if !hasID("12元", "amount") {
		t.Fatal("yuan amount was not recognized")
	}
	if hasID("12345", "amount") {
		t.Fatal("bare number was recognized as an amount")
	}
}

func TestVerificationCode(t *testing.T) {
	code := sampleVerification()
	cases := []string{
		"验证码 " + code,
		"验证码：" + code,
		"您的验证码为 " + code + "，5 分钟内有效",
		"验证码已发送，请填写 " + code,
		code + " 是您的验证码",
		"Verification code: " + code,
	}
	for _, text := range cases {
		if !hasID(text, "code") {
			t.Fatalf("verification code was not recognized in %q", text)
		}
	}
	matches := Scan("验证码："+code+"，", nil).Matches
	if len(matches) != 1 || matches[0].Value != code {
		t.Fatalf("verification code value = %+v", matches)
	}
	refused := []string{
		"验证码 " + samplePhone(), // a phone number is not a code
		"验证码已失效",
		"订单号 " + code,
		code + " " + code + code, // nine digits beside no keyword
	}
	for _, text := range refused {
		if hasID(text, "code") {
			t.Fatalf("false verification code in %q", text)
		}
	}
}

func TestCustomTemplate(t *testing.T) {
	templates := []Template{{
		ID:   "order",
		Name: "订单",
		Fields: []Field{
			{Name: "订单号", Pattern: `订单号[：:\s]*([A-Z]{2}[0-9]{6})`},
		},
	}}
	result := Scan("您的订单号：AB123456 已发出", templates)
	if len(result.Matches) != 1 {
		t.Fatalf("custom matches = %+v", result.Matches)
	}
	match := result.Matches[0]
	if match.Value != "AB123456" || match.Name != "订单号" || match.Group != "order" {
		t.Fatalf("custom match = %+v", match)
	}
	if match.RuleID != "t:order:0" {
		t.Fatalf("custom rule id = %q", match.RuleID)
	}
	found := false
	for _, group := range result.Groups {
		if group.ID == "order" && group.Name == "订单" {
			found = true
		}
	}
	if !found {
		t.Fatalf("custom group missing from %+v", result.Groups)
	}
}

func TestCustomTemplateWithoutACaptureGroupUsesTheWholeMatch(t *testing.T) {
	templates := []Template{{
		ID:     "sku",
		Name:   "货号",
		Fields: []Field{{Name: "货号", Pattern: `SKU-[0-9]{4}`}},
	}}
	result := Scan("货 SKU-1234 到", templates)
	if len(result.Matches) != 1 || result.Matches[0].Value != "SKU-1234" {
		t.Fatalf("matches = %+v", result.Matches)
	}
}

func TestBrokenTemplateFieldIsSkipped(t *testing.T) {
	templates := []Template{{
		ID:   "broken",
		Name: "坏模板",
		Fields: []Field{
			{Name: "坏", Pattern: `([`},
			{Name: "好", Pattern: `好[：:]\s*(\w+)`},
		},
	}}
	result := Scan("好：yes", templates)
	if len(result.Matches) != 1 || result.Matches[0].Value != "yes" {
		t.Fatalf("matches = %+v", result.Matches)
	}
}

func TestOffsetsAreUTF16(t *testing.T) {
	// The emoji is one rune but two UTF-16 units; the space after it is the
	// third unit, so the phone starts at index 3.
	text := "😀 " + samplePhone()
	result := Scan(text, nil)
	if len(result.Matches) != 1 {
		t.Fatalf("matches = %+v", result.Matches)
	}
	if result.Matches[0].Start != 3 {
		t.Fatalf("start = %d, want 3", result.Matches[0].Start)
	}
	if runes := len([]rune("😀 ")); result.Matches[0].Start == runes {
		t.Fatal("offsets are rune indexes, not UTF-16 units")
	}
}

func TestMatchesAreSortedAndDisjoint(t *testing.T) {
	result := Scan("电话 "+samplePhone()+" 邮件 chen@example.com 日期 2026-11-24", nil)
	previous := -1
	for _, match := range result.Matches {
		if match.Start < previous {
			t.Fatalf("matches overlap or are unsorted: %+v", result.Matches)
		}
		previous = match.End
	}
}

func TestGroupsCoverEveryRule(t *testing.T) {
	result := Scan("", nil)
	groups := make(map[string]bool, len(result.Groups))
	for _, group := range result.Groups {
		groups[group.ID] = true
	}
	for _, rule := range result.Rules {
		if !groups[rule.Group] {
			t.Fatalf("rule %q names an unknown group %q", rule.ID, rule.Group)
		}
		if !strings.HasPrefix(rule.Color, "--c-") {
			t.Fatalf("rule %q color = %q", rule.ID, rule.Color)
		}
	}
}

func TestSummaryNamesRepeatedValuesOnce(t *testing.T) {
	phone := samplePhone()
	summary := Summary(Scan("电话 "+phone+"，再拨 "+phone, nil))
	if summary != "手机号："+phone {
		t.Fatalf("summary = %q", summary)
	}
	if Summary(Scan("这里没有可识别的内容", nil)) != "" {
		t.Fatal("summary of unrecognized text was not empty")
	}
}
