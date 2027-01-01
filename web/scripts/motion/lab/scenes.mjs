// The scenes (run.mjs): each on a channel of its own, real words in it, what is seen told by judge.
import { writeFileSync } from "node:fs";
import { sleep } from "./lab.mjs";

const T = { bash: (cmd, result = "ok", ms = 350) => ({ call: "Bash", input: { command: cmd, description: "look" }, result, ms }), read: (p, ms = 250) => ({ call: "Read", input: { file_path: p }, result: "export const x = 1;", ms }) };
const OUT = Array.from({ length: 60 }, (_, i) => `web/src/file${i}.ts:${i * 7}: export function f${i}() {}`).join("\n");
/** A turn as a real one: thinks, says, calls, says, calls, answers. */
const turn = (L, i, cps = 500) => [{ wait: 500 }, { say: L.pick("short", i), cps }, T.bash("grep -rn f web/src | head -60", OUT), T.read("/w/a.ts"), { wait: 300 }, { say: L.pick("mid", i), cps }, T.bash("npm test"), T.bash("go vet ./..."), T.read("/w/b.ts"), { say: L.pick("long", i), cps }];
const BUTTONS = "\n\n<button>合入 main 并推送（会自动发 beta）</button>\n<button>先不合入：装到测试实例再试一轮</button>\n<at name=\"motion\" wait=\"选一项\"/>";
const DIAGRAM = "流程如下：\n\n```mermaid\nflowchart TD\n  A[收到消息] --> B{有人 @ 吗}\n  B -->|有| C[叫醒]\n  B -->|没有| D[只记录]\n  C --> E[开始一轮]\n  E --> F[写回频道]\n```\n\n以上。";
const MATH = "先看公式：\n\n$$\\int_0^1 x^2\\,dx = \\frac{1}{3}$$\n\n其中 $a^2+b^2=c^2$，再看一条：\n\n$$\\sum_{i=1}^{n} i = \\frac{n(n+1)}{2}$$\n\n就这样。";

/** A page of an agent's that is drawn late and gets taller twice. */
const page = (L) => {
  const f = `${L.dir}/lab-page.html`;
  writeFileSync(f, `<!doctype html><meta charset=utf-8><body style="margin:0;font:14px sans-serif"><div style="height:180px;background:#ddd">一</div><script>for (const [ms, h] of [[700, 260], [1500, 320]]) setTimeout(() => { const d = document.createElement("div"); d.style.cssText = "height:" + h + "px;background:hsl(" + h + " 40% 80%)"; document.body.append(d); }, ms);</script>`);
  return f;
};
const files = (L) => ["说明.md", "数据.csv"].map((n, i) => { const f = `${L.dir}/${n}`; writeFileSync(f, i ? "a,b\n1,2\n" : "# 说明\n\n两行。\n"); return f; });
/** A picture of its own: what the page looks like now. */
const picture = async (L, s) => { const f = `${L.dir}/picture.png`; await s.page.screenshot({ path: f, clip: { x: 300, y: 100, width: 640, height: 400 } }); return f; };

