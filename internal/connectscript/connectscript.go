// Package connectscript serves lightweight, single-user native scripts that connect a personal
// computer (macOS, Linux, Windows) to an Iridium server without installing or running the full
// iridium binary. Each script automatically stops any legacy `iridium computer` process/service,
// pairs with a single-user join code, and runs a zero-dependency script speaking the executor
// WebSocket protocol (files, commands, and interactive PTY/ConPTY terminals).
package connectscript

import (
	"embed"
	"net/http"
	"regexp"
	"strings"
)

//go:embed connect.sh agent.py connect.ps1
var files embed.FS

// Paths served without authentication (nothing secret lives in the scripts themselves).
var Paths = []string{"/connect.sh", "/connect.py", "/connect.ps1"}

// Path reports whether p is one of the connect script paths.
func Path(p string) bool {
	return p == "/connect.sh" || p == "/connect.py" || p == "/connect.ps1"
}

var originRE = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]+)?$|^https?://\[[0-9A-Fa-f:.]+\](:[0-9]+)?$`)

// Serve serves GET or HEAD for /connect.sh, /connect.py, or /connect.ps1.
func Serve(w http.ResponseWriter, r *http.Request, origin string) {
	if !Path(r.URL.Path) || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	origin = strings.TrimRight(origin, "/")
	if !originRE.MatchString(origin) {
		http.Error(w, "bad address", http.StatusBadRequest)
		return
	}
	name := "connect.sh"
	switch r.URL.Path {
	case "/connect.py":
		name = "agent.py"
	case "/connect.ps1":
		name = "connect.ps1"
	}
	b, err := Render(name, origin)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(b)
}

// Render returns the named embedded script with {{ORIGIN}} substituted safely.
func Render(name, origin string) ([]byte, error) {
	b, err := files.ReadFile(name)
	if err != nil {
		return nil, err
	}
	clean := strings.NewReplacer("'", "", "\n", "", "\r", "").Replace(strings.TrimRight(origin, "/"))
	return []byte(strings.ReplaceAll(string(b), "{{ORIGIN}}", clean)), nil
}
