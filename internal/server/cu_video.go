package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/remote"
)

type byteMapEntry struct {
	downEnd int64
	upEnd   int64
}

const (
	cuStallAckFirst  = 400 * time.Millisecond
	cuStallAckRepeat = time.Second
)

// startStallAckResend repeatedly triggers resend while a downstream write stays
// blocked past cuStallAckFirst so the upstream host pauses probes instead of
// resetting as a no-ack dropout. Fast writes cancel before the timer fires.
func startStallAckResend(ctx context.Context, resend func() bool) func() {
	var (
		mu      sync.Mutex
		stopped bool
		timer   *time.Timer
	)
	var fire func()
	fire = func() {
		mu.Lock()
		if stopped || ctx.Err() != nil {
			mu.Unlock()
			return
		}
		if resend() && !stopped && ctx.Err() == nil {
			timer = time.AfterFunc(cuStallAckRepeat, fire)
		}
		mu.Unlock()
	}
	mu.Lock()
	timer = time.AfterFunc(cuStallAckFirst, fire)
	mu.Unlock()
	return func() {
		mu.Lock()
		stopped = true
		timer.Stop()
		mu.Unlock()
	}
}

// serveLinkedCUVideoStream forwards a high-tier video=vp8 stream 1-to-1 over Link
// with zero merging, zero JPEG decode, and zero silent packet drops. Browser
// cumulative-byte acks are translated from downstream bytes to upstream bytes and
// forwarded coalesced (at most 1 POST in flight) to the upstream node.
// If the upstream node is older and returns JPEG full/patch packets, it falls back
// to the image stream's lossless cuFrameBuffer coalescer with true hold and ack-wake flushing.
func (s *Server) serveLinkedCUVideoStream(
	w http.ResponseWriter,
	r *http.Request,
	c caller,
	appID string,
	linkID string,
	as serverlink.Login,
	query url.Values,
) {
	path := "/v1/internal/cu/stream"
	if q := query.Encode(); q != "" {
		path += "?" + q
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, path, http.NoBody)
	if err != nil {
		s.error(w, r, err)
		return
	}
	resp, err := s.linkc.Send(r.Context(), linkID, &as, req)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		if errors.Is(err, serverlink.ErrOffline) {
			down := s.nodeDown(appID)
			refuse(w, fault.Of(down), down.Error())
			return
		}
		refuse(w, fault.Upstream, err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		status := resp.StatusCode
		if status == http.StatusUnauthorized {
			status = http.StatusForbidden
		}
		ct := cmp.Or(resp.Header.Get("Content-Type"), "application/json")
		body, _ := io.ReadAll(io.LimitReader(resp.Body, cuRelayErrorBodyLimit))
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(status)
		_, _ = w.Write(body)
		return
	}

	setTCPNotSentLowat(connFromContext(r.Context()), cuStreamTCPNotSentLowat)
	upStreamID := resp.Header.Get(cuStreamIDHeader)
	fl, _ := w.(http.Flusher)

	ackCtx, cancelAck := context.WithCancel(r.Context())
	defer cancelAck()

	var (
		mapMu         sync.Mutex
		downTotal     int64
		upTotal       int64
		byteMap       []byteMapEntry
		pendingUp     int64 = -1
		sendingUp     bool
		forceUp       bool
		lastUpAck     int64 = -1
		upAckDisabled bool
	)

	sendUpAck := func(upBytes int64, resend bool) {
		if upStreamID == "" || upBytes < 0 {
			return
		}
		mapMu.Lock()
		if upAckDisabled || upBytes < lastUpAck || (!resend && (upBytes <= lastUpAck || upBytes <= pendingUp)) {
			mapMu.Unlock()
			return
		}
		if upBytes > pendingUp {
			pendingUp = upBytes
		}
		if resend {
			forceUp = true
		}
		if sendingUp {
			mapMu.Unlock()
			return
		}
		sendingUp = true
		mapMu.Unlock()

		go func() {
			for {
				mapMu.Lock()
				next := pendingUp
				doForce := forceUp
				if upAckDisabled || ackCtx.Err() != nil || (next <= lastUpAck && !doForce) {
					forceUp = false
					sendingUp = false
					mapMu.Unlock()
					return
				}
				forceUp = false
				mapMu.Unlock()

				body, err := json.Marshal(api.CUStreamAck{Stream: upStreamID, Bytes: next})
				if err != nil {
					mapMu.Lock()
					sendingUp = false
					mapMu.Unlock()
					return
				}
				pctx, pcancel := context.WithTimeout(ackCtx, 5*time.Second)
				areq, aerr := http.NewRequestWithContext(pctx, http.MethodPost, "/v1/internal/cu/stream/ack", bytes.NewReader(body))
				var statusCode int
				var rerr error
				if aerr == nil {
					areq.Header.Set("Content-Type", "application/json")
					aresp, sendErr := s.linkc.Send(pctx, linkID, &as, areq)
					rerr = sendErr
					if sendErr == nil && aresp != nil {
						statusCode = aresp.StatusCode
						_, _ = io.Copy(io.Discard, aresp.Body)
						_ = aresp.Body.Close()
					}
				}
				pcancel()
				if statusCode >= 400 && statusCode < 500 {
					mapMu.Lock()
					upAckDisabled = true
					sendingUp = false
					mapMu.Unlock()
					return
				}
				if statusCode >= 200 && statusCode < 300 {
					mapMu.Lock()
					lastUpAck = next
					mapMu.Unlock()
				}
				if aerr != nil || rerr != nil || statusCode < 200 || statusCode >= 300 {
					mapMu.Lock()
					sendingUp = false
					mapMu.Unlock()
					return
				}
			}
		}()
	}

	var onByteAck func(int64)
	if upStreamID != "" {
		onByteAck = func(downAcked int64) {
			if downAcked == 0 {
				sendUpAck(0, false)
				return
			}
			mapMu.Lock()
			var upAcked int64 = -1
			cut := 0
			for cut < len(byteMap) && byteMap[cut].downEnd <= downAcked {
				upAcked = byteMap[cut].upEnd
				cut++
			}
			if cut > 0 {
				copy(byteMap, byteMap[cut:])
				byteMap = byteMap[:len(byteMap)-cut]
			}
			mapMu.Unlock()
			if upAcked > 0 {
				sendUpAck(upAcked, false)
			}
		}
	}
	flow, unreg := s.beginCUStreamWithAckCallbacks(w, c, query.Get("tier"), nil, onByteAck)
	defer unreg()

	var (
		writeMu   sync.Mutex
		fb        cuVideoImageFallback
		watchDone = make(chan struct{})
	)
	writePacket := func(raw []byte, isFrame bool, upEnd int64) error {
		downLen := int64(len(raw))
		t0 := time.Now()
		mapMu.Lock()
		downTotal += downLen
		if isFrame && upStreamID != "" {
			if len(byteMap) >= cuAckLedgerCap {
				copy(byteMap, byteMap[1:])
				byteMap = byteMap[:cuAckLedgerCap-1]
			}
			byteMap = append(byteMap, byteMapEntry{downEnd: downTotal, upEnd: upEnd})
		}
		mapMu.Unlock()
		if flow != nil {
			flow.recordSent(len(raw), isFrame, t0)
		}
		stop := startStallAckResend(ackCtx, func() bool {
			mapMu.Lock()
			last := lastUpAck
			disabled := upAckDisabled
			mapMu.Unlock()
			if last < 0 || disabled {
				return false
			}
			sendUpAck(last, true)
			return true
		})
		_, werr := w.Write(raw)
		if werr == nil && fl != nil {
			fl.Flush()
		}
		stop()
		return werr
	}
	if flow != nil {
		go func() {
			defer close(watchDone)
			var timer *time.Timer
			defer func() {
				if timer != nil {
					timer.Stop()
				}
			}()
			for {
				var tickC <-chan time.Time
				writeMu.Lock()
				needPoll := fb.needsPoll()
				writeMu.Unlock()
				if needPoll {
					if timer == nil {
						timer = time.NewTimer(cuAckHoldPoll)
					} else {
						if !timer.Stop() {
							select {
							case <-timer.C:
							default:
							}
						}
						timer.Reset(cuAckHoldPoll)
					}
					tickC = timer.C
				}
				select {
				case <-ackCtx.Done():
					return
				case <-flow.wake:
				case <-tickC:
				}
				writeMu.Lock()
				out, _, upEnd, ok := fb.flushOrRecover(flow)
				var werr error
				if ok {
					werr = writePacket(out, true, upEnd)
				}
				writeMu.Unlock()
				if werr != nil {
					cancelAck()
					return
				}
			}
		}()
	} else {
		close(watchDone)
	}
	defer func() {
		cancelAck()
		<-watchDone
	}()

	var parser cuPacketParser
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			pkts, perr := parser.push(buf[:n])
			if perr != nil {
				return
			}
			for _, pkt := range pkts {
				isFrame := pkt.kind == "full" || pkt.kind == "patch" || pkt.kind == "video"
				writeMu.Lock()
				mapMu.Lock()
				upTotal += int64(len(pkt.wire))
				curUp := upTotal
				mapMu.Unlock()
				raw, held := fb.apply(pkt.kind, pkt.wire, 0, curUp, flow)
				var werr error
				if !held {
					werr = writePacket(raw, isFrame, curUp)
				}
				writeMu.Unlock()
				if werr != nil {
					return
				}
				if pkt.kind == "error" && pkt.errorCode == fault.CUStopped.Code {
					return
				}
			}
		}
		if rerr != nil {
			return
		}
	}
}

