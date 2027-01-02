package satori

import (
	"reflect"
	"testing"
)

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
			name:      "plain at without wait is untouched",
			in:        `Hi <at name="kumo"/>, check this.`,
			wantClean: `Hi <at name="kumo"/>, check this.`,
			want:      TurnStatus{},
		},
		{
			name:      "done on own line",
			in:        "All fixed.\n<iridium:done/>",
			wantClean: "All fixed.",
			want:      TurnStatus{Has: true},
		},
		{
			name:      "working on own line",
			in:        "Two subagents are on it.\n<iridium:working/>",
			wantClean: "Two subagents are on it.",
			want:      TurnStatus{Has: true, Working: true},
		},
		{
			name:      "working followed by done ends done",
			in:        "Status update.\n<iridium:working/>\n<iridium:done/>",
			wantClean: "Status update.",
			want:      TurnStatus{Has: true, Working: false},
		},
		{
			name:      "done followed by working stays working",
			in:        "Status update.\n<iridium:done/>\n<iridium:working/>",
			wantClean: "Status update.",
			want:      TurnStatus{Has: true, Working: true},
		},
		{
			name:      "working followed by next clears working",
			in:        "Handing off.\n<iridium:working/>\n<iridium:next name=\"Beta\">review</iridium:next>",
			wantClean: "Handing off.",
			want: TurnStatus{
				Has:     true,
				Working: false,
				Need:    "review",
				Waits:   []WaitTarget{{Name: "Beta", Wait: "review"}},
			},
		},
		{
			name:      "next followed by working keeps handoff",
			in:        "Handing off.\n<iridium:next name=\"Beta\">review</iridium:next>\n<iridium:working/>",
			wantClean: "Handing off.",
			want: TurnStatus{
				Has:     true,
				Working: false,
				Need:    "review",
				Waits:   []WaitTarget{{Name: "Beta", Wait: "review"}},
			},
		},
		{
			name:      "standalone at wait stripped",
			in:        "Please pick A or B.\n<at name=\"kumo\" wait=\"确认方案 A 还是 B\"/>",
			wantClean: "Please pick A or B.",
			want: TurnStatus{
				Has:  true,
				Need: "确认方案 A 还是 B",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "确认方案 A 还是 B"},
				},
			},
		},
		{
			name:      "trailing at wait after sentence boundary stripped",
			in:        `后端接口好了。<at name="Beta" wait="做前端"/>`,
			wantClean: "后端接口好了。",
			want: TurnStatus{
				Has:  true,
				Need: "做前端",
				Waits: []WaitTarget{
					{Name: "Beta", Wait: "做前端"},
				},
			},
		},
		{
			name:      "inline at wait keeps clean at in prose",
			in:        `改好了，<at name="kumo" platform="local" wait="确认方案"/> 看下。`,
			wantClean: `改好了，<at name="kumo" platform="local"/> 看下。`,
			want: TurnStatus{
				Has:  true,
				Need: "确认方案",
				Waits: []WaitTarget{
					{Name: "kumo", Platform: "local", HasPlatform: true, Wait: "确认方案"},
				},
			},
		},
		{
			name:      "nameless at wait stripped",
			in:        "还差这一步。\n<at wait=\"确认上线\"/>",
			wantClean: "还差这一步。",
			want: TurnStatus{
				Has:  true,
				Need: "确认上线",
				Waits: []WaitTarget{
					{Wait: "确认上线"},
				},
			},
		},
		{
			name:      "multiple standalone wait tags on same line",
			in:        "两边都看下：\n<at name=\"kumo\" wait=\"确认方案\"/> <at name=\"Riku\" platform=\"starfx\" wait=\"确认方案\"/>",
			wantClean: "两边都看下：",
			want: TurnStatus{
				Has:  true,
				Need: "确认方案",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "确认方案"},
					{Name: "Riku", Platform: "starfx", HasPlatform: true, Wait: "确认方案"},
				},
			},
		},
		{
			name:      "pure tag produces empty clean text",
			in:        "<iridium:done/>",
			wantClean: "",
			want:      TurnStatus{Has: true},
		},
		{
			name:      "legacy iridium:need is removed and ignored",
			in:        "Done\n<iridium:need>old</iridium:need>",
			wantClean: "Done\n<iridium:need>old</iridium:need>",
			want:      TurnStatus{},
		},
		{
			name:      "ignored in inline code and fenced code",
			in:        "Use `<at name=\"kumo\" wait=\"fake\"/>` or:\n```xml\n<iridium:done/>\n<button type=\"send\">no</button>\n```\nDone!\n<at name=\"kumo\" wait=\"等待确认\"/>",
			wantClean: "Use `<at name=\"kumo\" wait=\"fake\"/>` or:\n```xml\n<iridium:done/>\n<button type=\"send\">no</button>\n```\nDone!",
			want: TurnStatus{
				Has:  true,
				Need: "等待确认",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "等待确认"},
				},
			},
		},
		{
			name:      "wait overrides done",
			in:        "Part 1\n<at name=\"kumo\" wait=\"确认权限\"/>\nPart 2\n<iridium:done/>",
			wantClean: "Part 1\nPart 2",
			want: TurnStatus{
				Has:  true,
				Need: "确认权限",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "确认权限"},
				},
			},
		},
		{
			name: "buttons send and secret extracted up to 4 and invalid types ignored",
			in: "选一个方案，或者填入凭证：\n" +
				`<button type="send" text="按方案 A 执行">方案 A</button>` + "\n" +
				`<button type="send">方案 B</button>` + "\n" +
				`<button type="secret" name="CF_API_TOKEN" note="部署 Cloudflare">填入 CF Token</button>` + "\n" +
				`<button type="input">不应解析</button>` + "\n" +
				`<button type="send">按钮 4</button>` + "\n" +
				`<button type="send">按钮 5 超限丢弃</button>` + "\n" +
				`<at name="kumo" wait="确认方案"/>`,
			wantClean: "选一个方案，或者填入凭证：\n<button type=\"input\">不应解析</button>",
			want: TurnStatus{
				Has:  true,
				Need: "确认方案",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "确认方案"},
				},
				Buttons: []ReplyButton{
					{Type: "send", Label: "方案 A", Text: "按方案 A 执行"},
					{Type: "send", Label: "方案 B", Text: "方案 B"},
					{Type: "secret", Label: "填入 CF Token", Name: "CF_API_TOKEN", Note: "部署 Cloudflare"},
					{Type: "send", Label: "按钮 4", Text: "按钮 4"},
				},
			},
		},
		{
			name:      "code only has no status",
			in:        "```xml\n<at name=\"kumo\" wait=\"inside fence\"/>\n```",
			wantClean: "```xml\n<at name=\"kumo\" wait=\"inside fence\"/>\n```",
			want:      TurnStatus{},
		},
		{
			name: "mismatched double-open single-close backticks do not poison buttons (47d0bcd9 #6)",
			in: "格式为 ``<serverID>:ir-device`，请确认是否继续：\n" +
				"<button>好的，按这个格式继续执行。</button>\n" +
				`<at name="kumo" wait="确认设备 ID 格式"/>`,
			wantClean: "格式为 ``<serverID>:ir-device`，请确认是否继续：",
			want: TurnStatus{
				Has:  true,
				Need: "确认设备 ID 格式",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "确认设备 ID 格式"},
				},
				Buttons: []ReplyButton{
					{Type: "send", Label: "好的，按这个格式继续执行。", Text: "好的，按这个格式继续执行。"},
				},
			},
		},
		{
			name: "escaped Go struct tag backticks do not poison buttons (b3516e86 #71)",
			in: "新增字段 `Zero bool \\`json:\"zero,omitempty\"\\`` 后即可兼容。\n" +
				"<button>好的，按这个结构字段合入。</button>\n" +
				`<at name="kumo" wait="确认字段定义"/>`,
			wantClean: "新增字段 `Zero bool \\`json:\"zero,omitempty\"\\`` 后即可兼容。",
			want: TurnStatus{
				Has:  true,
				Need: "确认字段定义",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "确认字段定义"},
				},
				Buttons: []ReplyButton{
					{Type: "send", Label: "好的，按这个结构字段合入。", Text: "好的，按这个结构字段合入。"},
				},
			},
		},
		{
			name: "unmatched single backticks across paragraphs never pair across blank lines",
			in: "第一段有个漏闭合的 `foo\n\n" +
				"<button>中间段落的真按钮</button>\n\n" +
				"第三段也有个漏闭合的 `bar\n" +
				"<iridium:done/>",
			wantClean: "第一段有个漏闭合的 `foo\n\n\n第三段也有个漏闭合的 `bar",
			want: TurnStatus{
				Has: true,
				Buttons: []ReplyButton{
					{Type: "send", Label: "中间段落的真按钮", Text: "中间段落的真按钮"},
				},
			},
		},
		{
			name: "double-backtick inline code and list-indented fence keep inner tags untouched",
			in: "- 示例 ``用 `<button>假按钮 1</button>` 触发``：\n" +
				"    ```xml\n" +
				"    <button>假按钮 2</button>\n" +
				"    <at name=\"kumo\" wait=\"假等待\"/>\n" +
				"    ```\n" +
				"<button>真按钮：确认执行</button>\n" +
				`<at name="kumo" wait="确认执行"/>`,
			wantClean: "- 示例 ``用 `<button>假按钮 1</button>` 触发``：\n" +
				"    ```xml\n" +
				"    <button>假按钮 2</button>\n" +
				"    <at name=\"kumo\" wait=\"假等待\"/>\n" +
				"    ```",
			want: TurnStatus{
				Has:  true,
				Need: "确认执行",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "确认执行"},
				},
				Buttons: []ReplyButton{
					{Type: "send", Label: "真按钮：确认执行", Text: "真按钮：确认执行"},
				},
			},
		},
		{
			name:      "at wait attribute containing inner angle brackets (7997dd9d #366)",
			in:        "要不要支持这个？\n" + `<at name="kumo" wait="Agent 正文里的 <at> 要不要也能唤醒别的 Agent"/>`,
			wantClean: "要不要支持这个？",
			want: TurnStatus{
				Has:  true,
				Need: "Agent 正文里的 <at> 要不要也能唤醒别的 Agent",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "Agent 正文里的 <at> 要不要也能唤醒别的 Agent"},
				},
			},
		},
		{
			name: "simplified button syntax and forgiving raw body with angle brackets ampersand and quotes",
			in: "请确认下一步：\n" +
				`<button>完整句子直接发送</button>` + "\n" +
				`<button text="按方案 B 落地">展示短句 B</button>` + "\n" +
				`<button>含 <at> 与 a < b & "引号" 以及 <button> 字样的句子</button>` + "\n" +
				`<button name="API_KEY" note="用于测试">填入 API Key</button>` + "\n" +
				`<at name="kumo" wait="确认下一步"/>`,
			wantClean: "请确认下一步：",
			want: TurnStatus{
				Has:  true,
				Need: "确认下一步",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "确认下一步"},
				},
				Buttons: []ReplyButton{
					{Type: "send", Label: "完整句子直接发送", Text: "完整句子直接发送"},
					{Type: "send", Label: "展示短句 B", Text: "按方案 B 落地"},
					{Type: "send", Label: `含 <at> 与 a < b & "引号" 以及 <button> 字样的句子`, Text: `含 <at> 与 a < b & "引号" 以及 <button> 字样的句子`},
					{Type: "secret", Label: "填入 API Key", Name: "API_KEY", Note: "用于测试"},
				},
			},
		},
		{
			name: "Satori attach and action buttons with id or action type are left untouched (1dcc4668 #58, 9575b053 #14)",
			in: "控件示例：\n" +
				`<button id="omd.ultra" pressed>Ultra</button>` + "\n" +
				`<button id="omd.ultra" type="action" theme="primary">Ultra</button>` + "\n" +
				`<iridium:done/>`,
			wantClean: "控件示例：\n" +
				`<button id="omd.ultra" pressed>Ultra</button>` + "\n" +
				`<button id="omd.ultra" type="action" theme="primary">Ultra</button>`,
			want: TurnStatus{Has: true},
		},
		{
			name:      "done in backticks alone on the last line",
			in:        "All fixed.\n\n`<iridium:done/>`\n",
			wantClean: "All fixed.",
			want:      TurnStatus{Has: true},
		},
		{
			name:      "at wait in backticks alone on the last line",
			in:        "Pick one.\n`<at name=\"kumo\" wait=\"A or B\"/>`",
			wantClean: "Pick one.",
			want:      TurnStatus{Has: true, Need: "A or B", Waits: []WaitTarget{{Name: "kumo", Wait: "A or B"}}},
		},
		{
			name:      "tag in backticks ending a sentence stays code",
			in:        "End with `<iridium:done/>`",
			wantClean: "End with `<iridium:done/>`",
		},
		{
			name:      "tag in backticks on a line before the last stays code",
			in:        "Write:\n`<iridium:done/>`\nthen stop.",
			wantClean: "Write:\n`<iridium:done/>`\nthen stop.",
		},
		{
			name:      "tag in backticks before a real tag stays code",
			in:        "Write:\n`<at name=\"kumo\" wait=\"x\"/>`\n<iridium:done/>",
			wantClean: "Write:\n`<at name=\"kumo\" wait=\"x\"/>`",
			want:      TurnStatus{Has: true},
		},
		{
			name:      "plain at in backticks on the last line stays code",
			in:        "Call it with\n`<at name=\"Beta\"/>`",
			wantClean: "Call it with\n`<at name=\"Beta\"/>`",
		},
		{
			name:      "tag in a fence at the end stays code",
			in:        "Write:\n```\n`<iridium:done/>`\n```",
			wantClean: "Write:\n```\n`<iridium:done/>`\n```",
		},
		{
			name:      "iridium next to user",
			in:        "Please pick A or B.\n<iridium:next name=\"kumo\">确认方案 A 还是 B</iridium:next>",
			wantClean: "Please pick A or B.",
			want: TurnStatus{
				Has:  true,
				Need: "确认方案 A 还是 B",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "确认方案 A 还是 B"},
				},
			},
		},
		{
			name:      "iridium next to agent with platform and raw angle brackets",
			in:        "接口已修好。\n<iridium:next name=\"Riku\" platform=\"starfx\">检查 <at> & \"引号\"</iridium:next>",
			wantClean: "接口已修好。",
			want: TurnStatus{
				Has:  true,
				Need: `检查 <at> & "引号"`,
				Waits: []WaitTarget{
					{Name: "Riku", Platform: "starfx", HasPlatform: true, Wait: `检查 <at> & "引号"`},
				},
			},
		},
		{
			name:      "multiple iridium next tags on same line",
			in:        "两边都看下：\n<iridium:next name=\"kumo\">确认方案</iridium:next> <iridium:next name=\"Beta\">同步测试</iridium:next>",
			wantClean: "两边都看下：",
			want: TurnStatus{
				Has:  true,
				Need: "同步测试",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "确认方案"},
					{Name: "Beta", Wait: "同步测试"},
				},
			},
		},
		{
			name:      "iridium next self-closing with note and empty summary fallback",
			in:        "交给你。\n<iridium:next name=\"Beta\" note=\"做前端\"/>",
			wantClean: "交给你。",
			want: TurnStatus{
				Has:  true,
				Need: "做前端",
				Waits: []WaitTarget{
					{Name: "Beta", Wait: "做前端"},
				},
			},
		},
		{
			name:      "iridium next self-closing target without summary",
			in:        "交给你。\n<iridium:next name=\"Beta\"/>",
			wantClean: "交给你。",
			want: TurnStatus{
				Has: true,
				Waits: []WaitTarget{
					{Name: "Beta"},
				},
			},
		},
		{
			name:      "iridium next alone in backticks on last line",
			in:        "请确认。\n`<iridium:next name=\"kumo\">确认发布</iridium:next>`",
			wantClean: "请确认。",
			want: TurnStatus{
				Has:  true,
				Need: "确认发布",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "确认发布"},
				},
			},
		},
		{
			name:      "multiple iridium next tags in backticks on last line",
			in:        "请各自核对。\n`<iridium:next name=\"Mizuho\">核对权限</iridium:next> <iridium:next name=\"Ippei\">核对卡片</iridium:next>`",
			wantClean: "请各自核对。",
			want: TurnStatus{
				Has:  true,
				Need: "核对卡片",
				Waits: []WaitTarget{
					{Name: "Mizuho", Wait: "核对权限"},
					{Name: "Ippei", Wait: "核对卡片"},
				},
			},
		},
		{
			name:      "iridium next overrides done",
			in:        "Part 1\n<iridium:next name=\"kumo\">确认权限</iridium:next>\nPart 2\n<iridium:done/>",
			wantClean: "Part 1\nPart 2",
			want: TurnStatus{
				Has:  true,
				Need: "确认权限",
				Waits: []WaitTarget{
					{Name: "kumo", Wait: "确认权限"},
				},
			},
		},
		{
			name:      "iridium next ignored inside code fence and inline code",
			in:        "Use `<iridium:next name=\"kumo\">fake</iridium:next>` or:\n```xml\n<iridium:next name=\"kumo\">fence</iridium:next>\n```",
			wantClean: "Use `<iridium:next name=\"kumo\">fake</iridium:next>` or:\n```xml\n<iridium:next name=\"kumo\">fence</iridium:next>\n```",
		},
		{
			name:      "empty nameless iridium next is ignored",
			in:        "Done\n<iridium:next></iridium:next>",
			wantClean: "Done\n<iridium:next></iridium:next>",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clean, st := ExtractStatus(tc.in)
			if clean != tc.wantClean || !reflect.DeepEqual(st, tc.want) {
				t.Fatalf("ExtractStatus(%q)\n got: %q, %+v\nwant: %q, %+v", tc.in, clean, st, tc.wantClean, tc.want)
			}
		})
	}
}

