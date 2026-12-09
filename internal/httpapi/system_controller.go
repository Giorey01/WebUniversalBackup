package httpapi

import (
	"net/http"

	"github.com/giorey01/webuniversalbackup/api"
)

type systemController struct {
	health  HealthChecker
	version string
}

func (c *systemController) routes() []Route {
	return []Route{
		{"GET", "/v1/health", public, c.getHealth},
		{"GET", "/v1/openapi.yaml", public, c.openAPI},
	}
}

func (c *systemController) getHealth(w http.ResponseWriter, r *http.Request) {
	if err := c.health.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "The database does not answer.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": c.version})
}

func (c *systemController) openAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(api.OpenAPI)
}
