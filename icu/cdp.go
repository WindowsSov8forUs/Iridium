package icu

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type cdpTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// discoverCDPPort finds a loopback DevTools port for win if the process itself
// was started with --remote-debugging-port=N or ICU_CDP_PORT/ICU_CDP_URL is set.
func discoverCDPPort(win Window) (string, bool) {
	if raw := strings.TrimSpace(os.Getenv("ICU_CDP_URL")); raw != "" {
		if base, ok := sanitizeLoopbackHTTP(raw); ok {
			return base, true
		}
	}
	if p := strings.TrimSpace(os.Getenv("ICU_CDP_PORT")); p != "" {
		if port, err := strconv.Atoi(p); err == nil && port > 0 && port < 65536 {
			return fmt.Sprintf("http://127.0.0.1:%d", port), true
		}
	}
	if win.PID <= 0 {
		return "", false
	}
	if port, ok := processDebugPort(win.PID); ok {
		return fmt.Sprintf("http://127.0.0.1:%d", port), true
	}
	return "", false
}

func sanitizeLoopbackHTTP(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	host := u.Hostname()
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return "", false
		}
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host, "/"), true
}

func processDebugPort(pid int32) (int, bool) {
	var args []string
	switch runtime.GOOS {
	case "linux":
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err != nil {
			return 0, false
		}
		for _, part := range bytes.Split(b, []byte{0}) {
			if len(part) > 0 {
				args = append(args, string(part))
			}
		}
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/bin/ps", "-p", strconv.Itoa(int(pid)), "-o", "args=").Output()
		if err != nil {
			return 0, false
		}
		args = strings.Fields(string(out))
	default:
		return 0, false
	}
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--remote-debugging-port="); ok {
			if port, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && port > 0 && port < 65536 {
				return port, true
			}
		}
		if a == "--remote-debugging-port" && i+1 < len(args) {
			if port, err := strconv.Atoi(strings.TrimSpace(args[i+1])); err == nil && port > 0 && port < 65536 {
				return port, true
			}
		}
	}
	return 0, false
}

func findCDPTarget(ctx context.Context, baseURL string, win Window) (cdpTarget, bool) {
	cctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, baseURL+"/json/list", nil)
	if err != nil {
		return cdpTarget{}, false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return cdpTarget{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return cdpTarget{}, false
	}
	var targets []cdpTarget
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return cdpTarget{}, false
	}
	var pages []cdpTarget
	for _, t := range targets {
		if t.Type == "page" && t.WebSocketDebuggerURL != "" {
			pages = append(pages, t)
		}
	}
	if len(pages) == 0 {
		return cdpTarget{}, false
	}
	want := strings.ToLower(strings.TrimSpace(win.Title))
	if want != "" {
		for _, p := range pages {
			pt := strings.ToLower(strings.TrimSpace(p.Title))
			if pt != "" && (pt == want || strings.Contains(want, pt) || strings.Contains(pt, want)) {
				return p, true
			}
		}
	}
	if len(pages) == 1 {
		return pages[0], true
	}
	return cdpTarget{}, false
}

type cdpSession struct {
	mu   sync.Mutex
	conn *websocket.Conn
	seq  int
}

func dialCDP(ctx context.Context, wsURL string) (*cdpSession, error) {
	u, err := url.Parse(wsURL)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") {
		return nil, fmt.Errorf("invalid CDP websocket URL")
	}
	host := u.Hostname()
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return nil, errors.New("refusing non-loopback CDP endpoint")
		}
	}
	dctx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()
	conn, _, err := websocket.Dial(dctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(32 << 20)
	return &cdpSession{conn: conn}, nil
}

func (s *cdpSession) Close() error {
	if s == nil || s.conn == nil {
		return nil
	}
	return s.conn.Close(websocket.StatusNormalClosure, "")
}

func (s *cdpSession) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	id := s.seq
	req, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := s.conn.Write(cctx, websocket.MessageText, req); err != nil {
		return nil, err
	}
	for {
		_, data, err := s.conn.Read(cctx)
		if err != nil {
			return nil, err
		}
		var msg struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(data, &msg); err != nil || msg.ID != id {
			continue // skip CDP events
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("CDP %s: %s (%d)", method, msg.Error.Message, msg.Error.Code)
		}
		return msg.Result, nil
	}
}

