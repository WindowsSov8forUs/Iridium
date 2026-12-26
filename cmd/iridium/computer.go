package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/desktop"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/irhelp"
)

// iridium computer (docs/exec.md "安装"): this computer as a computer of other Iridiums, for
// one with no window. It changes the settings the runtime follows (internal/desktop, the same the
// app's page changes) and reads what the runtime says of each join; the joining is the runtime's.

const computerUsage = `  ir computer join <address> [--name <name>] [--roots a,b] [--no-shell] [--cu] [--proxy]
                                   this computer as a computer of that Iridium (its files,
                                   command lines, or Computer Use there): a person there allows
                                   it by the code shown; --cu: enable Computer Use
  ir computer ls                   the Iridiums joined: this computer's name, state, terms at each
  ir computer leave <address>      not joined there any more
`

// computerCmd is iridium computer: join, ls, leave; or the line a person's own page gives
// (<address> <code>, computerCode).
func computerCmd(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "join":
			return computerJoin(args[1:], os.Stdout, os.Stderr)
		case "ls":
			return computerLs(os.Stdout)
		case "leave":
			return computerLeave(args[1:], os.Stdout, os.Stderr)
		case "help":
			fmt.Print(irhelp.Command("computer"))
			return 0
		}
	}
	return computerCode(args)
}

// parseAll parses fs's flags wherever they are among args: the words that are not flags.
func parseAll(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for rest := args; ; {
		if err := fs.Parse(rest); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos, rest = append(pos, fs.Arg(0)), fs.Args()[1:]
	}
}

// Hooks for tests: the runtime had running, a rename at an Iridium, and how the runtime's record
// is waited on.
var (
	ensureRuntimeFn = ensureRuntime
	renameAt        = desktop.RenameAt
	// joinSettle: the runtime's next look at the settings (every 2 s), before what it says is
	// taken as said of them; joinLimit: how long the outcome is waited for.
	joinSettle, joinPoll, joinLimit = 3 * time.Second, 500 * time.Millisecond, 10 * time.Minute
)

