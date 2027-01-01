package cuhost

import (
	"cmp"
	"image"
	"runtime"
	"sync"
	"time"

	cu "github.com/kumoSleeping/iridium/icu"
	"github.com/kumoSleeping/iridium/icu/webm"
	"github.com/kumoSleeping/iridium/internal/api"
)

const (
	videoActiveInterval = 68 * time.Millisecond // ~14.7 fps ceiling (12-15 fps with 22-27ms Windows capture)
	videoMinSleep       = 2 * time.Millisecond
	videoIdleInterval   = 220 * time.Millisecond // well under Windows WGC 1.8s warm-session idle limit
	videoIdleAfterTicks = 4
	videoSharpDelay     = 250 * time.Millisecond

	videoLaneNormal = 0
	videoLaneSlow   = 1

	videoNormalStartQ = 64
	videoNormalMinQ   = 32
	videoNormalMaxQ   = 96
	videoHighBitrate  = 450 << 10 // step q up above 3.6 Mbit/s to keep scrolling <= 4 Mbit/s
	videoLowBitrate   = 300 << 10
	videoHighFrame    = 35 << 10
	videoLowFrame     = 22 << 10

	videoQueueCap        = 7 // maxInFlight (6) + 1; never silently drop a P-frame
	videoAckInterval     = 200 * time.Millisecond
	videoAckInitWin      = 84 << 10
	videoAckMinWin       = 24 << 10
	videoAckMaxWin       = 2 << 20
	videoAckMaxHold      = 1100 * time.Millisecond
	videoAckDropoutBase  = 4 * time.Second
	videoDownBlockedHold = 1500 * time.Millisecond
	videoMinRTTClampLo   = time.Millisecond
	videoMinRTTClampHi   = 2 * time.Second
	videoPromoteStable   = 3 * time.Second
	videoLedgerCap       = 1024
)

var videoTierQFloor = [4]int{videoNormalMinQ, 68, 88, 108}

type videoLedgerEntry struct {
	seq      int64
	endBytes int64
	bytes    int
	sentAt   time.Time
	key      bool
}

type videoSizeSample struct {
	at time.Time
	n  int
}

type videoSubState struct {
	kicked          bool
	queue           []*EncodedPacket
	waitingKey      bool
	lastEnqueuedSeq int64
	lane            int

	// Congestion state (aligned with the image stream's byte window + "one late ack is not a slow link").
	headersAt        time.Time
	ackExpectedUntil time.Time
	hasAck           bool
	lastAckAt        time.Time
	downBlockedUntil time.Time
	lastFrameWriteAt time.Time
	totalSent        int64
	ledger           []videoLedgerEntry
	minRTT           time.Duration
	win              int64
	tier             int // 0..3
	full             bool
	lastLate         time.Time
	lateMark         int64
	confirmedSlow    bool
	writeActive      bool
	writeStart       time.Time
	cleanSince       time.Time
	resyncMisses     int
	lastMissSeq      int64
}

func newVideoSubState() *videoSubState {
	return &videoSubState{
		waitingKey: true,
		lane:       videoLaneNormal,
		win:        videoAckInitWin,
	}
}

func clampVideoRTT(d time.Duration) time.Duration {
	if d < videoMinRTTClampLo {
		return videoMinRTTClampLo
	}
	if d > videoMinRTTClampHi {
		return videoMinRTTClampHi
	}
	return d
}

func (v *videoSubState) clearQueueLocked() {
	v.queue = v.queue[:0]
}

func (v *videoSubState) inFlightBytesLocked() int64 {
	var total int64
	for _, p := range v.queue {
		total += int64(len(p.Wire))
	}
	for _, e := range v.ledger {
		total += int64(e.bytes)
	}
	return total
}

func (v *videoSubState) inFlightFramesLocked() int {
	return len(v.queue) + len(v.ledger)
}

func (v *videoSubState) oldestLedgerAtLocked() time.Time {
	if len(v.ledger) == 0 {
		return time.Time{}
	}
	return v.ledger[0].sentAt
}

func (v *videoSubState) ackSuppressedLocked(now time.Time) bool {
	return v.hasAck || (!v.ackExpectedUntil.IsZero() && now.Before(v.ackExpectedUntil))
}

func (v *videoSubState) enqueueLocked(pkt *EncodedPacket) bool {
	if v.kicked {
		return false
	}
	if pkt.DeltaErr {
		v.waitingKey = true
		v.queue = append(v.queue, pkt)
		if pkt.Seq > v.lastEnqueuedSeq {
			v.lastEnqueuedSeq = pkt.Seq
		}
		return true
	}
	if pkt.Seq <= v.lastEnqueuedSeq {
		return false
	}
	if v.waitingKey && !pkt.Key {
		return false
	}
	v.waitingKey = false
	v.lastEnqueuedSeq = pkt.Seq
	v.queue = append(v.queue, pkt)
	return true
}

