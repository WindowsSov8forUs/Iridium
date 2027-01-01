package store

import (
	"strings"
	"time"
	"unicode/utf8"
)

// TimelineSender is a distinct sender inside a TimelineBucket.
type TimelineSender struct {
	Member string
	Name   string
}

// TimelineBucket is one contiguous time window of a channel's history, split on 60-minute gaps
// or calendar day changes (matching web/src/chat/channel/rows.ts MARK_GAP).
type TimelineBucket struct {
	First   int64
	Last    int64
	At      int64
	EndAt   int64
	Count   int
	Preview string
	Senders []TimelineSender
}

// ChannelTimeline is a channel's lightweight chronological index, cached in msgCache.
type ChannelTimeline struct {
	End     int64
	Total   int
	Buckets []TimelineBucket
}

const (
	timelineGapMs      = int64(60 * 60 * 1000)
	timelineMaxSenders = 3
	timelineMaxRunes   = 84
)

type timelineRow struct {
	seq    int64
	author string
	name   string
	kind   string
	text   string
	at     int64
}

// ClampTZOffset normalizes a JS-style getTimezoneOffset() value (minutes west of UTC) to [-840, 840].
func ClampTZOffset(offsetMin int) int {
	if offsetMin < -840 {
		return -840
	}
	if offsetMin > 840 {
		return 840
	}
	return offsetMin
}

// ChannelTimeline returns the channel's chronological bucket index for the caller's timezone
// offset (minutes west of UTC, matching JS Date.getTimezoneOffset), computed from the lightweight
// columns of channel_messages and cached in memory until the channel changes.
// clean formats raw message text into a one-line preview (typically transcript.Line + satori.AtWords).
func (s *Store) ChannelTimeline(channel string, tzOffsetMin int, clean func(string) string) (ChannelTimeline, error) {
	tzOffsetMin = ClampTZOffset(tzOffsetMin)
	if tl, ok := s.msgs.getTimeline(channel, tzOffsetMin); ok {
		return tl, nil
	}
	all, gen := s.msgs.version(channel)
	rows, err := s.db.Query(
		`SELECT seq, author, name, kind, text, at FROM channel_messages WHERE channel = ? AND gone = 0 ORDER BY seq`,
		channel,
	)
	if err != nil {
		return ChannelTimeline{}, err
	}
	defer rows.Close()
	var list []timelineRow
	for rows.Next() {
		var r timelineRow
		if err := rows.Scan(&r.seq, &r.author, &r.name, &r.kind, &r.text, &r.at); err != nil {
			return ChannelTimeline{}, err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return ChannelTimeline{}, err
	}
	loc := time.FixedZone("", -tzOffsetMin*60)
	tl := buildTimeline(list, loc, clean)
	s.msgs.putTimeline(channel, tzOffsetMin, all, gen, tl)
	return tl, nil
}

func sameDayIn(a, b int64, loc *time.Location) bool {
	ta, tb := time.UnixMilli(a).In(loc), time.UnixMilli(b).In(loc)
	ya, ma, da := ta.Date()
	yb, mb, db := tb.Date()
	return ya == yb && ma == mb && da == db
}

func isEventKind(kind string) bool {
	return kind == "event" || kind == "note"
}

func clipPreview(raw string, clean func(string) string) string {
	if raw == "" {
		return ""
	}
	s := raw
	if clean != nil {
		s = clean(s)
	}
	s = strings.TrimSpace(strings.Join(strings.Fields(s), " "))
	if utf8.RuneCountInString(s) <= timelineMaxRunes {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:timelineMaxRunes])) + "…"
}

func buildTimeline(rows []timelineRow, loc *time.Location, clean func(string) string) ChannelTimeline {
	out := ChannelTimeline{Buckets: []TimelineBucket{}}
	if len(rows) == 0 {
		return out
	}
	if loc == nil {
		loc = time.Local
	}
	var cur *TimelineBucket
	var seen map[string]bool
	var previewRank int // 0=none, 1=event, 2=non-event
	var lastAt int64

	for _, r := range rows {
		out.Total++
		if r.seq > out.End {
			out.End = r.seq
		}
		split := cur == nil
		if !split && lastAt > 0 && r.at > 0 {
			if r.at-lastAt >= timelineGapMs || !sameDayIn(lastAt, r.at, loc) {
				split = true
			}
		}
		if split {
			out.Buckets = append(out.Buckets, TimelineBucket{
				First: r.seq,
				Last:  r.seq,
				At:    r.at,
				EndAt: r.at,
			})
			cur = &out.Buckets[len(out.Buckets)-1]
			seen = map[string]bool{}
			previewRank = 0
		}
		cur.Last = r.seq
		cur.Count++
		if r.at > 0 {
			if cur.At == 0 {
				cur.At = r.at
			}
			cur.EndAt = r.at
			lastAt = r.at
		}

		ev := isEventKind(r.kind)
		if !ev && r.author != "" && r.author != "iridium" && len(cur.Senders) < timelineMaxSenders && !seen[r.author] {
			seen[r.author] = true
			cur.Senders = append(cur.Senders, TimelineSender{Member: r.author, Name: r.name})
		}

		rank := 2
		if ev {
			rank = 1
		}
		if rank > previewRank {
			if text := clipPreview(r.text, clean); text != "" {
				cur.Preview = text
				previewRank = rank
			}
		}
	}
	return out
}
