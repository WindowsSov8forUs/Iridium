package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	cu "github.com/kumoSleeping/iridium/icu"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/cuhost"
	"github.com/kumoSleeping/iridium/internal/fault"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/remote"
)

var errCUStopped = errors.New("cu stream stopped") // internal: signals a relay loop to stop cleanly after cu_stopped

const (
	cuRelayMaxHeaderBytes = 1 << 20
	cuRelayMaxBodyBytes   = 16 << 20
	cuRelayMaxCanvasDim   = 16384
	cuRelayMaxDeltas      = 32
	cuRelayMaxDeltaBytes  = 1 << 20
	cuRelayFastQueueMax   = 4
	cuRelayCompactQuality = 76
	cuRelayFullQuality    = 72
	cuRelayErrorBodyLimit = 64 << 10
)

type cuRelayKey struct {
	nodeID      string
	loginKey    string
	computer    string
	channel     string
	byChannelID string
	windowID    uint32
	displayID   uint32
	tier        string
	video       string
}

type cuRemoteRelayKey struct {
	compID    string
	byKey     string
	windowID  uint32
	displayID uint32
	tier      string
}

func cuByKey(by *api.CUBy) string {
	if by == nil {
		return ""
	}
	return by.Node + "\x00" + by.Name + "\x00" + string(by.Agent) + "\x00" + by.ChannelID
}

type cuRelayPacket struct {
	kind      string
	errorCode string
	wire      []byte
}

func parseCUPacket(wire []byte) (api.CUStreamHeader, [][]byte, error) {
	if len(wire) < 4 {
		return api.CUStreamHeader{}, nil, errors.New("short cu stream packet")
	}
	hdrLen := int(binary.BigEndian.Uint32(wire[:4]))
	if hdrLen <= 0 || hdrLen > cuRelayMaxHeaderBytes || len(wire) < 4+hdrLen {
		return api.CUStreamHeader{}, nil, errors.New("invalid cu stream header length")
	}
	var hdr api.CUStreamHeader
	if err := json.Unmarshal(wire[4:4+hdrLen], &hdr); err != nil {
		return api.CUStreamHeader{}, nil, err
	}
	off := 4 + hdrLen
	patches := make([][]byte, 0, len(hdr.Patches))
	for _, p := range hdr.Patches {
		if p.Len < 0 || p.Len > cuRelayMaxBodyBytes || off+p.Len > len(wire) {
			return api.CUStreamHeader{}, nil, errors.New("invalid cu stream patch length")
		}
		patches = append(patches, wire[off:off+p.Len])
		off += p.Len
	}
	return hdr, patches, nil
}

// cuFrameBuffer keeps raw full+delta packets for zero-decode passthrough while
// all viewers keep up, and only decodes/encodes JPEG when folding long patch
// runs, synthesizing a composite late-join frame, or adapting a slow viewer.
type cuFrameBuffer struct {
	baseFull            []byte
	deltas              [][]byte
	deltaBytes          int
	canvas              *image.RGBA
	canvasMeta          api.CUStreamHeader
	canvasApplied       int // -1 means baseFull is not decoded onto canvas yet
	canvasAuthoritative bool
	decodeCount         atomic.Int64
	encodeCount         atomic.Int64
}

func newCUFrameBuffer() cuFrameBuffer {
	return cuFrameBuffer{canvasApplied: -1}
}

func (b *cuFrameBuffer) applyWireLocked(wire []byte) bool {
	hdr, patches, err := parseCUPacket(wire)
	if err != nil {
		return false
	}
	if (hdr.Kind != "full" && hdr.Kind != "patch") || (hdr.MIME != "" && hdr.MIME != "image/jpeg") {
		return false
	}
	if hdr.W <= 0 || hdr.H <= 0 || hdr.W > cuRelayMaxCanvasDim || hdr.H > cuRelayMaxCanvasDim {
		return false
	}
	if len(patches) != len(hdr.Patches) {
		return false
	}
	if hdr.Kind == "full" || b.canvas == nil || b.canvas.Bounds().Dx() != hdr.W || b.canvas.Bounds().Dy() != hdr.H {
		b.canvas = image.NewRGBA(image.Rect(0, 0, hdr.W, hdr.H))
	}
	decodedAny := false
	for i, p := range hdr.Patches {
		img, derr := jpeg.Decode(bytes.NewReader(patches[i]))
		if derr != nil {
			return false
		}
		b.decodeCount.Add(1)
		decodedAny = true
		dst := image.Rect(p.X, p.Y, p.X+p.W, p.Y+p.H).Intersect(b.canvas.Bounds())
		if !dst.Empty() {
			draw.Draw(b.canvas, dst, img, img.Bounds().Min, draw.Src)
		}
	}
	if !decodedAny {
		return false
	}
	b.canvasMeta = hdr
	return true
}

