package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// AgentBuild is one desktop agent build offered for download.
type AgentBuild struct {
	File string // e.g. wub-agent-windows-amd64.exe
	OS   string
	Arch string
	Size int64
	path string
}

// agentFiles are the only names served, whatever else the folder holds.
var agentFiles = []struct{ file, os, arch string }{
	{"wub-agent-windows-amd64.exe", "windows", "amd64"},
	{"wub-agent-darwin-arm64", "darwin", "arm64"},
	{"wub-agent-darwin-amd64", "darwin", "amd64"},
	{"wub-agent-linux-amd64", "linux", "amd64"},
}

// AgentDownloads lists the agent builds present in dir.
func AgentDownloads(dir string) []AgentBuild {
	var out []AgentBuild
	if dir == "" {
		return out
	}
	for _, f := range agentFiles {
		p := filepath.Join(dir, f.file)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			out = append(out, AgentBuild{File: f.file, OS: f.os, Arch: f.arch, Size: st.Size(), path: p})
		}
	}
	return out
}

type agentController struct {
	srv    *Server
	builds []AgentBuild
}

func (c *agentController) routes() []Route {
	return []Route{
		{http.MethodGet, "/v1/agent/downloads", signedIn, c.list},
		{http.MethodGet, "/v1/agent/downloads/{file}", signedIn, c.download},
	}
}

func (c *agentController) list(w http.ResponseWriter, r *http.Request) {
	type build struct {
		File string `json:"file"`
		OS   string `json:"os"`
		Arch string `json:"arch"`
		Size int64  `json:"size"`
	}
	out := []build{}
	for _, b := range c.builds {
		out = append(out, build{b.File, b.OS, b.Arch, b.Size})
	}
	writeJSON(w, http.StatusOK, map[string]any{"downloads": out})
}

func (c *agentController) download(w http.ResponseWriter, r *http.Request) {
	for _, b := range c.builds {
		if b.File != r.PathValue("file") {
			continue
		}
		f, err := os.Open(b.path)
		if err != nil {
			c.srv.fail(w, r, err)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", attachment(b.File))
		http.ServeContent(w, r, b.File, time.Time{}, f)
		return
	}
	writeError(w, http.StatusNotFound, "not_found", "No agent build with this name.")
}
