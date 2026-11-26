package oauth

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"
)

// configFile is the package's own app registration: one public client ID per
// provider, which is not a secret and ships in the archive. An empty value
// means this build has none, and the page asks the person for their own.
//
//go:embed oauth.config.json
var configFile []byte

var (
	configOnce sync.Once
	configIDs  map[string]string
)

// ConfiguredClientID is the shipped client ID for one provider, or "".
func ConfiguredClientID(provider string) string {
	configOnce.Do(func() {
		var parsed map[string]string
		if err := json.Unmarshal(configFile, &parsed); err != nil {
			parsed = map[string]string{}
		}
		configIDs = make(map[string]string, len(parsed))
		for key, value := range parsed {
			configIDs[key] = strings.TrimSpace(value)
		}
	})
	return configIDs[provider]
}