func (b *cuFrameBuffer) ingestLocked(pkt cuRelayPacket) {
	switch pkt.kind {
	case "full":
		b.baseFull = pkt.wire
		b.deltas = nil
		b.deltaBytes = 0
		b.canvasApplied = -1
		b.canvasAuthoritative = false
	case "patch":
		if len(b.baseFull) == 0 && !b.canvasAuthoritative {
			return
		}
		if len(b.deltas) < cuRelayMaxDeltas && b.deltaBytes+len(pkt.wire) <= cuRelayMaxDeltaBytes {
			b.deltas = append(b.deltas, pkt.wire)
			b.deltaBytes += len(pkt.wire)
			return
		}
		// Fold long patch runs onto canvas in memory without re-encoding until
		// a late joiner or slow viewer actually needs a synthesized full frame.
		if !b.materializeCanvasLocked() {
			return
		}
		if !b.applyWireLocked(pkt.wire) {
			return
		}
		b.canvasAuthoritative = true
		b.baseFull = nil
		b.deltas = nil
		b.deltaBytes = 0
		b.canvasApplied = 0
	}
}

func (b *cuFrameBuffer) materializeCanvasLocked() bool {
	if !b.canvasAuthoritative && b.canvasApplied == -1 {
		if len(b.baseFull) == 0 {
			return false
		}
		if !b.applyWireLocked(b.baseFull) {
			return false
		}
		b.canvasApplied = 0
	}
	for b.canvasApplied < len(b.deltas) {
		_ = b.applyWireLocked(b.deltas[b.canvasApplied])
		b.canvasApplied++
	}
	return b.canvas != nil
}

func (b *cuFrameBuffer) encodeCanvasLocked(quality int) ([]byte, bool) {
	if !b.materializeCanvasLocked() {
		return nil, false
	}
	var jpegBuf bytes.Buffer
	if err := jpeg.Encode(&jpegBuf, b.canvas, &jpeg.Options{Quality: quality}); err != nil {
		return nil, false
	}
	b.encodeCount.Add(1)
	rect := b.canvas.Bounds()
	hdr := b.canvasMeta
	hdr.Kind = "full"
	hdr.MIME = "image/jpeg"
	hdr.W = rect.Dx()
	hdr.H = rect.Dy()
	hdr.Patches = nil
	hdr.Bytes = 0
	var out []byte
	var err error
	out, err = cuhost.EncodePacket(hdr, cu.DeltaPatch{X: 0, Y: 0, W: rect.Dx(), H: rect.Dy(), Data: jpegBuf.Bytes()})
	if err != nil {
		return nil, false
	}
	return out, true
}

func (b *cuFrameBuffer) replayForLateLocked() []cuRelayPacket {
	if b.canvasAuthoritative {
		wire, ok := b.encodeCanvasLocked(cuRelayCompactQuality)
		if !ok {
			return nil
		}
		b.baseFull = wire
		b.canvasAuthoritative = false
		b.deltas = nil
		b.deltaBytes = 0
		b.canvasApplied = 0
		return []cuRelayPacket{{kind: "full", wire: wire}}
	}
	if len(b.baseFull) == 0 {
		return nil
	}
	replay := make([]cuRelayPacket, 0, 1+len(b.deltas))
	replay = append(replay, cuRelayPacket{kind: "full", wire: b.baseFull})
	for _, d := range b.deltas {
		replay = append(replay, cuRelayPacket{kind: "patch", wire: d})
	}
	return replay
}

func (b *cuFrameBuffer) fullPacketAtLocked(qTier int, rawFull []byte) ([]byte, bool) {
	if qTier == 0 {
		if !b.canvasAuthoritative && len(b.deltas) == 0 && len(b.baseFull) > 0 {
			return b.baseFull, true
		}
		if len(rawFull) > 0 {
			return rawFull, true
		}
		wire, ok := b.encodeCanvasLocked(cuRelayFullQuality)
		if ok {
			b.baseFull = wire
			b.deltas = nil
			b.deltaBytes = 0
			b.canvasApplied = 0
			b.canvasAuthoritative = false
		}
		return wire, ok
	}
	return b.encodeCanvasLocked(cuhost.QualityFor(qTier, cuRelayFullQuality))
}

type cuRelaySub struct {
	mu        sync.Mutex
	queue     [][]byte
	graceLeft int
	needFull  bool
	pace      cuhost.ViewerPace
	closed    bool
	notify    chan struct{}
}

func newCURelaySub() *cuRelaySub {
	return &cuRelaySub{notify: make(chan struct{}, 1)}
}

func (sub *cuRelaySub) setAckExpected(until time.Time) {
	sub.mu.Lock()
	sub.pace.SetAckExpectedLocked(until)
	sub.mu.Unlock()
}

func (sub *cuRelaySub) setAckState(active bool, tier int, hold bool) {
	sub.mu.Lock()
	sub.pace.SetAckStateLocked(time.Now(), active, tier, hold)
	sub.mu.Unlock()
}

func (sub *cuRelaySub) hasPending() bool {
	sub.mu.Lock()
	v := len(sub.queue) > 0
	sub.mu.Unlock()
	return v
}

