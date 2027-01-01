package server

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kumoSleeping/iridium/icu"
	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/cuhost"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/ipo"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/store"
)

func (s *Server) ipoRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/internal/phones/run", s.ipoRun)
	mux.HandleFunc("POST /v1/internal/phones/input", s.ipoInput)
	mux.HandleFunc("GET /v1/internal/phones/stream", s.ipoStream)
}

func (s *Server) ipoCallerOK(c caller) bool {
	if c.Host() || c.Web() || c.socket || c.commandSocket {
		return true
	}
	l, ok := s.linkOf(c)
	return ok && !l.ReceiveOnly
}

func (s *Server) ipoPeerOldMsg(nodeID string) string {
	return "对面节点 " + s.nodeName(nodeID) + " 的 Iridium 版本较旧，还不支持 ipo，请先更新对面节点"
}

func isIPOPeerOldResponse(status int, body []byte) bool {
	return peerRouteMissing(status, body, fault.NoSuchPhone.Code, fault.NoSuchComputer.Code)
}

func (s *Server) localUsablePhones(c caller) []string {
	all, err := s.st.Phones()
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range all {
		if s.may(c, store.PhoneMachine(p.ID), access.NeedBash) == nil {
			out = append(out, place.At(p.Name, s.ownName()))
		}
	}
	slices.Sort(out)
	return out
}

func (s *Server) callerUsablePhones(ctx context.Context, c caller, ir string) []string {
	if ir == "" {
		return nil
	}
	remote, err := s.callerPhones(ctx, c, ir)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(remote))
	for _, p := range remote {
		out = append(out, p.Host)
	}
	slices.Sort(out)
	return out
}

func (s *Server) displayPhoneRef(ref string) string {
	if comp, node, ok := place.Ref(ref); ok && node == s.self {
		return place.At(comp, s.ownName())
	}
	return ref
}

func (s *Server) refuseNoSuchPhone(w http.ResponseWriter, r *http.Request, c caller, ref string) {
	shown := s.displayPhoneRef(ref)
	avail := s.localUsablePhones(c)
	if len(avail) > 0 {
		refuse(w, fault.NoSuchPhone, "没有这台手机："+shown+"（可用手机："+strings.Join(avail, ", ")+"）")
		return
	}
	if ir := s.calledAt(c); ir != "" {
		if farAvail := s.callerUsablePhones(r.Context(), c, ir); len(farAvail) > 0 {
			refuse(w, fault.NoSuchPhone, "没有这台手机："+shown+"（该节点上没有你可用的手机；调用节点可用手机："+strings.Join(farAvail, ", ")+"）")
			return
		}
	}
	refuse(w, fault.NoSuchPhone, "没有这台手机："+shown+"（该节点上没有你可用的手机）")
}

func (s *Server) refuseBadPhonePlace(w http.ResponseWriter, r *http.Request, c caller, ref string) {
	avail := s.localUsablePhones(c)
	if ir := s.calledAt(c); ir != "" {
		seen := make(map[string]bool, len(avail))
		for _, h := range avail {
			seen[h] = true
		}
		for _, h := range s.callerUsablePhones(r.Context(), c, ir) {
			if !seen[h] {
				seen[h] = true
				avail = append(avail, h)
			}
		}
		slices.Sort(avail)
	}
	if len(avail) > 0 {
		refuse(w, fault.BadPlace, ref+"：请写完整手机名 <手机>@<节点>（可用手机："+strings.Join(avail, ", ")+"）")
		return
	}
	refuse(w, fault.BadPlace, ref+"：请写完整手机名 <手机>@<节点>（当前没有你可用的手机）")
}

