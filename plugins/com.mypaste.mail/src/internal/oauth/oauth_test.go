package oauth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fakeToken is a token endpoint that answers one scripted way.
func fakeToken(t *testing.T, handle func(form url.Values) (int, string)) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("the client did not send a form: %v", err)
		}
		status, body := handle(r.PostForm)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

// useProvider points one provider at a local token endpoint for one test.
func useProvider(t *testing.T, key string, token string) {
	t.Helper()
	original, had := providers[key]
	providers[key] = Provider{
		Label: "Gmail", Authorize: "https://consent.example.test/auth",
		Token: token, Scope: "https://mail.example.test/",
		RedirectHost: "127.0.0.1",
		Extra:        map[string]string{"access_type": "offline"},
	}
	t.Cleanup(func() {
		if had {
			providers[key] = original
		} else {
			delete(providers, key)
		}
	})
	useRegistration(t, key, Registration{ClientID: "client-123"})
}

// useRegistration sets the shipped registration one test sees, restoring it
// afterwards. It resets configOnce through a pointer so the swap never copies
// the Once itself.
func useRegistration(t *testing.T, key string, value Registration) {
	t.Helper()
	original, had := configured[key]
	configOnce.Do(func() {})
	configured = map[string]Registration{key: value}
	t.Cleanup(func() {
		if had {
			configured[key] = original
		} else {
			delete(configured, key)
		}
	})
}

func TestChallengeMatchesRFC7636(t *testing.T) {
	// RFC 7636 appendix B: the verifier and challenge published there.
	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	const challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got := challengeFor(verifier); got != challenge {
		t.Fatalf("challenge = %q, want %q", got, challenge)
	}
}

func TestStartNeedsAClientID(t *testing.T) {
	if _, err := Start("gmail", "  "); err == nil {
		t.Fatal("the flow started without an app registration")
	}
	if _, err := Start("qq", "client-id"); err == nil {
		t.Fatal("QQ has no browser login")
	}
}