func (sub *cuRelaySub) hasShownLowQ() bool {
	sub.mu.Lock()
	v := sub.pace.ShownLowQ
	sub.mu.Unlock()
	return v
}

func (sub *cuRelaySub) signal() {
	select {
	case sub.notify <- struct{}{}:
	default:
	}
}

func (sub *cuRelaySub) beginWrite() {
	sub.mu.Lock()
	sub.pace.BeginWriteLocked(time.Now())
	sub.mu.Unlock()
}

func (sub *cuRelaySub) endWrite(wireBytes int) {
	now := time.Now()
	sub.mu.Lock()
	prevTier := sub.pace.QualityTier
	sub.pace.EndWriteLocked(now, wireBytes)
	if prevTier > 0 && sub.pace.QualityTier == 0 && sub.pace.ShownLowQ {
		sub.needFull = true
	}
	sub.mu.Unlock()
}

func (sub *cuRelaySub) reportWrite(dur time.Duration, wireBytes int) {
	now := time.Now()
	sub.mu.Lock()
	prevTier := sub.pace.QualityTier
	sub.pace.ReportWriteLocked(now, dur, wireBytes)
	if prevTier > 0 && sub.pace.QualityTier == 0 && sub.pace.ShownLowQ {
		sub.needFull = true
	}
	sub.mu.Unlock()
}

func (sub *cuRelaySub) seedInitial(replay []cuRelayPacket) {
	if len(replay) == 0 {
		return
	}
	sub.mu.Lock()
	if sub.closed {
		sub.mu.Unlock()
		return
	}
	sub.queue = sub.queue[:0]
	for _, pkt := range replay {
		sub.queue = append(sub.queue, pkt.wire)
	}
	// Do not treat the initial late-join replay batch as congestion.
	sub.graceLeft = len(replay)
	sub.needFull = false
	sub.mu.Unlock()
	sub.signal()
}

func (sub *cuRelaySub) state(now time.Time) (needFull bool, qTier int, qLen int, grace bool) {
	sub.mu.Lock()
	needFull = sub.needFull
	qTier = sub.pace.EffectiveTierLocked(now)
	qLen = len(sub.queue)
	grace = sub.graceLeft > 0
	sub.mu.Unlock()
	return needFull, qTier, qLen, grace
}

func (sub *cuRelaySub) pushError(wire []byte) {
	sub.mu.Lock()
	if sub.closed {
		sub.mu.Unlock()
		return
	}
	sub.queue = append(sub.queue, wire)
	sub.mu.Unlock()
	sub.signal()
}

// pushPrimary delivers a passthrough packet for a healthy subscriber.
// Returns true if the queue hit its bound so the hub should compact into a full frame.
func (sub *cuRelaySub) pushPrimary(pkt cuRelayPacket) (overflow bool) {
	sub.mu.Lock()
	if sub.closed {
		sub.mu.Unlock()
		return false
	}
	if pkt.kind == "full" {
		now := time.Now()
		sub.pace.CheckActiveWriteLocked(now)
		prevLen := len(sub.queue)
		wasGrace := sub.graceLeft > 0
		sub.queue = append(sub.queue[:0], pkt.wire)
		sub.graceLeft = 0
		sub.needFull = false
		if prevLen > 0 && !wasGrace {
			sub.pace.RecordOverwriteLocked(now, true, false)
		} else {
			sub.pace.ResetOverwriteLocked()
			if sub.pace.QualityTier == 0 && sub.pace.AckTier == 0 && sub.pace.WriteStart.IsZero() && !sub.pace.AckHold {
				sub.pace.ShownLowQ = false
			}
		}
		sub.mu.Unlock()
		sub.signal()
		return false
	}
	if sub.needFull && pkt.kind == "patch" {
		sub.mu.Unlock()
		return false
	}
	limit := cuRelayFastQueueMax + sub.graceLeft
	if pkt.kind == "patch" && len(sub.queue) >= limit {
		now := time.Now()
		sub.graceLeft = 0
		if !sub.pace.WriteTimingSuppressedLocked(now) {
			sub.pace.MarkCongestedLocked(now, true)
		}
		sub.needFull = true
		sub.queue = sub.queue[:0]
		sub.mu.Unlock()
		return true
	}
	sub.queue = append(sub.queue, pkt.wire)
	sub.mu.Unlock()
	sub.signal()
	return false
}

func (sub *cuRelaySub) replaceFull(wire []byte, qTier int) {
	now := time.Now()
	sub.mu.Lock()
	if sub.closed {
		sub.mu.Unlock()
		return
	}
	sub.pace.CheckActiveWriteLocked(now)
	sub.queue = append(sub.queue[:0], wire)
	sub.graceLeft = 0
	sub.needFull = false
	sub.pace.MarkDeliveredFullLocked(qTier, false)
	if qTier == 0 && sub.pace.QualityTier == 0 && sub.pace.AckTier == 0 && sub.pace.WriteStart.IsZero() && !sub.pace.AckHold {
		sub.pace.ResetOverwriteLocked()
	}
	sub.mu.Unlock()
	sub.signal()
}