func (s *Server) ipoRun(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.ipoCallerOK(c) {
		s.forbid(w, r, access.ErrManage)
		return
	}
	var req api.PhoneRun
	if !readJSON(w, r, &req) {
		return
	}
	req.By = s.cuBy(c, req.By)
	ref := strings.TrimSpace(req.Phone)
	if ref == "" {
		refuse(w, fault.BadRequest, "missing phone (<name>@<node>)")
		return
	}
	at, err := s.placeID(c, ref)
	if errors.Is(err, errNoComputer) {
		s.refuseNoSuchPhone(w, r, c, ref)
		return
	}
	if fault.Of(err) == fault.BadPlace {
		s.refuseBadPhonePlace(w, r, c, ref)
		return
	}
	if placeError(w, err) {
		return
	}
	if err != nil {
		s.error(w, r, err)
		return
	}
	switch at.Kind {
	case placeHere, placeComputer:
		refuse(w, fault.BadPlace, ref+" 是电脑，请改用 icu")
	case placeCaller:
		req.Phone = at.ID
		setJSON(r, req)
		if !s.toCaller(w, r) {
			placeError(w, s.callerDown(c))
		}
	case placeNode:
		if err := s.mayReachNode(c, at.ID); err != nil {
			s.forbid(w, r, err)
			return
		}
		targetName := at.Computer
		targetHost := place.At(targetName, s.nodeName(at.ID))
		if targetName == "" {
			refuse(w, fault.BadPlace, ref+" 是节点，请指定手机 <手机>@<节点>")
			return
		}
		fwd := req
		fwd.Phone = place.At(targetName, at.ID)
		setJSON(r, fwd)
		resp := s.nodeResponse(w, r, at.ID, "/v1/internal/phones/run")
		if resp == nil {
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if isIPOPeerOldResponse(resp.StatusCode, body) {
			refuse(w, fault.PeerOld, s.ipoPeerOldMsg(at.ID))
			return
		}
		w.Header().Set("Content-Type", cmp.Or(resp.Header.Get("Content-Type"), "application/json"))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(body)
		if resp.StatusCode == http.StatusOK && c.session != "" {
			var parsed api.CUResult
			if json.Unmarshal(body, &parsed) == nil {
				s.recordCUActivityWithKind(c, api.CURun{Script: req.Script}, targetHost, "phone", parsed)
			}
		}
	case placePhone:
		// Authorize FIRST before parsing or running any command (zero commands on 403).
		if err := s.may(c, store.PhoneMachine(at.ID), access.NeedBash); err != nil {
			s.forbid(w, r, err)
			return
		}
		cmds, err := ipo.ParseScript(req.Script)
		if err != nil {
			refuse(w, fault.BadRequest, err.Error())
			return
		}
		ph, err := s.st.Phone(at.ID)
		if err != nil {
			s.phoneError(w, r, err)
			return
		}
		wantImage := req.Image == nil || *req.Image
		target, runner := s.phoneExecTarget(ph)
		auth := func() error {
			if err := s.may(c, store.PhoneMachine(at.ID), access.NeedBash); err != nil {
				if _, pErr := s.st.Phone(at.ID); errors.Is(pErr, store.ErrNoPhone) {
					return errors.New("手机已移除")
				}
				return errors.New("手机使用权限已收回")
			}
			cur, err := s.st.Phone(at.ID)
			if err != nil {
				if errors.Is(err, store.ErrNoPhone) {
					return errors.New("手机已移除")
				}
				return err
			}
			if cur.Machine != ph.Machine || cur.Serial != ph.Serial || cur.ADB != ph.ADB {
				return errors.New("手机已更换")
			}
			return nil
		}
		res := s.ipo.Exec(r.Context(), target, runner, cuSession(c, req.Session), cmds, wantImage, req.NoZones, req.Force, auth)
		res.HostOS = "android"
		targetHost := place.At(ph.Name, s.ownName())
		if c.session != "" {
			s.recordCUActivityWithKind(c, api.CURun{Script: req.Script}, targetHost, "phone", res)
		}
		reply(w, http.StatusOK, res)
	default:
		refuse(w, fault.NoSuchPhone, "no such phone: "+ref)
	}
}

func (s *Server) ipoInput(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.ipoCallerOK(c) {
		s.forbid(w, r, access.ErrManage)
		return
	}
	if c.byAgent() || (c.Node && strings.HasPrefix(c.Login, ident.AgentPrefix)) {
		s.forbid(w, r, errApprove)
		return
	}
	var req api.PhoneInput
	if !readJSON(w, r, &req) {
		return
	}
	ref := strings.TrimSpace(req.Phone)
	if ref == "" {
		refuse(w, fault.BadRequest, "missing phone (<name>@<node>)")
		return
	}
	at, err := s.placeID(c, ref)
	if errors.Is(err, errNoComputer) {
		s.refuseNoSuchPhone(w, r, c, ref)
		return
	}
	if placeError(w, err) {
		return
	}
	if err != nil {
		s.error(w, r, err)
		return
	}
	switch at.Kind {
	case placeHere, placeComputer:
		refuse(w, fault.BadPlace, ref+" 是电脑，请改用 icu")
	case placeCaller:
		req.Phone = at.ID
		setJSON(r, req)
		if !s.toCaller(w, r) {
			placeError(w, s.callerDown(c))
		}
	case placeNode:
		if err := s.mayReachNode(c, at.ID); err != nil {
			s.forbid(w, r, err)
			return
		}
		if at.Computer == "" {
			refuse(w, fault.BadPlace, ref+" 是节点，请指定手机 <手机>@<节点>")
			return
		}
		fwd := req
		fwd.Phone = place.At(at.Computer, at.ID)
		setJSON(r, fwd)
		resp := s.nodeResponse(w, r, at.ID, "/v1/internal/phones/input")
		if resp == nil {
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if isIPOPeerOldResponse(resp.StatusCode, body) {
			refuse(w, fault.PeerOld, s.ipoPeerOldMsg(at.ID))
			return
		}
		w.Header().Set("Content-Type", cmp.Or(resp.Header.Get("Content-Type"), "application/json"))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(body)
	case placePhone:
		if err := s.may(c, store.PhoneMachine(at.ID), access.NeedBash); err != nil {
			s.forbid(w, r, err)
			return
		}
		ph, err := s.st.Phone(at.ID)
		if err != nil {
			s.phoneError(w, r, err)
			return
		}
		target, runner := s.phoneExecTarget(ph)
		res, code := s.ipo.HumanInput(r.Context(), target, runner, req)
		if !res.OK {
			refuse(w, phoneInputFaultKind(code), res.Error)
			return
		}
		s.pokePhoneStream(ph.ID)
		reply(w, http.StatusOK, res)
	default:
		refuse(w, fault.NoSuchPhone, "no such phone: "+ref)
	}
}

var phoneInputFaults = map[string]*fault.Kind{
	"bad_request": fault.BadRequest, "bad_serial": fault.BadSerial,
	"phone_screen_off": fault.PhoneScreenOff, "phone_locked": fault.PhoneLocked, "phone_secure": fault.PhoneSecure,
	"computer_offline": fault.Offline, "no_shell": fault.PhoneNoShell, "unauthorized": fault.PhoneUnauthorized,
	"no_adb": fault.PhoneNoADB, "timeout": fault.Timeout,
	"disconnected": fault.PhoneDisconnected, "no_usb_permission": fault.PhoneDisconnected, "offline": fault.PhoneDisconnected,
}

func phoneInputFaultKind(code string) *fault.Kind {
	if k := phoneInputFaults[code]; k != nil {
		return k
	}
	return fault.PhoneCommandFailed
}

func (s *Server) pokePhoneStream(phoneID string) {
	s.phoneStreams.mu.Lock()
	defer s.phoneStreams.mu.Unlock()
	for _, v := range []bool{false, true} {
		if h := s.phoneStreams.m[phoneStreamKey{id: phoneID, video: v}]; h != nil {
			select {
			case h.poke <- struct{}{}:
			default:
			}
		}
	}
}

func (s *Server) ipoStream(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.ipoCallerOK(c) {
		s.forbid(w, r, access.ErrManage)
		return
	}
	ref := strings.TrimSpace(r.URL.Query().Get("phone"))
	if ref == "" {
		refuse(w, fault.BadRequest, "missing phone (<name>@<node>)")
		return
	}
	at, err := s.placeID(c, ref)
	if errors.Is(err, errNoComputer) {
		s.refuseNoSuchPhone(w, r, c, ref)
		return
	}
	if placeError(w, err) {
		return
	}
	if err != nil {
		s.error(w, r, err)
		return
	}
	switch at.Kind {
	case placeHere, placeComputer:
		refuse(w, fault.BadPlace, ref+" 是电脑，请改用 icu")
	case placeNode:
		if err := s.mayReachNode(c, at.ID); err != nil {
			s.forbid(w, r, err)
			return
		}
		if at.Computer == "" {
			refuse(w, fault.BadPlace, ref+" 是节点，请指定手机 <手机>@<节点>")
			return
		}
		q := make(url.Values)
		q.Set("phone", place.At(at.Computer, at.ID))
		if r.URL.Query().Get("video") == "1" {
			q.Set("video", "1")
		}
		fwdReq := r.Clone(r.Context())
		fwdReq.URL.RawQuery = q.Encode()
		resp := s.nodeResponse(w, fwdReq, at.ID, "/v1/internal/phones/stream")
		if resp == nil {
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			if isIPOPeerOldResponse(resp.StatusCode, body) {
				refuse(w, fault.PeerOld, s.ipoPeerOldMsg(at.ID))
				return
			}
			w.Header().Set("Content-Type", cmp.Or(resp.Header.Get("Content-Type"), "application/json"))
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(body)
			return
		}
		s.beginCUStreamHeaders(w)
		fl, _ := w.(http.Flusher)
		buf := make([]byte, 32*1024)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				if _, werr := w.Write(buf[:n]); werr != nil {
					return
				}
				if fl != nil {
					fl.Flush()
				}
			}
			if err != nil {
				return
			}
		}
	case placePhone:
		s.servePhoneStream(w, r, c, at.ID)
	default:
		refuse(w, fault.NoSuchPhone, "no such phone: "+ref)
	}
}

