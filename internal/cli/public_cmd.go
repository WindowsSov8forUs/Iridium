package cli

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// publicCmd is ir public (docs/public.md "命令行"), a front of the daemon's steps (public.Flow),
// the same the web page shows:
//
//	ir public                          on: the address, how, the state; off: asks how, then goes
//	ir public cloudflare [--host <h>]  through a Cloudflare tunnel (--host: the address wanted)
//	ir public url <address>            one's own address (a reverse proxy, Tailscale Funnel …)
//	ir public off
//
// Looking is anyone's; turning it on or off a person's, at a terminal.
func publicCmd(e adminEnv, args []string, stdout, stderr io.Writer) int {
	var req *api.StartPublic
	off := false
	switch {
	case len(args) == 0:
	case len(args) == 1 && args[0] == "off":
		off = true
	case len(args) == 2 && (args[0] == "--host" || args[0] == "-host"): // iridium install -public
		req = &api.StartPublic{Method: "cloudflare", Host: args[1]}
	case args[0] == "cloudflare" && len(args) == 1:
		req = &api.StartPublic{Method: "cloudflare"}
	case args[0] == "cloudflare" && len(args) == 3 && (args[1] == "--host" || args[1] == "-host"):
		req = &api.StartPublic{Method: "cloudflare", Host: args[2]}
	case args[0] == "url" && len(args) == 2:
		req = &api.StartPublic{Method: "url", URL: args[1]}
	default:
		fmt.Fprintln(stderr, "用法：ir public | ir public cloudflare [--host <地址>] | ir public url <地址> | ir public off")
		return 2
	}
	var st api.PublicState
	if _, err := e.call("GET", "/v1/internal/public", nil, &st); err != nil {
		return failed(stderr, "public", err)
	}
	person := e.tty && !e.agent
	if len(args) == 0 && st.Origin != "" {
		printPublic(stdout, st)
		// This machine's browser: a link of its own, once, for a while (docs/public.md "本机窗口").
		var lw api.LocalWindow
		if !e.agent {
			if _, err := e.call("POST", "/v1/internal/public/local", nil, &lw); err == nil {
				fmt.Fprintf(stdout, "本机  %s（%s 前有效，用一次）\n", lw.Link, time.UnixMilli(lw.Expires).Format("15:04"))
			}
		}
		return 0
	}
	if !person {
		fmt.Fprintln(stderr, "公网访问：关。开启、关闭要本人在终端里跑 ir public（或在网页 管理 › Iridium 里）；agent 不能替你跑。")
		return 2
	}
	in := bufio.NewReader(e.stdin)
	switch {
	case off:
		if _, err := e.call("DELETE", "/v1/internal/public", nil, nil); err != nil {
			return failed(stderr, "public", err)
		}
		fmt.Fprintln(stdout, "公网访问：关")
		return 0
	case req != nil:
		if _, err := e.call("POST", "/v1/internal/public/flow", req, nil); err != nil {
			return failed(stderr, "public", err)
		}
	case st.Flow.Running:
	case st.Flow.Method != "":
		// Begun before and stopped: on from there.
		if _, err := e.call("POST", "/v1/internal/public/flow/retry", nil, nil); err != nil {
			return failed(stderr, "public", err)
		}
	default:
		fmt.Fprint(stdout, "方式\n  1  Cloudflare        Cloudflare 上的域名\n  2  自己的地址        反向代理、Tailscale Funnel 等\n选择 [1]: ")
		r := &api.StartPublic{Method: "cloudflare"}
		if line(in) == "2" {
			fmt.Fprintf(stdout, "转到      %s\n地址: ", st.Flow.Local)
			r = &api.StartPublic{Method: "url", URL: line(in)}
		}
		if _, err := e.call("POST", "/v1/internal/public/flow", r, nil); err != nil {
			return failed(stderr, "public", err)
		}
	}
	return e.followPublic(in, stdout, stderr)
}

func line(in *bufio.Reader) string {
	s, _ := in.ReadString('\n')
	return strings.TrimSpace(s)
}

