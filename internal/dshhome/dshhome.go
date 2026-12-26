// Package dshhome reads what DeepSeek Harness keeps in its home ($DSH_HOME, ~/.dsh) besides the
// transcripts themselves (docs/exec.md "dsh 插件"): its workspace registry, the one DSH Desktop's
// sidebar shows (storages/workspace.json); its sessions' projection cache, one small document per
// session with its folder and title (storages/session_projcache/sessions/<id>.json); and a
// transcript's header line, from the first bytes of its zstd file. Formats as of dsh 0.2.2;
// another reads as ErrFormat, never as a guess. Paths are the caller's: nothing here touches a
// disk, so it reads another machine's home as well as this one's.
package dshhome

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

// ErrFormat: the document is not one this package knows (another dsh version, or cut short).
var ErrFormat = errors.New("dshhome: unknown format")

// Where things are, below the home: path elements, joined by the caller's separator.
var (
	RegistryPath = []string{"storages", "workspace.json"}
	SummaryDir   = []string{"storages", "session_projcache", "sessions"}
	SessionsDir  = []string{"sessions"}
	// AttachmentsDir holds what sessions were given (a picture a tool read, one you sent), each
	// by its content's sha256: <first two hex digits>/<hex>, whatever its kind (attachments v1).
	AttachmentsDir = []string{"attachments", "v1", "objects"}
)

// Home is dsh's home at a machine, as dsh finds it there: the one its executor said (said), else
// DSH_HOME in env; "" for neither (then .dsh in the user's home).
func Home(said string, env []string) string {
	if said != "" {
		return said
	}
	home := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "DSH_HOME="); ok {
			home = v
		}
	}
	return home
}

// Attachment is where, below the home, the attachment handle names ("sha256:<hex>", as a
// session's record gives it) is kept, and its sha256 (hex); ok false for any other handle.
func Attachment(handle string) (elems []string, sum string, ok bool) {
	sum, ok = strings.CutPrefix(handle, "sha256:")
	if !ok || len(sum) != 64 || strings.Trim(sum, "0123456789abcdef") != "" {
		return nil, "", false
	}
	return append(slices.Clone(AttachmentsDir), sum[:2], sum), sum, true
}

// Workspace is one of the registry's: a folder (the machine's own path), its title in DSH
// Desktop, the sessions filed under it.
type Workspace struct {
	ID        string
	Title     string
	Path      string
	Sessions  []string
	UpdatedAt int64 // ms since the epoch; 0 if not known
}

// Registry is the workspace registry: its workspaces in DSH Desktop's order, and the sessions
// archived there.
type Registry struct {
	Workspaces []Workspace
	Archived   map[string]bool
}

// ParseRegistry reads storages/workspace.json (the "workspace" unit, version 2: a single JSON
// document whose tables.workspaces holds each record as it is).
func ParseRegistry(b []byte) (Registry, error) {
	var doc struct {
		Unit struct {
			Name    string `json:"name"`
			Version int    `json:"version"`
		} `json:"unit"`
		Global struct {
			WorkspaceIDs []string `json:"workspaceIds"`
			Archived     []string `json:"archivedSessionIds"`
		} `json:"global"`
		Tables struct {
			Workspaces map[string]struct {
				Path       string   `json:"path"`
				Title      string   `json:"title"`
				SessionIDs []string `json:"sessionIds"`
				UpdatedAt  string   `json:"updatedAt"`
			} `json:"workspaces"`
		} `json:"tables"`
	}
	if err := json.Unmarshal(b, &doc); err != nil || doc.Unit.Name != "workspace" || doc.Unit.Version != 2 {
		return Registry{}, ErrFormat
	}
	r := Registry{Archived: map[string]bool{}}
	for _, id := range doc.Global.Archived {
		r.Archived[id] = true
	}
	seen := map[string]bool{}
	add := func(id string) {
		w, ok := doc.Tables.Workspaces[id]
		if !ok || seen[id] || w.Path == "" {
			return
		}
		seen[id] = true
		r.Workspaces = append(r.Workspaces, Workspace{ID: id, Title: w.Title, Path: w.Path, Sessions: w.SessionIDs, UpdatedAt: millis(w.UpdatedAt)})
	}
	for _, id := range doc.Global.WorkspaceIDs {
		add(id)
	}
	// Records the order does not name (a registration under way): after, the latest first.
	var rest []string
	for id := range doc.Tables.Workspaces {
		if !seen[id] {
			rest = append(rest, id)
		}
	}
	slices.SortFunc(rest, func(a, b string) int {
		return int(millis(doc.Tables.Workspaces[b].UpdatedAt) - millis(doc.Tables.Workspaces[a].UpdatedAt))
	})
	for _, id := range rest {
		add(id)
	}
	return r, nil
}