type phoneStreamKey struct {
	id    string
	video bool
}

type phoneStreamHubs struct {
	mu sync.Mutex
	m  map[phoneStreamKey]*phoneStreamHub
}

type phoneStreamMsg struct {
	pkt   []byte
	isErr bool
}

type phoneStreamSub struct {
	ch        chan phoneStreamMsg
	stallWake chan struct{}
	needFull  bool
	needKey   bool
	stalled   bool
}

type phoneStreamHub struct {
	s           *Server
	key         phoneStreamKey
	hostName    string
	isHost      bool
	target      ipo.Target
	runner      ipo.Runner
	ctx         context.Context
	cancel      context.CancelFunc
	vcancel     context.CancelFunc
	bps         int
	inVideo     bool
	vRestart    bool
	vDrop       bool
	lastDrop    time.Time
	dropTimer   *time.Timer
	videoFailed bool
	noSoftCodec bool
	gen         uint64
	poke        chan struct{}
	subs        map[*phoneStreamSub]struct{}
	lastFullPkt []byte
	lastErrPkt  []byte
}

const phoneVideoReadTimeout = 8500 * time.Millisecond

func defaultVideoBitrate(isHost bool) int {
	if isHost {
		return ipo.VideoHostBitrate
	}
	return ipo.VideoRemoteBitrate
}

