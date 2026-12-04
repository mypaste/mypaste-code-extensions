//go:build !darwin

package oauth

import "errors"

// openBrowser exists so the package builds off macOS; this package ships for
// the one platform MyPaste ships for, where the browser opener is real.
func openBrowser(string) error {
	return errors.New("这个平台还不能替人打开浏览器")
}