func (sub *cuRelaySub) canRecover(now time.Time) bool {
	sub.mu.Lock()
	ok := !sub.closed && sub.pace.CanRecoverLocked(now, len(sub.queue) == 0)
	sub.mu.Unlock()
	return ok
}

func (sub *cuRelaySub) claimRecovery(now time.Time) bool {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	if sub.closed || !sub.pace.CanRecoverLocked(now, len(sub.queue) == 0) {
		return false
	}
	sub.pace.ResetForRecoveryLocked()
	sub.needFull = false
	return true
}

func (sub *cuRelaySub) peekLen() int {
	sub.mu.Lock()
	n := 0
	if len(sub.queue) > 0 {
		n = len(sub.queue[0])
	}
	sub.mu.Unlock()
	return n
}

func (sub *cuRelaySub) takeOne() ([]byte, bool) {
	sub.mu.Lock()
	if len(sub.queue) == 0 {
		sub.mu.Unlock()
		return nil, false
	}
	raw := sub.queue[0]
	copy(sub.queue, sub.queue[1:])
	sub.queue[len(sub.queue)-1] = nil
	sub.queue = sub.queue[:len(sub.queue)-1]
	if sub.graceLeft > 0 {
		sub.graceLeft--
	}
	sub.mu.Unlock()
	return raw, true
}

func (sub *cuRelaySub) close() {
	sub.mu.Lock()
	sub.closed = true
	sub.mu.Unlock()
	sub.signal()
}

// cuFrameHub fans out live preview frames to subscribers on a relay or
// Lite Bash node endpoint using lazy decoding and per-viewer degradation.
type cuFrameHub struct {
	readyOnce sync.Once
	ready     chan struct{}
	errStatus int
	errType   string
	errBody   []byte
	errKind   *fault.Kind
	errMsg    string

	mu            sync.Mutex
	subs          map[*cuRelaySub]struct{}
	buf           cuFrameBuffer
	stopped       bool
	stopFn        context.CancelFunc
	attemptCancel context.CancelFunc
	ownerMu       *sync.Mutex
	onRemove      func()
	onReplayBuilt func() // test hook invoked between replay snapshot and seedInitial under mu
}

func newCUFrameHub(stopFn context.CancelFunc) *cuFrameHub {
	return &cuFrameHub{
		ready:  make(chan struct{}),
		subs:   map[*cuRelaySub]struct{}{},
		buf:    newCUFrameBuffer(),
		stopFn: stopFn,
	}
}

func (h *cuFrameHub) markReadyOK() {
	h.readyOnce.Do(func() { close(h.ready) })
}

func (h *cuFrameHub) markReadyErr(status int, contentType string, body []byte) {
	h.readyOnce.Do(func() {
		h.errStatus = status
		h.errType = contentType
		h.errBody = body
		close(h.ready)
	})
}

func (h *cuFrameHub) markReadyFault(kind *fault.Kind, msg string) {
	h.readyOnce.Do(func() {
		h.errKind, h.errMsg, h.errStatus = kind, msg, kind.Status
		close(h.ready)
	})
}

func (h *cuFrameHub) attach(sub *cuRelaySub) bool {
	h.mu.Lock()
	if h.stopped {
		h.mu.Unlock()
		return false
	}
	h.subs[sub] = struct{}{}
	replay := h.buf.replayForLateLocked()
	if h.onReplayBuilt != nil {
		h.onReplayBuilt()
	}
	sub.seedInitial(replay)
	h.mu.Unlock()
	return true
}

func (h *cuFrameHub) broadcast(pkt cuRelayPacket) {
	if pkt.kind == "keepalive" {
		return
	}
	if pkt.kind == "error" {
		h.mu.Lock()
		subs := make([]*cuRelaySub, 0, len(h.subs))
		for sub := range h.subs {
			subs = append(subs, sub)
		}
		h.mu.Unlock()
		for _, sub := range subs {
			sub.pushError(pkt.wire)
		}
		return
	}

	h.mu.Lock()
	if pkt.kind == "full" || pkt.kind == "patch" {
		h.buf.ingestLocked(pkt)
	}
	subs := make([]*cuRelaySub, 0, len(h.subs))
	for sub := range h.subs {
		subs = append(subs, sub)
	}
	var rawFull []byte
	if pkt.kind == "full" {
		rawFull = pkt.wire
	}
	var fullCache [3][]byte
	var fullOK [3]bool
	getFull := func(tier int) ([]byte, bool) {
		if tier < 0 {
			tier = 0
		}
		if tier > 2 {
			tier = 2
		}
		if fullOK[tier] {
			return fullCache[tier], true
		}
		wire, ok := h.buf.fullPacketAtLocked(tier, rawFull)
		if ok {
			fullCache[tier] = wire
			fullOK[tier] = true
		}
		return wire, ok
	}

	for _, sub := range subs {
		if pkt.kind != "full" && pkt.kind != "patch" {
			_ = sub.pushPrimary(pkt)
			continue
		}
		needFull, qTier, qLen, grace := sub.state(time.Now())
		limit := cuRelayFastQueueMax
		if grace {
			limit = cuRelayMaxDeltas + cuRelayFastQueueMax
		}
		if qTier > 0 || needFull || (pkt.kind == "patch" && qLen >= limit) {
			targetTier := qTier
			if targetTier == 0 && pkt.kind == "patch" && qLen >= limit {
				now := time.Now()
				sub.mu.Lock()
				if !sub.pace.WriteTimingSuppressedLocked(now) {
					targetTier = 1
					sub.pace.MarkCongestedLocked(now, false)
				}
				sub.mu.Unlock()
			}
			if wire, ok := getFull(targetTier); ok {
				sub.replaceFull(wire, targetTier)
			}
			continue
		}
		if sub.pushPrimary(pkt) {
			_, effTier, _, _ := sub.state(time.Now())
			if wire, ok := getFull(effTier); ok {
				sub.replaceFull(wire, effTier)
			}
		}
	}
	h.mu.Unlock()
}