func (v *videoSubState) popLocked(now time.Time) *EncodedPacket {
	if len(v.queue) == 0 {
		return nil
	}
	pkt := v.queue[0]
	copy(v.queue, v.queue[1:])
	v.queue[len(v.queue)-1] = nil
	v.queue = v.queue[:len(v.queue)-1]
	if pkt.DeltaErr {
		return pkt
	}
	if len(v.ledger) == 0 && !v.lastFrameWriteAt.IsZero() && now.Sub(v.lastFrameWriteAt) >= time.Second && v.win > videoAckInitWin {
		v.win = videoAckInitWin
	}
	v.totalSent += int64(len(pkt.Wire))
	v.lastFrameWriteAt = now
	if len(v.ledger) >= videoLedgerCap {
		copy(v.ledger, v.ledger[1:])
		v.ledger = v.ledger[:videoLedgerCap-1]
	}
	v.ledger = append(v.ledger, videoLedgerEntry{
		seq:      pkt.Seq,
		endBytes: v.totalSent,
		bytes:    len(pkt.Wire),
		sentAt:   now,
		key:      pkt.Key,
	})
	return pkt
}

func (v *videoSubState) markWriteStartLocked(seq int64, now time.Time) {
	v.writeActive = true
	v.writeStart = now
	for i := range v.ledger {
		if v.ledger[i].seq == seq {
			v.ledger[i].sentAt = now
			return
		}
	}
}

func (v *videoSubState) reportWriteLocked(now time.Time, dur time.Duration, wireBytes int) {
	v.writeActive = false
	v.writeStart = time.Time{}
	if wireBytes < 64 || v.ackSuppressedLocked(now) {
		return
	}
	v.ackExpectedUntil = time.Time{}
	// No HTTP acks (e.g. non-browser client or unit test): retire oldest sent frame on write completion.
	if len(v.ledger) > 0 {
		cut := 1
		copy(v.ledger, v.ledger[cut:])
		v.ledger = v.ledger[:len(v.ledger)-cut]
	}
	v.lastAckAt = now
	slow := dur > SlowWriteDur || (wireBytes >= MinSlowBytes && dur > 0 && float64(wireBytes)/dur.Seconds() < SlowBPS)
	if slow {
		if dur > VerySlowDur {
			v.win = max(videoAckMinWin, v.win/2)
			v.tier = min(3, max(2, v.tier+1))
			v.confirmedSlow = true
			v.lastLate = now
			v.cleanSince = time.Time{}
		} else if v.lateMark == 0 {
			v.lateMark = v.totalSent
		} else {
			v.win = max(videoAckMinWin, v.win/2)
			v.tier = min(3, v.tier+1)
			v.confirmedSlow = true
			v.lastLate = now
			v.cleanSince = time.Time{}
		}
		return
	}
	if v.full {
		v.win = min(videoAckMaxWin, v.win+int64(wireBytes))
		v.full = false
	}
	if dur <= FastWriteDur {
		if v.cleanSince.IsZero() {
			v.cleanSince = now
		}
		if v.tier > 0 && (v.lastLate.IsZero() || now.Sub(v.lastLate) >= time.Second) {
			v.tier--
			v.lastLate = now
			if v.tier == 0 {
				v.confirmedSlow = false
				v.lateMark = 0
			}
		}
	}
}

