package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	cu "github.com/kumoSleeping/iridium/icu"
)

// ScriptStepResult records one executed line in `ir cu run`.
type ScriptStepResult struct {
	InputMethod     string `json:"input_method,omitempty"`
	info            string
	Index           int    `json:"index"`
	Line            string `json:"line"`
	Seq             int    `json:"seq,omitempty"`
	MarksCount      int    `json:"marks_count,omitempty"`
	Marked          string `json:"marked,omitempty"`
	Changed         *bool  `json:"changed,omitempty"`
	SettledReason   string `json:"settled_reason,omitempty"`
	Offscreen       bool   `json:"offscreen,omitempty"` // its window is not on the screen now
	Covered         bool   `json:"covered,omitempty"`   // other windows hide all of its window
	Interrupted     bool   `json:"interrupted,omitempty"`
	InterruptReason string `json:"interrupt_reason,omitempty"`
	ElapsedMS       int64  `json:"elapsed_ms"`
	Error           string `json:"error,omitempty"`
}

// RunResult is returned by `ir cu run <script|->`.
type RunResult struct {
	Completed     int                `json:"completed"`
	Total         int                `json:"total"`
	StoppedReason string             `json:"stopped_reason,omitempty"`
	FinalMarked   string             `json:"final_marked,omitempty"`
	Steps         []ScriptStepResult `json:"steps"`
}

func runScriptCmd(ctx context.Context, eng *cu.Engine, args []string, plain bool) int {
	fs := newFS("run")
	stopNoChange := fs.Bool("stop-on-no-change", false, "abort script if an action reports changed=false")
	saveAll := fs.Bool("save-all", false, "encode and save marked screenshots for every intermediate step")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"stop-on-no-change": true, "save-all": true})); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: ir cu run <script-file|-> [--stop-on-no-change]")
		return 2
	}
	src := fs.Arg(0)
	var r io.Reader
	if src == "-" {
		r = os.Stdin
	} else {
		f, err := os.Open(src)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ir cu run: %v\n", err)
			return 1
		}
		defer f.Close()
		r = f
	}

	res, err := RunScript(ctx, eng, r, *stopNoChange, *saveAll)
	if err != nil {
		return finish(nil, err, plain)
	}
	code := finish(res, nil, plain)
	if res.StoppedReason != "" {
		return 1
	}
	return code
}

// Text is the same summary as ir cu run --plain, or the requested information
// for a single status, windows, resolve, version or display command.
func (res RunResult) Text() string {
	if len(res.Steps) == 1 && res.Steps[0].info != "" {
		return res.Steps[0].info
	}
	var b strings.Builder
	printPlain(&b, res)
	return strings.TrimSpace(b.String())
}