func (s *Server) joinPhoneStream(ph store.Phone, wantVideo bool) (*phoneStreamHub, *phoneStreamSub) {
	hostName := place.At(ph.Name, s.ownName())
	target, runner := s.phoneExecTarget(ph)
	key := phoneStreamKey{id: ph.ID, video: wantVideo}

	s.phoneStreams.mu.Lock()
	defer s.phoneStreams.mu.Unlock()
	if s.phoneStreams.m == nil {
		s.phoneStreams.m = map[phoneStreamKey]*phoneStreamHub{}
	}
	h := s.phoneStreams.m[key]
	start := false
	if h == nil {
		ctx, cancel := context.WithCancel(context.Background())
		bps := defaultVideoBitrate(ph.Machine == store.Host)
		h = &phoneStreamHub{
			s:        s,
			key:      key,
			hostName: hostName,
			isHost:   ph.Machine == store.Host,
			bps:      bps,
			target:   target,
			runner:   runner,
			ctx:      ctx,
			cancel:   cancel,
			poke:     make(chan struct{}, 1),
			subs:     map[*phoneStreamSub]struct{}{},
		}
		s.phoneStreams.m[key] = h
		start = true
	} else {
		h.hostName = hostName
		if h.isHost != (ph.Machine == store.Host) {
			h.isHost = ph.Machine == store.Host
			h.bps = defaultVideoBitrate(h.isHost)
		}
		h.target = target
		h.runner = runner
	}
	qcap := 4
	if wantVideo {
		qcap = 24
	}
	sub := &phoneStreamSub{ch: make(chan phoneStreamMsg, qcap), stallWake: make(chan struct{}, 1), needKey: true}
	switch {
	case h.lastErrPkt != nil:
		sub.ch <- phoneStreamMsg{pkt: h.lastErrPkt, isErr: true}
		sub.needFull = true
	case h.lastFullPkt != nil:
		sub.ch <- phoneStreamMsg{pkt: h.lastFullPkt}
	default:
		sub.needFull = true
	}
	h.subs[sub] = struct{}{}
	if start {
		go h.run()
	} else if wantVideo && h.inVideo {
		h.reqRestartLocked(false)
	}
	return h, sub
}

