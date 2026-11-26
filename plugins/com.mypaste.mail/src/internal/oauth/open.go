package oauth

// Open starts the person's browser at the consent page. The runtime passes it
// into Flow.Wait; tests pass their own opener.
func Open(address string) error { return openBrowser(address) }