// serveRemoteCUVideoStream bridges a Lite Bash executor opened with video="vp8".
// Video packets forward 1-to-1 with zero drops while browser byte acks translate
// into cu.stream.ack {stream, seq} notifications back to the executor.
// If an older executor ignores video="vp8" and returns JPEG full/patch packets,
// it seamlessly falls back to the image stream's lossless cuFrameBuffer coalescer with true hold
// and ack-wake flushing.
func (s *Server) serveRemoteCUVideoStream(
	w http.ResponseWriter,
	r *http.Request,
	c caller,
	compID string,
	mc *remote.Machine,
	windowID, displayID uint32,
	tier string,
	by *api.CUBy,
) {
	watchCtx, cancelWatch := context.WithCancel(r.Context())
	var (
		flow          *cuStreamFlow
		unreg         = func() {}
		fl, _         = w.(http.Flusher)
		opened        bool
		writeMu       sync.Mutex
		fb            cuVideoImageFallback
		watchStarted  bool
		watchDone     = make(chan struct{})
		sendAckFn     func(seq int64)
		ackMu         sync.Mutex
		headersSentAt time.Time
		hasAnyAck     bool
		lastAckSeq    int64 = -1
	)
	defer func() {
		cancelWatch()
		if watchStarted {
			<-watchDone
		}
		unreg()
	}()

	ensureHeaders := func() {
		if opened {
			return
		}
		opened = true
		setTCPNotSentLowat(connFromContext(r.Context()), cuStreamTCPNotSentLowat)
		flow, unreg = s.beginCUStreamWithAckCallbacks(w, c, tier, func(seq int64, _ time.Duration) {
			ackMu.Lock()
			hasAnyAck = true
			lastAckSeq = max(lastAckSeq, seq)
			cur := lastAckSeq
			fn := sendAckFn
			ackMu.Unlock()
			if fn != nil {
				fn(cur)
			}
		}, nil)
		if flow != nil {
			headersSentAt = flow.headersAt
			watchStarted = true
			go func() {
				defer close(watchDone)
				var timer *time.Timer
				defer func() {
					if timer != nil {
						timer.Stop()
					}
				}()
				for {
					var tickC <-chan time.Time
					writeMu.Lock()
					needPoll := fb.needsPoll()
					writeMu.Unlock()
					if needPoll {
						if timer == nil {
							timer = time.NewTimer(cuAckHoldPoll)
						} else {
							if !timer.Stop() {
								select {
								case <-timer.C:
								default:
								}
							}
							timer.Reset(cuAckHoldPoll)
						}
						tickC = timer.C
					}
					select {
					case <-watchCtx.Done():
						return
					case <-flow.wake:
					case <-tickC:
					}
					writeMu.Lock()
					out, seq, _, ok := fb.flushOrRecover(flow)
					var werr error
					if ok {
						flow.recordSentSeq(len(out), seq, true, time.Now())
						_, werr = w.Write(out)
						if werr == nil && fl != nil {
							fl.Flush()
						}
					}
					writeMu.Unlock()
					if werr != nil {
						cancelWatch()
						return
					}
				}
			}()
		}
	}

	err := mc.StreamCUVideo(r.Context(), windowID, displayID, tier, by, func(sendAck func(seq int64)) {
		ensureHeaders()
		ackMu.Lock()
		sendAckFn = sendAck
		ackMu.Unlock()
	}, func(raw []byte) error {
		ensureHeaders()
		hdr, _, perr := parseCUPacket(raw)
		if perr != nil {
			return perr
		}
		isFrame := hdr.Kind == "video" || hdr.Kind == "full" || hdr.Kind == "patch"
		writeMu.Lock()
		out, held := fb.apply(hdr.Kind, raw, hdr.Seq, 0, flow)
		var werr error
		if !held {
			t0 := time.Now()
			if flow != nil {
				flow.recordSentSeq(len(out), hdr.Seq, isFrame, t0)
			}
			stop := startStallAckResend(watchCtx, func() bool {
				ackMu.Lock()
				ok := hasAnyAck && lastAckSeq >= 0 && sendAckFn != nil
				seq := lastAckSeq
				fn := sendAckFn
				ackMu.Unlock()
				if !ok {
					return false
				}
				fn(seq)
				return true
			})
			_, werr = w.Write(out)
			if werr == nil && fl != nil {
				fl.Flush()
			}
			stop()
		}
		writeMu.Unlock()
		if werr != nil {
			return werr
		}
		if hdr.Kind == "error" && hdr.ErrorCode == fault.CUStopped.Code {
			return errCUStopped
		}
		// Fallback for older non-browser clients that never send HTTP byte acks.
		if hdr.Kind == "video" {
			ackMu.Lock()
			acked := hasAnyAck
			fn := sendAckFn
			hs := headersSentAt
			ackMu.Unlock()
			if !acked && fn != nil && !hs.IsZero() && time.Since(hs) > time.Second {
				fn(hdr.Seq)
			}
		}
		return nil
	})
	if errors.Is(err, errCUStopped) {
		return
	}
	if !opened && err != nil {
		if r.Context().Err() != nil {
			return
		}
		s.error(w, r, err)
	}
}

