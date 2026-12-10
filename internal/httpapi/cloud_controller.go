package httpapi

import (
	"net/http"
	"net/url"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/rclone"
	"github.com/giorey01/webuniversalbackup/internal/service"
)

// cloudController serves cloud accounts copied with rclone.
type cloudController struct {
	srv    *Server
	clouds CloudService
}

func (c *cloudController) routes() []Route {
	return []Route{
		{http.MethodGet, "/v1/cloud", signedIn, c.overview},
		{http.MethodPost, "/v1/cloud/accounts", signedIn, c.start},
		{http.MethodPatch, "/v1/cloud/accounts/{id}", signedIn, c.update},
		{http.MethodDelete, "/v1/cloud/accounts/{id}", signedIn, c.remove},
		{http.MethodPost, "/v1/cloud/accounts/{id}/answer", signedIn, c.answer},
		{http.MethodPost, "/v1/cloud/accounts/{id}/backup", signedIn, c.backup},
		// The service sends the browser back here without the session cookie
		// (SameSite=Strict): the state and the browser's nonce cookie stand in for it.
		{http.MethodGet, "/v1/cloud/oauth/callback", public, c.callback},
		{http.MethodGet, "/v1/settings/cloud-apps", adminOnly, c.apps},
		{http.MethodPut, "/v1/settings/cloud-apps/{provider}", adminOnly, c.setApp},
	}
}

const oauthCookie = "wub_oauth"

// stepJSON answers a connection step; a sign-in address comes with the
// browser's nonce cookie, which the callback checks.
func (c *cloudController) writeStep(w http.ResponseWriter, status int, acct domain.CloudAccount, step service.CloudStep) {
	if step.LoginNonce != "" {
		http.SetCookie(w, &http.Cookie{Name: oauthCookie, Value: step.LoginNonce, Path: "/v1/cloud/oauth", MaxAge: 15 * 60,
			HttpOnly: true, Secure: c.srv.cfg.SecureCookies(), SameSite: http.SameSiteLaxMode})
	}
	writeJSON(w, status, cloudStepJSON{Account: toCloudAccountJSON(acct), Question: toQuestionJSON(step.Question), Error: step.Error, LoginURL: step.LoginURL})
}

func (c *cloudController) callback(w http.ResponseWriter, r *http.Request) {
	if c.clouds == nil {
		http.Redirect(w, r, "/cloud", http.StatusSeeOther)
		return
	}
	q := r.URL.Query()
	nonce := ""
	if ck, err := r.Cookie(oauthCookie); err == nil {
		nonce = ck.Value
	}
	http.SetCookie(w, &http.Cookie{Name: oauthCookie, Value: "", Path: "/v1/cloud/oauth", MaxAge: -1,
		HttpOnly: true, Secure: c.srv.cfg.SecureCookies(), SameSite: http.SameSiteLaxMode})
	acct, err := c.clouds.FinishOAuth(r.Context(), q.Get("state"), nonce, q.Get("code"), q.Get("error"))
	back := url.Values{}
	if acct.ID != "" {
		back.Set("collegato", acct.ID)
	}
	if err != nil {
		code := "oauth_failed"
		if de, ok := domain.AsError(err); ok {
			code = de.Code
		} else {
			c.srv.log.Warn("cloud sign-in failed") // the error may carry rclone's output: not logged
		}
		back.Set("errore", code)
	}
	http.Redirect(w, r, "/cloud?"+back.Encode(), http.StatusSeeOther)
}

type cloudAppJSON struct {
	Provider   string `json:"provider"`
	Label      string `json:"label"`
	ClientID   string `json:"client_id"`
	Configured bool   `json:"configured"`
	ConsoleURL string `json:"console_url"`
}

func toCloudAppJSON(a service.OAuthApp) cloudAppJSON {
	return cloudAppJSON{Provider: a.Provider, Label: a.Label, ClientID: a.ClientID, Configured: a.Configured, ConsoleURL: a.Console}
}

func (c *cloudController) apps(w http.ResponseWriter, r *http.Request) {
	if !c.ready(w, r) {
		return
	}
	apps := []cloudAppJSON{}
	for _, a := range c.clouds.OAuthApps(r.Context()) {
		apps = append(apps, toCloudAppJSON(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{"redirect_uri": c.clouds.RedirectURI(), "apps": apps})
}

func (c *cloudController) setApp(w http.ResponseWriter, r *http.Request) {
	if !c.ready(w, r) {
		return
	}
	var req struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	a, err := c.clouds.SetOAuthApp(r.Context(), r.PathValue("provider"), req.ClientID, req.ClientSecret)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toCloudAppJSON(a))
}

type cloudAccountJSON struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Provider     string     `json:"provider"`
	Status       string     `json:"status"`
	Folder       string     `json:"folder"`
	CreatedAt    time.Time  `json:"created_at"`
	LastBackupAt *time.Time `json:"last_backup_at,omitempty"`
}

