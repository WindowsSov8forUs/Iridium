package server

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/cuhost"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/store"
)

func (s *Server) cuRoutes(mux *http.ServeMux) {
	// A Link login sent by nodeResponse has its own grant on the provider.
	allowed := func(c caller, r *http.Request) bool {
		return s.agentHere(c, r) || s.isLinkCaller(c) && s.usesWhole(c, store.Host)
	}
	mux.HandleFunc("GET /v1/internal/cu/cap", s.nonGuestOr(allowed, s.cuCap))
	mux.HandleFunc("GET /v1/internal/cu/hosts", s.nonGuestOr(allowed, s.cuHosts))
	// Each handler checks the target machine with cuAt or mayReachNode.
	target := func(c caller, r *http.Request) bool {
		return s.agentHere(c, r) || s.isLinkCaller(c)
	}
	mux.HandleFunc("GET /v1/internal/cu/stream", s.nonGuestOr(target, s.cuStream))
	mux.HandleFunc("POST /v1/internal/cu/stream/ack", s.nonGuestOr(func(c caller, _ *http.Request) bool {
		return s.isLinkCaller(c)
	}, s.cuStreamAck))
	mux.HandleFunc("POST /v1/internal/cu/run", s.nonGuestOr(target, s.cuRun))
	mux.HandleFunc("POST /v1/internal/cu/input", s.nonGuestOr(target, s.cuInput))
	mux.HandleFunc("POST /v1/internal/sessions/inject-image", s.nonGuestOr(s.agentHere, s.injectImage))
}

var allowedInjectMIME = map[string]bool{
	"image/webp": true,
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
}

// injectImage steers compressed images into the calling hosted session's active turn
// (used when agy calls icu/read MCP tools, because agy offloads MCP inline images to disk).
func (s *Server) injectImage(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.session == "" {
		s.forbid(w, r, &access.Denied{What: "inject-image", Rule: "an agent calls it from its own session"})
		return
	}
	var req api.InjectImages
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 24<<20)).Decode(&req); err != nil {
		refuse(w, fault.BadRequest, err.Error())
		return
	}
	if len(req.Images) == 0 || len(req.Images) > 8 {
		refuse(w, fault.BadRequest, "inject-image expects 1..8 images")
		return
	}
	const maxTotalBytes = 16 << 20
	imgs := make([]agent.Image, 0, len(req.Images))
	total := 0
	for i, im := range req.Images {
		mime := strings.ToLower(strings.TrimSpace(im.MIME))
		if mime == "image/jpg" {
			mime = "image/jpeg"
		}
		if !allowedInjectMIME[mime] {
			refuse(w, fault.BadRequest, fmt.Sprintf("image %d: unsupported mimeType %q", i, im.MIME))
			return
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(im.Data))
		if err != nil || len(raw) == 0 {
			refuse(w, fault.BadRequest, fmt.Sprintf("image %d: invalid base64 image data", i))
			return
		}
		total += len(raw)
		if total > maxTotalBytes {
			refuse(w, fault.BadRequest, "inject-image payload exceeds 16 MiB")
			return
		}
		imgs = append(imgs, agent.Image{MediaType: mime, Data: raw})
	}
	label := strings.TrimSpace(req.Text)
	if label == "" {
		tag := cmp.Or(strings.TrimSpace(req.Tag), "tool")
		if len(imgs) == 1 {
			label = tag + " image attached"
		} else {
			label = fmt.Sprintf("%s: %d images attached", tag, len(imgs))
		}
	}
	line := assemble.Of(assemble.IridiumPart(assemble.Iridium{Events: []string{label}}))
	ok, err := s.ss.SendIfRunning(r.Context(), c.session, "", line, imgs...)
	if err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, api.InjectImagesResult{OK: true, Injected: ok})
}

func (s *Server) cuCap(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusOK, api.CUCap{Supported: s.cu.usable(), OS: runtime.GOOS})
}

// CUHost returns the server's on-demand local ICU host.
func (s *Server) CUHost() *cuhost.Host { return s.cu.host }