// reqRestartLocked restarts screenrecord to emit a fresh keyframe. New viewers
// restart immediately without lowering bitrate; slow viewers and slow links
// share one 5s cooldown, deferring (never dropping) requests made inside it.
func (h *phoneStreamHub) reqRestartLocked(drop bool) {
	if !h.inVideo || h.vcancel == nil {
		return
	}
	if !drop || h.lastDrop.IsZero() || time.Since(h.lastDrop) >= 5*time.Second {
		h.vDrop = h.vDrop || drop
		h.stopDropTimerLocked()
		h.vRestart = true
		h.vcancel()
		return
	}
	h.vDrop = true
	wait := 5*time.Second - time.Since(h.lastDrop)
	if h.dropTimer != nil {
		return
	}
	h.dropTimer = time.AfterFunc(wait, func() {
		h.s.phoneStreams.mu.Lock()
		defer h.s.phoneStreams.mu.Unlock()
		h.dropTimer = nil
		if h.inVideo && h.vcancel != nil && h.vDrop {
			h.vRestart = true
			h.vcancel()
		}
	})
}

func (h *phoneStreamHub) stopDropTimerLocked() {
	if h.dropTimer != nil {
		h.dropTimer.Stop()
		h.dropTimer = nil
	}
}

func (s *Server) closeHubLocked(h *phoneStreamHub) {
	delete(s.phoneStreams.m, h.key)
	h.lastFullPkt, h.lastErrPkt = nil, nil
	h.stopDropTimerLocked()
	h.cancel()
}

func drainSubCh(ch chan phoneStreamMsg) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func (s *Server) updatePhoneStream(ph store.Phone) {
	hostName := place.At(ph.Name, s.ownName())
	target, runner := s.phoneExecTarget(ph)

	s.phoneStreams.mu.Lock()
	defer s.phoneStreams.mu.Unlock()
	for _, v := range []bool{false, true} {
		h := s.phoneStreams.m[phoneStreamKey{id: ph.ID, video: v}]
		if h == nil {
			continue
		}
		h.hostName = hostName
		if h.isHost != (ph.Machine == store.Host) {
			h.isHost = ph.Machine == store.Host
			h.bps = defaultVideoBitrate(h.isHost)
		}
		h.target = target
		h.runner = runner
		h.gen++
		h.lastFullPkt = nil
		h.lastErrPkt = nil
		for sub := range h.subs {
			sub.needFull = true
			sub.needKey = true
			sub.stalled = false
		}
		if h.vcancel != nil {
			h.vcancel()
		}
		select {
		case h.poke <- struct{}{}:
		default:
		}
	}
}

func (s *Server) stopPhoneStream(phoneID string) {
	s.phoneStreams.mu.Lock()
	defer s.phoneStreams.mu.Unlock()
	for _, v := range []bool{false, true} {
		key := phoneStreamKey{id: phoneID, video: v}
		h := s.phoneStreams.m[key]
		if h == nil {
			continue
		}
		s.closeHubLocked(h)
	}
}