func (v *videoSubState) reportAckLocked(seq int64, rtt time.Duration, now time.Time) bool {
	if !v.hasAck && seq == 0 {
		v.hasAck = true
		v.lastAckAt = now
		sample := rtt
		if sample <= 0 && !v.headersAt.IsZero() {
			sample = now.Sub(v.headersAt)
		}
		if sample > 0 {
			sample = clampVideoRTT(sample)
			if v.minRTT == 0 || sample < v.minRTT {
				v.minRTT = sample
			}
		}
		return false
	}

	var last videoLedgerEntry
	hasFrame := false
	var got int64
	cut := 0
	for cut < len(v.ledger) && v.ledger[cut].seq <= seq {
		last = v.ledger[cut]
		got += int64(last.bytes)
		hasFrame = true
		cut++
	}
	if cut > 0 {
		copy(v.ledger, v.ledger[cut:])
		v.ledger = v.ledger[:len(v.ledger)-cut]
	}
	wasAcked := v.hasAck
	v.lastAckAt = now
	v.hasAck = true
	if !hasFrame {
		if wasAcked && len(v.ledger) > 0 {
			v.downBlockedUntil = now.Add(videoDownBlockedHold)
		}
		return false
	}
	wasHeld := v.full || !v.downBlockedUntil.IsZero()
	v.downBlockedUntil = time.Time{}

	took := rtt
	if took <= 0 {
		took = now.Sub(last.sentAt)
	}
	took = clampVideoRTT(took)
	if v.minRTT == 0 || took < v.minRTT {
		v.minRTT = took
	}
	baseRTT := cmp.Or(v.minRTT, 50*time.Millisecond)
	over := max(time.Duration(0), took-baseRTT-videoAckInterval)
	limit := 2*baseRTT + 150*time.Millisecond
	if v.win <= 160<<10 && limit > 280*time.Millisecond {
		limit = 280 * time.Millisecond
	}
	fresh := v.lateMark > 0 && last.endBytes > v.lateMark

	switch {
	case over <= limit:
		growLimit := baseRTT + 150*time.Millisecond
		if v.win < 160<<10 || v.tier > 0 {
			growLimit = 120 * time.Millisecond
		}
		if v.full && v.tier == 0 && v.lateMark == 0 && got >= 32<<10 && over <= 80*time.Millisecond {
			// High-BDP fast link (e.g. 50 Mbit/s 200ms RTT): open window immediately on first large ack.
			v.win = min(videoAckMaxWin, v.win+max(got*2, 160<<10))
			v.full = false
		} else if v.full && v.lateMark == 0 && over <= growLimit {
			if v.tier > 0 {
				v.win = min(56<<10, v.win+min(got, 8<<10))
			} else if v.win < 160<<10 && got < 32<<10 {
				v.win = min(videoAckMaxWin, v.win+min(got, 8<<10))
			} else {
				v.win = min(videoAckMaxWin, v.win+got)
			}
			v.full = false
		}
		if fresh && over*3 <= limit*2 {
			v.lateMark = 0
		}
		cleanOK := over*5/2 < limit
		if v.win < 160<<10 || v.tier > 0 {
			cleanOK = cleanOK && over <= 120*time.Millisecond
		}
		if over <= 80*time.Millisecond {
			v.resyncMisses = 0
			v.lastMissSeq = 0
		}
		if cleanOK {
			if v.cleanSince.IsZero() {
				v.cleanSince = now
			}
			if v.tier > 0 && (v.lastLate.IsZero() || now.Sub(v.lastLate) > 3*time.Second) {
				v.tier--
				v.lastLate = now
				if v.tier == 0 {
					v.confirmedSlow = false
				}
			}
		} else {
			v.cleanSince = time.Time{}
		}
	case v.lateMark == 0:
		// One late receipt only marks a stall watermark; win, compression, and lane stay unchanged.
		v.lateMark = v.totalSent
		v.cleanSince = time.Time{}
	case fresh:
		v.tier = min(3, v.tier+1)
		v.win = max(videoAckMinWin, min(v.win/2, 36<<10))
		v.confirmedSlow = true
		v.lastLate = now
		v.lateMark = v.totalSent
		v.cleanSince = time.Time{}
	}
	return wasHeld && (!v.full || v.inFlightBytesLocked() < v.win)
}

type videoEvalResult struct {
	canSend       bool
	probeNow      bool
	confirmedSlow bool
	hasLate       bool
	tier          int
	inFlight      int
	inFlightBytes int64
	win           int64
	canPromote    bool
	stalled       bool
}

