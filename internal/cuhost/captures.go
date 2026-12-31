package cuhost

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"runtime"
	"slices"
	"sync/atomic"
	"time"

	cu "github.com/kumoSleeping/iridium/icu"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
)

type runCapture struct {
	id      string
	key     [sha256.Size]byte
	by      *api.CUBy
	since   time.Time
	target  string
	mem     *cu.MemorySession
	recID   *string
	recAt   *time.Time
	cancel  context.CancelFunc
	stopped atomic.Bool
}

func cloneCUBy(by *api.CUBy) *api.CUBy {
	if by == nil {
		return nil
	}
	cp := *by
	return &cp
}

func newCaptureID(prefix string) string {
	var raw [6]byte
	_, _ = rand.Read(raw[:])
	return prefix + "-" + hex.EncodeToString(raw[:])
}

func stoppedPacket(host string) *EncodedPacket {
	wire, _ := EncodePacket(api.CUStreamHeader{
		Kind:      "error",
		Host:      host,
		OS:        runtime.GOOS,
		ErrorCode: fault.CUStopped.Code,
		Error:     fault.CUStopped.Means,
	})
	return &EncodedPacket{
		Wire:     wire,
		DeltaErr: true,
		Stopped:  true,
	}
}

// kick enqueues a terminal cu_stopped error packet for this subscriber and ignores further frames.
func (sub *StreamSub) kick(pkt *EncodedPacket) {
	sub.mu.Lock()
	if sub.kicked {
		sub.mu.Unlock()
		return
	}
	sub.kicked = true
	if sub.vid != nil {
		sub.vid.kicked = true
		sub.vid.clearQueueLocked()
		sub.vid.queue = append(sub.vid.queue, pkt)
	} else {
		sub.pending = pkt
		sub.needFull = false
	}
	sub.mu.Unlock()
	sub.signal()
}

func recordingTargetLabel(mem *cu.MemorySession) string {
	if mem == nil {
		return ""
	}
	disp, win, ok := mem.RecordingTarget()
	if !ok {
		return ""
	}
	return TargetLabel(win, disp)
}