func (s *Server) leavePhoneStream(h *phoneStreamHub, sub *phoneStreamSub) {
	s.phoneStreams.mu.Lock()
	defer s.phoneStreams.mu.Unlock()
	delete(h.subs, sub)
	if len(h.subs) == 0 && s.phoneStreams.m[h.key] == h {
		s.closeHubLocked(h)
	}
}

func (h *phoneStreamHub) broadcast(gen uint64, fullPkt, patchPkt []byte, isErr bool) {
	h.s.phoneStreams.mu.Lock()
	defer h.s.phoneStreams.mu.Unlock()
	if h.ctx.Err() != nil || h.gen != gen {
		return
	}
	if isErr {
		h.lastFullPkt = nil
		h.lastErrPkt = fullPkt
	} else if fullPkt != nil {
		h.lastFullPkt = fullPkt
		h.lastErrPkt = nil
	}
	for sub := range h.subs {
		pkt := patchPkt
		if pkt == nil || isErr || sub.needFull {
			pkt = fullPkt
		}
		if pkt == nil {
			continue
		}
		msg := phoneStreamMsg{pkt: pkt, isErr: isErr}
		if isErr {
			drainSubCh(sub.ch)
			sub.ch <- msg
			sub.needFull = true
			sub.needKey = true
			sub.stalled = false
			continue
		}
		select {
		case sub.ch <- msg:
			sub.needFull = false
		default:
			sub.needFull = true
		}
	}
}

func (h *phoneStreamHub) broadcastVideo(gen uint64, pkt []byte, key bool) {
	h.s.phoneStreams.mu.Lock()
	defer h.s.phoneStreams.mu.Unlock()
	if h.ctx.Err() != nil || h.gen != gen {
		return
	}
	for sub := range h.subs {
		if sub.stalled {
			continue
		}
		if sub.needKey {
			if !key {
				continue
			}
			sub.needKey = false
		}
		select {
		case sub.ch <- phoneStreamMsg{pkt: pkt}:
		default:
			drainSubCh(sub.ch)
			sub.needKey = true
			sub.stalled = true
			select {
			case sub.stallWake <- struct{}{}:
			default:
			}
		}
	}
}

func encodeCUStreamDelta(hostName string, seq int64, df *icu.DeltaFrame) ([]byte, error) {
	kind := "patch"
	if df.Full {
		kind = "full"
	}
	hdr := api.CUStreamHeader{
		Seq: seq, Kind: kind, MIME: cmp.Or(df.MIME, "image/jpeg"),
		W: df.W, H: df.H, Host: hostName, OS: "android", FPS: 1, Bytes: df.TotalBytes,
	}
	for _, pt := range df.Patches {
		hdr.Patches = append(hdr.Patches, api.CUStreamPatch{X: pt.X, Y: pt.Y, W: pt.W, H: pt.H, Len: len(pt.Data)})
	}
	return cuhost.EncodePacket(hdr, df.Patches...)
}