// SetCUEnabled turns local Computer Use on or off at runtime.
func (s *Server) SetCUEnabled(on bool) {
	s.cu.host.SetEnabled(on)
	s.terminalsChanged()
}

// cuRun resolves the host before checking for a native backend. A node
// without screen support can still reach a linked Mac or a CapCU computer.
func (s *Server) cuRun(w http.ResponseWriter, r *http.Request) {
	var req api.CURun
	if !readJSON(w, r, &req) {
		return
	}
	c := callerOf(r)
	req.By = s.cuBy(c, req.By)
	ref := strings.TrimSpace(req.Computer)
	at, err := s.placeID(c, ref)
	if errors.Is(err, errNoComputer) {
		s.cuUnsupportedComputer(w, c)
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
	case placePhone:
		refuse(w, fault.BadPlace, s.phoneUseICUMsg(ref, at.ID))
	case placeCaller:
		// The node that called the turn holds the person's login (and routes 3-node places onward).
		req.Computer = at.ID
		setJSON(r, req)
		if !s.toCaller(w, r) {
			placeError(w, s.callerDown(callerOf(r)))
		}
	case placeNode:
		if err := s.mayReachNode(c, at.ID); err != nil {
			s.forbid(w, r, err)
			return
		}
		origReq := req
		targetHost := place.At(place.Host, s.nodeName(at.ID))
		if at.Computer == "" {
			req.Computer = ""
		} else {
			targetHost = place.At(at.Computer, s.nodeName(at.ID))
			if p, ok := s.pairPlace(c, at.ID, at.Computer); ok {
				req.Computer = p
			} else {
				req.Computer = place.At(at.Computer, at.ID)
			}
		}
		setJSON(r, req)
		resp := s.nodeResponse(w, r, at.ID, "/v1/internal/cu/run")
		if resp == nil {
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", cmp.Or(resp.Header.Get("Content-Type"), "application/json"))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		if resp.StatusCode == http.StatusOK && c.session != "" {
			var capBuf bytes.Buffer
			_, _ = io.Copy(w, io.TeeReader(resp.Body, &capBuf))
			var parsed api.CUResult
			if json.Unmarshal(capBuf.Bytes(), &parsed) == nil {
				s.recordCUActivity(c, origReq, targetHost, parsed)
			}
		} else {
			_, _ = io.Copy(w, resp.Body)
		}
	case placeComputer:
		if err := s.cuAt(c, at.ID); err != nil {
			s.forbid(w, r, err)
			return
		}
		var mc *remote.Machine
		if s.Remote != nil {
			mc = s.Remote.Find(at.ID)
		}
		if mc == nil || !mc.Has(wire.CapCU) {
			s.cuUnsupportedComputer(w, c)
			return
		}
		s.cuRemoteComputer(w, r, c, at.ID, mc, req)
	case placeHere:
		if err := s.cuAt(c, ""); err != nil {
			s.forbid(w, r, err)
			return
		}
		s.cuLocal(w, r, c, req)
	default:
		s.cuUnsupportedComputer(w, c)
	}
}

// cuBy names c for the computer it uses (api.CURun.By). One another Iridium sent on for a caller of
// its own is named as said there (got), the face read through this one.
func (s *Server) cuBy(c caller, got *api.CUBy) *api.CUBy {
	if l, ok := s.linkOf(c); ok && got != nil {
		by := *got
		by.Face, by.Node, by.At = nodeFaceURL(c.App, by.Face), cmp.Or(by.Node, l.Name), ""
		return &by
	}
	if c.session == "" {
		who, _ := s.usageWho(c.ID())
		by := &api.CUBy{Name: who.Name, Face: who.Avatar, Node: s.ownName()}
		if l, ok := s.linkOf(c); ok {
			by.Node = l.Name
		}
		return by
	}
	chID := s.cuChannelOf(c.session)
	name := s.ch.Shown(c.session)
	if chID != "" {
		if nick := s.ch.ShownIn(chID, c.session); nick != "" {
			name = nick
		}
	}
	by := &api.CUBy{Name: name, Node: s.ownName(), Session: c.session}
	if st, err := s.ss.State(c.session); err == nil {
		by.Agent, by.Color, by.Face = st.Agent, st.Color, sessionFaceURL(st)
	}
	if chID != "" {
		by.ChannelID = chID
		if ch, ok := s.ch.Channel(chID); ok {
			by.Channel = ch.Name
		}
	}
	return by
}

