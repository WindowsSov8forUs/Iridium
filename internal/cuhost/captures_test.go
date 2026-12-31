package cuhost

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
	"time"

	cu "github.com/kumoSleeping/iridium/icu"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
)

func decodePacketHeader(t *testing.T, wire []byte) api.CUStreamHeader {
	t.Helper()
	if len(wire) < 4 {
		t.Fatalf("short packet: %d bytes", len(wire))
	}
	n := int(binary.BigEndian.Uint32(wire[:4]))
	var hdr api.CUStreamHeader
	if err := json.Unmarshal(wire[4:4+n], &hdr); err != nil {
		t.Fatalf("unmarshal packet header: %v", err)
	}
	return hdr
}

func TestCapturesSharedProducerAndPerSubscriberStop(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.RGBA{10, 80, 200, 255}}, image.Point{}, draw.Src)
	mb := &mutableMockBackend{img: img}
	h := NewWith(func() (cu.Backend, error) { return mb, nil }, func() bool { return true })

	byA := &api.CUBy{Name: "kumo", Node: "Kumo-2", ChannelID: "ch-a", Channel: "Alpha"}
	byB := &api.CUBy{Name: "otae", Node: "otae", ChannelID: "ch-b", Channel: "Beta"}

	subA, unsubA := h.Subscribe("host@mac", 0, 0, Tier("mini"), byA)
	defer unsubA()
	subB, unsubB := h.Subscribe("host@mac", 0, 0, Tier("mini"), byB)
	defer unsubB()

	if got := h.ProducerCount(); got != 1 {
		t.Fatalf("shared producer count = %d, want 1", got)
	}

	// Wait for first frame so producer resolves target.
	for _, sub := range []*StreamSub{subA, subB} {
		select {
		case <-sub.Notify():
			_ = sub.Take()
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for initial frame")
		}
	}

	snap := h.Captures()
	if len(snap.Active) != 2 {
		t.Fatalf("active captures = %d, want 2: %+v", len(snap.Active), snap.Active)
	}
	var capA, capB *api.CUCapture
	for i := range snap.Active {
		c := &snap.Active[i]
		if strings.Contains(c.Target, "mini") {
			t.Fatalf("target must not include tier: %q", c.Target)
		}
		if c.By != nil && c.By.Name == "kumo" {
			capA = c
		} else if c.By != nil && c.By.Name == "otae" {
			capB = c
		}
	}
	if capA == nil || capA.By.Channel != "Alpha" || capA.Tier != "mini" || capB == nil || capB.By.Channel != "Beta" {
		t.Fatalf("unexpected active captures: %+v", snap.Active)
	}

	// Stop only subA; subA receives cu_stopped while subB keeps streaming.
	if !h.StopCapture(capA.ID) {
		t.Fatalf("StopCapture(%s) = false, want true", capA.ID)
	}
	select {
	case <-subA.Notify():
		pkt := subA.Take()
		if pkt == nil || !pkt.Stopped || !pkt.DeltaErr {
			t.Fatalf("expected stopped terminal packet for subA, got %+v", pkt)
		}
		hdr := decodePacketHeader(t, pkt.Wire)
		if hdr.Kind != "error" || hdr.ErrorCode != fault.CUStopped.Code {
			t.Fatalf("unexpected stopped header: %+v", hdr)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for subA stopped packet")
	}
	unsubA()

	if got := h.ProducerCount(); got != 1 {
		t.Fatalf("producer count after stopping subA = %d, want 1", got)
	}
	nextImg := image.NewRGBA(image.Rect(0, 0, 320, 200))
	draw.Draw(nextImg, nextImg.Bounds(), &image.Uniform{C: color.RGBA{30, 180, 90, 255}}, image.Point{}, draw.Src)
	mb.mu.Lock()
	mb.img = nextImg
	mb.mu.Unlock()
	h.NotifyProducers()

	select {
	case <-subB.Notify():
		pkt := subB.Take()
		if pkt == nil || pkt.Stopped || pkt.DeltaErr {
			t.Fatalf("subB should keep receiving frames, got %+v", pkt)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for subB frame after subA stopped")
	}

	if n := h.StopAllCaptures(); n != 1 {
		t.Fatalf("StopAllCaptures() = %d, want 1", n)
	}
	if !h.Enabled() {
		t.Fatal("StopAllCaptures must not disable Host")
	}
}

type ctxHeldBackend struct {
	mockBackend
	taking chan struct{}
	letGo  chan struct{}
}

func (b *ctxHeldBackend) Capture(ctx context.Context, d cu.Display) (image.Image, error) {
	select {
	case b.taking <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.letGo:
		return b.mockBackend.Capture(ctx, d)
	}
}

func TestRunningScriptTargetIsolationAndCancel(t *testing.T) {
	b := &ctxHeldBackend{taking: make(chan struct{}, 1), letGo: make(chan struct{})}
	t.Cleanup(func() {
		select {
		case <-b.letGo:
		default:
			close(b.letGo)
		}
	})
	h := NewWith(func() (cu.Backend, error) { return b, nil }, func() bool { return true })
	// Simulate another viewer having set lastTarget earlier.
	h.stateMu.Lock()
	h.lastTarget = "OtherViewerWindow"
	h.stateMu.Unlock()

	key := sha256.Sum256([]byte("agent-sess-1"))
	done := make(chan api.CUResult, 1)
	go func() {
		res, _ := h.Run(context.Background(), key, "", api.CURun{
			Script: "shot",
			By:     &api.CUBy{Name: "Shigetaka", Agent: api.AgentAgy, Session: "sess-42", ChannelID: "ch-1", Channel: "Dev"},
		})
		done <- res
	}()

	within(t, "script capturing", b.taking)
	snap := h.Captures()
	if len(snap.Active) != 1 || snap.Active[0].Kind != "script" {
		t.Fatalf("expected 1 running script capture, got %+v", snap.Active)
	}
	if snap.Active[0].Target == "OtherViewerWindow" {
		t.Fatalf("running script leaked another viewer's lastTarget: %q", snap.Active[0].Target)
	}
	if snap.Active[0].By == nil || snap.Active[0].By.Session != "sess-42" || snap.Active[0].By.Channel != "Dev" {
		t.Fatalf("missing session/channel attribution: %+v", snap.Active[0].By)
	}

	if !h.StopCapture(snap.Active[0].ID) {
		t.Fatal("StopCapture on running script returned false")
	}
	select {
	case res := <-done:
		if res.OK || res.Error != fault.CUStopped.Means {
			t.Fatalf("cancelled script result = %+v, want error %q", res, fault.CUStopped.Means)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cancelled script to finish")
	}
}

func TestStopAllStopsRecordingDuringRunningScript(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.RGBA{40, 120, 220, 255}}, image.Point{}, draw.Src)
	mb := &mutableMockBackend{img: img}
	held := &ctxHeldBackend{taking: make(chan struct{}, 1), letGo: make(chan struct{})}
	t.Cleanup(func() {
		select {
		case <-held.letGo:
		default:
			close(held.letGo)
		}
	})

	calls := 0
	h := NewWith(func() (cu.Backend, error) {
		calls++
		if calls <= 2 { // 1: Run #1 backend, 2: recorder's own backend
			return mb, nil
		}
		return held, nil
	}, func() bool { return true })

	key := sha256.Sum256([]byte("rec-during-script"))
	by := &api.CUBy{Name: "Shigetaka", Session: "sess-rec2", ChannelID: "ch-r", Channel: "Rec"}

	res, err := h.Run(context.Background(), key, "", api.CURun{Script: "shot\nrecord start", By: by})
	if err != nil || !res.OK {
		t.Fatalf("record start failed: res=%+v err=%v", res, err)
	}

	done := make(chan api.CUResult, 1)
	go func() {
		r, _ := h.Run(context.Background(), key, "", api.CURun{Script: "shot", By: by})
		done <- r
	}()
	within(t, "second script capturing while recording", held.taking)

	snap := h.Captures()
	var hasScript, hasRecord bool
	for _, c := range snap.Active {
		if c.Kind == "script" {
			hasScript = true
		}
		if c.Kind == "record" {
			hasRecord = true
		}
	}
	if !hasScript || !hasRecord {
		t.Fatalf("expected both script and record active during script, got %+v", snap.Active)
	}

	h.StopAllCaptures()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for script stop")
	}
	if after := h.Captures(); len(after.Active) != 0 {
		t.Fatalf("expected 0 active captures after StopAllCaptures, got %+v", after.Active)
	}
}

