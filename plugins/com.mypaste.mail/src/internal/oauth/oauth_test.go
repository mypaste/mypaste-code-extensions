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
