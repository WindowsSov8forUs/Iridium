package desktop

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	cu "github.com/kumoSleeping/iridium/icu"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/cuhost"
)

type stubCUBackend struct{ img image.Image }

func (b stubCUBackend) Permissions() cu.Permissions {
	return cu.Permissions{ScreenRecording: true, Accessibility: true}
}
func (b stubCUBackend) Displays() ([]cu.Display, error) {
	return []cu.Display{{Index: 0, ID: 1, Main: true, LogicalW: 320, LogicalH: 200, PixelW: 320, PixelH: 200, Scale: 1}}, nil
}
func (b stubCUBackend) Capture(_ context.Context, _ cu.Display) (image.Image, error) {
	return b.img, nil
}
func (b stubCUBackend) Input(cu.Window, *cu.Cursor) (cu.Input, error) { return nil, nil }
func (b stubCUBackend) AllWindows() ([]cu.Window, error)              { return nil, nil }

func TestDualSocketCaptureAggregationAndStop(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("IR_APP_CONFIG", filepath.Join(dir, "app.json"))
	t.Setenv("XDG_CONFIG_HOME", dir)
	localCfg := localPath()
	if err := os.MkdirAll(filepath.Dir(localCfg), 0o700); err != nil {
		t.Fatal(err)
	}
	srvSock := filepath.Join(dir, "ir.sock")
	if err := os.WriteFile(localCfg, []byte(`{"socket":"`+filepath.ToSlash(srvSock)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.RGBA{20, 90, 180, 255}}, image.Point{}, draw.Src)

	// 1. Runtime cuhost over runtime.sock.
	rtHost := cuhost.NewWith(func() (cu.Backend, error) { return stubCUBackend{img: img}, nil }, func() bool { return true })
	stopRT := serveRuntimeCaptures(t.Context(), rtHost, func(string, ...any) {})
	t.Cleanup(stopRT)
	subRT, unsubRT := rtHost.Subscribe("mac", 0, 0, cuhost.Tier("mini"), &api.CUBy{Name: "kumo", Node: "Kumo-2", Channel: "JoinCh"})
	defer unsubRT()

	// 2. Local server cuhost over ir.sock.
	srvHost := cuhost.NewWith(func() (cu.Backend, error) { return stubCUBackend{img: img}, nil }, func() bool { return true })
	ln, err := net.Listen("unix", srvSock)
	if err != nil {
		t.Skipf("unix socket unavailable: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/internal/cu/captures", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(srvHost.Captures())
	})
	mux.HandleFunc("POST /v1/internal/cu/captures/stop", func(w http.ResponseWriter, r *http.Request) {
		var req api.CUCaptureStop
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.All {
			srvHost.StopAllCaptures()
		} else if req.ID != "" {
			srvHost.StopCapture(req.ID)
		}
		_ = json.NewEncoder(w).Encode(srvHost.Captures())
	})
	httpSrv := &http.Server{Handler: mux}
	go httpSrv.Serve(ln)
	t.Cleanup(func() { _ = httpSrv.Close() })
	subSrv, unsubSrv := srvHost.Subscribe("host@mac", 0, 0, cuhost.Tier("high"), &api.CUBy{Name: "otae", Node: "otae", Channel: "LinkCh"})
	defer unsubSrv()

	all := queryAllCaptures(t.Context())
	if len(all.Active) != 2 {
		t.Fatalf("expected 2 merged active captures, got %+v", all.Active)
	}

	// Stop only the runtime capture; server capture must remain untouched.
	var rtID string
	for _, c := range all.Active {
		if c.By != nil && c.By.Channel == "JoinCh" {
			rtID = c.ID
		}
	}
	if rtID == "" {
		t.Fatalf("missing runtime capture in %+v", all.Active)
	}
	after := stopCaptures(t.Context(), api.CUCaptureStop{ID: rtID})
	if len(after.Active) != 1 || after.Active[0].By == nil || after.Active[0].By.Channel != "LinkCh" {
		t.Fatalf("unexpected remaining captures after single stop: %+v", after.Active)
	}
	_ = subRT
	_ = subSrv

	// Stop all clears the remaining server capture too.
	empty := stopCaptures(t.Context(), api.CUCaptureStop{All: true})
	if len(empty.Active) != 0 {
		t.Fatalf("expected 0 captures after StopAll, got %+v", empty.Active)
	}
}