func TestStripPendingStatusTail(t *testing.T) {
	t.Parallel()
	if got := StripPendingStatusTail("Hello\n<irid"); got != "Hello" {
		t.Fatalf("partial done prefix: %q", got)
	}
	if got := StripPendingStatusTail("Hello\n<button type=\"send\">选"); got != "Hello" {
		t.Fatalf("partial button: %q", got)
	}
	if got := StripPendingStatusTail("Hello\n<at name=\"kumo\" wait=\"确认"); got != "Hello" {
		t.Fatalf("unclosed at wait: %q", got)
	}
	if got := StripPendingStatusTail("```xml\n<at name=\"kumo\" wait=\"open"); got != "```xml\n<at name=\"kumo\" wait=\"open" {
		t.Fatalf("inside fence should stay: %q", got)
	}
	if got := StripPendingStatusTail("Use `<at name=\"kumo\" wait="); got != "Use `<at name=\"kumo\" wait=" {
		t.Fatalf("inside inline code should stay: %q", got)
	}
	if got := StripPendingStatusTail("Hello\n<iridium:work"); got != "Hello" {
		t.Fatalf("partial working: %q", got)
	}
	if got := StripPendingStatusTail("a < b"); got != "a < b" {
		t.Fatalf("normal lt should stay: %q", got)
	}
	if got := StripPendingStatusTail("Hello\n<button>第 3 站先记着"); got != "Hello" {
		t.Fatalf("partial simplified button: %q", got)
	}
	if got := StripPendingStatusTail("Hello\n<button>含 <at> 与 a < b"); got != "Hello" {
		t.Fatalf("partial button with inner angle brackets: %q", got)
	}
	if got := StripPendingStatusTail(`Hello` + "\n" + `<at name="kumo" wait="Agent 正文里的 <at> 要不要`); got != "Hello" {
		t.Fatalf("partial at wait with inner <at>: %q", got)
	}
	if got := StripPendingStatusTail("格式 ``<serverID>:ir-device`\n<button>半截"); got != "格式 ``<serverID>:ir-device`" {
		t.Fatalf("partial button after mismatched backticks on earlier line: %q", got)
	}
	if got := StripPendingStatusTail(`控件 <button id="omd.ultra" pressed>Ultra`); got != `控件 <button id="omd.ultra" pressed>Ultra` {
		t.Fatalf("Satori attach button with id should not be hidden: %q", got)
	}
	if got := StripPendingStatusTail("Hello\n<iridium:ne"); got != "Hello" {
		t.Fatalf("partial next prefix: %q", got)
	}
	if got := StripPendingStatusTail(`Hello` + "\n" + `<iridium:next name="ku`); got != "Hello" {
		t.Fatalf("unclosed next start tag: %q", got)
	}
	if got := StripPendingStatusTail(`Hello` + "\n" + `<iridium:next name="kumo">确认方案`); got != "Hello" {
		t.Fatalf("unclosed next body: %q", got)
	}
	if got := StripPendingStatusTail("```xml\n<iridium:next name=\"kumo\">open"); got != "```xml\n<iridium:next name=\"kumo\">open" {
		t.Fatalf("iridium next inside fence should stay: %q", got)
	}
}