// computerJoin is ir computer join: the join put in the settings under the terms given (its
// name there only when given), paired by a card there unless paired already; the runtime started
// if it is not; then its outcome: connected, the code to compare there while it waits, or
// declined, or the name refused there (exit 1).
func computerJoin(args []string, stdout, stderr io.Writer) int {
	if refuseAgent("computer join") {
		return 2
	}
	fs := flag.NewFlagSet("computer join", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfg := fs.String("config", config.DefaultPath(), "")
	name := fs.String("name", "", "")
	roots := fs.String("roots", "", "")
	noShell := fs.Bool("no-shell", false, "")
	cu := fs.Bool("cu", false, "")
	proxy := fs.Bool("proxy", false, "")
	pos, err := parseAll(fs, args)
	if err != nil || len(pos) != 1 {
		fmt.Fprint(stderr, "usage:\n"+computerUsage)
		return 2
	}
	if *name != "" {
		n, err := gate.NormalizeName(*name)
		if err != nil {
			fmt.Fprintf(stderr, "ir computer join: 名字 %q 不能用（%v）\n", *name, err)
			return 2
		}
		*name = n
	}
	t, err := desktop.ParseTerms(pos, *name, *roots, *noShell)
	if err != nil {
		fmt.Fprintf(stderr, "ir computer join: %v\n", err)
		return 2
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	for k, f := range map[string]string{"roots": "roots", "shell": "no-shell", "cu": "cu", "proxy": "proxy"} {
		if !set[f] {
			t.Unset = append(t.Unset, k)
		}
	}
	a := t.Addrs[0]
	paired := desktop.Paired(a)
	t.CU, t.Proxy, t.Card = *cu, *proxy, !paired
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if paired && *name != "" {
		// Paired: its name there is changed there (refused there, nothing is changed here).
		if err := renameAt(ctx, a, *name); err != nil {
			if errors.Is(err, join.ErrNameTaken) {
				fmt.Fprintf(stderr, "名字 %s 在 %s 已被占用：换一个（--name）\n", *name, a)
				return 1
			}
			return failedCmd("computer join", err)
		}
	}
	if err := desktop.Join(t); err != nil {
		return failedCmd("computer join", err)
	}
	if err := ensureRuntimeFn(*cfg); err != nil {
		return failedCmd("computer join", err)
	}
	return waitJoin(ctx, a, stdout, stderr)
}

// waitJoin says how the join to a goes, from the runtime's record, till it ends one way or the
// other (or joinLimit, or ctx: it goes on in the runtime all the same).
func waitJoin(ctx context.Context, a string, stdout, stderr io.Writer) int {
	if !pause(ctx, joinSettle) {
		return 130
	}
	said := ""
	tell := func(line string) {
		if line != said {
			fmt.Fprintln(stdout, line)
			said = line
		}
	}
	for end := time.Now().Add(joinLimit); ; {
		st, running, ok := desktop.JoinStatus(a)
		switch {
		case !ok:
			// Taken away there as it was tried (the settings turn it off), or left meanwhile.
			fmt.Fprintf(stderr, "未接入 %s\n", a)
			return 1
		case !running:
			tell("ir 未运行（ir status）")
		case st.Up:
			fmt.Fprintf(stdout, "已连接 %s，名字 %s\n", a, st.Name)
			return 0
		case st.Status == join.ErrNameTaken.Error():
			fmt.Fprintf(stderr, "名字 %s 在 %s 已被占用：换一个，ir computer join %s --name <名字>\n", st.Name, a, a)
			return 1
		case strings.HasPrefix(st.Status, join.ErrBadName.Error()):
			fmt.Fprintf(stderr, "%s：%s，ir computer join %s --name <名字>\n", st.Status, st.Name, a)
			return 1
		case st.Status == join.ErrDenied.Error():
			fmt.Fprintf(stderr, "%s 拒绝了配对\n", a)
			return 1
		case st.Status != "" && st.Status != "连接中":
			tell(st.Status) // 配对码 1234：在 … 的网页上核对后允许; 无法配对 …
		}
		if time.Now().After(end) {
			fmt.Fprintln(stdout, "等待中（ir computer ls）")
			return 0
		}
		if !pause(ctx, joinPoll) {
			return 130
		}
	}
}

func pause(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// computerLs is iridium computer ls: a line for each Iridium joined.
func computerLs(stdout io.Writer) int {
	all, running := desktop.JoinStates()
	if len(all) == 0 {
		fmt.Fprintln(stdout, "未接入（ir computer join <地址>）")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "地址\t名字\t状态\t命令行\tCU\t文件夹")
	for _, s := range all {
		shell, cuWord, roots := "关", "关", "全部"
		if s.Shell {
			shell = "开"
		}
		if s.CU {
			cuWord = "开"
		}
		if len(s.Roots) > 0 {
			roots = strings.Join(s.Roots, ",")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", s.URL, s.Name, joinWord(s, running), shell, cuWord, roots)
	}
	_ = tw.Flush()
	return 0
}

// joinWord is a join's state, short.
func joinWord(s desktop.JoinState, running bool) string {
	switch {
	case !running:
		return "ir 未运行"
	case s.Up && s.RTT > 0:
		return fmt.Sprintf("已连接 %d ms", s.RTT)
	case s.Up:
		return "已连接"
	case s.Status == "":
		return "连接中"
	}
	return s.Status
}

// computerLeave is iridium computer leave: not joined there any more (the runtime disconnects;
// the TOKEN is kept, a join again needs no pairing).
func computerLeave(args []string, stdout, stderr io.Writer) int {
	if refuseAgent("computer leave") {
		return 2
	}
	if len(args) != 1 {
		fmt.Fprint(stderr, "usage:\n"+computerUsage)
		return 2
	}
	a, err := desktop.Normalize(args[0])
	if err == nil {
		err = desktop.Leave(a)
	}
	if err != nil {
		return failedCmd("computer leave", err)
	}
	fmt.Fprintf(stdout, "已退出 %s\n", a)
	return 0
}

// computerCode is ir computer <address> <code> [--proxy]: what the line a person's own page gives
// ends in (docs/exec.md "接入码"), not in the help. This computer joins that Iridium as the
// code's maker's computer: kept in the settings, ir started if it is not (with no Iridium of its
// own when it never ran here). A person runs it, never an agent.
func computerCode(args []string) int {
	if refuseAgent("computer") {
		return 2
	}
	fs := flag.NewFlagSet("ir computer", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfg := fs.String("config", config.DefaultPath(), "this computer's Iridium's config file")
	proxy := fs.Bool("proxy", false, "fetch iridium through that Iridium, not from GitHub")
	pos, err := parseAll(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) != 2 {
		fmt.Fprintln(os.Stderr, "ir computer: 这一行从网页上复制：设置 › 电脑 › 添加电脑，或设置 › 自己的名字 › 添加电脑（或 ir computer join <地址>）")
		return 2
	}
	t, err := desktop.ParseTerms(pos[:1], "", "", false)
	if err != nil {
		return failedCmd("computer", err)
	}
	t.Code, t.Proxy = pos[1], *proxy
	if err := desktop.Join(t); err != nil {
		return failedCmd("computer", err)
	}
	return applied("computer", *cfg)
}