func TestTheConsentAddressCarriesPKCE(t *testing.T) {
	flow, err := Start("gmail", "client-123")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer flow.Close()
	address, err := url.Parse(flow.URL())
	if err != nil {
		t.Fatalf("the consent address is not a URL: %v", err)
	}
	query := address.Query()
	for key, want := range map[string]string{
		"client_id":             "client-123",
		"response_type":         "code",
		"scope":                 "https://mail.google.com/",
		"code_challenge_method": "S256",
		"access_type":           "offline",
	} {
		if got := query.Get(key); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
	if challenge := query.Get("code_challenge"); len(challenge) != 43 {
		t.Fatalf("code_challenge = %q", challenge)
	}
	if state := query.Get("state"); len(state) < 32 {
		t.Fatalf("state = %q", state)
	}
	redirect := query.Get("redirect_uri")
	if !strings.HasPrefix(redirect, "http://127.0.0.1:") || !strings.HasSuffix(redirect, "/") {
		t.Fatalf("redirect_uri = %q", redirect)
	}
}

func TestTheFlowExchangesTheCode(t *testing.T) {
	server := fakeToken(t, func(form url.Values) (int, string) {
		if form.Get("grant_type") != "authorization_code" || form.Get("code") != "abc" ||
			form.Get("client_id") != "client-123" || form.Get("code_verifier") == "" ||
			!strings.HasPrefix(form.Get("redirect_uri"), "http://127.0.0.1:") {
			t.Errorf("unexpected exchange form: %v", form)
		}
		return http.StatusOK,
			`{"access_token":"access-one","refresh_token":"refresh-one","expires_in":3600}`
	})
	useProvider(t, "gmail", server.URL)
	flow, err := Start("gmail", "client-123")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer flow.Close()
	tokens, err := flow.Wait(context.Background(), func(address string) error {
		parsed, parseErr := url.Parse(address)
		if parseErr != nil {
			return parseErr
		}
		go func() {
			redirect := parsed.Query().Get("redirect_uri")
			state := parsed.Query().Get("state")
			response, getErr := http.Get(redirect + "?code=abc&state=" + url.QueryEscape(state))
			if getErr == nil {
				response.Body.Close()
			}
		}()
		return nil
	})
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	if tokens.Access != "access-one" || tokens.Refresh != "refresh-one" {
		t.Fatalf("tokens = %+v", tokens)
	}
	if time.Until(tokens.Expiry) < 50*time.Minute {
		t.Fatalf("expiry = %v", tokens.Expiry)
	}
}

func TestTheFlowRefusesAnotherState(t *testing.T) {
	useProvider(t, "gmail", fakeToken(t, func(url.Values) (int, string) {
		return http.StatusOK, `{"access_token":"access-one","refresh_token":"refresh-one"}`
	}).URL)
	flow, err := Start("gmail", "client-123")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer flow.Close()
	_, err = flow.Wait(context.Background(), func(address string) error {
		parsed, _ := url.Parse(address)
		redirect := parsed.Query().Get("redirect_uri")
		state := parsed.Query().Get("state")
		go func() {
			// A redirect with somebody else's state must not finish the flow.
			response, getErr := http.Get(redirect + "?code=abc&state=not-the-one")
			if getErr == nil {
				response.Body.Close()
			}
			// The real redirect still does.
			response, getErr = http.Get(redirect + "?code=abc&state=" + url.QueryEscape(state))
			if getErr == nil {
				response.Body.Close()
			}
		}()
		return nil
	})
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
}

func TestABrowserThatWillNotOpenCarriesTheAddress(t *testing.T) {
	flow, err := Start("gmail", "client-123")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer flow.Close()
	_, err = flow.Wait(context.Background(), func(string) error {
		return errors.New("no browser here")
	})
	var openFailure *OpenError
	if !errors.As(err, &openFailure) {
		t.Fatalf("error = %v, want an OpenError", err)
	}
	if openFailure.URL != flow.URL() {
		t.Fatalf("the address was lost: %q", openFailure.URL)
	}
}

func TestRefreshKeepsTheGrantWhenNoneIsIssued(t *testing.T) {
	server := fakeToken(t, func(form url.Values) (int, string) {
		if form.Get("grant_type") != "refresh_token" ||
			form.Get("refresh_token") != "refresh-one" ||
			form.Get("client_id") != "client-123" {
			t.Errorf("unexpected refresh form: %v", form)
		}
		return http.StatusOK, `{"access_token":"access-two","expires_in":3599}`
	})
	useProvider(t, "gmail", server.URL)
	tokens, err := Refresh(context.Background(), "gmail", "client-123", "refresh-one")
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if tokens.Access != "access-two" || tokens.Refresh != "refresh-one" {
		t.Fatalf("tokens = %+v", tokens)
	}
}

func TestARotatedGrantIsReturned(t *testing.T) {
	useProvider(t, "gmail", fakeToken(t, func(url.Values) (int, string) {
		return http.StatusOK, `{"access_token":"access-two","refresh_token":"refresh-two"}`
	}).URL)
	tokens, err := Refresh(context.Background(), "gmail", "client-123", "refresh-one")
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if tokens.Refresh != "refresh-two" {
		t.Fatalf("refresh = %q", tokens.Refresh)
	}
}

func TestAProviderFailureIsASentence(t *testing.T) {
	useProvider(t, "gmail", fakeToken(t, func(url.Values) (int, string) {
		return http.StatusBadRequest,
			`{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`
	}).URL)
	_, err := Refresh(context.Background(), "gmail", "client-123", "refresh-one")
	if err == nil {
		t.Fatal("a revoked grant refreshed")
	}
	if !strings.Contains(err.Error(), "授权已经失效") ||
		!strings.Contains(err.Error(), "expired or revoked") {
		t.Fatalf("error = %v", err)
	}
	var providerFailure *ProviderError
	if !errors.As(err, &providerFailure) {
		t.Fatalf("error = %v, want a ProviderError", err)
	}
}

func TestAnEmptyGrantIsRefused(t *testing.T) {
	if _, err := Refresh(context.Background(), "gmail", "client-123", ""); err == nil {
		t.Fatal("an account with no grant refreshed")
	}
}

func TestTheRegistrationSecretFinishesTheExchange(t *testing.T) {
	// Some providers accept only confidential clients at their token endpoint
	// even for a desktop registration; the shipped secret then rides along and
	// PKCE stays the actual proof.
	server := fakeToken(t, func(form url.Values) (int, string) {
		if form.Get("client_secret") != "shipped-secret" {
			t.Errorf("client_secret = %q, want the shipped one", form.Get("client_secret"))
		}
		if form.Get("code_verifier") == "" {
			t.Error("the secret replaced PKCE instead of riding along")
		}
		return http.StatusOK, `{"access_token":"access-one","refresh_token":"refresh-one"}`
	})
	useProvider(t, "gmail", server.URL)
	useRegistration(t, "gmail", Registration{ClientID: "client-123", ClientSecret: "shipped-secret"})
	flow, err := Start("gmail", "client-123")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer flow.Close()
	_, err = flow.Wait(context.Background(), func(address string) error {
		parsed, _ := url.Parse(address)
		go func() {
			redirect := parsed.Query().Get("redirect_uri")
			response, getErr := http.Get(redirect + "?code=abc&state=" +
				url.QueryEscape(parsed.Query().Get("state")))
			if getErr == nil {
				response.Body.Close()
			}
		}()
		return nil
	})
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	// Refresh carries it too.
	useRegistration(t, "gmail", Registration{ClientID: "client-123", ClientSecret: "shipped-secret"})
	server2 := fakeToken(t, func(form url.Values) (int, string) {
		if form.Get("client_secret") != "shipped-secret" {
			t.Errorf("refresh client_secret = %q", form.Get("client_secret"))
		}
		return http.StatusOK, `{"access_token":"access-two"}`
	})
	providers["gmail"] = Provider{Token: server2.URL}
	if _, err = Refresh(context.Background(), "gmail", "client-123", "refresh-one"); err != nil {
		t.Fatalf("refresh: %v", err)
	}
}

func TestAPastedClientIDSkipsTheShippedSecret(t *testing.T) {
	// A person's own registration has its own secret, which this build does
	// not know; nothing of the shipped one may leak onto their exchange.
	server := fakeToken(t, func(form url.Values) (int, string) {
		if form.Get("client_secret") != "" {
			t.Errorf("a pasted client id sent the shipped secret")
		}
		return http.StatusOK, `{"access_token":"access-one","refresh_token":"refresh-one"}`
	})
	useProvider(t, "gmail", server.URL)
	useRegistration(t, "gmail", Registration{ClientID: "client-123", ClientSecret: "shipped-secret"})
	flow, err := Start("gmail", "my-own-client")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer flow.Close()
	_, err = flow.Wait(context.Background(), func(address string) error {
		parsed, _ := url.Parse(address)
		go func() {
			redirect := parsed.Query().Get("redirect_uri")
			response, getErr := http.Get(redirect + "?code=abc&state=" +
				url.QueryEscape(parsed.Query().Get("state")))
			if getErr == nil {
				response.Body.Close()
			}
		}()
		return nil
	})
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
}

func TestTheSecretNeverRidesTheConsentAddress(t *testing.T) {
	useProvider(t, "gmail", fakeToken(t, func(url.Values) (int, string) {
		return http.StatusOK, `{}`
	}).URL)
	useRegistration(t, "gmail", Registration{ClientID: "client-123", ClientSecret: "shipped-secret"})
	flow, err := Start("gmail", "client-123")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer flow.Close()
	if strings.Contains(flow.URL(), "shipped-secret") {
		t.Fatal("the consent address carries the secret")
	}
}

// --- finishing a login from a pasted address ------------------------------

// The browser may end on a loopback address nobody listens on any more: a
// proxy that swallows it, or a consent page that outlived the call which
// opened it. The person pastes that address, and the stored state and verifier
// finish the exchange.
func TestAPastedAddressFinishesTheLogin(t *testing.T) {
	var seen url.Values
	server := fakeToken(t, func(form url.Values) (int, string) {
		seen = form
		return http.StatusOK,
			`{"access_token":"access-one","refresh_token":"refresh-one","expires_in":3600}`
	})
	useProvider(t, "gmail", server.URL)
	flow, err := Start("gmail", "client-123")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	consent, _ := url.Parse(flow.URL())
	pending := flow.Pending()
	flow.Close()

	resumed, err := Resume(pending)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	defer resumed.Close()
	callback := consent.Query().Get("redirect_uri") + "?state=" +
		url.QueryEscape(consent.Query().Get("state")) + "&iss=" +
		url.QueryEscape("https://accounts.example.test") + "&code=4%2F0Aabc&scope=" +
		url.QueryEscape("https://mail.example.test/")
	tokens, err := resumed.Finish(context.Background(), callback)
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	if tokens.Refresh != "refresh-one" || tokens.Access != "access-one" {
		t.Fatalf("tokens = %+v", tokens)
	}
	if seen.Get("code") != "4/0Aabc" || seen.Get("code_verifier") != pending.Verifier ||
		seen.Get("redirect_uri") != pending.RedirectURI {
		t.Fatalf("exchange form = %v", seen)
	}
}

// The bare code is what some people copy out of the address bar once the rest
// of the address is gone; PKCE still binds it to this login.
func TestAPastedCodeAloneIsAccepted(t *testing.T) {
	var seen url.Values
	server := fakeToken(t, func(form url.Values) (int, string) {
		seen = form
		return http.StatusOK, `{"access_token":"access-one","refresh_token":"refresh-one"}`
	})
	useProvider(t, "gmail", server.URL)
	flow, err := Start("gmail", "client-123")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	pending := flow.Pending()
	flow.Close()
	resumed, err := Resume(pending)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	tokens, err := resumed.Finish(context.Background(), "4/0Aabc")
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	if tokens.Refresh != "refresh-one" || seen.Get("code") != "4/0Aabc" {
		t.Fatalf("tokens = %+v, form = %v", tokens, seen)
	}
}

// An address from another login is refused before anything is exchanged.
func TestAPastedAddressFromAnotherLoginIsRefused(t *testing.T) {
	useProvider(t, "gmail", fakeToken(t, func(url.Values) (int, string) {
		t.Error("the exchange ran for another login's state")
		return http.StatusOK, `{}`
	}).URL)
	flow, err := Start("gmail", "client-123")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	pending := flow.Pending()
	flow.Close()
	resumed, err := Resume(pending)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	_, err = resumed.Finish(context.Background(),
		"http://127.0.0.1:51507/?state=not-the-one&code=abc")
	if err == nil || !strings.Contains(err.Error(), "没有对上") {
		t.Fatalf("finish error = %v", err)
	}
}

func TestResumeRefusesAnIncompleteRecord(t *testing.T) {
	if _, err := Resume(Pending{Provider: "gmail", ClientID: "client-123", State: "s"}); err == nil {
		t.Fatal("resume accepted a record without its verifier")
	}
}