// RunScript executes commands on one engine, stopping on the first error or
// interception. Script lines never open files or start another script.
func RunScript(ctx context.Context, eng *cu.Engine, r io.Reader, stopNoChange, saveAll bool) (RunResult, error) {
	var lines []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines = append(lines, line)
	}
	if err := sc.Err(); err != nil {
		return RunResult{}, fmt.Errorf("read script: %w", err)
	}

	// A button left down by the script is let go when it ends, however it ends.
	defer eng.Release()
	eng.BeginScript()
	defer eng.EndScript()
	res := RunResult{
		Total: len(lines),
		Steps: make([]ScriptStepResult, 0, len(lines)),
	}
	for i, line := range lines {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		start := time.Now()
		tokens, err := splitScriptLine(line)
		if err != nil {
			res.Steps = append(res.Steps, ScriptStepResult{
				Index: i + 1, Line: line, Error: err.Error(), ElapsedMS: time.Since(start).Milliseconds(),
			})
			res.StoppedReason = "parse_error"
			break
		}
		// Accept a command copied from either CLI spelling.
		if len(tokens) >= 2 && (tokens[0] == "ir" || tokens[0] == "iridium") && tokens[1] == "cu" {
			tokens = tokens[2:]
		} else if len(tokens) > 0 && tokens[0] == "ir-cu" {
			tokens = tokens[1:]
		}
		if len(tokens) == 0 {
			res.Steps = append(res.Steps, ScriptStepResult{Index: i + 1, Line: line, Error: "missing command"})
			res.StoppedReason = "parse_error"
			break
		}
		cmd, rest := tokens[0], tokens[1:]
		step := ScriptStepResult{Index: i + 1, Line: line}

		if cmd == "sleep" {
			if len(rest) != 1 {
				step.Error = "usage: sleep <seconds>"
				res.Steps = append(res.Steps, step)
				res.StoppedReason = "error"
				break
			}
			sec, err := strconv.ParseFloat(rest[0], 64)
			if err != nil || !(sec >= 0 && sec <= 30) {
				step.Error = fmt.Sprintf("invalid sleep seconds %q (0..30)", rest[0])
				res.Steps = append(res.Steps, step)
				res.StoppedReason = "error"
				break
			}
			select {
			case <-ctx.Done():
				return res, ctx.Err()
			case <-time.After(time.Duration(sec * float64(time.Second))):
			}
			step.ElapsedMS = time.Since(start).Milliseconds()
			res.Steps = append(res.Steps, step)
			res.Completed++
			continue
		}

		// The final step or an interception needs an image. Earlier steps
		// only need coordinates unless the CLI requested every frame.
		eng.SetScriptFastMode(!saveAll && i+1 < len(lines), i > 0)
		out, err := dispatchAction(ctx, eng, cmd, rest)
		eng.SetScriptFastMode(false, false)
		step.ElapsedMS = time.Since(start).Milliseconds()
		if err != nil {
			step.Error = err.Error()
			res.Steps = append(res.Steps, step)
			res.StoppedReason = "error"
			break
		}
		if sr, ok := out.(cu.StepResult); ok {
			step.Seq = sr.Seq
			step.InputMethod = sr.InputMethod
			step.MarksCount = sr.MarksCount
			step.Marked = sr.Marked
			step.Changed = sr.Changed
			step.SettledReason = sr.SettledReason
			step.Offscreen = sr.Window != nil && sr.Window.Offscreen
			step.Covered = sr.Window != nil && sr.Window.Covered
			step.Interrupted = sr.Interrupted
			step.InterruptReason = sr.InterruptReason
			if sr.Marked != "" {
				res.FinalMarked = sr.Marked
			}
			res.Steps = append(res.Steps, step)
			if sr.Interrupted {
				res.StoppedReason = "interrupted:" + sr.InterruptReason
				break
			}
			res.Completed++
			if stopNoChange && sr.Changed != nil && !*sr.Changed {
				res.StoppedReason = "no_change"
				break
			}
		} else {
			var b strings.Builder
			printPlain(&b, out)
			step.info = strings.TrimSpace(b.String())
			res.Steps = append(res.Steps, step)
			res.Completed++
		}
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	// The last capture can precede an error, a sleep or an info command.
	if path, err := eng.FlushLastFrame(); err != nil {
		return res, err
	} else if path != "" {
		res.FinalMarked = path
	}
	return res, nil
}

// splitScriptLine parses a single command line with basic single/double quotes and backslash escapes.
func splitScriptLine(line string) ([]string, error) {
	var out []string
	var cur strings.Builder
	inToken := false
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			if c == '\\' && quote == '"' && i+1 < len(line) {
				i++
				cur.WriteByte(line[i])
				continue
			}
			cur.WriteByte(c)
			continue
		}
		switch c {
		case ' ', '\t':
			if inToken {
				out = append(out, cur.String())
				cur.Reset()
				inToken = false
			}
		case '"', '\'':
			quote = c
			inToken = true
		case '#':
			if !inToken {
				return out, nil
			}
			cur.WriteByte(c)
		case '\\':
			if i+1 < len(line) {
				i++
				cur.WriteByte(line[i])
				inToken = true
			}
		default:
			cur.WriteByte(c)
			inToken = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote in %q", line)
	}
	if inToken {
		out = append(out, cur.String())
	}
	return out, nil
}