func (v *videoSubState) evalLocked(now time.Time, estNextBytes int64) videoEvalResult {
	inFlightFrames := v.inFlightFramesLocked()
	inFlightBytes := v.inFlightBytesLocked()
	baseRTT := cmp.Or(v.minRTT, 50*time.Millisecond)
	oldest := v.oldestLedgerAtLocked()
	downBlocked := v.hasAck && !v.downBlockedUntil.IsZero() && now.Before(v.downBlockedUntil)
	stalled := (v.writeActive && !v.writeStart.IsZero() && now.Sub(v.writeStart) >= videoAckMaxHold) || downBlocked

	if len(v.ledger) > 0 && !oldest.IsZero() {
		waitingSince := oldest
		if v.lastAckAt.After(waitingSince) {
			waitingSince = v.lastAckAt
		}
		dropoutDur := max(videoAckDropoutBase, 6*baseRTT+time.Second)
		writeFast := !v.writeActive || now.Sub(v.writeStart) <= SlowWriteDur
		initTimeout := !v.hasAck && !v.ackExpectedUntil.IsZero() && !now.Before(v.ackExpectedUntil) && !v.writeActive
		midDropout := v.hasAck && now.Sub(waitingSince) >= dropoutDur && writeFast
		if initTimeout || midDropout {
			v.hasAck = false
			v.tier = 0
			v.win = videoAckInitWin
			v.full = false
			v.lateMark = 0
			v.confirmedSlow = false
			v.ledger = nil
			v.ackExpectedUntil = time.Time{}
			v.downBlockedUntil = time.Time{}
			inFlightFrames = v.inFlightFramesLocked()
			inFlightBytes = v.inFlightBytesLocked()
		} else if v.hasAck {
			maxHold := max(videoAckMaxHold, 3*baseRTT+500*time.Millisecond)
			if now.Sub(oldest) >= maxHold && !v.lastFrameWriteAt.IsZero() && now.Sub(v.lastFrameWriteAt) >= videoAckMaxHold {
				v.tier = 3
				v.confirmedSlow = true
				v.lastLate = now
				v.win = max(videoAckMinWin, min(v.win, inFlightBytes))
				if v.lateMark == 0 {
					v.lateMark = v.totalSent
				}
				v.cleanSince = time.Time{}
				emptyQueue := len(v.queue) == 0 && !downBlocked
				return videoEvalResult{
					canSend:       emptyQueue,
					probeNow:      emptyQueue,
					confirmedSlow: true,
					tier:          v.tier,
					inFlight:      inFlightFrames,
					inFlightBytes: inFlightBytes,
					win:           v.win,
					stalled:       stalled,
				}
			}
			if now.Sub(oldest) > 3*baseRTT+350*time.Millisecond {
				if v.lateMark == 0 {
					v.lateMark = v.totalSent
				}
				v.cleanSince = time.Time{}
				return videoEvalResult{
					canSend:       false,
					confirmedSlow: v.confirmedSlow,
					tier:          v.tier,
					inFlight:      inFlightFrames,
					inFlightBytes: inFlightBytes,
					win:           v.win,
					stalled:       stalled,
				}
			}
		}
	}

	if downBlocked {
		return videoEvalResult{canSend: false, confirmedSlow: v.confirmedSlow, hasLate: v.lateMark > 0, tier: v.tier, inFlight: inFlightFrames, inFlightBytes: inFlightBytes, win: v.win, stalled: true}
	}

	if inFlightFrames == 0 && !v.lastFrameWriteAt.IsZero() && now.Sub(v.lastFrameWriteAt) >= videoAckInterval*2 {
		if v.tier > 0 && now.Sub(v.lastFrameWriteAt) >= 1500*time.Millisecond {
			v.tier = 0
			v.confirmedSlow = false
			v.lateMark = 0
			v.full = false
		}
	}

	canPromote := v.lane == videoLaneSlow && v.tier == 0 && !v.confirmedSlow &&
		((!v.cleanSince.IsZero() && now.Sub(v.cleanSince) >= videoPromoteStable) ||
			(inFlightFrames == 0 && !v.lastFrameWriteAt.IsZero() && now.Sub(v.lastFrameWriteAt) >= videoPromoteStable))

	if len(v.queue) > 0 {
		return videoEvalResult{canSend: false, confirmedSlow: v.confirmedSlow, hasLate: v.lateMark > 0, tier: v.tier, inFlight: inFlightFrames, inFlightBytes: inFlightBytes, win: v.win, canPromote: canPromote, stalled: stalled}
	}
	if inFlightFrames == 0 {
		return videoEvalResult{canSend: true, confirmedSlow: v.confirmedSlow, hasLate: v.lateMark > 0, tier: v.tier, inFlight: 0, inFlightBytes: 0, win: v.win, canPromote: canPromote}
	}
	if len(v.ledger) > 0 && v.ledger[0].key && v.win <= videoAckInitWin {
		v.full = true
		return videoEvalResult{canSend: false, confirmedSlow: v.confirmedSlow, hasLate: v.lateMark > 0, tier: v.tier, inFlight: inFlightFrames, inFlightBytes: inFlightBytes, win: v.win, canPromote: canPromote, stalled: stalled}
	}
	if inFlightBytes+estNextBytes > v.win {
		v.full = true
		return videoEvalResult{canSend: false, confirmedSlow: v.confirmedSlow, tier: v.tier, inFlight: inFlightFrames, inFlightBytes: inFlightBytes, win: v.win, canPromote: canPromote, stalled: stalled}
	}
	return videoEvalResult{canSend: true, confirmedSlow: v.confirmedSlow, hasLate: v.lateMark > 0, tier: v.tier, inFlight: inFlightFrames, inFlightBytes: inFlightBytes, win: v.win, canPromote: canPromote}
}

// MarkVideoHeadersSent records when HTTP response headers were flushed so the
// browser's initial bytes=0 ack measures true base RTT.
func (sub *StreamSub) MarkVideoHeadersSent(at time.Time) {
	sub.mu.Lock()
	if sub.vid != nil && sub.vid.headersAt.IsZero() {
		sub.vid.headersAt = at
	}
	sub.mu.Unlock()
}

