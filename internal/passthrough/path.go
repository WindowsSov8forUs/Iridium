// Package passthrough maps an agent's single-file tools to Iridium places.
package passthrough

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path"
	"path/filepath"
	"strings"
)

const Prefix = "/@ir/"
const Unsupported = "Only single-file reads, edits and writes support /@ir/. Use ir sh <place> -- ... for commands, searches and listings."
const MaxFile = 4 << 20

// EnvVars names the session and its transport for the file MCP server.
// The driver passes names only where supported, never token values in argv.
var EnvVars = []string{
	"IRIDIUM_SESSION", "IRIDIUM_SOCKET", "IRIDIUM_CONFIG",
	"IRIDIUM_URL", "IRIDIUM_TOKEN", "DSH_IRIDIUM_URL", "DSH_IRIDIUM_TOKEN",
}

func IsVirtual(p string) bool { return strings.HasPrefix(p, Prefix) }

// Place validates a single-file /@ir/<computer>@<node>/<path> virtual path without ever cleaning
// traversal into another place, returning the canonical /@ir/... place string.
func Place(p string) (string, error) {
	rest, ok := strings.CutPrefix(p, Prefix)
	at, file, slash := strings.Cut(rest, "/")
	if !ok || !slash || at == "" || file == "" || file == "~" || file == "." || strings.ContainsAny(rest, "\\:\x00\r\n") || path.Clean(p) != p || strings.Count(at, "@") > 1 || strings.HasSuffix(at, "@") || strings.HasPrefix(at, "@") || strings.HasPrefix(at, "~") {
		return "", errors.New("expected /@ir/<computer>@<node>/<file path> without ..")
	}
	if len(file) == 1 && file[0] >= 'A' && file[0] <= 'Z' {
		return "", errors.New("expected /@ir/<computer>@<node>/<file path> without ..")
	}
	return p, nil
}

func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Virtual works without opening the file: a transcript may outlive the shadow.
func Virtual(shadow string) (string, bool) {
	_, tail, ok := strings.Cut(filepath.ToSlash(shadow), "/ir-shadow/")
	session, tail, sep := strings.Cut(tail, "/")
	key, name, split := strings.Cut(tail, "/")
	p := "/" + name
	if !ok || !sep || !split || len(session) != 64 || key != Hash([]byte(p)) || !IsVirtual(p) {
		return "", false
	}
	if _, err := Place(p); err != nil {
		return "", false
	}
	return p, true
}

func DisplayShadow(shadow string) (string, bool) {
	return Virtual(shadow)
}
