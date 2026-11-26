//go:build darwin

package oauth

import (
	"errors"
	"os/exec"
	"strings"
)

// openBrowser hands one address to the person's default browser. It is the
// first shipping platform's only way to start the consent page, and it accepts
// nothing but the https address this package built.
func openBrowser(address string) error {
	if !strings.HasPrefix(address, "https://") {
		return errors.New("只接受 https 地址")
	}
	if err := exec.Command("/usr/bin/open", address).Run(); err != nil {
		return err
	}
	return nil
}