func millis(s string) int64 {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// Summary is what a session's projection cache says of it.
type Summary struct {
	Cwd   string
	Title string
	Last  int64 // ms since the epoch of the last message; 0 if not known
	Ended bool  // a turn ran and none is open now (turnBoundary)
}

// ParseSummary reads storages/session_projcache/sessions/<id>.json: a per-record document,
// {version, record: {identity, rows}}, each row {ver, seq, val}.
func ParseSummary(b []byte) (Summary, error) {
	var doc struct {
		Record *struct {
			Identity struct {
				Cwd string `json:"cwd"`
			} `json:"identity"`
			Rows struct {
				Title struct {
					Val string `json:"val"`
				} `json:"title"`
				Time struct {
					Val struct {
						LastMessage int64 `json:"lastMessageTime"`
					} `json:"val"`
				} `json:"timeContext"`
				Turn struct {
					Val *struct {
						Open     *int64 `json:"openTurnStartSeq"`
						LastTurn int    `json:"lastTurn"`
					} `json:"val"`
				} `json:"turnBoundary"`
			} `json:"rows"`
		} `json:"record"`
	}
	if err := json.Unmarshal(b, &doc); err != nil || doc.Record == nil || doc.Record.Identity.Cwd == "" {
		return Summary{}, ErrFormat
	}
	r := doc.Record
	t := r.Rows.Turn.Val
	return Summary{Cwd: r.Identity.Cwd, Title: oneLine(r.Rows.Title.Val), Last: r.Rows.Time.Val.LastMessage, Ended: t != nil && t.Open == nil && t.LastTurn > 0}, nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// SaidBytes: a transcript longer than this (compressed) has said something; a shorter one is read
// whole to tell (Said). One with nothing said (DSH Desktop's new session: its settings alone) is
// under 1 KiB.
const SaidBytes = 16 << 10

// Said says whether anything was said in the whole transcript b (a run of zstd frames), as
// transcript.Dsh keeps it: a message of the user's (source "user": the others are dsh's for the
// model), the model's, or a command the user ran other than the mode ones DSH Desktop runs at
// every start (permission, plan) and compact.
func Said(b []byte) (bool, error) {
	d, err := zstd.NewReader(bytes.NewReader(b), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(64<<20))
	if err != nil {
		return false, err
	}
	defer d.Close()
	sc := bufio.NewScanner(d)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		var l struct {
			Type string `json:"type"`
			Data struct {
				Name   string `json:"name"`
				Source struct {
					Kind string `json:"kind"`
				} `json:"source"`
			} `json:"data"`
		}
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		switch l.Type {
		case "assistant/message":
			return true, nil
		case "user/message":
			if l.Data.Source.Kind == "user" {
				return true, nil
			}
		case "command/run":
			if l.Data.Source.Kind == "user" && l.Data.Name != "" && l.Data.Name != "permission" && l.Data.Name != "plan" && l.Data.Name != "compact" {
				return true, nil
			}
		}
	}
	return false, sc.Err()
}

// HeadBytes is how much of a transcript ParseHead wants: its first frame holds the header.
const HeadBytes = 64 << 10

// Head is a transcript's header line.
type Head struct {
	Cwd    string
	Parent string // the session that started it, for a subagent's
	Sub    bool   // a subagent's
}

// ParseHead reads the header line of a session.vN.jsonl.zstd from its first bytes (HeadBytes or
// the whole file): a run of zstd frames, the first one's first line {"type":"session", ...}.
func ParseHead(b []byte) (Head, error) {
	d, err := zstd.NewReader(bytes.NewReader(b), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(64<<20))
	if err != nil {
		return Head{}, err
	}
	defer d.Close()
	line, err := bufio.NewReaderSize(d, 64<<10).ReadSlice('\n')
	if err != nil {
		return Head{}, ErrFormat // no whole line: cut short, or not zstd
	}
	var h struct {
		Type          string `json:"type"`
		Cwd           string `json:"cwd"`
		Origin        string `json:"origin"`
		ParentSession string `json:"parentSession"`
	}
	if json.Unmarshal(line, &h) != nil || h.Type != "session" {
		return Head{}, ErrFormat
	}
	return Head{Cwd: h.Cwd, Parent: h.ParentSession, Sub: h.Origin == "subagent"}, nil
}
