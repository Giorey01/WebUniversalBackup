package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// Signing in to Google, Microsoft or Dropbox from the browser: the admin
// registers an OAuth app with each service once and enters its client ID and
// secret; then connecting an account is a click on «Accedi con Google» instead
// of running `rclone authorize` on another computer.
//
// The service sends the browser back to GET /v1/cloud/oauth/callback. The
// session cookie does not come along (it is SameSite=Strict), so the callback
// is tied to the browser that started by a nonce cookie, and to the account by
// a single-use state that expires after 15 minutes. PKCE protects the code.

// OAuthEndpoint is how a service signs in.
type OAuthEndpoint struct {
	AuthURL  string
	TokenURL string
	Scopes   string
	Extra    url.Values        // added to the sign-in address
	Rclone   map[string]string // rclone options that must match the token (scopes)
	Console  string            // where the admin registers the app
}

// OAuthEndpoints are the services' sign-in addresses, read-only access only.
var OAuthEndpoints = map[string]OAuthEndpoint{
	"google_drive": {
		AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL: "https://oauth2.googleapis.com/token",
		Scopes:   "https://www.googleapis.com/auth/drive.readonly",
		Extra:    url.Values{"access_type": {"offline"}, "prompt": {"consent"}},
		Console:  "https://console.cloud.google.com/apis/credentials",
	},
	"onedrive": {
		AuthURL:  "https://login.microsoftonline.com/common/oauth2/v2.0/authorize",
		TokenURL: "https://login.microsoftonline.com/common/oauth2/v2.0/token",
		Scopes:   "Files.Read Files.Read.All Sites.Read.All offline_access",
		Extra:    url.Values{"prompt": {"select_account"}},
		Rclone:   map[string]string{"access_scopes": "Files.Read Files.Read.All Sites.Read.All offline_access"},
		Console:  "https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade",
	},
	"dropbox": {
		AuthURL:  "https://www.dropbox.com/oauth2/authorize",
		TokenURL: "https://api.dropboxapi.com/oauth2/token",
		Scopes:   "account_info.read files.metadata.read files.content.read",
		Extra:    url.Values{"token_access_type": {"offline"}},
		Console:  "https://www.dropbox.com/developers/apps",
	},
}

// AppSettings keeps server-wide settings (the store's app_settings).
type AppSettings interface {
	AppSetting(ctx context.Context, key string) ([]byte, error)
	SaveAppSetting(ctx context.Context, key string, value []byte) error
	DeleteAppSetting(ctx context.Context, key string) error
}

// OAuthApp is what the admin sees of a service's sign-in app: never the secret.
type OAuthApp struct {
	Provider   string
	Label      string
	ClientID   string
	Configured bool
	Console    string
}

type oauthAppSecret struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

type oauthPending struct {
	userID, accountID, provider string
	verifier                    string
	nonceHash                   [32]byte
	expires                     time.Time
}

const oauthTTL = 15 * time.Minute

var (
	errOAuthExpired = domain.Invalid("oauth_expired", "This sign-in has expired or was already used: start connecting the account again.")
	errOAuthBrowser = domain.Forbidden("oauth_other_browser", "Finish signing in from the browser where you started connecting the account.")
)

func oauthKey(provider string) string     { return "oauth_app:" + provider }
func oauthContext(provider string) string { return "oauth-app:" + provider }

// RedirectURI is the address to register with every service.
func (c *Clouds) RedirectURI() string { return c.publicURL + "/v1/cloud/oauth/callback" }

func (c *Clouds) oauthApp(ctx context.Context, provider string) (oauthAppSecret, bool) {
	if _, ok := c.oauthEnds[provider]; !ok || c.settings == nil {
		return oauthAppSecret{}, false
	}
	sealed, err := c.settings.AppSetting(ctx, oauthKey(provider))
	if err != nil {
		return oauthAppSecret{}, false
	}
	plain, err := c.vault.Open(sealed, oauthContext(provider))
	if err != nil {
		return oauthAppSecret{}, false
	}
	var a oauthAppSecret
	if json.Unmarshal(plain, &a) != nil || a.ClientID == "" {
		return oauthAppSecret{}, false
	}
	return a, true
}

// BrowserLogin tells, for each service, whether accounts sign in from the browser.
func (c *Clouds) BrowserLogin(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	for id := range c.oauthEnds {
		_, out[id] = c.oauthApp(ctx, id)
	}
	return out
}