type cuVideoImageFallback struct {
	active    bool
	buf       cuFrameBuffer
	bufInit   bool
	lastFull  []byte
	tier      int
	shownLowQ bool
	pending   bool
	lastSeq   int64
	holdUpEnd int64
}

func (f *cuVideoImageFallback) needsPoll() bool {
	return f.active && (f.pending || f.shownLowQ || f.tier > 0)
}

func (f *cuVideoImageFallback) apply(kind string, raw []byte, seq int64, upEnd int64, flow *cuStreamFlow) (out []byte, held bool) {
	if kind == "full" || kind == "patch" {
		f.active = true
	}
	if !f.active || (kind != "full" && kind != "patch") {
		return raw, false
	}
	if !f.bufInit {
		f.buf = newCUFrameBuffer()
		f.bufInit = true
	}
	if flow != nil {
		flow.mu.Lock()
		flow.onVideoAck = nil
		flow.mu.Unlock()
	}
	f.buf.applyWireLocked(raw)
	if kind == "full" {
		f.lastFull = raw
	}
	if flow == nil {
		return raw, false
	}
	_, hold, ackTier, recoverNow := flow.eval(time.Now(), true, f.shownLowQ, true, len(raw))
	if recoverNow {
		if full, ok := f.buf.fullPacketAtLocked(0, f.lastFull); ok {
			f.shownLowQ = false
			f.tier = 0
			f.pending = false
			return full, false
		}
	}
	if hold {
		f.pending = true
		f.tier = ackTier
		f.lastSeq = seq
		f.holdUpEnd = upEnd
		return nil, true
	}
	if ackTier > 0 {
		f.tier = ackTier
		if full, ok := f.buf.fullPacketAtLocked(ackTier, f.lastFull); ok {
			f.shownLowQ = true
			f.pending = false
			return full, false
		}
	} else if f.tier > 0 || f.shownLowQ || f.pending {
		f.tier = 0
		if full, ok := f.buf.fullPacketAtLocked(0, f.lastFull); ok {
			f.shownLowQ = false
			f.pending = false
			return full, false
		}
	}
	f.pending = false
	return raw, false
}

func (f *cuVideoImageFallback) flushOrRecover(flow *cuStreamFlow) (out []byte, seq int64, upEnd int64, ok bool) {
	if !f.active || flow == nil || (!f.pending && !f.shownLowQ && f.tier == 0) {
		return nil, 0, 0, false
	}
	_, hold, ackTier, recoverNow := flow.eval(time.Now(), true, f.shownLowQ, f.pending, 0)
	if recoverNow {
		if full, fok := f.buf.fullPacketAtLocked(0, f.lastFull); fok {
			f.shownLowQ = false
			f.tier = 0
			f.pending = false
			return full, f.lastSeq, f.holdUpEnd, true
		}
		return nil, 0, 0, false
	}
	if !f.pending || hold {
		return nil, 0, 0, false
	}
	f.tier = ackTier
	if full, fok := f.buf.fullPacketAtLocked(ackTier, f.lastFull); fok {
		f.shownLowQ = ackTier > 0
		f.pending = false
		return full, f.lastSeq, f.holdUpEnd, true
	}
	return nil, 0, 0, false
}