// MarkVideoWriteStart records when a writer goroutine starts flushing packet seq.
func (sub *StreamSub) MarkVideoWriteStart(seq int64) {
	now := time.Now()
	sub.mu.Lock()
	if sub.vid != nil {
		sub.vid.markWriteStartLocked(seq, now)
	}
	sub.mu.Unlock()
}

// ReportAck delivers frame-delivery feedback (seq 0 measures base RTT before frames).
func (sub *StreamSub) ReportAck(seq int64, rtt time.Duration) {
	now := time.Now()
	var wake chan struct{}
	sub.mu.Lock()
	if sub.vid != nil && sub.vid.reportAckLocked(seq, rtt, now) {
		wake = sub.prodWake
	}
	sub.mu.Unlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// VideoLane returns the subscriber's current lane (0 normal, 1 slow).
func (sub *StreamSub) VideoLane() int {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	if sub.vid == nil {
		return 0
	}
	return sub.vid.lane
}

// VideoTier returns the subscriber's current compression tier (0..3).
func (sub *StreamSub) VideoTier() int {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	if sub.vid == nil {
		return 0
	}
	return sub.vid.tier
}

type videoLaneState struct {
	enc            *webm.LiveEncoder
	forceKey       bool
	q              int
	estBytes       int64
	samples        []videoSizeSample
	lastChangeAt   time.Time
	dirtyUnencoded bool
}

func newVideoLaneState(est int64) *videoLaneState {
	return &videoLaneState{
		forceKey: true,
		q:        videoNormalStartQ,
		estBytes: est,
	}
}

func (l *videoLaneState) noteInter(now time.Time, n int, allowLower bool) {
	l.estBytes = (l.estBytes*3 + int64(n)) / 4
	if l.estBytes < 8<<10 {
		l.estBytes = 8 << 10
	}
	if l.estBytes > 64<<10 {
		l.estBytes = 64 << 10
	}
	cutoff := now.Add(-time.Second)
	keep := 0
	for keep < len(l.samples) && l.samples[keep].at.Before(cutoff) {
		keep++
	}
	if keep > 0 {
		copy(l.samples, l.samples[keep:])
		l.samples = l.samples[:len(l.samples)-keep]
	}
	l.samples = append(l.samples, videoSizeSample{at: now, n: n})
	bytes1s := 0
	for _, s := range l.samples {
		bytes1s += s.n
	}
	if !allowLower && n > 30<<10 {
		l.q = min(108, l.q+20)
	} else if n > 50<<10 {
		l.q = min(videoNormalMaxQ, l.q+16)
	} else if bytes1s > videoHighBitrate || n > videoHighFrame {
		l.q = min(videoNormalMaxQ, l.q+10)
	} else if allowLower && bytes1s < videoLowBitrate && n < videoLowFrame {
		l.q = max(videoNormalMinQ, l.q-3)
	}
}

func (l *videoLaneState) resetSize(w, h int) {
	l.enc = webm.NewLiveEncoder(w, h)
	l.forceKey = true
	l.dirtyUnencoded = true
}

type videoProducerState struct {
	mu      sync.Mutex
	nextSeq int64
	normal  *videoLaneState
	slow    *videoLaneState
	w, h    int
}

func newVideoProducerState() *videoProducerState {
	return &videoProducerState{
		normal: newVideoLaneState(32 << 10),
		slow:   newVideoLaneState(16 << 10),
	}
}

func (vp *videoProducerState) allocSeq() int64 {
	vp.mu.Lock()
	vp.nextSeq++
	s := vp.nextSeq
	vp.mu.Unlock()
	return s
}

func (vp *videoProducerState) encoderCount() int {
	vp.mu.Lock()
	n := 0
	if vp.normal.enc != nil {
		n++
	}
	if vp.slow.enc != nil {
		n++
	}
	vp.mu.Unlock()
	return n
}

func buildVideoPacket(seq int64, vp8 []byte, isKey bool, w, h int, host, target string, winID, dispID uint32, fps float64) (*EncodedPacket, error) {
	wire, err := EncodePacket(api.CUStreamHeader{
		Seq:       seq,
		Kind:      "video",
		MIME:      "vp8",
		Key:       isKey,
		W:         w,
		H:         h,
		Host:      host,
		OS:        runtime.GOOS,
		Target:    target,
		WindowID:  winID,
		DisplayID: dispID,
		FPS:       fps,
	}, cu.DeltaPatch{X: 0, Y: 0, W: w, H: h, Data: vp8})
	if err != nil {
		return nil, err
	}
	return &EncodedPacket{
		Seq:     seq,
		Full:    isKey,
		Key:     isKey,
		IsVideo: true,
		Wire:    wire,
	}, nil
}

func (h *Host) runVideoProducer(prod *streamProducer) {
	var (
		prevRaw    *image.RGBA
		scaled     *image.RGBA
		winLabel   string
		resolvedW  uint32
		resolvedD  uint32
		staticRuns int
		fpsEMA     float64
		lastSendAt time.Time
	)
	vp := prod.video
	h.runProducerLoop(prod, producerHooks{
		cleanup: func() {
			vp.mu.Lock()
			vp.normal.enc = nil
			vp.slow.enc = nil
			vp.mu.Unlock()
		},
		nextSeq: vp.allocSeq,
		onErr: func() {
			prevRaw = nil
			vp.mu.Lock()
			vp.normal.forceKey = true
			vp.slow.forceKey = true
			vp.mu.Unlock()
		},
		onFrame: func(tickStart time.Time, raw image.Image, label string, wid, did uint32) (time.Duration, bool) {

			var rawRGBA *image.RGBA
			if r, ok := raw.(*image.RGBA); ok {
				rawRGBA = r
			}
			rawSame := rawRGBA != nil && prevRaw != nil && sameRGBA(rawRGBA, prevRaw)
			if !rawSame || scaled == nil {
				scaled = cu.EncodePreviewRGBAInto(scaled, raw, prod.spec.MaxWidth)
				if rawRGBA != nil {
					prevRaw = copyRGBAInto(prevRaw, rawRGBA)
				} else {
					prevRaw = nil
				}
				winLabel, resolvedW, resolvedD = label, wid, did
				prod.frameBytes.Store(uint64(len(scaled.Pix)))
			}

			evenW := max(2, scaled.Rect.Dx()&^1)
			evenH := max(2, scaled.Rect.Dy()&^1)
			now := time.Now()

			// Snapshot subscribers and classify lane membership.
			prod.mu.Lock()
			allSubs := make([]*StreamSub, 0, len(prod.subs))
			for s := range prod.subs {
				allSubs = append(allSubs, s)
			}
			prod.mu.Unlock()
			if len(allSubs) == 0 {
				return 0, false
			}

			vp.mu.Lock()
			sizeChanged := vp.w != evenW || vp.h != evenH
			if sizeChanged {
				vp.w, vp.h = evenW, evenH
				vp.normal.resetSize(evenW, evenH)
				if vp.slow.enc != nil {
					vp.slow.resetSize(evenW, evenH)
				}
			} else if vp.normal.enc == nil {
				vp.normal.resetSize(evenW, evenH)
			}
			vp.mu.Unlock()

			var normalSubs, slowSubs []*StreamSub
			evals := make(map[*StreamSub]videoEvalResult, len(allSubs))
			anyWaitingKey := false
			vp.mu.Lock()
			normEst, normForce := vp.normal.estBytes, vp.normal.forceKey
			slowEst := vp.slow.estBytes
			vp.mu.Unlock()
			for _, sub := range allSubs {
				sub.mu.Lock()
				v := sub.vid
				if v == nil {
					sub.mu.Unlock()
					continue
				}
				lane := v.lane
				est := normEst
				if lane == videoLaneSlow {
					est = slowEst
				}
				if v.waitingKey || (normForce && lane == videoLaneNormal) {
					est = max(est, 48<<10)
				}
				res := v.evalLocked(now, est)
				if v.waitingKey {
					anyWaitingKey = true
				}
				evals[sub] = res
				sub.mu.Unlock()
				if lane == videoLaneSlow {
					slowSubs = append(slowSubs, sub)
				} else {
					normalSubs = append(normalSubs, sub)
				}
			}

			// Promote recovered slow subscribers back to normal with a fresh keyframe.
			if len(slowSubs) > 0 {
				keptSlow := slowSubs[:0]
				for _, sub := range slowSubs {
					if evals[sub].canPromote {
						sub.mu.Lock()
						if sub.vid != nil {
							sub.vid.clearQueueLocked()
							sub.vid.waitingKey = true
							sub.vid.lane = videoLaneNormal
						}
						sub.mu.Unlock()
						normalSubs = append(normalSubs, sub)
						vp.mu.Lock()
						vp.normal.forceKey = true
						vp.mu.Unlock()
						anyWaitingKey = true
					} else {
						keptSlow = append(keptSlow, sub)
					}
				}
				slowSubs = keptSlow
			}

			// Demote confirmed-slow subset from normal to slow when >= 2 viewers exist on normal.
			if len(normalSubs) >= 2 {
				var fastList []*StreamSub
				var demoteList []*StreamSub
				for _, sub := range normalSubs {
					if evals[sub].confirmedSlow {
						demoteList = append(demoteList, sub)
					} else {
						fastList = append(fastList, sub)
					}
				}
				if len(fastList) > 0 && len(demoteList) > 0 {
					normalSubs = fastList
					for _, sub := range demoteList {
						sub.mu.Lock()
						if sub.vid != nil {
							sub.vid.clearQueueLocked()
							sub.vid.waitingKey = true
							sub.vid.lane = videoLaneSlow
						}
						sub.mu.Unlock()
						slowSubs = append(slowSubs, sub)
					}
					vp.mu.Lock()
					if vp.slow.enc == nil {
						vp.slow.resetSize(evenW, evenH)
					} else {
						vp.slow.forceKey = true
					}
					vp.mu.Unlock()
					anyWaitingKey = true
				}
			}

			// Free slow encoder immediately when empty.
			if len(slowSubs) == 0 {
				vp.mu.Lock()
				vp.slow.enc = nil
				vp.mu.Unlock()
			} else {
				vp.mu.Lock()
				if vp.slow.enc == nil {
					vp.slow.resetSize(evenW, evenH)
				}
				vp.mu.Unlock()
			}

			// Determine if raw content changed compared to last encode.
			screenChanged := !rawSame || sizeChanged
			if screenChanged {
				staticRuns = 0
				vp.mu.Lock()
				vp.normal.dirtyUnencoded = true
				vp.slow.dirtyUnencoded = true
				vp.mu.Unlock()
			} else {
				staticRuns++
			}

			recordFPS := func() {
				if !lastSendAt.IsZero() {
					dt := now.Sub(lastSendAt).Seconds()
					if dt > 0.01 && dt < 2.0 {
						inst := 1.0 / dt
						if fpsEMA == 0 {
							fpsEMA = inst
						} else {
							fpsEMA = fpsEMA*0.7 + inst*0.3
						}
					}
				}
				lastSendAt = now
			}

			processLane := func(lane *videoLaneState, subs []*StreamSub, isSlow bool) (didSend, needFastPoll bool) {
				if len(subs) == 0 || lane.enc == nil {
					return false, false
				}
				vp.mu.Lock()
				forceKey := lane.forceKey
				dirtyUnenc := lane.dirtyUnencoded
				lastChg := lane.lastChangeAt
				laneQ := lane.q
				vp.mu.Unlock()

				deliverSubs := make([]*StreamSub, 0, len(subs))
				heldSubs := make([]*StreamSub, 0)
				for _, sub := range subs {
					r := evals[sub]
					if r.canSend || r.probeNow {
						deliverSubs = append(deliverSubs, sub)
					} else {
						heldSubs = append(heldSubs, sub)
					}
				}
				if len(deliverSubs) == 0 {
					return false, true
				}
				if isSlow && len(heldSubs) > 0 {
					waitHeld := false
					for _, sub := range heldSubs {
						if !evals[sub].stalled {
							waitHeld = true
							break
						}
					}
					if waitHeld {
						hasProbe := false
						for _, sub := range deliverSubs {
							if evals[sub].probeNow {
								hasProbe = true
								break
							}
						}
						if !hasProbe {
							return false, true
						}
					}
				}
				markHeldWaiting := func() {
					var moveSlow []*StreamSub
					for _, sub := range heldSubs {
						sub.mu.Lock()
						if sub.vid != nil {
							// Never demote on a single held tick; only confirmedSlow or 2 distinct >baseRTT+300ms stalled frames.
							sub.vid.waitingKey = true
							if !isSlow && len(sub.vid.ledger) > 0 {
								baseRTT := cmp.Or(sub.vid.minRTT, 50*time.Millisecond)
								oldest := sub.vid.ledger[0]
								if oldest.seq != sub.vid.lastMissSeq && now.Sub(oldest.sentAt) >= max(450*time.Millisecond, baseRTT+300*time.Millisecond) {
									sub.vid.lastMissSeq = oldest.seq
									sub.vid.resyncMisses++
									if sub.vid.resyncMisses >= 2 {
										sub.vid.confirmedSlow = true
										sub.vid.tier = max(sub.vid.tier, 1)
										sub.vid.win = max(videoAckMinWin, min(sub.vid.win/2, 36<<10))
										sub.vid.clearQueueLocked()
										sub.vid.lane = videoLaneSlow
										sub.vid.resyncMisses = 0
										moveSlow = append(moveSlow, sub)
									}
								}
							}
						}
						sub.mu.Unlock()
					}
					if len(moveSlow) > 0 {
						vp.mu.Lock()
						if vp.slow.enc == nil {
							vp.slow.resetSize(evenW, evenH)
						} else {
							vp.slow.forceKey = true
						}
						vp.mu.Unlock()
					}
				}

				wantKey := forceKey || sizeChanged
				maxTier := 0
				anySlow := false
				anyLate := false
				minWin := int64(videoAckMaxWin)
				anyProbe := false
				allSmallInFlight := true
				allCanSend := true
				for _, sub := range deliverSubs {
					r := evals[sub]
					if r.tier > maxTier {
						maxTier = r.tier
					}
					if r.confirmedSlow {
						anySlow = true
					}
					if r.hasLate {
						anyLate = true
					}
					if r.win > 0 && r.win < minWin {
						minWin = r.win
					}
					if !r.canSend {
						allCanSend = false
					}
					if r.probeNow {
						anyProbe = true
					}
					if r.inFlightBytes > 32<<10 {
						allSmallInFlight = false
					}
					sub.mu.Lock()
					if sub.vid != nil && sub.vid.waitingKey {
						wantKey = true
					}
					sub.mu.Unlock()
				}

				// Wait until sharp refresh can run when screen is unchanged and already encoded.
				if !screenChanged && !dirtyUnenc && !wantKey && !anyProbe {
					if lane.enc.NeedsSharpRefresh(webm.DefaultSharpQ) {
						if allCanSend && allSmallInFlight && !lastChg.IsZero() && now.Sub(lastChg) >= videoSharpDelay {
							rf, isKey := lane.enc.EncodeSharpRefresh(scaled, webm.DefaultSharpQ)
							if len(rf) > 0 {
								seq := vp.allocSeq()
								pkt, perr := buildVideoPacket(seq, rf, isKey, evenW, evenH, prod.host, winLabel, resolvedW, resolvedD, fpsEMA)
								if perr == nil {
									for _, sub := range deliverSubs {
										sub.mu.Lock()
										if sub.vid != nil && sub.vid.enqueueLocked(pkt) {
											sub.lastSeq = pkt.Seq
											sub.signal()
										}
										sub.mu.Unlock()
									}
									markHeldWaiting()
									return true, len(heldSubs) > 0
								}
							}
						}
						return false, true
					}
					return false, len(heldSubs) > 0
				}

				// Effective compression quality: bitrate control on normal, tier floor on slow or sole congested viewer.
				q := laneQ
				if isSlow || maxTier > 0 {
					q = max(q, videoTierQFloor[min(3, maxTier)])
				}
				if !isSlow && maxTier == 0 && !anySlow && anyLate && minWin < 160<<10 {
					q = max(q, 96)
				}
				if !isSlow && wantKey {
					q = max(q, 68)
				}
				if anyProbe {
					q = 108
					wantKey = wantKey || isSlow
				}
				frame, isKey, chg := lane.enc.Encode(scaled, q, wantKey)
				vp.mu.Lock()
				lane.dirtyUnencoded = false
				vp.mu.Unlock()
				if len(frame) == 0 {
					return false, lane.enc.NeedsSharpRefresh(webm.DefaultSharpQ) || len(heldSubs) > 0
				}
				vp.mu.Lock()
				if chg > 0 {
					lane.lastChangeAt = now
				} else if lane.lastChangeAt.IsZero() {
					lane.lastChangeAt = now
				}
				lane.forceKey = false
				if !isKey && !anyProbe {
					lane.noteInter(now, len(frame), !isSlow && maxTier == 0 && !anySlow && minWin >= 160<<10)
				}
				vp.mu.Unlock()
				if !isSlow {
					recordFPS()
				}
				seq := vp.allocSeq()
				pkt, perr := buildVideoPacket(seq, frame, isKey, evenW, evenH, prod.host, winLabel, resolvedW, resolvedD, fpsEMA)
				if perr != nil {
					return false, false
				}
				for _, sub := range deliverSubs {
					sub.mu.Lock()
					if sub.vid != nil && sub.vid.enqueueLocked(pkt) {
						sub.lastSeq = pkt.Seq
						sub.signal()
					}
					sub.mu.Unlock()
				}
				markHeldWaiting()
				return true, lane.enc.NeedsSharpRefresh(webm.DefaultSharpQ) || len(heldSubs) > 0
			}

			// Single sequential goroutine encodes normal then slow (cannot exceed 1 CPU core).
			_, fastN := processLane(vp.normal, normalSubs, false)
			_, fastS := processLane(vp.slow, slowSubs, true)

			interval := videoActiveInterval
			if !screenChanged && staticRuns >= videoIdleAfterTicks && !anyWaitingKey && !fastN && !fastS {
				interval = videoIdleInterval
			}
			return max(videoMinSleep, interval-time.Since(tickStart)), true
		},
	})
}