func (h *cuFrameHub) broadcastError(msg string) {
	if msg == "" {
		return
	}
	if wireBytes, err := cuhost.EncodePacket(api.CUStreamHeader{
		Kind:  "error",
		Error: msg,
	}); err == nil {
		h.broadcast(cuRelayPacket{kind: "error", wire: wireBytes})
	}
}

func (h *cuFrameHub) coalesceForAckTier(sub *cuRelaySub, active bool, tier int) {
	sub.setAckState(active, tier, true)
	if tier <= 0 {
		return
	}
	sub.mu.Lock()
	hasQ := len(sub.queue) > 0
	sub.mu.Unlock()
	if !hasQ {
		return
	}
	h.mu.Lock()
	wire, ok := h.buf.fullPacketAtLocked(tier, nil)
	h.mu.Unlock()
	if ok {
		sub.replaceFull(wire, tier)
	}
}

func (h *cuFrameHub) forceFullForAck(sub *cuRelaySub) ([]byte, bool) {
	sub.mu.Lock()
	sub.pace.ResetForRecoveryLocked()
	sub.needFull = false
	sub.mu.Unlock()
	h.mu.Lock()
	wire, ok := h.buf.fullPacketAtLocked(0, nil)
	h.mu.Unlock()
	return wire, ok
}

func (h *cuFrameHub) tryRecover(sub *cuRelaySub) ([]byte, bool) {
	now := time.Now()
	if !sub.canRecover(now) {
		return nil, false
	}
	h.mu.Lock()
	wire, ok := h.buf.fullPacketAtLocked(0, nil)
	h.mu.Unlock()
	if !ok {
		return nil, false
	}
	if !sub.claimRecovery(time.Now()) {
		return nil, false
	}
	return wire, true
}

func (h *cuFrameHub) detachLocked(sub *cuRelaySub) (stopFn, attemptCancel context.CancelFunc, becameEmpty bool) {
	delete(h.subs, sub)
	becameEmpty = len(h.subs) == 0 && !h.stopped
	if becameEmpty {
		h.stopped = true
		stopFn = h.stopFn
		attemptCancel = h.attemptCancel
	}
	return stopFn, attemptCancel, becameEmpty
}

func (h *cuFrameHub) closeAllLocked() []*cuRelaySub {
	h.stopped = true
	subs := make([]*cuRelaySub, 0, len(h.subs))
	for sub := range h.subs {
		subs = append(subs, sub)
	}
	clear(h.subs)
	return subs
}

type cuRelay struct {
	key    cuRelayKey
	owner  *cuLive
	srv    *Server
	linkID string
	as     serverlink.Login
	query  url.Values
	hub    *cuFrameHub
	dials  atomic.Int64
}

func (h *cuFrameHub) setOwner(mu *sync.Mutex, onRemove func()) {
	h.ownerMu = mu
	h.onRemove = onRemove
}

func (h *cuFrameHub) detach(sub *cuRelaySub) {
	if h.ownerMu != nil {
		h.ownerMu.Lock()
	}
	h.mu.Lock()
	stopFn, attemptCancel, empty := h.detachLocked(sub)
	if empty && h.onRemove != nil {
		h.onRemove()
	}
	h.mu.Unlock()
	if h.ownerMu != nil {
		h.ownerMu.Unlock()
	}

	sub.close()
	if attemptCancel != nil {
		attemptCancel()
	}
	if stopFn != nil {
		stopFn()
	}
}

func (h *cuFrameHub) closeAll(errMsg string) {
	if errMsg != "" {
		h.broadcastError(errMsg)
	}
	if h.ownerMu != nil {
		h.ownerMu.Lock()
	}
	h.mu.Lock()
	if h.onRemove != nil {
		h.onRemove()
	}
	subs := h.closeAllLocked()
	h.mu.Unlock()
	if h.ownerMu != nil {
		h.ownerMu.Unlock()
	}

	for _, sub := range subs {
		sub.close()
	}
}

