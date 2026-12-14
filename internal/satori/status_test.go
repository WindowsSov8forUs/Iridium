package satori

import "testing"

func TestExtractStatus(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		in        string
		wantClean string
		want      TurnStatus
	}{
		{
			name:      "plain text",
			in:        "hello world",
			wantClean: "hello world",
			want:      TurnStatus{},
		},
		{
			name:      "done on own line",
			in:        "All fixed.\n<iridium:done/>",
			wantClean: "All fixed.",
			want:      TurnStatus{Has: true},
		},
		{
			name:      "need inline with to",
			in:        `Please pick A or B. <iridium:need to="kumo">确认方案 A 还是 B</iridium:need>`,
			wantClean: "Please pick A or B.",
			want:      TurnStatus{Has: true, Need: "确认方案 A 还是 B", To: "kumo"},
		},
		{
			name:      "pure tag produces empty clean text",
			in:        "<iridium:done/>",
			wantClean: "",
			want:      TurnStatus{Has: true},
		},
		{
			name:      "ignored in inline code and fenced code",
			in:        "Use `<iridium:need>fake</iridium:need>` or:\n```xml\n<iridium:done/>\n```\nDone!\n<iridium:need>等待确认</iridium:need>",
			wantClean: "Use `<iridium:need>fake</iridium:need>` or:\n```xml\n<iridium:done/>\n```\nDone!",
			want:      TurnStatus{Has: true, Need: "等待确认"},
		},
		{
			name:      "need overrides done",
			in:        "Part 1 <iridium:need>确认权限</iridium:need>\nPart 2 <iridium:done/>",
			wantClean: "Part 1\nPart 2",
			want:      TurnStatus{Has: true, Need: "确认权限"},
		},
		{
			name:      "code only has no status",
			in:        "```xml\n<iridium:need>inside fence</iridium:need>\n```",
			wantClean: "```xml\n<iridium:need>inside fence</iridium:need>\n```",
			want:      TurnStatus{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clean, st := ExtractStatus(tc.in)
			if clean != tc.wantClean || st != tc.want {
				t.Fatalf("ExtractStatus(%q)\n got: %q, %+v\nwant: %q, %+v", tc.in, clean, st, tc.wantClean, tc.want)
			}
		})
	}
}

func TestStripPendingStatusTail(t *testing.T) {
	t.Parallel()
	if got := StripPendingStatusTail("Hello\n<irid"); got != "Hello" {
		t.Fatalf("partial prefix: %q", got)
	}
	if got := StripPendingStatusTail("Hello\n<iridium:need>确认"); got != "Hello" {
		t.Fatalf("unclosed need: %q", got)
	}
	if got := StripPendingStatusTail("```xml\n<iridium:need>open"); got != "```xml\n<iridium:need>open" {
		t.Fatalf("inside fence should stay: %q", got)
	}
	if got := StripPendingStatusTail("Use `<iridium:need"); got != "Use `<iridium:need" {
		t.Fatalf("inside inline code should stay: %q", got)
	}
	if got := StripPendingStatusTail("a < b"); got != "a < b" {
		t.Fatalf("normal lt should stay: %q", got)
	}
}