// OAuthApps lists the services that can sign in from the browser (admin).
func (c *Clouds) OAuthApps(ctx context.Context) []OAuthApp {
	var out []OAuthApp
	for _, p := range c.providers {
		end, ok := c.oauthEnds[p.ID]
		if !ok {
			continue
		}
		a, set := c.oauthApp(ctx, p.ID)
		out = append(out, OAuthApp{Provider: p.ID, Label: p.Label, ClientID: a.ClientID, Configured: set, Console: end.Console})
	}
	return out
}

// SetOAuthApp saves a service's client ID and secret (admin). An empty client
// ID removes the app; an empty secret keeps the saved one.
func (c *Clouds) SetOAuthApp(ctx context.Context, provider, clientID, secret string) (OAuthApp, error) {
	if c.settings == nil {
		return OAuthApp{}, domain.Unavailable("settings_unavailable", "Settings are not available on this server.")
	}
	prov, ok := c.provider(provider)
	end, ok2 := c.oauthEnds[provider]
	if !ok || !ok2 {
		return OAuthApp{}, domain.Invalid("invalid_provider", "This service does not sign in from the browser.")
	}
	clientID, secret = strings.TrimSpace(clientID), strings.TrimSpace(secret)
	if clientID == "" {
		if err := c.settings.DeleteAppSetting(ctx, oauthKey(provider)); err != nil {
			return OAuthApp{}, err
		}
		return OAuthApp{Provider: provider, Label: prov.Label, Console: end.Console}, nil
	}
	for _, v := range []string{clientID, secret} {
		if len(v) > 512 || strings.ContainsFunc(v, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
			return OAuthApp{}, domain.Invalid("invalid_oauth_app", "The client ID and secret are single words, as the service shows them.")
		}
	}
	if secret == "" {
		old, ok := c.oauthApp(ctx, provider)
		if !ok || old.ClientID != clientID {
			return OAuthApp{}, domain.Invalid("missing_secret", "Enter the client secret too.")
		}
		secret = old.ClientSecret
	}
	plain, _ := json.Marshal(oauthAppSecret{ClientID: clientID, ClientSecret: secret})
	if err := c.settings.SaveAppSetting(ctx, oauthKey(provider), c.vault.Seal(plain, oauthContext(provider))); err != nil {
		return OAuthApp{}, err
	}
	return OAuthApp{Provider: provider, Label: prov.Label, ClientID: clientID, Configured: true, Console: end.Console}, nil
}

func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// beginOAuth prepares the sign-in of an account: the address to send the
// browser to and the nonce to keep in its cookie.
func (c *Clouds) beginOAuth(userID, accountID, provider string, app oauthAppSecret) (loginURL, nonce string) {
	end := c.oauthEnds[provider]
	state, verifier := randomString(24), randomString(48)
	nonce = randomString(24)
	sum := sha256.Sum256([]byte(verifier))
	c.oauthMu.Lock()
	now := time.Now()
	for k, p := range c.pending {
		if now.After(p.expires) || (p.userID == userID && p.accountID == accountID) {
			delete(c.pending, k)
		}
	}
	c.pending[state] = oauthPending{userID: userID, accountID: accountID, provider: provider, verifier: verifier,
		nonceHash: sha256.Sum256([]byte(nonce)), expires: now.Add(oauthTTL)}
	c.oauthMu.Unlock()

	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {app.ClientID},
		"redirect_uri":          {c.RedirectURI()},
		"scope":                 {end.Scopes},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	for k, v := range end.Extra {
		q[k] = v
	}
	return end.AuthURL + "?" + q.Encode(), nonce
}

// withLogin adds the sign-in address to a step that asks for the token, when
// the service's app is set up.
func (c *Clouds) withLogin(ctx context.Context, userID string, acct domain.CloudAccount, step *CloudStep) {
	if step.Question == nil || step.Question.Name != "config_token" {
		return
	}
	if app, ok := c.oauthApp(ctx, acct.Provider); ok {
		step.LoginURL, step.LoginNonce = c.beginOAuth(userID, acct.ID, acct.Provider, app)
	}
}