func TestStopRecordingPreservesVideoAndWorksDuringScript(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: color.RGBA{40, 120, 220, 255}}, image.Point{}, draw.Src)
	mb := &mutableMockBackend{img: img}
	h := NewWith(func() (cu.Backend, error) { return mb, nil }, func() bool { return true })

	key := sha256.Sum256([]byte("rec-sess"))
	by := &api.CUBy{Name: "Shigetaka", Session: "sess-rec", ChannelID: "ch-r", Channel: "Rec"}

	res, err := h.Run(context.Background(), key, "", api.CURun{Script: "shot\nrecord start", By: by})
	if err != nil || !res.OK {
		t.Fatalf("record start failed: res=%+v err=%v", res, err)
	}

	snap := h.Captures()
	if len(snap.Active) != 1 || snap.Active[0].Kind != "record" {
		t.Fatalf("expected 1 active recording, got %+v", snap.Active)
	}
	if !h.StopCapture(snap.Active[0].ID) {
		t.Fatal("StopCapture on recording returned false")
	}

	// Recording must no longer be active immediately.
	if after := h.Captures(); len(after.Active) != 0 {
		t.Fatalf("expected 0 active captures after stopping recording, got %+v", after.Active)
	}

	// Subsequent record stop must still return the recorded video with the stop note, not an error.
	stopRes, err := h.Run(context.Background(), key, "", api.CURun{Script: "record stop", By: by})
	if err != nil || !stopRes.OK {
		t.Fatalf("record stop after host stop failed: res=%+v err=%v", stopRes, err)
	}
	if stopRes.VideoBase64 == "" {
		t.Fatal("expected preserved video from record stop")
	}
	if !strings.Contains(stopRes.Text, fault.CUStopped.Means) {
		t.Fatalf("expected stop note %q in text %q", fault.CUStopped.Means, stopRes.Text)
	}
}

func TestStopCaptureVideoSubscriber(t *testing.T) {
	mb := &videoMockBackend{img: makeTestFrame(640, 400, 0)}
	h := NewWith(func() (cu.Backend, error) { return mb, nil }, nil)
	spec := Tier("high")
	spec.Video = "vp8"

	sub, unsub := h.Subscribe("pc", 0, 0, spec, &api.CUBy{Name: "kumo", Channel: "Video"})
	defer unsub()

	snap := h.Captures()
	if len(snap.Active) != 1 {
		t.Fatalf("active = %d, want 1", len(snap.Active))
	}
	if !h.StopCapture(snap.Active[0].ID) {
		t.Fatal("StopCapture on video sub returned false")
	}
	select {
	case <-sub.Notify():
		pkt := sub.Take()
		if pkt == nil || !pkt.Stopped || !pkt.DeltaErr {
			t.Fatalf("expected stopped packet on video sub, got %+v", pkt)
		}
		hdr := decodePacketHeader(t, pkt.Wire)
		if hdr.ErrorCode != fault.CUStopped.Code {
			t.Fatalf("unexpected errorCode: %q", hdr.ErrorCode)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for video stopped packet")
	}
}