func toCloudAccountJSON(a domain.CloudAccount) cloudAccountJSON {
	return cloudAccountJSON{ID: a.ID, Name: a.Name, Provider: a.Provider, Status: a.Status, Folder: a.Folder,
		CreatedAt: a.CreatedAt, LastBackupAt: a.LastBackupAt}
}

type cloudFieldJSON struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	Secret bool   `json:"secret"`
}

type cloudProviderJSON struct {
	ID           string           `json:"id"`
	Label        string           `json:"label"`
	Fields       []cloudFieldJSON `json:"fields"`
	OAuth        bool             `json:"oauth"`
	BrowserLogin bool             `json:"browser_login"`
}

type cloudExampleJSON struct {
	Value string `json:"value"`
	Help  string `json:"help"`
}

type cloudQuestionJSON struct {
	Name      string             `json:"name"`
	Help      string             `json:"help"`
	Type      string             `json:"type"`
	Default   string             `json:"default"`
	Examples  []cloudExampleJSON `json:"examples"`
	Password  bool               `json:"password"`
	Required  bool               `json:"required"`
	Exclusive bool               `json:"exclusive"`
}

type cloudStepJSON struct {
	Account  cloudAccountJSON   `json:"account"`
	Question *cloudQuestionJSON `json:"question,omitempty"`
	Error    string             `json:"error,omitempty"`
	LoginURL string             `json:"login_url,omitempty"`
}

func toQuestionJSON(o *rclone.Option) *cloudQuestionJSON {
	if o == nil {
		return nil
	}
	q := &cloudQuestionJSON{Name: o.Name, Help: o.Help, Type: o.Type, Default: o.DefaultStr,
		Password: o.IsPassword || o.Sensitive, Required: o.Required, Exclusive: o.Exclusive, Examples: []cloudExampleJSON{}}
	for _, e := range o.Examples {
		q.Examples = append(q.Examples, cloudExampleJSON{Value: e.Value, Help: e.Help})
	}
	return q
}

func (c *cloudController) ready(w http.ResponseWriter, r *http.Request) bool {
	if c.clouds == nil {
		c.srv.fail(w, r, domain.Unavailable("cloud_unavailable", "Cloud backups are not set up on this server."))
		return false
	}
	return true
}

func (c *cloudController) overview(w http.ResponseWriter, r *http.Request) {
	if !c.ready(w, r) {
		return
	}
	list, err := c.clouds.List(r.Context(), principal(r))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	accounts := make([]cloudAccountJSON, len(list))
	for i, a := range list {
		accounts[i] = toCloudAccountJSON(a)
	}
	providers := []cloudProviderJSON{}
	browser := c.clouds.BrowserLogin(r.Context())
	for _, p := range c.clouds.Providers() {
		fields := []cloudFieldJSON{}
		for _, f := range p.Fields {
			fields = append(fields, cloudFieldJSON{Name: f.Name, Label: f.Label, Secret: f.Secret})
		}
		providers = append(providers, cloudProviderJSON{ID: p.ID, Label: p.Label, Fields: fields, OAuth: p.OAuth, BrowserLogin: browser[p.ID]})
	}
	reason := c.clouds.Available()
	writeJSON(w, http.StatusOK, map[string]any{
		"available": reason == "", "unavailable_reason": reason, "providers": providers, "accounts": accounts,
	})
}

func (c *cloudController) start(w http.ResponseWriter, r *http.Request) {
	if !c.ready(w, r) {
		return
	}
	var req struct {
		Name     string            `json:"name"`
		Provider string            `json:"provider"`
		Fields   map[string]string `json:"fields"`
		Folder   string            `json:"folder"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	acct, step, err := c.clouds.Start(r.Context(), principal(r),
		service.CloudStartInput{Name: req.Name, Provider: req.Provider, Fields: req.Fields, Folder: req.Folder})
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	c.writeStep(w, http.StatusCreated, acct, step)
}

func (c *cloudController) answer(w http.ResponseWriter, r *http.Request) {
	if !c.ready(w, r) {
		return
	}
	var req struct {
		Answer string `json:"answer"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	acct, step, err := c.clouds.Answer(r.Context(), principal(r), r.PathValue("id"), req.Answer)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	c.writeStep(w, http.StatusOK, acct, step)
}

func (c *cloudController) update(w http.ResponseWriter, r *http.Request) {
	if !c.ready(w, r) {
		return
	}
	var req struct {
		Folder string `json:"folder"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	acct, err := c.clouds.SetFolder(r.Context(), principal(r), r.PathValue("id"), req.Folder)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toCloudAccountJSON(acct))
}

func (c *cloudController) remove(w http.ResponseWriter, r *http.Request) {
	if !c.ready(w, r) {
		return
	}
	if err := c.clouds.Delete(r.Context(), principal(r), r.PathValue("id")); err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *cloudController) backup(w http.ResponseWriter, r *http.Request) {
	if !c.ready(w, r) {
		return
	}
	job, err := c.clouds.Backup(r.Context(), principal(r), r.PathValue("id"))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.Header().Set("Location", "/v1/jobs/"+job.ID)
	writeJSON(w, http.StatusAccepted, toJobJSON(job))
}
