package relay

import (
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

func TestErrorWordsBoundariesAndQuota(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{`429: {"error":{"type":"usage_limit_reached","resets_at":1798165231}}`, "额度用完"},
		{"You hit your usage limit", "额度用完"},
		{"429: rate limit", "请求太频繁"},
		{"HTTP 429 Too Many Requests", "请求太频繁"},
		{"status=401", "认证失败"},
		{"(402) payment required", "余额不足"},
		{"API error: 429.", "请求太频繁"},
		{"Error 429. Please retry", "请求太频繁"},
		{`{"status":429}`, "请求太频繁"},
		{`{"status":429,"msg":"x"}`, "请求太频繁"},
		{"201,429 tokens > 200,000 maximum", "201,429 tokens > 200,000 maximum"},
		{"1,402 ms", "1,402 ms"},
		{"429,000", "429,000"},
		{"request #429 failed in 1401ms cost 0.402 ts=1798164290000 id=ab-401-cd", "request #429 failed in 1401ms cost 0.402 ts=1798164290000 id=ab-401-cd"},
		{"bad path /tmp/402/out price $402 progress 429% host 127.0.0.1:429 ver 402.5", "bad path /tmp/402/out price $402 progress 429% host 127.0.0.1:429 ver 402.5"},
	} {
		if got := errorWords(tc.in); got != tc.want {
			t.Errorf("errorWords(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFormatResetTimeTimezone(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, loc)
	same := time.Date(2026, 12, 25, 10, 20, 0, 0, loc)
	next := time.Date(2026, 12, 26, 10, 20, 0, 0, loc)
	if got := formatResetTime(same.UnixMilli(), now); got != "10:20 UTC+8" {
		t.Fatalf("same day: %q", got)
	}
	if got := formatResetTime(next.UnixMilli(), now); got != "12-26 10:20 UTC+8" {
		t.Fatalf("next day: %q", got)
	}
}

func TestSilentQuotaAndMidTurnErrors(t *testing.T) {
	resetAt := time.Now().Add(2 * time.Hour).UnixMilli()
	silentEvents := func(g *rig) []told {
		var out []told
		for _, x := range g.ev.since(0) {
			if x.m.D.Event != nil && x.m.D.Event.Type == "silent" {
				out = append(out, x)
			}
		}
		return out
	}

	// 1. pi exhausted at turn start: single silent event with resets.
	g1 := newRig(t)
	g1.channel("c1", 1, "a")
	g1.called("a", "t1", "c1", 1)
	g1.notice("a", "t1", session.Notice{Kind: session.NoticeQuota, Resets: resetAt})
	g1.notice("a", "t1", session.Notice{Kind: session.NoticeTurnEnd, Failed: `429: {"type":"usage_limit_reached"}`})
	g1.wait("pi start silent", func() bool { return len(silentEvents(g1)) == 1 })
	if ev := silentEvents(g1)[0]; ev.m.D.Event.Reason != "额度用完" || ev.m.D.Event.Resets != resetAt || !strings.Contains(ev.m.Text, "UTC") || strings.Contains(ev.m.Text, "继续") {
		t.Fatalf("pi start: %+v / %q", ev.m.D.Event, ev.m.Text)
	}

	// 2. pi spoke mid-turn then hit quota: single silent event with resets, no mark nudge.
	g2 := newRig(t)
	g2.r.RequireTurnMark = true
	g2.channel("c1", 1, "a")
	g2.called("a", "t2", "c1", 1)
	g2.notice("a", "t2", session.Notice{Kind: session.NoticeMessage, Text: "step 1 done"})
	g2.notice("a", "t2", session.Notice{Kind: session.NoticeTool})
	g2.notice("a", "t2", session.Notice{Kind: session.NoticeQuota, Resets: resetAt})
	g2.notice("a", "t2", session.Notice{Kind: session.NoticeTurnEnd, Failed: `429: {"type":"usage_limit_reached"}`})
	g2.wait("pi mid-turn silent", func() bool { return len(silentEvents(g2)) == 1 })
	if ev := silentEvents(g2)[0]; ev.m.D.Event.Reason != "额度用完" || ev.m.D.Event.Resets != resetAt {
		t.Fatalf("pi mid-turn: %+v", ev.m.D.Event)
	}
	g2.wait("g2 answers done", func() bool { return !g2.r.Answering("a") })
	if len(g2.ss.given("a")) != 0 {
		t.Fatalf("unexpected mark nudge: %+v", g2.ss.given("a"))
	}

	// 3. Codex multi-line / >500-char quota reply whose Failed was truncated to first line: no duplicate even past 50 channel messages.
	g3 := newRig(t)
	g3.channel("c1", 1, "a")
	g3.called("a", "t3", "c1", 1)
	for range 55 {
		if _, _, err := g3.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: "c1", Author: "n1/u1", Name: "u1", Kind: channel.KindUser, Text: "busy"}}); err != nil {
			t.Fatal(err)
		}
	}
	codexFirst := "You've hit your usage limit. " + strings.Repeat("a", 520)
	codexFull := codexFirst + "\nTry again at 10:20."
	g3.notice("a", "t3", session.Notice{Kind: session.NoticeQuota, Resets: resetAt})
	g3.notice("a", "t3", session.Notice{Kind: session.NoticeTurnEnd, Text: codexFull, Failed: shortFirstLine(codexFirst)})
	g3.r.Settled(patience)
	g3.wait("g3 answers done", func() bool { return !g3.r.Answering("a") })
	if got := silentEvents(g3); len(got) != 0 {
		t.Fatalf("codex duplicate silent: %+v", got)
	}

	// 4. agy used a tool, wrote its quota message, ended normally: no duplicate silent and no mark nudge.
	g4 := newRig(t)
	g4.r.RequireTurnMark = true
	g4.channel("c1", 1, "a")
	g4.called("a", "t4", "c1", 1)
	g4.notice("a", "t4", session.Notice{Kind: session.NoticeTool})
	g4.notice("a", "t4", session.Notice{Kind: session.NoticeMessage, Text: "⚠ Individual quota reached. Resets in 2h."})
	g4.notice("a", "t4", session.Notice{Kind: session.NoticeQuota, Resets: resetAt})
	g4.notice("a", "t4", session.Notice{Kind: session.NoticeTurnEnd})
	g4.r.Settled(patience)
	g4.wait("g4 answers done", func() bool { return !g4.r.Answering("a") })
	if got := silentEvents(g4); len(got) != 0 {
		t.Fatalf("agy duplicate silent: %+v", got)
	}
	if len(g4.ss.given("a")) != 0 {
		t.Fatalf("agy unexpected mark nudge: %+v", g4.ss.given("a"))
	}

	// 5. Ordinary mid-turn error (e.g. dsh) posts silent event with reason; human stop does not.
	g5 := newRig(t)
	g5.channel("c1", 1, "a")
	g5.called("a", "t5", "c1", 1)
	g5.notice("a", "t5", session.Notice{Kind: session.NoticeMessage, Text: "checking files"})
	g5.notice("a", "t5", session.Notice{Kind: session.NoticeTurnEnd, Failed: "500 upstream error"})
	g5.wait("mid-turn err silent", func() bool { return len(silentEvents(g5)) == 1 })
	if ev := silentEvents(g5)[0]; ev.m.D.Event.Reason != "500 upstream error" {
		t.Fatalf("mid-turn err: %+v", ev.m.D.Event)
	}

	g6 := newRig(t)
	g6.channel("c1", 1, "a")
	g6.called("a", "t6", "c1", 1)
	g6.notice("a", "t6", session.Notice{Kind: session.NoticeMessage, Text: "partial reply"})
	g6.r.MarkStopped("a", satori.User{ID: "n1/u1", Name: "alice"})
	g6.notice("a", "t6", session.Notice{Kind: session.NoticeTurnEnd, Failed: "interrupted"})
	g6.r.Settled(patience)
	g6.wait("g6 answers done", func() bool { return !g6.r.Answering("a") })
	if got := silentEvents(g6); len(got) != 0 {
		t.Fatalf("stopped mid-turn should not emit error silent: %+v", got)
	}

	// 7. Normal spoke turn (including RequireTurnMark with a mark, and even with an earlier retried API error block) does not read records.
	g7 := newRig(t)
	g7.r.RequireTurnMark = true
	g7.channel("c1", 1, "a")
	g7.called("a", "t7", "c1", 1)
	g7.ss.mu.Lock()
	g7.ss.blocks["a"] = []api.Block{
		{At: "0.0", Kind: api.BlockKindAssistant, Text: "working"},
		{At: "1.0", Kind: api.BlockKindSystem, Event: api.SystemEventAPIError, Text: "Connection error."},
		{At: "2.0", Kind: api.BlockKindTool, Name: "shell"},
	}
	g7.ss.mu.Unlock()
	g7.notice("a", "t7", session.Notice{Kind: session.NoticeMessage, Text: "done<iridium:done/>"})
	g7.notice("a", "t7", session.Notice{Kind: session.NoticeTurnEnd})
	g7.r.Settled(patience)
	g7.wait("g7 answers done", func() bool { return !g7.r.Answering("a") })
	g7.ss.mu.Lock()
	reads := g7.ss.msgReads["a"]
	g7.ss.mu.Unlock()
	if reads != 0 {
		t.Fatalf("normal spoke turn read records %d times, want 0", reads)
	}
	if got := silentEvents(g7); len(got) != 0 {
		t.Fatalf("retried API error should not emit silent on normal spoke turn: %+v", got)
	}
}