// cuByForStream builds trusted caller attribution for GET /v1/internal/cu/stream.
// Non-Link callers cannot spoof channel names; only an authenticated Link peer may
// supply forwarded origin channel metadata (byChannelId/byChannel).
func (s *Server) cuByForStream(c caller, channelID, linkChannelID, linkChannelName string) *api.CUBy {
	by := s.cuBy(c, nil)
	if by == nil {
		by = &api.CUBy{}
	}
	if _, isLink := s.linkOf(c); isLink {
		if linkChannelID != "" && by.ChannelID == "" {
			by.ChannelID = linkChannelID
		}
		if linkChannelName != "" && by.Channel == "" {
			by.Channel = linkChannelName
		}
	}
	if channelID != "" && by.ChannelID == "" {
		by.ChannelID = channelID
	}
	if by.ChannelID != "" && by.Channel == "" && (s.nonGuest(c) || s.seesID(c, by.ChannelID)) {
		if ch, ok := s.ch.Channel(by.ChannelID); ok {
			by.Channel = ch.Name
		}
	}
	return by
}

func (s *Server) cuCaptures(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.machine() || !c.bare() {
		refuse(w, fault.NoPermission, "local host only")
		return
	}
	reply(w, http.StatusOK, s.cu.host.Captures())
}

func (s *Server) cuCapturesStop(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.machine() || !c.bare() {
		refuse(w, fault.NoPermission, "local host only")
		return
	}
	var req api.CUCaptureStop
	if !readJSON(w, r, &req) {
		return
	}
	if req.All {
		s.cu.host.StopAllCaptures()
	} else if strings.TrimSpace(req.ID) != "" {
		s.cu.host.StopCapture(strings.TrimSpace(req.ID))
	}
	reply(w, http.StatusOK, s.cu.host.Captures())
}

// cuSession is the caller's own session by that name: its last picture and marks, never another
// caller's.
func cuSession(c caller, name string) [sha256.Size]byte {
	return sha256.Sum256([]byte(strings.Join([]string{c.ID(), c.linkFor, c.session, cmp.Or(name, "default")}, "\x00")))
}

func (s *Server) cuRemoteComputer(w http.ResponseWriter, r *http.Request, c caller, compID string, mc *remote.Machine, req api.CURun) {
	if strings.TrimSpace(req.Script) == "" {
		refuse(w, fault.BadRequest, "empty cu script")
		return
	}
	if req.MaxWidth < 0 || req.Quality < 0 || req.Quality > 100 {
		refuse(w, fault.BadRequest, "maxWidth must be non-negative and quality must be 1..100 (0 for default)")
		return
	}
	run := req
	run.Session = fmt.Sprintf("%x", cuSession(c, req.Session))
	result, err := mc.RunCU(r.Context(), run)
	switch {
	case err == nil:
	case errors.Is(err, wire.ErrOffline):
		placeError(w, errOffline)
		return
	case wire.IsCode(err, wire.CodeFailed):
		refuse(w, fault.CUBusy, err.Error())
		return
	case wire.IsCode(err, wire.CodeDenied):
		refuse(w, fault.CUDenied, err.Error())
		return
	case wire.IsCode(err, wire.CodeUnsupported):
		s.cuUnsupportedComputer(w, c)
		return
	default:
		refuse(w, fault.BadRequest, s.MaskText(err.Error()))
		return
	}
	result.Text = s.MaskText(result.Text)
	result.Error = s.MaskText(result.Error)
	if c.session != "" {
		s.recordCUActivity(c, req, place.At(s.placeName(compID), s.ownName()), result)
	}
	reply(w, http.StatusOK, result)
}