export const scenes = [
  // --- one agent writes
  { id: "A1", say: "agent 流式长文", run: (s, L) => s.play(0, [{ say: L.pick("long", 3), cps: 400 }]).then(() => s.idle()) },
  { id: "A2", say: "agent 流式表格", run: (s, L) => s.play(0, [{ say: L.pick("table", 5), cps: 400 }]).then(() => s.idle()) },
  { id: "A3", say: "agent 流式代码块", run: (s, L) => s.play(0, [{ say: L.pick("code", 5), cps: 400 }]).then(() => s.idle()) },
  { id: "A4", say: "agent 发带图回答", run: (s, L) => s.play(0, [{ say: L.pick("image", 7), cps: 400 }, T.bash("ls"), { say: L.pick("image", 20), cps: 400 }]).then(() => s.idle()) },
  { id: "A5", say: "整轮：思考、说、工具、再说", run: (s, L) => s.play(0, turn(L, 4)).then(() => s.idle()) },
  { id: "A6", say: "极快吐长文（超过一屏）", run: (s, L) => s.play(0, [{ say: L.pick("long", 6) + "\n\n" + L.pick("long", 7), cps: 6000 }]).then(() => s.idle()) },
  { id: "A7", say: "回答末尾带按钮和等待", run: (s, L) => s.play(0, [T.bash("ls"), { say: L.pick("list", 8) + BUTTONS, cps: 500 }]).then(() => s.idle()) },
  { id: "A8", say: "流程图和公式", run: (s) => s.play(0, [{ say: DIAGRAM, cps: 300 }, T.bash("ls"), { say: MATH, cps: 200 }]).then(() => s.idle()) },
  { id: "A9", say: "连续十条短话", run: (s, L) => s.play(0, Array.from({ length: 10 }, (_, i) => [{ say: L.pick("short", i + 30), cps: 600 }, T.bash("ls", "ok", 150)]).flat()).then(() => s.idle()) },
  { id: "A0", say: "回答里带网页预览，加载后变高两次", run: (s, L) => s.play(0, [{ say: "页面在这里：\n\n![实测页](" + page(L) + ")\n\n以上。", cps: 300 }, T.bash("ls"), { say: L.pick("short", 12), cps: 300 }, { wait: 2500 }]).then(() => s.idle()) },
  { id: "B0", say: "五个 agent 同时写，最上面的一直写长文", run: async (s, L) => {
    const work = (i) => [{ wait: 300 }, { say: L.pick("mid", i), cps: 200 }, T.bash("look.py", OUT, 1400), T.read("/w/a", 500), T.bash("grep -n x y", "ok", 2500), { wait: 1200 }, { say: L.pick("mid", i + 7), cps: 120 }, T.bash("sleep 3", "ok", 3000), { say: L.pick("short", i), cps: 100 }];
    await s.play(0, [{ say: Array.from({ length: 3 }, (_, i) => L.pick("long", 30 + i)).join("\n\n").slice(0, 3300), cps: 110 }]);
    await sleep(2500);
    await Promise.all([1, 2, 3, 4].map((i) => sleep(i * 1000).then(() => s.play(i, work(40 + i)))));
    await s.idle(60000);
  } },
  // --- others come in between
  { id: "B1", say: "agent 写长文，别人插三句", run: async (s, L) => { await s.play(0, turn(L, 9)); await sleep(1500); for (let i = 0; i < 3; i++) { await s.say(L.pick("user", 40 + i), "peer"); await sleep(700); } await s.idle(); } },
  { id: "B2", say: "agent 写长文，自己从输入框插两句", run: async (s, L) => { await s.play(0, turn(L, 10)); await sleep(1800); await s.send("这里先等一下，看看别的"); await sleep(900); await s.send("再补一句：\n第二行也要有\n第三行"); await s.idle(); } },
  { id: "B3", say: "自己发送的同时别人插一句（0/40/120ms）", run: async (s, L) => { for (const ms of [0, 40, 120]) { await s.type("同时发送 " + ms); await sleep(80); await s.mark("send"); const a = s.page.keyboard.press("Enter"); await sleep(ms); await Promise.all([a, s.say(L.pick("user", 50 + ms), "peer")]); await sleep(1300); } await s.idle(); } },
  { id: "B4", say: "连着发送两句（150ms 内）", run: async (s) => { await s.send("第一句"); await sleep(90); await s.send("第二句，稍微长一点，看两条一起往上走的时候会不会叠在一起"); await s.idle(); } },
  { id: "B5", say: "三个 agent 同时写", run: async (s, L) => { await Promise.all([0, 1, 2].map((i) => s.play(i, turn(L, 12 + i)))); await s.idle(60000); } },
  { id: "B6", say: "agent 写着，别人插一大段", run: async (s, L) => { await s.play(0, turn(L, 14)); await sleep(1500); await s.say(L.pick("long", 20), "peer"); await s.idle(); } },
  { id: "B7", say: "三个 agent 写，自己和别人同时插话", run: async (s, L) => { await Promise.all([0, 1, 2].map((i) => s.play(i, turn(L, 20 + i)))); await sleep(1500); await s.type("我也说一句"); await Promise.all([s.page.keyboard.press("Enter"), s.say("同时插一句", "peer")]); await sleep(1500); await s.send("再一句"); await s.idle(60000); } },
  { id: "B8", say: "八条消息 80ms 一条", run: async (s, L) => { for (let i = 0; i < 8; i++) { void s.say(L.pick("user", 70 + i), i % 2 ? "peer" : "me"); await sleep(80); } await sleep(500); await s.idle(); } },
  { id: "B9", say: "agent 刚说完的那一刻自己发送", run: async (s, L) => { await s.play(0, [T.bash("ls"), { say: L.pick("mid", 30), cps: 800 }]); await sleep(1100 + (L.pick("mid", 30).length / 800) * 1000); await s.send("接着来"); await s.idle(); } },
  // --- read further up
  { id: "C1", say: "上翻 500 看旧的，agent 写整轮", mode: "hold", before: (s) => s.wheel(-500), run: (s, L) => s.play(0, turn(L, 16)).then(() => s.idle()) },
  { id: "C2", say: "上翻时三个 agent 写、别人插话", mode: "hold", before: (s) => s.wheel(-700), run: async (s, L) => { await Promise.all([0, 1, 2].map((i) => s.play(i, turn(L, 24 + i)))); await sleep(1000); await s.say(L.pick("long", 9), "peer"); await s.idle(60000); } },
  { id: "C3", say: "上翻 200，正在写的那条就在屏幕里", mode: "free", stays: true, run: async (s, L) => { await s.play(0, [{ say: L.pick("long", 11), cps: 300 }]); await sleep(2500); await s.wheel(-200); await s.idle(); } },
  { id: "C4", say: "上翻后按“到底部”，同时有人说话", mode: "free", before: (s) => s.wheel(-1500), run: async (s, L) => { await s.play(0, turn(L, 5)); await sleep(1500); await s.page.click("main [role=log] ~ div > button:last-child"); await s.idle(); } },
  // --- another channel and back
  { id: "D1", say: "两个会话来回切五次", mode: "free", run: async (s) => { for (let i = 0; i < 5; i++) { await s.go("crowd"); await sleep(260); await s.go(s.k); await sleep(260); } await sleep(800); } },
  { id: "D2", say: "开着别处时这里来了整轮和插话，再点进来", mode: "free", before: async (s, L) => { await s.go("crowd"); await sleep(1200); await s.play(0, turn(L, 17, 3000)); await s.say(L.pick("long", 13), "peer"); await s.say(L.pick("user", 90), "peer"); await s.idle(); await sleep(2500); }, run: async (s) => { await s.go(s.k); await sleep(2000); } },
  { id: "D3", say: "agent 还在写时点进来", mode: "free", before: async (s, L) => { await s.go("crowd"); await sleep(1000); await s.play(0, turn(L, 18)); await sleep(2500); }, run: async (s) => { await s.go(s.k); await s.idle(); } },
  { id: "D4", say: "发出一句马上切走，再切回", mode: "free", run: async (s) => { await s.send("发完就走"); await sleep(60); await s.go("crowd"); await sleep(700); await s.go(s.k); await s.idle(); } },
  // --- the composer
  { id: "E1", say: "输入框变高变矮（跟随）", mode: "end", run: async (s) => { await s.page.click("main textarea"); for (let i = 0; i < 6; i++) { await s.page.keyboard.insertText("第" + i + "行"); await s.page.keyboard.press("Shift+Enter"); await sleep(120); } await sleep(400); await s.page.keyboard.press("Control+A"); await s.page.keyboard.press("Backspace"); await sleep(600); }, allowDown: true },
  { id: "E2", say: "agent 写着时输入框变高变矮", run: async (s, L) => { await s.play(0, turn(L, 19)); await sleep(1500); await s.page.click("main textarea"); for (let i = 0; i < 6; i++) { await s.page.keyboard.insertText("第" + i + "行"); await s.page.keyboard.press("Shift+Enter"); await sleep(120); } await s.page.keyboard.press("Control+A"); await s.page.keyboard.press("Backspace"); await s.idle(); }, allowDown: true },
  { id: "E3", say: "发送超过一屏的长文", mode: "free", run: async (s, L) => { await s.send(L.pick("long", 2)); await s.idle(); } },
  { id: "E4", say: "输入框带图发送", mode: "free", run: async (s, L) => { await s.page.setInputFiles("input[type=file]", await picture(L, s)); await s.page.waitForSelector("[data-attachments] img"); await sleep(900); await s.send("看这张图"); await s.idle(); } },
  { id: "E5", say: "带两个文件，去掉一个，再发送，agent 在写", mode: "free", run: async (s, L) => { await s.play(0, turn(L, 23)); await s.page.setInputFiles("input[type=file]", files(L)); await s.page.waitForSelector("[data-attachments]"); await sleep(900); await s.page.locator('[data-attachments] button[aria-label*="移除"], [data-attachments] button[aria-label*="删除"]').first().click({ timeout: 3000 }); await sleep(500); await s.send("看看这个文件"); await s.idle(); } },
  { id: "E6", say: "引用一条，取消，再引用并发送", run: async (s, L) => { await s.play(0, turn(L, 25)); await sleep(700); const q = async () => { await s.press("right"); await s.page.getByRole("menuitem", { name: "引用" }).click({ timeout: 3000 }); }; await q(); await sleep(700); await s.page.locator('button[aria-label="取消引用"]').click({ timeout: 3000 }); await sleep(500); await q(); await sleep(400); await s.send("引用着回一句"); await s.idle(); }, allowDown: true },
  // --- cards, and what changes later
  { id: "F1", say: "审批卡出现、批准", run: async (s) => { await s.say(`<at name="${s.nicks[0]}"/> ASK`, "peer"); await sleep(2500); await s.answer(); await s.idle(); }, allowDown: true },
  { id: "F2", say: "提问卡出现时别人插话", run: async (s, L) => { await s.say(`<at name="${s.nicks[1]}"/> QUESTION`, "peer"); await sleep(1500); await s.say(L.pick("user", 33), "peer"); await sleep(1500); await s.reply(); await s.idle(); }, allowDown: true },
  { id: "F3", say: "给中间一条加表情、去掉", run: async (s) => { const a = await s.lastSeq(3), b = await s.lastSeq(1); await s.react(a, "👍"); await sleep(900); await s.react(b, "🎉"); await sleep(900); await s.unreact(a, "👍"); await sleep(900); }, allowDown: true },
  { id: "F4", say: "上翻时给上方一条加表情", mode: "hold", before: (s) => s.wheel(-900), run: async (s) => { const n = await s.topSeq(); await s.react(n - 2, "👍"); await sleep(900); } },
  { id: "F5", say: "撤回中间一条和最后一条", mode: "free", run: async (s) => { await s.say("要撤回的中间一条", "peer"); await s.say("后面一条", "peer"); await s.say("最后一条", "peer"); await s.idle(); await sleep(500); await s.recall((await s.lastSaid("要撤回的中间一条"))); await sleep(1200); await s.recall((await s.lastSaid("最后一条"))); await sleep(1200); } },
  { id: "F6", say: "上下文压缩", run: async (s) => { await s.say(`<at name="${s.nicks[0]}"/> /compact`).catch(() => {}); await sleep(5000); await s.idle(); } },
  { id: "F7", say: "后台任务和自己接着的一轮", run: async (s) => { await s.say(`<at name="${s.nicks[0]}"/> BGREPORT`, "peer"); await sleep(3000); await s.idle(); } },
  { id: "F8", say: "点回答末尾的按钮，agent 接着写", run: async (s, L) => { await s.play(0, [{ say: L.pick("short", 14) + BUTTONS, cps: 900 }]); await sleep(2500); await s.page.locator("main [role=log] button", { hasText: "先不合入" }).last().click({ timeout: 4000 }); await sleep(400); await s.play(0, turn(L, 26)); await s.idle(); }, allowDown: true },
  { id: "F9", say: "agent 在写，中间一条被改长再改短", run: async (s, L) => { await s.say("要改的一条", "me"); await s.say(L.pick("user", 34), "peer"); await s.play(0, turn(L, 27)); await sleep(1500); const n = await s.lastSaid("要改的一条"), put = (t) => s.call("message.update", { channel_id: s.id, message_id: String(n), content: t }); await put("要改的一条\n" + L.pick("mid", 3)); await sleep(1200); await put("改短了"); await s.idle(); } },
  { id: "F0", say: "转发三条的卡片和进程卡片", run: async (s, L) => { const n = await s.lastSeq(); await s.raw({ content: `<message forward>${[n - 4, n - 3, n - 2].map((i) => `<message id="${i}"/>`).join("")}</message>` }, "peer"); await sleep(900); await s.say(L.pick("user", 35), "peer"); await s.raw({ content: "看这个进程 [Iridium](ir:proc/self)" }, "peer"); await sleep(900); await s.play(0, turn(L, 28)); await s.idle(); } },
  // --- the pane
  { id: "G1", say: "agent 写着时窗口宽窄变化", mode: "free", run: async (s, L) => { await s.play(0, turn(L, 21)); await sleep(1500); for (const w of [1000, 860, 1100]) { await s.page.setViewportSize({ width: w, height: 860 }); await sleep(500); } await s.idle(); } },
  { id: "G2", say: "上翻时窗口宽窄变化", mode: "free", before: (s) => s.wheel(-900), run: async (s) => { for (const w of [1000, 860, 1100]) { await s.page.setViewportSize({ width: w, height: 860 }); await sleep(500); } } },
  { id: "J1", say: "点引用跳到很前面的一条，再回到底部", mode: "free", run: async (s, L) => { const n = await s.lastSeq(); await s.raw({ content: `<quote id="${Math.max(2, n - 60)}"/>回一下很前面那条` }, "peer"); await sleep(900); await s.page.locator("main [role=log] [data-said] button", { hasText: /./ }).last().click({ timeout: 4000 }); await sleep(1500); await s.say(L.pick("user", 36), "peer"); await sleep(600); await s.page.click("main [role=log] ~ div > button:last-child"); await sleep(1500); } },
  { id: "J2", say: "写到一半刷新页面", mode: "free", before: async (s, L) => { await s.play(0, turn(L, 29)); await sleep(1500); await s.page.reload({ waitUntil: "domcontentloaded" }); await s.page.waitForSelector("main [role=log] [data-seq]"); }, run: (s) => s.idle() },
  { id: "K1", say: "累积：三个 agent 各四轮，人插话八次，中间切走两次", mode: "free", run: async (s, L) => { for (let r = 0; r < 4; r++) { await Promise.all([0, 1, 2].map((i) => s.play(i, [{ say: L.pick("short", r * 3 + i), cps: 900 }, T.bash("ls", "ok", 150), { say: L.pick(["mid", "list", "table"][i], r * 3 + i), cps: 900 }]))); await sleep(700); await s.say(L.pick("user", r * 2), "peer"); await s.send("第 " + r + " 轮我插一句"); if (r % 2) { await s.go("crowd"); await sleep(500); await s.go(s.k); } await s.idle(); } } },
  // --- a phone
  { id: "P1", say: "手机：整轮加别人插话", phone: true, run: async (s, L) => { await s.play(0, turn(L, 22)); await sleep(1500); await s.say(L.pick("user", 61), "peer"); await sleep(600); await s.say(L.pick("user", 62), "peer"); await s.idle(); } },
  { id: "P2", say: "手机：带图回答和表格", phone: true, run: (s, L) => s.play(0, [{ say: L.pick("image", 9), cps: 500 }, T.bash("ls"), { say: L.pick("table", 9), cps: 500 }]).then(() => s.idle()) },
  { id: "P3", say: "手机：agent 写着，输入三行再发送", phone: true, run: async (s, L) => { await s.play(0, turn(L, 30)); await sleep(1200); await s.send("第一行\n第二行\n第三行"); await s.idle(); } },
  // --- the past
  { id: "H1", say: "长会话一直往上翻", ch: "crowd", mode: "scroll", run: async (s) => { for (let i = 0; i < 45; i++) { await s.wheel(-420); await sleep(70); } } },
  { id: "H2", say: "带图带文件的会话往上翻再翻回", ch: "files", mode: "scroll", run: async (s) => { for (let i = 0; i < 25; i++) { await s.wheel(-420); await sleep(90); } for (let i = 0; i < 25; i++) { await s.wheel(420); await sleep(60); } } },
  { id: "H3", say: "带网页预览的会话往上翻", ch: "html", mode: "scroll", run: async (s) => { for (let i = 0; i < 40; i++) { await s.wheel(-420); await sleep(90); } } },
];