// cdpCaptureWindow captures a Chromium/Electron page directly via DevTools
// Page.captureScreenshot when the window exposes a loopback debugging port.
func cdpCaptureWindow(ctx context.Context, win Window) (image.Image, bool, error) {
	base, ok := discoverCDPPort(win)
	if !ok {
		return nil, false, nil
	}
	target, ok := findCDPTarget(ctx, base, win)
	if !ok {
		return nil, false, nil
	}
	sess, err := dialCDP(ctx, target.WebSocketDebuggerURL)
	if err != nil {
		return nil, false, nil
	}
	defer sess.Close()
	raw, err := sess.call(ctx, "Page.captureScreenshot", map[string]any{"format": "png"})
	if err != nil {
		return nil, false, nil
	}
	var out struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Data == "" {
		return nil, false, nil
	}
	pngBytes, err := base64.StdEncoding.DecodeString(out.Data)
	if err != nil {
		return nil, false, nil
	}
	img, _, err := image.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, false, nil
	}
	return img, true, nil
}

// cdpInput drives a Chromium/Electron window via DevTools Input.* commands,
// delivering background CSS :hover, clicks, drags, wheel events, Unicode text,
// and modifier shortcuts even while completely occluded.
type cdpInput struct {
	win     Window
	sess    *cdpSession
	pointFn func(FloatPoint, bool)
	mods    []Modifier
	buttons int
}

func openCDPInput(ctx context.Context, win Window, pointFn func(FloatPoint, bool)) (Input, bool) {
	base, ok := discoverCDPPort(win)
	if !ok {
		return nil, false
	}
	target, ok := findCDPTarget(ctx, base, win)
	if !ok {
		return nil, false
	}
	sess, err := dialCDP(ctx, target.WebSocketDebuggerURL)
	if err != nil {
		return nil, false
	}
	return &cdpInput{win: win, sess: sess, pointFn: pointFn}, true
}

func (c *cdpInput) Point(pt FloatPoint, pressed bool) {
	if c.pointFn != nil {
		c.pointFn(pt, pressed)
	}
}

func (c *cdpInput) Hold(mods []Modifier) { c.mods = mods }
func (c *cdpInput) Done() {
	if c.sess != nil {
		s := c.sess
		c.sess = nil
		_ = s.Close()
	}
}
func (c *cdpInput) LastInputMethod() string { return "cdp" }

func (c *cdpInput) local(pt FloatPoint) (float64, float64) {
	return pt.X - c.win.OriginX, pt.Y - c.win.OriginY
}

func cdpModMask(mods []Modifier) int {
	var m int
	for _, mod := range mods {
		switch mod {
		case ModAlt:
			m |= 1
		case ModCtrl:
			m |= 2
		case ModMeta:
			m |= 4
		case ModShift:
			m |= 8
		}
	}
	return m
}

func cdpButtonName(btn Button) (string, int) {
	switch btn {
	case ButtonRight:
		return "right", 2
	case ButtonMiddle:
		return "middle", 4
	default:
		return "left", 1
	}
}

func (c *cdpInput) Move(pt FloatPoint) error {
	x, y := c.local(pt)
	_, err := c.sess.call(context.Background(), "Input.dispatchMouseEvent", map[string]any{
		"type":      "mouseMoved",
		"x":         x,
		"y":         y,
		"modifiers": cdpModMask(c.mods),
		"buttons":   c.buttons,
	})
	if err == nil {
		c.Point(pt, c.buttons != 0)
	}
	return err
}

func (c *cdpInput) DragMove(pt FloatPoint, _ Button) error { return c.Move(pt) }

func (c *cdpInput) MouseButton(pt FloatPoint, btn Button, down bool, clickState int) error {
	x, y := c.local(pt)
	name, mask := cdpButtonName(btn)
	evType := "mouseReleased"
	if down {
		evType = "mousePressed"
		c.buttons |= mask
	} else {
		c.buttons &^= mask
	}
	if clickState < 1 {
		clickState = 1
	}
	_, err := c.sess.call(context.Background(), "Input.dispatchMouseEvent", map[string]any{
		"type":       evType,
		"x":          x,
		"y":          y,
		"button":     name,
		"buttons":    c.buttons,
		"clickCount": clickState,
		"modifiers":  cdpModMask(c.mods),
	})
	if err == nil {
		c.Point(pt, down)
	}
	return err
}