func (s *Server) cuAvailableHosts(c caller) []string {
	var hosts []string
	if s.cu.usable() && s.usesWhole(c, store.Host) {
		hosts = append(hosts, place.At(place.Host, s.ownName()))
	}
	var comps []string
	if s.Remote != nil {
		for _, id := range s.Remote.Online() {
			mc := s.Remote.Find(id)
			if mc == nil || !mc.Has(wire.CapCU) {
				continue
			}
			if s.cuAt(c, id) != nil {
				continue
			}
			if name := s.placeName(id); name != "" {
				comps = append(comps, place.At(name, s.ownName()))
			}
		}
		slices.Sort(comps)
		hosts = append(hosts, comps...)
	}
	var links []string
	for _, e := range s.gate().Access().Endpoints {
		if !isNode(e) || !s.nodeOnline(e.ID) {
			continue
		}
		if err := s.receivedNodeAdmin(c, e.ID); err != nil {
			continue
		}
		if supported, known := s.cu.live.cachedLinkCUSupported(e.ID); known && !supported {
			continue
		}
		links = append(links, place.At(place.Host, e.Name))
	}
	slices.Sort(links)
	return append(hosts, links...)
}

func (s *Server) cuHostsHint(c caller) string {
	avail := s.cuAvailableHosts(c)
	if len(avail) == 0 {
		return "No online Link nodes, Computer Use connections, or supported local host available right now."
	}
	return "Available targets (Link/host/CU): " + strings.Join(avail, ", ") + "."
}

func (s *Server) cuUnsupportedComputer(w http.ResponseWriter, c caller) {
	msg := "cu requires a Link host (host@<node>), a computer connection with Computer Use enabled (<name>@<node>), or a supported local host; plain Lite Bash connections without Computer Use are not supported. " + s.cuHostsHint(c)
	refuse(w, fault.CUNotSupported, msg)
}

type cuHost struct {
	host *cuhost.Host
	live cuLive
}

func newCUHost() cuHost {
	return cuHost{host: cuhost.New()}
}

// usable: this host has Computer Use enabled and a screen to control now.
func (h *cuHost) usable() bool { return h.host != nil && h.host.Usable() }

func (s *Server) cuLocal(w http.ResponseWriter, r *http.Request, c caller, req api.CURun) {
	if strings.TrimSpace(req.Script) == "" {
		refuse(w, fault.BadRequest, "empty cu script")
		return
	}
	if req.MaxWidth < 0 || req.Quality < 0 || req.Quality > 100 {
		refuse(w, fault.BadRequest, "maxWidth must be non-negative and quality must be 1..100 (0 for default)")
		return
	}
	if !s.cu.usable() {
		msg := "native cu requires macOS, Windows, or Linux with DISPLAY set to an X11/VNC session (this host runs " + runtime.GOOS + "); plain Lite Bash connections are not supported, use a supported Link host (host@<node>) or Computer Use connection. " + s.cuHostsHint(c)
		refuse(w, fault.CUNotSupported, msg)
		return
	}
	key := cuSession(c, req.Session)
	dir := filepath.Join(s.listenConfig().StatePath(), "cu", fmt.Sprintf("%x", key))
	result, err := s.cu.host.Run(r.Context(), key, dir, req)
	if errors.Is(err, cuhost.ErrBusy) {
		refuse(w, fault.CUBusy, err.Error())
		return
	}
	if errors.Is(err, cuhost.ErrDisabled) {
		s.cuUnsupportedComputer(w, c)
		return
	}
	if err != nil {
		refuse(w, fault.BadRequest, s.MaskText(err.Error()))
		return
	}
	result.Text = s.MaskText(result.Text)
	result.Error = s.MaskText(result.Error)
	if c.session != "" {
		s.recordCUActivity(c, req, place.At(place.Host, s.ownName()), result)
	} else {
		s.cu.host.NotifyProducers()
	}
	reply(w, http.StatusOK, result)
}