func (h *phoneStreamHub) run() {
	var seq int64
	var prev *image.RGBA
	for h.ctx.Err() == nil {
		start := time.Now()
		h.s.phoneStreams.mu.Lock()
		hostName, target, runner, gen := h.hostName, h.target, h.runner, h.gen
		h.s.phoneStreams.mu.Unlock()

		img, se, usedHelper, err := h.s.ipo.CaptureLiveFrame(h.ctx, target, runner)
		if h.ctx.Err() != nil {
			return
		}
		h.s.phoneStreams.mu.Lock()
		changed := h.gen != gen
		h.s.phoneStreams.mu.Unlock()
		if changed {
			prev = nil
			continue
		}
		seq++
		switch {
		case se != nil:
			prev = nil
			if pkt, e := cuhost.EncodePacket(api.CUStreamHeader{
				Seq: seq, Kind: "error", Host: hostName, OS: "android",
				ErrorCode: se.State, Error: se.Message, Clear: se.Clear,
			}); e == nil {
				h.broadcast(gen, pkt, pkt, true)
			}
		case errors.Is(err, context.Canceled):
			prev = nil
			select {
			case <-h.ctx.Done():
				return
			case <-h.poke:
			case <-time.After(2 * time.Second):
			}
			continue
		case err != nil:
			prev = nil
			var ae *ipo.ADBError
			code, msg := "", err.Error()
			if errors.As(err, &ae) {
				code, msg = ae.Code, ae.Message
			} else if errors.Is(err, context.DeadlineExceeded) {
				code, msg = "timeout", "手机响应超时"
			}
			if pkt, e := cuhost.EncodePacket(api.CUStreamHeader{
				Seq: seq, Kind: "error", Host: hostName, OS: "android",
				ErrorCode: code, Error: msg, Clear: true,
			}); e == nil {
				h.broadcast(gen, pkt, pkt, true)
			}
		default:
			df, encErr := icu.EncodeDeltaFrame(prev, img, 75, prev == nil)
			if encErr != nil {
				prev = nil
				continue
			}
			if !df.Changed {
				if pkt, e := cuhost.EncodePacket(api.CUStreamHeader{
					Seq: seq, Kind: "keepalive", Host: hostName, OS: "android", FPS: 1,
				}); e == nil {
					h.broadcast(gen, nil, pkt, false)
				}
			} else {
				prev = img
				patchPkt, pe := encodeCUStreamDelta(hostName, seq, &df)
				if pe != nil {
					prev = nil
					continue
				}
				fullPkt := patchPkt
				if !df.Full {
					if fdf, fe := icu.EncodeDeltaFrame(nil, img, 75, true); fe == nil {
						if fp, fe2 := encodeCUStreamDelta(hostName, seq, &fdf); fe2 == nil {
							fullPkt = fp
						}
					}
				}
				h.broadcast(gen, fullPkt, patchPkt, false)
			}
			if h.key.video && usedHelper {
				h.s.phoneStreams.mu.Lock()
				enterVideo := !h.videoFailed && h.gen == gen
				h.s.phoneStreams.mu.Unlock()
				if enterVideo {
					h.runVideo(gen, hostName, target, runner, &seq)
					prev = nil
					continue
				}
			}
		}
		wait := time.Second - time.Since(start)
		if wait <= 0 {
			wait = 100 * time.Millisecond
		}
		select {
		case <-h.ctx.Done():
			return
		case <-h.poke:
			prev = nil
		case <-time.After(wait):
		}
	}
}