func (c *cdpInput) Scroll(pt FloatPoint, dx, dy int) error {
	x, y := c.local(pt)
	_, err := c.sess.call(context.Background(), "Input.dispatchMouseEvent", map[string]any{
		"type":      "mouseWheel",
		"x":         x,
		"y":         y,
		"deltaX":    float64(dx * 60),
		"deltaY":    float64(-dy * 60), // positive dy = scroll up = negative deltaY in DOM
		"modifiers": cdpModMask(c.mods),
	})
	return err
}

func (c *cdpInput) TypeText(text string, _ bool) error {
	if text == "" {
		return nil
	}
	_, err := c.sess.call(context.Background(), "Input.insertText", map[string]any{"text": text})
	return err
}

func (c *cdpInput) PressKey(mods []Modifier, key KeyCode) error {
	k, code, vk := cdpKeyInfo(key)
	mask := cdpModMask(mods)
	params := map[string]any{
		"type":                  "rawKeyDown",
		"key":                   k,
		"code":                  code,
		"windowsVirtualKeyCode": vk,
		"nativeVirtualKeyCode":  vk,
		"modifiers":             mask,
	}
	if len(k) == 1 && mask&(2|4) == 0 {
		params["text"] = k
		params["unmodifiedText"] = k
	}
	if _, err := c.sess.call(context.Background(), "Input.dispatchKeyEvent", params); err != nil {
		return err
	}
	params["type"] = "keyUp"
	delete(params, "text")
	delete(params, "unmodifiedText")
	_, err := c.sess.call(context.Background(), "Input.dispatchKeyEvent", params)
	return err
}

func (c *cdpInput) ZoomKeys() string {
	if runtime.GOOS == "darwin" {
		return "cmd"
	}
	return "ctrl"
}

func (c *cdpInput) PinchZoom(_ FloatPoint, delta int) error {
	mod := ModCtrl
	if runtime.GOOS == "darwin" {
		mod = ModMeta
	}
	key := KeyCode("=")
	steps := delta
	if delta < 0 {
		key = "-"
		steps = -delta
	}
	for range steps {
		if err := c.PressKey([]Modifier{mod}, key); err != nil {
			return err
		}
	}
	return nil
}

func cdpKeyInfo(key KeyCode) (domKey, code string, vk int) {
	special := map[KeyCode][3]any{
		"enter": {"Enter", "Enter", 13}, "tab": {"Tab", "Tab", 9}, "space": {" ", "Space", 32},
		"backspace": {"Backspace", "Backspace", 8}, "delete": {"Delete", "Delete", 46}, "esc": {"Escape", "Escape", 27},
		"home": {"Home", "Home", 36}, "end": {"End", "End", 35}, "pageup": {"PageUp", "PageUp", 33}, "pagedown": {"PageDown", "PageDown", 34},
		"left": {"ArrowLeft", "ArrowLeft", 37}, "up": {"ArrowUp", "ArrowUp", 38}, "right": {"ArrowRight", "ArrowRight", 39}, "down": {"ArrowDown", "ArrowDown", 40},
	}
	if v, ok := special[key]; ok {
		return v[0].(string), v[1].(string), v[2].(int)
	}
	s := string(key)
	if len(s) == 1 {
		c := s[0]
		if c >= 'a' && c <= 'z' {
			upper := strings.ToUpper(s)
			return s, "Key" + upper, int(upper[0])
		}
		if c >= '0' && c <= '9' {
			return s, "Digit" + s, int(c)
		}
		return s, s, int(c)
	}
	if strings.HasPrefix(s, "f") {
		if n, err := strconv.Atoi(s[1:]); err == nil && n >= 1 && n <= 12 {
			f := strings.ToUpper(s)
			return f, f, 111 + n
		}
	}
	return s, s, 0
}