func (s *Server) cuInput(w http.ResponseWriter, r *http.Request) {
	var req api.CUInput
	if !readJSON(w, r, &req) {
		return
	}
	c := callerOf(r)
	if req.Kind == "move" {
		req.By = nil // many a second, each after a press that named who
	} else {
		req.By = s.cuBy(c, req.By)
	}
	ref := strings.TrimSpace(req.Computer)
	at, err := s.placeID(c, ref)
	if errors.Is(err, errNoComputer) {
		s.cuUnsupportedComputer(w, c)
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
	case placePhone:
		refuse(w, fault.BadPlace, s.phoneUseICUMsg(ref, at.ID))
	case placeCaller:
		req.Computer = at.ID
		setJSON(r, req)
		if !s.toCaller(w, r) {
			placeError(w, s.callerDown(callerOf(r)))
		}
	case placeNode:
		if err := s.mayReachNode(c, at.ID); err != nil {
			s.forbid(w, r, err)
			return
		}
		if at.Computer == "" {
			req.Computer = ""
		} else if p, ok := s.pairPlace(c, at.ID, at.Computer); ok {
			req.Computer = p
		} else {
			req.Computer = place.At(at.Computer, at.ID)
		}
		setJSON(r, req)
		resp := s.nodeResponse(w, r, at.ID, "/v1/internal/cu/input")
		if resp == nil {
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", cmp.Or(resp.Header.Get("Content-Type"), "application/json"))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	case placeComputer:
		if err := s.cuAt(c, at.ID); err != nil {
			s.forbid(w, r, err)
			return
		}
		var mc *remote.Machine
		if s.Remote != nil {
			mc = s.Remote.Find(at.ID)
		}
		if mc == nil || !mc.Has(wire.CapCU) {
			s.cuUnsupportedComputer(w, c)
			return
		}
		result, err := mc.InputCU(r.Context(), req)
		switch {
		case err == nil:
		case errors.Is(err, wire.ErrOffline):
			placeError(w, errOffline)
			return
		case wire.IsCode(err, wire.CodeFailed):
			refuse(w, fault.CUBusy, err.Error())
			return
		case wire.IsCode(err, wire.CodeDenied):
			refuse(w, fault.CUDenied, err.Error())
			return
		case wire.IsCode(err, wire.CodeUnsupported):
			s.cuUnsupportedComputer(w, c)
			return
		default:
			refuse(w, fault.BadRequest, s.MaskText(err.Error()))
			return
		}
		if c.session != "" {
			result.Text = s.MaskText(result.Text)
		}
		result.Error = s.MaskText(result.Error)
		reply(w, http.StatusOK, result)
	case placeHere:
		if err := s.cuAt(c, ""); err != nil {
			s.forbid(w, r, err)
			return
		}
		if strings.TrimSpace(req.Kind) == "" {
			refuse(w, fault.BadRequest, "missing cu input kind")
			return
		}
		if !s.cu.usable() {
			msg := "native cu requires macOS, Windows, or Linux with DISPLAY set to an X11/VNC session (this host runs " + runtime.GOOS + "). " + s.cuHostsHint(c)
			refuse(w, fault.CUNotSupported, msg)
			return
		}
		result, err := s.cu.host.Input(r.Context(), req)
		if errors.Is(err, cuhost.ErrBusy) {
			refuse(w, fault.CUBusy, err.Error())
			return
		}
		if errors.Is(err, cuhost.ErrDisabled) {
			s.cuUnsupportedComputer(w, c)
			return
		}
		if err != nil {
			refuse(w, fault.BadRequest, s.MaskText(err.Error()))
			return
		}
		if c.session != "" {
			result.Text = s.MaskText(result.Text)
		}
		result.Error = s.MaskText(result.Error)
		reply(w, http.StatusOK, result)
	default:
		s.cuUnsupportedComputer(w, c)
	}
}
