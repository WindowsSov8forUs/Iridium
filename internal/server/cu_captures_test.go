package server

import (
	"image"
	"image/color"
	"image/draw"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/store"
)

func TestCUCapturesAuthNonSpoofableChannelAndStop(t *testing.T) {
	t.Parallel()
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.RGBA{30, 100, 200, 255}}, image.Point{}, draw.Src)
	l := startWith(t, cuDisplay(img))

	chID := "ch-real-1"
	if err := l.s.ch.Create(store.Channel{ID: chID, Name: "RealChannel", Cwd: l.work}); err != nil {
		t.Fatal(err)
	}

	// Open a web preview stream passing forged byChannel/byChannelId along with a real channel.
	packets, leave := openCUStream(t, l, "tier=mini&channel="+chID+"&byChannel=ForgedName&byChannelId=forged-id")
	defer leave()
	wantFullFrame(t, packets)

	// Non-bare socket caller and web caller must NOT be able to list or stop captures.
	l.want(http.StatusForbidden, "socket", "GET", "/v1/internal/cu/captures", nil, nil)
	l.want(http.StatusForbidden, "socket", "POST", "/v1/internal/cu/captures/stop", api.CUCaptureStop{All: true}, nil)
	l.want(http.StatusNotFound, "web", "GET", "/v1/internal/cu/captures", nil, nil)
	l.want(http.StatusNotFound, "web", "POST", "/v1/internal/cu/captures/stop", api.CUCaptureStop{All: true}, nil)

	// Bare host socket sees the active stream with the REAL channel name (forged query params ignored).
	var caps api.CUCaptures
	l.want(http.StatusOK, "bare", "GET", "/v1/internal/cu/captures", nil, &caps)
	if len(caps.Active) != 1 {
		t.Fatalf("active captures = %d, want 1: %+v", len(caps.Active), caps.Active)
	}
	cap0 := caps.Active[0]
	if cap0.Kind != "stream" || cap0.Tier != "mini" {
		t.Fatalf("unexpected capture kind/tier: %+v", cap0)
	}
	if cap0.By == nil || cap0.By.ChannelID != chID || cap0.By.Channel != "RealChannel" {
		t.Fatalf("expected real channel attribution, got %+v", cap0.By)
	}

	// Stop that stream via bare host socket; viewer receives terminal cu_stopped packet and stream closes.
	var after api.CUCaptures
	l.want(http.StatusOK, "bare", "POST", "/v1/internal/cu/captures/stop", api.CUCaptureStop{ID: cap0.ID}, &after)

	done := make(chan api.CUStreamHeader, 1)
	go func() {
		for {
			h, _ := readOneCUPacket(t, packets)
			if h.Kind == "error" {
				done <- h
				return
			}
		}
	}()
	select {
	case errHdr := <-done:
		if errHdr.ErrorCode != fault.CUStopped.Code {
			t.Fatalf("error packet code = %q, want %q", errHdr.ErrorCode, fault.CUStopped.Code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cu_stopped terminal packet")
	}

	// Stream EOF should follow immediately after cu_stopped.
	var tail [1]byte
	if n, err := packets.Read(tail[:]); n != 0 || err != io.EOF {
		t.Fatalf("expected EOF after cu_stopped, got n=%d err=%v", n, err)
	}
}

func TestCUCapturesLinkAttributionAndNoReconnectOnStop(t *testing.T) {
	t.Parallel()
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.RGBA{90, 160, 220, 255}}, image.Point{}, draw.Src)
	provider := startWith(t, cuDisplay(img))
	client := start(t)
	_, node := pairBoth(t, provider, client)

	chID := "ch-link-1"
	if err := client.s.ch.Create(store.Channel{ID: chID, Name: "LinkedCh", Cwd: client.work}); err != nil {
		t.Fatal(err)
	}

	query := "tier=mini&channel=" + chID + "&computer=host@" + client.s.nodeName(node)
	packets, leave := openCUStream(t, client, query)
	defer leave()
	wantFullFrame(t, packets)

	// Provider's bare socket sees the forwarded channel attribution from the Link peer.
	var caps api.CUCaptures
	provider.want(http.StatusOK, "bare", "GET", "/v1/internal/cu/captures", nil, &caps)
	if len(caps.Active) != 1 {
		t.Fatalf("provider active captures = %d, want 1: %+v", len(caps.Active), caps.Active)
	}
	cap0 := caps.Active[0]
	if cap0.By == nil || cap0.By.ChannelID != chID || cap0.By.Channel != "LinkedCh" {
		t.Fatalf("provider missing forwarded channel attribution: %+v", cap0.By)
	}

	// Stopping on provider sends cu_stopped through the Link relay and must NOT trigger a relay reconnect.
	provider.want(http.StatusOK, "bare", "POST", "/v1/internal/cu/captures/stop", api.CUCaptureStop{ID: cap0.ID}, nil)

	done := make(chan api.CUStreamHeader, 1)
	go func() {
		for {
			h, _ := readOneCUPacket(t, packets)
			if h.Kind == "error" {
				done <- h
				return
			}
		}
	}()
	select {
	case errHdr := <-done:
		if errHdr.ErrorCode != fault.CUStopped.Code {
			t.Fatalf("relayed errorCode = %q, want %q", errHdr.ErrorCode, fault.CUStopped.Code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for relayed cu_stopped packet")
	}

	var tail [1]byte
	if n, err := packets.Read(tail[:]); n != 0 || err != io.EOF {
		t.Fatalf("expected relayed stream EOF after cu_stopped, got n=%d err=%v", n, err)
	}

	// Provider must stay asleep (no automatic relay reconnect).
	waitCUAsleep(t, provider)
	if got := client.s.cu.live.relayCount(); got != 0 {
		t.Fatalf("relay count after cu_stopped = %d, want 0", got)
	}
}