func TestOutsideCodeMismatchedBackticksAndQuotedAt(t *testing.T) {
	t.Parallel()
	in := "配置 ``<serverID>:ir-device` 好了，<at name=\"kumo\"/> 看下。"
	els := Ats(in)
	if len(els) != 1 || els[0].Attr("name") != "kumo" {
		t.Fatalf("Ats after mismatched backticks: %+v", els)
	}
	if got := EscapeWords(in); !reflect.DeepEqual(Parse(got), []Element{
		Text("配置 ``<serverID>:ir-device` 好了，"),
		{Type: "at", Attrs: []Attr{{Key: "name", Value: "kumo"}}},
		Text(" 看下。"),
	}) {
		t.Fatalf("EscapeWords after mismatched backticks: %q", got)
	}
}

// _data.text's words as content (wordsContent), read as sendOne reads them (atsKept, Plain): a
// status tag on a line of its own stays there, so it is stripped from the words; a line break
// around a mention is kept.
func TestWordsContentKeepsBreaks(t *testing.T) {
	t.Parallel()
	words := func(text string) string { return Plain(atsKept(Parse(wordsContent(text))), nil) }
	clean, st := ExtractStatus(words("交给你 look\n<at name=\"Beta\" wait=\"x\"/>"))
	if clean != "交给你 look" || len(st.Waits) != 1 || st.Waits[0].Name != "Beta" {
		t.Fatalf("status: %q %+v", clean, st)
	}
	clean, st = ExtractStatus(words("交给你 look\n<iridium:next name=\"Beta\">做前端</iridium:next>"))
	if clean != "交给你 look" || len(st.Waits) != 1 || st.Waits[0].Name != "Beta" || st.Need != "做前端" {
		t.Fatalf("iridium:next status: %q %+v", clean, st)
	}
	if got := Plain(atsKept(Parse(`好了。<iridium:next name="kumo">确认</iridium:next>`)), nil); got != `好了。<iridium:next name="kumo">确认</iridium:next>` {
		t.Fatalf("atsKept iridium:next: %q", got)
	}
	if got := words("a\n<at name=\"b\"/> c <d>\n"); got != "a\n<at name=\"b\"/> c <d>" {
		t.Fatalf("a mention after a line: %q", got)
	}
	if got := wordsContent("no <mention>\n"); got != "no &lt;mention&gt;\n" {
		t.Fatalf("no mention: %q", got)
	}
}
