package testagent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CodexModels is the file beside the fake Codex (its program's directory) naming, a line each,
// the models it lists, the first its default, as the account it is logged in to would: a test
// writes it to log in to another. Read as it starts, as Codex reads its login. None: fake-model
// alone. A model:level entry adds that effort to the model's low and high.
const CodexModels = "codex-models"

// CodexHold is a file beside the fake Codex: while it is there, model/list is not answered (a
// Codex slow to say its models).
const CodexHold = "codex-hold"

func codexModels() []string {
	b, err := os.ReadFile(filepath.Join(filepath.Dir(os.Args[0]), CodexModels))
	if ids := strings.Fields(string(b)); err == nil && len(ids) > 0 {
		return ids
	}
	return []string{"fake-model"}
}

// CodexVersion is the version the fake Codex says it is in initialize's userAgent.
const CodexVersion = "0.165.0"

// Codex is a fake `codex app-server` (stdio://): it opens a thread and takes what is said to it,
// answering nothing of its own. Enough for a session to be made, which is what a test that starts
// Codex needs; the real Codex would open a thread on the user's own account and write its rollout
// into their ~/.codex (2026-11-11: three tests left 95 of them there).
func Codex() int {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 1<<16), 1<<22)
	n := 0
	models := codexModels()
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(in.Bytes(), &m) != nil || m.Method == "" || len(m.ID) == 0 {
			continue // a notification, as initialized is
		}
		var result any = map[string]any{}
		switch m.Method {
		case "initialize":
			result = map[string]any{"userAgent": "codex_cli_rs/" + CodexVersion + " (fake)"}
		case "model/list":
			for {
				if _, err := os.Stat(filepath.Join(filepath.Dir(os.Args[0]), CodexHold)); err != nil {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			var data []map[string]any
			for i, model := range models {
				id, extra, _ := strings.Cut(model, ":")
				levels := []map[string]string{
					{"reasoningEffort": "low", "description": "low"},
					{"reasoningEffort": "high", "description": "high"},
				}
				if extra != "" {
					levels = append(levels, map[string]string{"reasoningEffort": extra, "description": extra})
				}
				data = append(data, map[string]any{
					"id": id, "displayName": id, "description": "the fake", "isDefault": i == 0,
					"defaultReasoningEffort": "low", "supportedReasoningEfforts": levels,
				})
			}
			result = map[string]any{"data": data}
		case "thread/start", "thread/resume":
			var p struct {
				ThreadID string `json:"threadId"`
				Model    string `json:"model"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if p.ThreadID == "" {
				p.ThreadID = codexThread(n)
				n++
			}
			result = map[string]any{"thread": map[string]any{"id": p.ThreadID}, "model": "fake-model", "approvalPolicy": "never"}
		case "turn/start":
			n++
			result = map[string]any{"turn": map[string]any{"id": codexThread(n)}}
		}
		b, _ := json.Marshal(map[string]any{"id": m.ID, "result": result})
		if _, err := fmt.Fprintf(os.Stdout, "%s\n", b); err != nil {
			return 1
		}
	}
	return 0
}

// codexThread is a thread or turn id the fake opens: one by n, of the shape Codex's own.
func codexThread(n int) string {
	return "01a1c000-0000-7000-8000-" + fmt.Sprintf("%012d", n)
}