func (r *cuRelay) detach(sub *cuRelaySub) { r.hub.detach(sub) }

func (r *cuRelay) closeAll(errMsg string) { r.hub.closeAll(errMsg) }

type cuRemoteRelay struct {
	key   cuRemoteRelayKey
	owner *cuLive
	mc    *remote.Machine
	by    *api.CUBy
	hub   *cuFrameHub
}

func (r *cuRemoteRelay) detach(sub *cuRelaySub) { r.hub.detach(sub) }

func (r *cuRemoteRelay) closeAll(errMsg string) { r.hub.closeAll(errMsg) }

func (r *cuRemoteRelay) run(ctx context.Context) {
	defer r.closeAll("")
	opened := false
	var parser cuPacketParser
	err := r.mc.StreamCURaw(
		ctx,
		r.key.windowID,
		r.key.displayID,
		r.key.tier,
		r.by,
		func() {
			opened = true
			r.hub.markReadyOK()
		},
		func(wire []byte) error {
			pkts, perr := parser.push(wire)
			if perr != nil {
				return perr
			}
			for _, pkt := range pkts {
				r.hub.broadcast(pkt)
				if pkt.kind == "error" && pkt.errorCode == fault.CUStopped.Code {
					return errCUStopped
				}
			}
			return nil
		},
	)
	if !opened {
		if ctx.Err() != nil {
			r.hub.markReadyFault(fault.Ended, errOffline.Error())
		} else if err != nil {
			r.hub.markReadyFault(fault.Upstream, err.Error())
		} else {
			r.hub.markReadyFault(fault.Ended, errOffline.Error())
		}
		return
	}
	if err != nil && !errors.Is(err, errCUStopped) && ctx.Err() == nil {
		r.hub.broadcastError(err.Error())
	}
}

func (l *cuLive) relayCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.relays)
}

func (l *cuLive) remoteRelayCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.remoteRelays)
}

func (l *cuLive) subscribeRelay(s *Server, key cuRelayKey, linkID string, as serverlink.Login, query url.Values) (*cuRelay, *cuRelaySub) {
	for {
		sub := newCURelaySub()
		l.mu.Lock()
		l.ensureInitLocked()
		r := l.relays[key]
		if r == nil {
			ctx, cancel := context.WithCancel(context.Background())
			r = &cuRelay{
				key:    key,
				owner:  l,
				srv:    s,
				linkID: linkID,
				as:     as,
				query:  query,
				hub:    newCUFrameHub(cancel),
			}
			r.hub.setOwner(&l.mu, func() {
				if l.relays[r.key] == r {
					delete(l.relays, r.key)
				}
			})
			l.relays[key] = r
			go r.run(ctx)
		}
		l.mu.Unlock()

		if r.hub.attach(sub) {
			return r, sub
		}
	}
}

func (l *cuLive) subscribeRemoteRelay(key cuRemoteRelayKey, mc *remote.Machine, by *api.CUBy) (*cuRemoteRelay, *cuRelaySub) {
	for {
		sub := newCURelaySub()
		l.mu.Lock()
		l.ensureInitLocked()
		r := l.remoteRelays[key]
		if r == nil {
			ctx, cancel := context.WithCancel(context.Background())
			r = &cuRemoteRelay{
				key:   key,
				owner: l,
				mc:    mc,
				by:    by,
				hub:   newCUFrameHub(cancel),
			}
			r.hub.setOwner(&l.mu, func() {
				if l.remoteRelays[r.key] == r {
					delete(l.remoteRelays, r.key)
				}
			})
			l.remoteRelays[key] = r
			go r.run(ctx)
		}
		l.mu.Unlock()

		if r.hub.attach(sub) {
			return r, sub
		}
	}
}

