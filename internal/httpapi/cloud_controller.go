package httpapi

import (
	"net/http"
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
	}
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
	ID     string           `json:"id"`
	Label  string           `json:"label"`
	Fields []cloudFieldJSON `json:"fields"`
	OAuth  bool             `json:"oauth"`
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
	for _, p := range c.clouds.Providers() {
		fields := []cloudFieldJSON{}
		for _, f := range p.Fields {
			fields = append(fields, cloudFieldJSON{Name: f.Name, Label: f.Label, Secret: f.Secret})
		}
		providers = append(providers, cloudProviderJSON{ID: p.ID, Label: p.Label, Fields: fields, OAuth: p.OAuth})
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
	writeJSON(w, http.StatusCreated, cloudStepJSON{Account: toCloudAccountJSON(acct), Question: toQuestionJSON(step.Question), Error: step.Error})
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
	writeJSON(w, http.StatusOK, cloudStepJSON{Account: toCloudAccountJSON(acct), Question: toQuestionJSON(step.Question), Error: step.Error})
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
