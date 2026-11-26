package oauth

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"
)

// configFile is the package's own app registration: one client ID per
// provider, with the client secret where the provider still asks for one at
// its token endpoint. Both values are public configuration — the ID appears
// in the consent address and the secret rides in the archive like gcloud's
// does — so what protects the exchange is PKCE plus the loopback redirect,
// not either value being hidden.
//
//go:embed oauth.config.json
var configFile []byte

// Registration is one provider's shipped app registration.
type Registration struct {
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret,omitempty"`
}

var (
	configOnce sync.Once
	configured map[string]Registration
)

// Configured is the shipped app registration for one provider, or zero.
func Configured(provider string) Registration {
	configOnce.Do(func() {
		var parsed map[string]Registration
		if err := json.Unmarshal(configFile, &parsed); err != nil {
			parsed = map[string]Registration{}
		}
		configured = make(map[string]Registration, len(parsed))
		for key, value := range parsed {
			configured[key] = Registration{
				ClientID:     strings.TrimSpace(value.ClientID),
				ClientSecret: strings.TrimSpace(value.ClientSecret),
			}
		}
	})
	return configured[provider]
}

// ConfiguredClientID is the shipped client ID for one provider, or "".
func ConfiguredClientID(provider string) string {
	return Configured(provider).ClientID
}