// Captures returns all currently active local screen captures (live preview streams,
// running scripts, and active recordings).
func (h *Host) Captures() api.CUCaptures {
	if h == nil {
		return api.CUCaptures{Active: []api.CUCapture{}}
	}
	h.stateMu.Lock()
	active := make([]api.CUCapture, 0)

	for _, prod := range h.producers {
		prod.mu.Lock()
		target := prod.target
		tier := prod.spec.Name
		for sub := range prod.subs {
			sub.mu.Lock()
			kicked := sub.kicked
			sub.mu.Unlock()
			if kicked {
				continue
			}
			active = append(active, api.CUCapture{
				ID:     sub.id,
				Kind:   "stream",
				By:     cloneCUBy(sub.by),
				Target: target,
				Tier:   tier,
				Since:  sub.since.UnixMilli(),
			})
		}
		prod.mu.Unlock()
	}

	for _, r := range h.activeRuns {
		if !r.stopped.Load() {
			active = append(active, api.CUCapture{
				ID:     r.id,
				Kind:   "script",
				By:     cloneCUBy(r.by),
				Target: r.target,
				Since:  r.since.UnixMilli(),
			})
		}
		if r.mem != nil && r.mem.Recording() {
			if *r.recID == "" {
				*r.recID = newCaptureID("rec")
				*r.recAt = time.Now()
			}
			active = append(active, api.CUCapture{
				ID:     *r.recID,
				Kind:   "record",
				By:     cloneCUBy(r.by),
				Target: recordingTargetLabel(r.mem),
				Since:  r.recAt.UnixMilli(),
			})
		}
	}

	for i := range h.recent {
		s := &h.recent[i]
		if s.mem == nil || !s.mem.Recording() {
			continue
		}
		if s.recID == "" {
			s.recID = newCaptureID("rec")
			s.recSince = time.Now()
		}
		active = append(active, api.CUCapture{
			ID:     s.recID,
			Kind:   "record",
			By:     cloneCUBy(s.recBy),
			Target: recordingTargetLabel(s.mem),
			Since:  s.recSince.UnixMilli(),
		})
	}
	h.stateMu.Unlock()

	slices.SortFunc(active, func(a, b api.CUCapture) int {
		if c := cmp.Compare(a.Since, b.Since); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return api.CUCaptures{Active: active}
}

// StopCapture stops one active stream subscriber, running script, or recording by ID.
// For a shared live preview producer, only the targeted subscriber is disconnected.
// For a recording, screen capture stops immediately while keeping recorded frames intact
// so a subsequent record stop still yields the video up to the stop point.
func (h *Host) StopCapture(id string) bool {
	if h == nil || id == "" {
		return false
	}
	var (
		kickedSub  *StreamSub
		kickedHost string
		cancelRun  context.CancelFunc
		stopMem    *cu.MemorySession
		stopped    bool
	)

	h.stateMu.Lock()
	for _, prod := range h.producers {
		prod.mu.Lock()
		for sub := range prod.subs {
			if sub.id == id {
				kickedSub = sub
				kickedHost = prod.host
				stopped = true
				break
			}
		}
		prod.mu.Unlock()
		if stopped {
			break
		}
	}

	if !stopped {
		if r, ok := h.activeRuns[id]; ok {
			r.stopped.Store(true)
			cancelRun = r.cancel
			stopped = true
		}
	}

	if !stopped {
		for _, r := range h.activeRuns {
			if r.mem != nil && r.mem.Recording() && r.recID != nil && *r.recID == id {
				stopMem = r.mem
				*r.recID = ""
				*r.recAt = time.Time{}
				stopped = true
				break
			}
		}
	}

	if !stopped {
		for i := range h.recent {
			s := &h.recent[i]
			if s.mem != nil && s.mem.Recording() && s.recID == id {
				stopMem = s.mem
				s.recID = ""
				s.recSince = time.Time{}
				stopped = true
				h.armIdleLocked()
				break
			}
		}
	}
	h.stateMu.Unlock()

	if kickedSub != nil {
		kickedSub.kick(stoppedPacket(kickedHost))
	}
	if cancelRun != nil {
		cancelRun()
	}
	if stopMem != nil {
		stopMem.StopRecording(fault.CUStopped.Means)
	}
	return stopped
}

// StopAllCaptures stops every active stream subscriber, running script, and recording
// without disabling Computer Use globally.
func (h *Host) StopAllCaptures() int {
	if h == nil {
		return 0
	}
	type subHost struct {
		sub  *StreamSub
		host string
	}
	var (
		subs     []subHost
		cancels  []context.CancelFunc
		stopMems []*cu.MemorySession
		stopped  int
	)

	h.stateMu.Lock()
	for _, prod := range h.producers {
		prod.mu.Lock()
		for sub := range prod.subs {
			subs = append(subs, subHost{sub: sub, host: prod.host})
			stopped++
		}
		prod.mu.Unlock()
	}
	for _, r := range h.activeRuns {
		if !r.stopped.Swap(true) && r.cancel != nil {
			cancels = append(cancels, r.cancel)
			stopped++
		}
		if r.mem != nil && r.mem.Recording() {
			stopMems = append(stopMems, r.mem)
			if r.recID != nil {
				*r.recID = ""
				*r.recAt = time.Time{}
			}
			stopped++
		}
	}
	for i := range h.recent {
		s := &h.recent[i]
		if s.mem != nil && s.mem.Recording() {
			stopMems = append(stopMems, s.mem)
			s.recID = ""
			s.recSince = time.Time{}
			stopped++
		}
	}
	h.armIdleLocked()
	h.stateMu.Unlock()

	for _, sh := range subs {
		sh.sub.kick(stoppedPacket(sh.host))
	}
	for _, cancel := range cancels {
		cancel()
	}
	for _, mem := range stopMems {
		mem.StopRecording(fault.CUStopped.Means)
	}
	return stopped
}
