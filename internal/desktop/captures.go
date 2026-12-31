package desktop

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/cuhost"
)

const captureSocketTimeout = 400 * time.Millisecond

func runtimeSocketPath() string {
	p, err := configPath()
	if err != nil || p == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(p), "runtime.sock")
}

func localServerSocketPath() string {
	cfg, err := config.Load(localPath())
	if err != nil {
		return ""
	}
	return cfg.SocketPath()
}

// serveRuntimeCaptures exposes the background runtime's cuhost capture list and stop
// endpoint over a 0600 local Unix socket beside app.json.
func serveRuntimeCaptures(ctx context.Context, cuh *cuhost.Host, logf func(string, ...any)) func() {
	sock := runtimeSocketPath()
	if sock == "" || cuh == nil {
		return func() {}
	}
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		logf("runtime: capture socket dir: %v", err)
		return func() {}
	}
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		logf("runtime: capture socket listen %s: %v", sock, err)
		return func() {}
	}
	_ = os.Chmod(sock, 0o600)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /captures", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(cuh.Captures())
	})
	mux.HandleFunc("POST /captures/stop", func(w http.ResponseWriter, r *http.Request) {
		var req api.CUCaptureStop
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if req.All {
			cuh.StopAllCaptures()
		} else if id := strings.TrimSpace(req.ID); id != "" {
			cuh.StopCapture(id)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(cuh.Captures())
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			logf("runtime: capture socket serve: %v", err)
		}
	}()
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = srv.Close()
		case <-done:
		}
	}()
	return func() {
		close(done)
		_ = srv.Close()
		_ = os.Remove(sock)
	}
}

func doCaptureSocket(ctx context.Context, sock, method, path string, body any) []api.CUCapture {
	if sock == "" {
		return nil
	}
	hc := socketClient(sock, captureSocketTimeout)
	defer hc.CloseIdleConnections()
	var rd *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil
		}
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://ir"+path, rd)
	if err != nil {
		return nil
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var out api.CUCaptures
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return nil
	}
	return out.Active
}

func mergeCaptures(parts ...[]api.CUCapture) api.CUCaptures {
	seen := map[string]struct{}{}
	active := make([]api.CUCapture, 0)
	for _, list := range parts {
		for _, c := range list {
			if c.ID == "" {
				continue
			}
			if _, ok := seen[c.ID]; ok {
				continue
			}
			seen[c.ID] = struct{}{}
			active = append(active, c)
		}
	}
	slices.SortFunc(active, func(a, b api.CUCapture) int {
		if d := cmp.Compare(a.Since, b.Since); d != 0 {
			return d
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return api.CUCaptures{Active: active}
}

// queryAllCaptures aggregates active screen captures from the local Link/server daemon
// and the local desktop runtime (Lite Bash joins).
func queryAllCaptures(ctx context.Context) api.CUCaptures {
	cctx, cancel := context.WithTimeout(ctx, captureSocketTimeout)
	defer cancel()
	srvCaps := doCaptureSocket(cctx, localServerSocketPath(), http.MethodGet, "/v1/internal/cu/captures", nil)
	rtCaps := doCaptureSocket(cctx, runtimeSocketPath(), http.MethodGet, "/captures", nil)
	return mergeCaptures(srvCaps, rtCaps)
}

// stopCaptures forwards a stop request to both local sockets and returns the remaining active captures.
func stopCaptures(ctx context.Context, req api.CUCaptureStop) api.CUCaptures {
	cctx, cancel := context.WithTimeout(ctx, captureSocketTimeout)
	defer cancel()
	srvCaps := doCaptureSocket(cctx, localServerSocketPath(), http.MethodPost, "/v1/internal/cu/captures/stop", req)
	rtCaps := doCaptureSocket(cctx, runtimeSocketPath(), http.MethodPost, "/captures/stop", req)
	return mergeCaptures(srvCaps, rtCaps)
}

func captureKindLabel(kind string) string {
	switch kind {
	case "stream":
		return say("预览")
	case "script":
		return say("脚本")
	case "record":
		return say("录屏")
	default:
		return kind
	}
}

func captureLine(c api.CUCapture) string {
	var parts []string
	if c.By != nil {
		if c.By.Name != "" {
			parts = append(parts, c.By.Name)
		}
		if c.By.Node != "" {
			parts = append(parts, c.By.Node)
		}
		if c.By.Channel != "" {
			parts = append(parts, c.By.Channel)
		}
	}
	if c.Target != "" {
		parts = append(parts, c.Target)
	}
	if k := captureKindLabel(c.Kind); k != "" {
		parts = append(parts, k)
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%s", c.ID)
	}
	return strings.Join(parts, " · ")
}

func captureSignature(list []api.CUCapture) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	for _, c := range list {
		b.WriteString(c.ID)
		b.WriteByte('|')
		b.WriteString(c.Target)
		b.WriteByte(';')
	}
	return b.String()
}