var stepName = map[string]string{"cloudflared": "cloudflared", "login": "授权", "host": "子域名", "tunnel": "隧道", "check": "外网检查"}

var noteWords = map[string]string{"running": "运行中", "checking": "检查中 %s 秒", "download_failed": "下载失败", "unauthorized": "未授权",
	"no_domain": "读不到域名", "dns_taken": "已有 DNS 记录", "bad_name": "只用字母、数字和 -", "error": "出错", "not_address": "不是地址",
	"not_https": "不是 HTTPS", "timeout": "超时", "unreachable": "不可达 %s", "not_this": "不是这台 Iridium", "not_outside": "无法区分外网请求", "forwarded_unmarked": "转发未标明来源"}

var noteCode = regexp.MustCompile(`^([a-z_]+)(?: (\d+))?$`)

// noteText is a step's note in words (the web page's noteText).
func noteText(n string) string {
	m := noteCode.FindStringSubmatch(n)
	if m == nil {
		return n
	}
	w, ok := noteWords[m[1]]
	if !ok {
		return n
	}
	if strings.Contains(w, "%s") {
		return fmt.Sprintf(w, m[2])
	}
	return w
}

// followPublic shows the steps as the daemon does them, a line each (the one at work rewritten
// in place), asks the subdomain when it is asked, and ends when the run does.
func (e adminEnv) followPublic(in *bufio.Reader, stdout, stderr io.Writer) int {
	shown := map[string]string{}
	link, live := "", "" // the link shown; the line being rewritten
	for {
		var st api.PublicState
		if _, err := e.call("GET", "/v1/internal/public", nil, &st); err != nil {
			return failed(stderr, "public", err)
		}
		f := st.Flow
		for _, s := range f.Steps {
			text := fmt.Sprintf("%-12s %s", stepName[s.Key], noteText(s.Note))
			switch s.State {
			case "run":
				if text != live {
					fmt.Fprintf(stdout, "\r\033[K… %s", text)
					live = text
				}
			case "done", "fail":
				if shown[s.Key] != s.State+text {
					mark := "✓"
					if s.State == "fail" {
						mark = "✗"
					}
					fmt.Fprintf(stdout, "\r\033[K%s %s\n", mark, text)
					shown[s.Key], live = s.State+text, ""
				}
			}
		}
		if f.Link != "" && f.Link != link {
			fmt.Fprintf(stdout, "\r\033[K  在浏览器里打开，登录 Cloudflare、选域名：\n  %s\n", f.Link)
			link, live = f.Link, ""
		}
		if f.Ask != "" {
			fmt.Fprintf(stdout, "\r\033[K子域名（.%s）[%s]: ", f.Domain, f.Ask)
			a := line(in)
			if a == "" {
				a = f.Ask
			}
			delete(shown, "host")
			if _, err := e.call("POST", "/v1/internal/public/flow/answer", api.PublicAnswer{Host: a}, nil); err != nil {
				return failed(stderr, "public", err)
			}
			live = ""
			continue
		}
		if !f.Running {
			if live != "" {
				fmt.Fprintln(stdout)
			}
			if f.Done && st.Origin != "" {
				fmt.Fprintf(stdout, "公网访问  %s\n邀请      ir invite\n", st.Origin)
				return 0
			}
			fmt.Fprintln(stderr, "停在出错的那一步；再跑 ir public 接着做。")
			return 1
		}
		time.Sleep(400 * time.Millisecond)
	}
}

// printPublic says where it is on: the address, how, the tunnel.
func printPublic(w io.Writer, st api.PublicState) {
	how := "自己的地址"
	if st.Method == "cloudflare" {
		how = "Cloudflare"
	}
	fmt.Fprintf(w, "地址  %s\n方式  %s\n", st.Origin, how)
	if st.Method == "cloudflare" {
		state := "已断开"
		if st.Tunnel {
			state = "运行中"
		}
		fmt.Fprintf(w, "状态  %s\n", state)
	}
}