// FinishOAuth completes a sign-in the service sent the browser back from:
// it trades the code for a token and gives it to rclone. It returns the
// account (when the state was known) even on failure.
func (c *Clouds) FinishOAuth(ctx context.Context, state, nonce, code, denied string) (domain.CloudAccount, error) {
	c.oauthMu.Lock()
	p, ok := c.pending[state]
	if ok {
		delete(c.pending, state) // single use, whatever happens next
	}
	c.oauthMu.Unlock()
	if !ok || state == "" || time.Now().After(p.expires) {
		return domain.CloudAccount{}, errOAuthExpired
	}
	acct, err := c.store.GetCloudAccount(ctx, p.userID, p.accountID)
	if err != nil {
		return domain.CloudAccount{}, errNoCloud
	}
	h := sha256.Sum256([]byte(nonce))
	if nonce == "" || subtle.ConstantTimeCompare(h[:], p.nonceHash[:]) != 1 {
		return acct, errOAuthBrowser
	}
	if denied != "" || code == "" {
		return acct, domain.Invalid("oauth_denied", "Access was not granted: the account is not connected.")
	}
	app, ok := c.oauthApp(ctx, p.provider)
	if !ok {
		return acct, domain.Invalid("oauth_not_configured", "Signing in from the browser is no longer set up for this service.")
	}
	token, err := c.exchange(ctx, c.oauthEnds[p.provider], app, code, p.verifier)
	if err != nil {
		return acct, err
	}
	acct, step, err := c.answerAs(ctx, p.userID, p.accountID, string(token))
	// What rclone asks after the token (which drive, shared drives) has a
	// sensible default: take it, as the browser cannot be asked any more.
	for i := 0; i < 6 && err == nil && step.Question != nil && acct.Status != domain.CloudReady; i++ {
		q := step.Question
		answer := q.DefaultStr
		if answer == "" && len(q.Examples) > 0 {
			answer = q.Examples[0].Value
		}
		if answer == "" && q.Type == "bool" {
			answer = "false"
		}
		if answer == "" || step.Error != "" {
			break
		}
		acct, step, err = c.answerAs(ctx, p.userID, p.accountID, answer)
	}
	if err != nil {
		return acct, err
	}
	if acct.Status != domain.CloudReady {
		return acct, domain.Invalid("oauth_incomplete", "The service asked something the server could not answer: connect the account again.")
	}
	c.log.Info("cloud account signed in from the browser", "user_id", p.userID, "provider", p.provider)
	return acct, nil
}

// rcloneToken is the token as rclone keeps it (golang.org/x/oauth2's Token).
type rcloneToken struct {
	AccessToken  string    `json:"access_token"`
	TokenType    string    `json:"token_type"`
	RefreshToken string    `json:"refresh_token"`
	Expiry       time.Time `json:"expiry"`
}

func (c *Clouds) exchange(ctx context.Context, end OAuthEndpoint, app oauthAppSecret, code, verifier string) ([]byte, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {c.RedirectURI()},
		"client_id":     {app.ClientID},
		"client_secret": {app.ClientSecret},
		"code_verifier": {verifier},
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, end.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, domain.Unavailable("oauth_unreachable", "The service could not be reached to finish signing in. Try again.")
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var t struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Error        string `json:"error"`
		Description  string `json:"error_description"`
	}
	_ = json.Unmarshal(body, &t)
	if res.StatusCode != http.StatusOK || t.AccessToken == "" {
		reason := t.Error
		if reason == "" {
			reason = fmt.Sprintf("HTTP %d", res.StatusCode)
		}
		if reason == "invalid_client" || reason == "unauthorized_client" {
			return nil, domain.Invalid("oauth_bad_app", "The service refused the app's client ID or secret: check them in Settings.")
		}
		return nil, domain.Invalid("oauth_refused", "The service refused to finish signing in ("+reason+"). Try again.")
	}
	if t.RefreshToken == "" {
		return nil, domain.Invalid("oauth_no_refresh", "The service gave no lasting access (refresh token): remove the app's access from your account and try again.")
	}
	if t.TokenType == "" || strings.EqualFold(t.TokenType, "bearer") {
		t.TokenType = "Bearer"
	}
	return json.Marshal(rcloneToken{AccessToken: t.AccessToken, TokenType: t.TokenType, RefreshToken: t.RefreshToken,
		Expiry: time.Now().Add(time.Duration(t.ExpiresIn) * time.Second).UTC()})
}