func (r *cuRelay) run(ctx context.Context) {
	defer r.closeAll("")
	path := "/v1/internal/cu/stream"
	if q := r.query.Encode(); q != "" {
		path += "?" + q
	}

	first := true
	backoff := 500 * time.Millisecond

	for {
		if ctx.Err() != nil {
			r.hub.markReadyFault(fault.Ended, errOffline.Error())
			return
		}
		if r.srv.linkc == nil {
			if first {
				r.hub.markReadyFault(fault.NoSuchNode, errNoNode.Error())
				return
			}
			r.closeAll(errNoNode.Error())
			return
		}

		attemptCtx, attemptCancel := context.WithCancel(ctx)
		r.hub.mu.Lock()
		if r.hub.stopped {
			r.hub.mu.Unlock()
			attemptCancel()
			return
		}
		r.hub.attemptCancel = attemptCancel
		r.hub.mu.Unlock()

		req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, path, http.NoBody)
		if err != nil {
			attemptCancel()
			if first {
				r.hub.markReadyFault(fault.Internal, err.Error())
				return
			}
			r.closeAll(err.Error())
			return
		}

		r.dials.Add(1)
		resp, err := r.srv.linkc.Send(attemptCtx, r.linkID, &r.as, req)
		if err != nil {
			attemptCancel()
			if ctx.Err() != nil {
				r.hub.markReadyFault(fault.Ended, errOffline.Error())
				return
			}
			if first {
				if errors.Is(err, serverlink.ErrOffline) {
					down := r.srv.nodeDown(r.key.nodeID)
					r.hub.markReadyFault(fault.Of(down), down.Error())
				} else {
					r.hub.markReadyFault(fault.Upstream, err.Error())
				}
				return
			}
			r.hub.broadcastError(err.Error())
			if !waitBackoff(ctx, backoff) {
				return
			}
			backoff = min(backoff*2, 4*time.Second)
			continue
		}

		if resp.StatusCode != http.StatusOK {
			status := resp.StatusCode
			if status == http.StatusUnauthorized {
				status = http.StatusForbidden
			}
			ct := cmp.Or(resp.Header.Get("Content-Type"), "application/json")
			body, _ := io.ReadAll(io.LimitReader(resp.Body, cuRelayErrorBodyLimit))
			_ = resp.Body.Close()
			attemptCancel()

			if first {
				r.hub.markReadyErr(status, ct, body)
				return
			}
			msg := strings.TrimSpace(string(body))
			if msg == "" {
				msg = http.StatusText(status)
			}
			if status == http.StatusForbidden || status == http.StatusNotFound || status == http.StatusNotImplemented {
				r.closeAll(msg)
				return
			}
			r.hub.broadcastError(msg)
			if !waitBackoff(ctx, backoff) {
				return
			}
			backoff = min(backoff*2, 4*time.Second)
			continue
		}

		first = false
		backoff = 500 * time.Millisecond
		r.hub.markReadyOK()

		var parser cuPacketParser
		buf := make([]byte, 32*1024)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				pkts, perr := parser.push(buf[:n])
				if perr != nil {
					r.hub.broadcastError(perr.Error())
					break
				}
				stopped := false
				for _, pkt := range pkts {
					r.hub.broadcast(pkt)
					if pkt.kind == "error" && pkt.errorCode == fault.CUStopped.Code {
						stopped = true
					}
				}
				if stopped {
					_ = resp.Body.Close()
					attemptCancel()
					return
				}
			}
			if rerr != nil {
				break
			}
		}
		_ = resp.Body.Close()
		attemptCancel()

		if ctx.Err() != nil {
			return
		}
		if !waitBackoff(ctx, backoff) {
			return
		}
		backoff = min(backoff*2, 4*time.Second)
	}
}

