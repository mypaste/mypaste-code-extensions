// Package classify decides whether a message reads like a notification: a
// verification code, a receipt, an order update, a security alert. Fog Mail's
// three shelves are the model — a reader that wants letters wants the machine
// mail out of the way — and the decision is local, from the sender and the
// subject only.
package classify

import (
	"strings"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/mailparse"
)

// senderMarks are sender local parts that belong to a service, not a person.
var senderMarks = []string{
	"no-reply", "noreply", "no_reply", "donotreply", "do-not-reply",
	"notification", "notifications", "notify", "mailer-daemon", "postmaster",
	"security", "verify", "verification", "alerts", "alert", "accounts",
	"account-security", "billing", "receipts", "orders", "support-alert",
}

// subjectMarks are phrases that name machine mail in Chinese and English.
var subjectMarks = []string{
	"验证码", "校验码", "动态码", "动态密码", "验证代码", "登录验证", "安全提醒",
	"安全警告", "异常登录", "新设备登录", "密码重置", "重置密码", "一次性密码",
	"收据", "发票", "电子发票", "订单确认", "订单号", "已发货", "已签收", "退款",
	"账单", "扣款", "支付成功", "订阅确认",
	"verification code", "security code", "one-time code", "one time password",
	"login code", "sign-in code", "security alert", "unusual sign-in",
	"new sign-in", "password reset", "your receipt", "invoice", "your order",
	"order confirmation", "has shipped", "out for delivery", "refund",
	"payment received", "billing",
}

// Notice reports whether the message reads like machine mail.
func Notice(from mailparse.Address, subject string) bool {
	local := strings.ToLower(from.Address)
	if at := strings.IndexByte(local, '@'); at > 0 {
		local = local[:at]
	}
	for _, mark := range senderMarks {
		if strings.Contains(local, mark) {
			return true
		}
	}
	lowerSubject := strings.ToLower(subject)
	for _, mark := range subjectMarks {
		if strings.Contains(lowerSubject, mark) {
			return true
		}
	}
	return false
}