func (h *phoneStreamHub) runVideo(gen uint64, hostName string, target ipo.Target, runner ipo.Runner, seq *int64) {
	h.s.phoneStreams.mu.Lock()
	bps, noSoft := h.bps, h.noSoftCodec
	// Drop the pre-video screenshot so late joiners never flash a stale image.
	h.lastFullPkt = nil
	h.s.phoneStreams.mu.Unlock()

	for h.ctx.Err() == nil {
		shell, ok := h.s.ipo.HelperStreamShell(h.key.id, bps, noSoft)
		if !ok {
			return
		}
		vctx, vcancel := context.WithCancel(h.ctx)
		h.s.phoneStreams.mu.Lock()
		if h.gen != gen || h.videoFailed {
			h.s.phoneStreams.mu.Unlock()
			vcancel()
			return
		}
		h.inVideo, h.vcancel = true, vcancel
		h.vRestart, h.vDrop = false, false
		for sub := range h.subs {
			if !sub.stalled {
				sub.needKey = true
			}
		}
		h.s.phoneStreams.mu.Unlock()

		pr, pw := io.Pipe()
		var timedOut atomic.Bool
		wd := time.AfterFunc(phoneVideoReadTimeout, func() {
			if vctx.Err() == nil {
				timedOut.Store(true)
				vcancel()
				_ = pr.Close()
			}
		})
		runDone := make(chan struct{})
		go func() {
			defer close(runDone)
			_ = pw.CloseWithError(runner.RunStream(vctx, pw, target.ADBPath, "-s", target.Serial, "shell", shell))
		}()

		segStart, minDelay, haveDelay := time.Now(), int64(0), false
		var lateSince time.Time
		sawFrame, sawStop := false, false
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 8<<20)
		for sc.Scan() {
			ev, ok := ipo.ParseVideoLine(sc.Text())
			if !ok {
				continue
			}
			if ev.Stop {
				sawStop = true
				vcancel()
				break
			}
			if ev.NoSoft {
				h.s.phoneStreams.mu.Lock()
				h.noSoftCodec = true
				h.s.phoneStreams.mu.Unlock()
				continue
			}
			if ev.Heartbeat {
				lateSince = time.Time{}
				if sawFrame {
					wd.Reset(phoneVideoReadTimeout)
				}
				continue
			}
			wd.Reset(phoneVideoReadTimeout)
			if !sawFrame {
				sawFrame = true
				h.s.ipo.SetVideoUnavailable(h.key.id, false)
			}
			delay := time.Since(segStart).Milliseconds() - ev.MS
			if !haveDelay || delay < minDelay {
				minDelay, haveDelay = delay, true
				lateSince = time.Time{}
			} else if delay-minDelay > 1000 {
				if lateSince.IsZero() {
					lateSince = time.Now()
				} else if time.Since(lateSince) >= time.Second {
					h.s.phoneStreams.mu.Lock()
					h.reqRestartLocked(true)
					h.s.phoneStreams.mu.Unlock()
				}
			} else {
				lateSince = time.Time{}
			}
			*seq++
			pkt, pe := cuhost.EncodePacket(api.CUStreamHeader{
				Seq: *seq, Kind: "video", Key: ev.Key, MIME: ev.Codec,
				W: ev.W, H: ev.H, Host: hostName, OS: "android", Bytes: len(ev.Data),
			}, icu.DeltaPatch{W: ev.W, H: ev.H, Data: ev.Data})
			if pe == nil {
				h.broadcastVideo(gen, pkt, ev.Key)
			}
		}
		wd.Stop()
		vcancel()
		_ = pr.Close()
		<-runDone

		h.s.phoneStreams.mu.Lock()
		h.inVideo, h.vcancel = false, nil
		h.stopDropTimerLocked()
		restart, drop := h.vRestart, h.vDrop
		h.vRestart, h.vDrop = false, false
		if restart && drop {
			h.lastDrop = time.Now()
			h.bps = max(ipo.VideoMinBitrate, h.bps/2)
		}
		bps, noSoft = h.bps, h.noSoftCodec
		changed := h.gen != gen
		h.s.phoneStreams.mu.Unlock()

		if changed || h.ctx.Err() != nil || sawStop {
			return
		}
		if restart {
			continue
		}
		if !sawFrame {
			h.s.phoneStreams.mu.Lock()
			h.videoFailed = true
			h.s.phoneStreams.mu.Unlock()
			h.s.ipo.SetVideoUnavailable(h.key.id, true)
			return
		}
		if timedOut.Load() {
			*seq++
			if pkt, e := cuhost.EncodePacket(api.CUStreamHeader{
				Seq: *seq, Kind: "error", Host: hostName, OS: "android",
				ErrorCode: "timeout", Error: "手机响应超时", Clear: true,
			}); e == nil {
				h.broadcast(gen, pkt, pkt, true)
			}
		}
		return
	}
}

func (s *Server) servePhoneStream(w http.ResponseWriter, r *http.Request, c caller, phoneID string) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	release, err := s.admit(c, store.PhoneMachine(phoneID), access.NeedBash, cancel)
	if err != nil {
		s.forbid(w, r, err)
		return
	}
	defer release()

	ph, err := s.st.Phone(phoneID)
	if err != nil {
		s.phoneError(w, r, err)
		return
	}
	s.beginCUStreamHeaders(w)
	fl, _ := w.(http.Flusher)

	hub, sub := s.joinPhoneStream(ph, r.URL.Query().Get("video") == "1")
	defer s.leavePhoneStream(hub, sub)

	for {
		s.phoneStreams.mu.Lock()
		if sub.stalled && len(sub.ch) == 0 {
			sub.stalled = false
			hub.reqRestartLocked(true)
		}
		s.phoneStreams.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-hub.ctx.Done():
			return
		case <-sub.stallWake:
			continue
		case msg := <-sub.ch:
			if _, err := w.Write(msg.pkt); err != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
		}
	}
}