func waitBackoff(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func cuLoginKey(as serverlink.Login) string {
	return strings.Join([]string{
		as.ID,
		as.For,
		fmt.Sprint(as.Limited),
		strings.Join(as.Holders, " "),
		strings.Join(as.Hops, ","),
	}, "\x00")
}

func (s *Server) serveLinkedCUStream(
	w http.ResponseWriter,
	r *http.Request,
	c caller,
	appID string,
	query url.Values,
) {
	if s.linkc == nil {
		placeError(w, errNoNode)
		return
	}
	linkID, linked := s.linkc.Of(appID)
	if !linked {
		placeError(w, errNoNode)
		return
	}
	as := s.linkLogin(c, appID)
	var winID uint32
	if raw := query.Get("window"); raw != "" {
		var parsed uint64
		_, _ = fmt.Sscanf(raw, "%d", &parsed)
		winID = uint32(parsed)
	}
	var dispID uint32
	if raw := query.Get("display"); raw != "" {
		var parsed uint64
		_, _ = fmt.Sscanf(raw, "%d", &parsed)
		dispID = uint32(parsed)
	}
	if query.Get("tier") == "high" && query.Get("video") == "vp8" {
		s.serveLinkedCUVideoStream(w, r, c, appID, linkID, as, query)
		return
	}
	key := cuRelayKey{
		nodeID:      appID,
		loginKey:    cuLoginKey(as),
		computer:    query.Get("computer"),
		channel:     query.Get("channel"),
		byChannelID: query.Get("byChannelId"),
		windowID:    winID,
		displayID:   dispID,
		tier:        query.Get("tier"),
	}

	relay, sub := s.cu.live.subscribeRelay(s, key, linkID, as, query)
	defer relay.detach(sub)
	s.serveCUHubStream(w, r, c, key.tier, relay.hub, sub)
}

func isCUFrameWire(raw []byte) bool {
	hdr, _, err := parseCUPacket(raw)
	if err != nil {
		return false
	}
	return hdr.Kind == "full" || hdr.Kind == "patch" || hdr.Kind == "video"
}

func (s *Server) serveCUHubStream(w http.ResponseWriter, r *http.Request, c caller, tierName string, hub *cuFrameHub, sub *cuRelaySub) {
	select {
	case <-r.Context().Done():
		return
	case <-hub.ready:
	}

	if hub.errStatus != 0 {
		if hub.errKind != nil {
			refuse(w, hub.errKind, hub.errMsg)
			return
		}
		w.Header().Set("Content-Type", cmp.Or(hub.errType, "application/json"))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(hub.errStatus)
		_, _ = w.Write(hub.errBody)
		return
	}

	setTCPNotSentLowat(connFromContext(r.Context()), cuStreamTCPNotSentLowat)
	flow, unreg := s.beginCUStreamWithAck(w, c, tierName)
	defer unreg()
	if flow != nil {
		sub.setAckExpected(flow.suppressUntil())
	}

	fl, _ := w.(http.Flusher)
	keepalive := time.NewTicker(cuhost.StreamKeepalive)
	defer keepalive.Stop()
	recoverTick := time.NewTicker(cuhost.RecoverPoll)
	defer recoverTick.Stop()
	holdTick := time.NewTicker(cuAckHoldPoll)
	defer holdTick.Stop()
	keepaliveWire, _ := cuhost.EncodePacket(api.CUStreamHeader{Kind: "keepalive"})

	var flowWake <-chan struct{}
	if flow != nil {
		flowWake = flow.wake
	}
	writeFast := true
	writeOne := func(raw []byte, countFrame bool) bool {
		sub.beginWrite()
		t0 := time.Now()
		if _, err := w.Write(raw); err != nil {
			sub.endWrite(0)
			return false
		}
		if fl != nil {
			fl.Flush()
		}
		writeFast = time.Since(t0) <= cuhost.FastWriteDur
		sub.endWrite(len(raw))
		if flow != nil {
			flow.recordSent(len(raw), countFrame, t0)
		}
		return true
	}
	flushPending := func() bool {
		for {
			if flow != nil {
				active, hold, ackTier, recoverNow := flow.eval(time.Now(), writeFast, sub.hasShownLowQ(), sub.hasPending(), sub.peekLen())
				if recoverNow {
					if wire, ok := hub.forceFullForAck(sub); ok {
						if !writeOne(wire, true) {
							return false
						}
					}
					return true
				}
				if hold {
					hub.coalesceForAckTier(sub, active, ackTier)
					return true
				}
				sub.setAckState(active, ackTier, false)
			}
			raw, ok := sub.takeOne()
			if !ok {
				return true
			}
			if !writeOne(raw, isCUFrameWire(raw)) {
				return false
			}
		}
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.notify:
			if !flushPending() {
				return
			}
			sub.mu.Lock()
			closed := sub.closed
			sub.mu.Unlock()
			if closed {
				return
			}
		case <-flowWake:
			if !flushPending() {
				return
			}
		case <-holdTick.C:
			if flow != nil {
				if !flushPending() {
					return
				}
			}
		case <-recoverTick.C:
			if wire, ok := hub.tryRecover(sub); ok {
				if !writeOne(wire, true) {
					return
				}
			}
		case <-keepalive.C:
			if len(keepaliveWire) > 0 {
				kaT0 := time.Now()
				if _, err := w.Write(keepaliveWire); err != nil {
					return
				}
				if fl != nil {
					fl.Flush()
				}
				if flow != nil {
					flow.recordSent(len(keepaliveWire), false, kaT0)
				}
			}
		}
	}
}

type cuPacketParser struct {
	buf []byte
}

func (p *cuPacketParser) push(chunk []byte) ([]cuRelayPacket, error) {
	if len(chunk) == 0 {
		return nil, nil
	}
	p.buf = append(p.buf, chunk...)
	var out []cuRelayPacket
	off := 0
	for len(p.buf)-off >= 4 {
		hdrLen := int(binary.BigEndian.Uint32(p.buf[off : off+4]))
		if hdrLen <= 0 || hdrLen > cuRelayMaxHeaderBytes {
			return nil, fmt.Errorf("invalid cu stream header length: %d", hdrLen)
		}
		if len(p.buf)-off < 4+hdrLen {
			break
		}
		var meta struct {
			Kind      string `json:"kind"`
			ErrorCode string `json:"errorCode"`
			Patches   []struct {
				Len int `json:"len"`
			} `json:"patches"`
		}
		if err := json.Unmarshal(p.buf[off+4:off+4+hdrLen], &meta); err != nil {
			return nil, fmt.Errorf("invalid cu stream header: %w", err)
		}
		var payloadLen int64
		for _, patch := range meta.Patches {
			if patch.Len < 0 || patch.Len > cuRelayMaxBodyBytes {
				return nil, fmt.Errorf("invalid cu patch length: %d", patch.Len)
			}
			payloadLen += int64(patch.Len)
			if payloadLen > cuRelayMaxBodyBytes {
				return nil, fmt.Errorf("cu packet payload too large: %d", payloadLen)
			}
		}
		packetLen := 4 + hdrLen + int(payloadLen)
		if len(p.buf)-off < packetLen {
			break
		}
		wireBytes := bytes.Clone(p.buf[off : off+packetLen])
		out = append(out, cuRelayPacket{kind: meta.Kind, errorCode: meta.ErrorCode, wire: wireBytes})
		off += packetLen
	}
	if off > 0 {
		rem := copy(p.buf, p.buf[off:])
		p.buf = p.buf[:rem]
	}
	return out, nil
}
