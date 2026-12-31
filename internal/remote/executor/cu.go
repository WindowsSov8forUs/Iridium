package executor

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/cuhost"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

type cuStream struct {
	conn      *wire.Conn
	stop      context.CancelFunc
	unsub     func()
	sub       *cuhost.StreamSub
	isVideo   bool
	headersAt time.Time
	mu        sync.Mutex
	sentAt    map[int64]time.Time
}

func (e *Executor) cuOn() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cu
}

// CU reports whether Computer Use is currently enabled on this executor.
func (e *Executor) CU() bool { return e.cuOn() }

func (e *Executor) ensureCUHost() *cuhost.Host {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cuh == nil {
		if e.o.CUHost != nil {
			e.cuh = e.o.CUHost
		} else {
			e.cuh = cuhost.New()
		}
	}
	return e.cuh
}

// cuBy is by as this computer has it: its face is had at the Iridium that asks. One from before
// CURun.By names no one: that Iridium alone.
func (e *Executor) cuBy(by *api.CUBy) *api.CUBy {
	var out api.CUBy
	if by != nil {
		out = *by
	}
	out.At = e.o.At
	return &out
}

func (e *Executor) cuUsable() bool {
	if !e.cuOn() {
		return false
	}
	return e.ensureCUHost().Usable()
}

func (e *Executor) cuCall(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if !e.cuOn() {
		e.deny(Denial{What: DeniedCU})
		return nil, &wire.Error{Code: wire.CodeDenied, Message: "computer use is turned off on this computer"}
	}
	h := e.ensureCUHost()
	if !h.Usable() {
		return nil, &wire.Error{Code: wire.CodeUnsupported, Message: "native cu is unavailable on this computer"}
	}

	switch method {
	case "cu.run":
		var req api.CURun
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, bad("%v", err)
		}
		req.By = e.cuBy(req.By)
		key := sha256.Sum256([]byte(cmp.Or(req.Session, "default")))
		dir := filepath.Join(e.o.State, "cu", fmt.Sprintf("%x", key))
		res, err := h.Run(ctx, key, dir, req)
		if errors.Is(err, cuhost.ErrBusy) {
			return nil, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
		}
		if err != nil {
			return nil, &wire.Error{Code: wire.CodeBadRequest, Message: err.Error()}
		}
		h.NotifyProducers()
		return res, nil

	case "cu.input":
		var req api.CUInput
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, bad("%v", err)
		}
		req.By = e.cuBy(req.By)
		res, err := h.Input(ctx, req)
		if errors.Is(err, cuhost.ErrBusy) {
			return nil, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
		}
		if err != nil {
			return nil, &wire.Error{Code: wire.CodeBadRequest, Message: err.Error()}
		}
		return res, nil

	case "cu.stream.open":
		var req wire.CUStreamOpen
		if err := json.Unmarshal(params, &req); err != nil || req.Stream == "" {
			return nil, bad("bad cu.stream.open")
		}
		e.mu.Lock()
		conn := e.conn
		if conn == nil {
			e.mu.Unlock()
			return nil, wire.ErrOffline
		}
		if e.cuStreams == nil {
			e.cuStreams = map[string]*cuStream{}
		}
		if prev := e.cuStreams[req.Stream]; prev != nil {
			prev.stop()
			prev.unsub()
			delete(e.cuStreams, req.Stream)
		}
		sctx, cancel := context.WithCancel(context.Background())
		spec := cuhost.Tier(req.Tier)
		isVideo := spec.Name == "high" && req.Video == "vp8"
		if isVideo {
			spec.Video = "vp8"
		}
		openedAt := time.Now()
		sub, unsub := h.Subscribe("", req.WindowID, req.DisplayID, spec, e.cuBy(req.By))
		if isVideo {
			sub.MarkVideoHeadersSent(openedAt)
			sub.SetAckExpected(openedAt.Add(time.Second))
		}
		st := &cuStream{
			conn:      conn,
			stop:      cancel,
			unsub:     unsub,
			sub:       sub,
			isVideo:   isVideo,
			headersAt: openedAt,
		}
		if isVideo {
			st.sentAt = map[int64]time.Time{}
		}
		e.cuStreams[req.Stream] = st
		e.mu.Unlock()

		go func() {
			defer func() {
				unsub()
				e.mu.Lock()
				if e.cuStreams[req.Stream] == st {
					delete(e.cuStreams, req.Stream)
				}
				e.mu.Unlock()
			}()
			for {
				select {
				case <-sctx.Done():
					return
				case <-sub.Notify():
					for {
						pkt := sub.Take()
						if pkt == nil {
							break
						}
						if isVideo && !pkt.DeltaErr {
							sub.MarkVideoWriteStart(pkt.Seq)
							st.mu.Lock()
							st.sentAt[pkt.Seq] = time.Now()
							st.mu.Unlock()
						}
						sub.BeginWrite()
						if err := conn.Notify(sctx, wire.EventCUFrame, wire.CUFrameEvent{
							Stream: req.Stream,
							Wire:   pkt.Wire,
						}); err != nil {
							sub.EndWrite(0)
							return
						}
						sub.EndWrite(len(pkt.Wire))
						if pkt.Stopped {
							return
						}
					}
				}
			}
		}()
		return struct{}{}, nil

	case "cu.stream.close":
		var req wire.CUStreamClose
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, bad("%v", err)
		}
		e.mu.Lock()
		if st := e.cuStreams[req.Stream]; st != nil {
			st.stop()
			st.unsub()
			delete(e.cuStreams, req.Stream)
		}
		e.mu.Unlock()
		return struct{}{}, nil
	}
	return nil, &wire.Error{Code: wire.CodeUnsupported, Message: method}
}

func (e *Executor) dropCUStreams(conn *wire.Conn) {
	e.mu.Lock()
	var stop []*cuStream
	for id, st := range e.cuStreams {
		if conn == nil || st.conn == conn {
			stop = append(stop, st)
			delete(e.cuStreams, id)
		}
	}
	cuh := e.cuh
	cuEnabled := e.cu
	e.mu.Unlock()
	for _, st := range stop {
		st.stop()
		st.unsub()
	}
	if cuh != nil && !cuEnabled {
		cuh.Sleep()
	}
}

func (e *Executor) onCUStreamAck(params json.RawMessage) {
	var ack wire.CUStreamAck
	if json.Unmarshal(params, &ack) != nil || ack.Stream == "" || ack.Seq < 0 {
		return
	}
	e.mu.Lock()
	st := e.cuStreams[ack.Stream]
	e.mu.Unlock()
	if st == nil || !st.isVideo || st.sub == nil {
		return
	}
	now := time.Now()
	var rtt time.Duration
	if ack.Seq == 0 {
		rtt = now.Sub(st.headersAt)
	} else {
		st.mu.Lock()
		if t0, ok := st.sentAt[ack.Seq]; ok {
			rtt = now.Sub(t0)
		}
		for seq := range st.sentAt {
			if seq <= ack.Seq {
				delete(st.sentAt, seq)
			}
		}
		st.mu.Unlock()
	}
	st.sub.ReportAck(ack.Seq, rtt)
}
