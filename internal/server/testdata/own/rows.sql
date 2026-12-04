-- A session that is its own channel, as the daemon before 2026-12-05 left one (docs/relay.md
-- "旧会话"): started by a person with "first", then told "again FASTSTREAM"; named "an old chat".
-- Written by that daemon's own code (v0.2.96); record.jsonl is its agent's record. Only the rows
-- of the session; own_test.go loads them into a new database. The last row: a session Iridium
-- only found on disk (an agent run outside it), its record's words read into the channel of its
-- id; it is no session's own channel and is left as it is.
INSERT INTO agent_nicks (session, nick) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 'Claude-ee75');
INSERT INTO channel_fts (rowid, terms) VALUES (1, 'first');
INSERT INTO channel_fts (rowid, terms) VALUES (2, 'ok: first');
INSERT INTO channel_fts (rowid, terms) VALUES (3, 'again FASTSTREAM');
INSERT INTO channel_fts (rowid, terms) VALUES (4, 'Looking at how the list is drawn first.');
INSERT INTO channel_fts (rowid, terms) VALUES (7, 'Here is what I found.

**Part 1.** The rows are placed by the layout, and what moves them is one animation on the column: it reads where each row was, where it is now, and plays the difference. Nothing else moves a row while that runs.

- the first point of part 1, a line long enough to wrap on a narrow pane and not on a wide one
- the second point, shorter

**Part 2.** The rows are placed by the layout, and what moves them is one animation on the column: it reads where each row was, where it is now, and plays the difference. Nothing else moves a row while that runs.

- the first point of part 2, a line long enough to wrap on a narrow pane and not on a wide one
- the second point, shorter

**Part 3.** The rows are placed by the layout, and what moves them is one animation on the column: it reads where each row was, where it is now, and plays the difference. Nothing else moves a row while that runs.

- the first point of part 3, a line long enough to wrap on a narrow pane and not on a wide one
- the second point, shorter

**Part 4.** The rows are placed by the layout, and what moves them is one animation on the column: it reads where each row was, where it is now, and plays the difference. Nothing else moves a row while that runs.

- the first point of part 4, a line long enough to wrap on a narrow pane and not on a wide one
- the second point, shorter

**Part 5.** The rows are placed by the layout, and what moves them is one animation on the column: it reads where each row was, where it is now, and plays the difference. Nothing else moves a row while that runs.

- the first point of part 5, a line long enough to wrap on a narrow pane and not on a wide one
- the second point, shorter

**Part 6.** The rows are placed by the layout, and what moves them is one animation on the column: it reads where each row was, where it is now, and plays the difference. Nothing else moves a row while that runs.

- the first point of part 6, a line long enough to wrap on a narrow pane and not on a wide one
- the second point, shorter

```ts
export function glide(by: number) {
  const from = at + by;
  return col.animate([{ transform: `translateY(${from}px)` }, { transform: "none" }]);
}
```

That is all of it.
grep');
INSERT INTO channel_members (channel, member, triggers, seen, joined_at, send) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 'agent:ee7582c5-9ff1-4194-be61-047fb11ee34c', '[{"message":{"from":["ir_web/*","local/*"]}}]', 2, 1796416216781, 'direct');
INSERT INTO channel_members (channel, member, triggers, seen, joined_at, send) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 'ir_web/*', 'all', 0, 1796416216781, '');
INSERT INTO channel_members (channel, member, triggers, seen, joined_at, send) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 'local/*', 'all', 0, 1796416216781, '');
INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone, said_in) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 1, 'local', 'Iridium', 'user', 'first', '{"session":"ee7582c5-9ff1-4194-be61-047fb11ee34c","block":"0.0"}', 'b9ce55ab-de1b-43cf-a6d5-95465af6946f', 'local', 0, 1796416216778, 0, 0, '');
INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone, said_in) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 2, 'agent:ee7582c5-9ff1-4194-be61-047fb11ee34c', '', 'said', 'ok: first', '{"session":"ee7582c5-9ff1-4194-be61-047fb11ee34c","block":"253.0","final":true}', 'b:ee7582c5-9ff1-4194-be61-047fb11ee34c:253.0', '', 0, 1796416216779, 0, 0, '');
INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone, said_in) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 3, 'local', 'Iridium', 'user', 'again FASTSTREAM', '', 'dc89fc39-9b20-49f5-a50f-ad1a70cf78c4', 'local', 0, 1796416216784, 0, 0, '');
INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone, said_in) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 4, 'agent:ee7582c5-9ff1-4194-be61-047fb11ee34c', '', 'said', 'Looking at how the list is drawn first.', '{"session":"ee7582c5-9ff1-4194-be61-047fb11ee34c","block":"757.0","work":{"steps":2,"tool":"Read","at":1796416216802,"ms":788,"from":1399,"to":2035}}', 'b:ee7582c5-9ff1-4194-be61-047fb11ee34c:757.0', '', 0, 1796416216785, 0, 0, '');
INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone, said_in) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 5, 'agent:ee7582c5-9ff1-4194-be61-047fb11ee34c', '', 'work', '', '', '', '', 0, 1796416216791, 1796416216793, 1, '');
INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone, said_in) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 6, 'agent:ee7582c5-9ff1-4194-be61-047fb11ee34c', '', 'work', '', '', '', '', 0, 1796416216798, 1796416216799, 1, '');
INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone, said_in) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 7, 'agent:ee7582c5-9ff1-4194-be61-047fb11ee34c', '', 'said', 'Here is what I found.

**Part 1.** The rows are placed by the layout, and what moves them is one animation on the column: it reads where each row was, where it is now, and plays the difference. Nothing else moves a row while that runs.

- the first point of part 1, a line long enough to wrap on a narrow pane and not on a wide one
- the second point, shorter

**Part 2.** The rows are placed by the layout, and what moves them is one animation on the column: it reads where each row was, where it is now, and plays the difference. Nothing else moves a row while that runs.

- the first point of part 2, a line long enough to wrap on a narrow pane and not on a wide one
- the second point, shorter

**Part 3.** The rows are placed by the layout, and what moves them is one animation on the column: it reads where each row was, where it is now, and plays the difference. Nothing else moves a row while that runs.

- the first point of part 3, a line long enough to wrap on a narrow pane and not on a wide one
- the second point, shorter

**Part 4.** The rows are placed by the layout, and what moves them is one animation on the column: it reads where each row was, where it is now, and plays the difference. Nothing else moves a row while that runs.

- the first point of part 4, a line long enough to wrap on a narrow pane and not on a wide one
- the second point, shorter

**Part 5.** The rows are placed by the layout, and what moves them is one animation on the column: it reads where each row was, where it is now, and plays the difference. Nothing else moves a row while that runs.

- the first point of part 5, a line long enough to wrap on a narrow pane and not on a wide one
- the second point, shorter

**Part 6.** The rows are placed by the layout, and what moves them is one animation on the column: it reads where each row was, where it is now, and plays the difference. Nothing else moves a row while that runs.

- the first point of part 6, a line long enough to wrap on a narrow pane and not on a wide one
- the second point, shorter

```ts
export function glide(by: number) {
  const from = at + by;
  return col.animate([{ transform: `translateY(${from}px)` }, { transform: "none" }]);
}
```

That is all of it.', '{"session":"ee7582c5-9ff1-4194-be61-047fb11ee34c","block":"2337.0","final":true,"activity":{"bash":1,"cmds":{"grep":1},"read":1,"ms":803}}', 'b:ee7582c5-9ff1-4194-be61-047fb11ee34c:2337.0', '', 0, 1796416217589, 1796416217592, 0, '');
INSERT INTO channel_sync (session, record, offset, pending) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', '', 4836, '');
INSERT INTO inputs (id, session, terminal, text, state, created_at, sent_at, tag, login, device) VALUES ('b9ce55ab-de1b-43cf-a6d5-95465af6946f', 'ee7582c5-9ff1-4194-be61-047fb11ee34c', 'local', 'first', 'sent', 1796416216766, 1796416216766, 'Iridium', '', '');
INSERT INTO inputs (id, session, terminal, text, state, created_at, sent_at, tag, login, device) VALUES ('dc89fc39-9b20-49f5-a50f-ad1a70cf78c4', 'ee7582c5-9ff1-4194-be61-047fb11ee34c', 'local', 'again FASTSTREAM', 'sent', 1796416216785, 1796416216785, 'Iridium', '', '');
INSERT INTO names (session, name, auto) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 'an old chat', 0);
INSERT INTO openers (session, terminal, at) VALUES ('ee7582c5-9ff1-4194-be61-047fb11ee34c', 'local', 1796416216782);
INSERT INTO shown (agent, session, shown, size, quiet_until, at) VALUES ('claude', 'ee7582c5-9ff1-4194-be61-047fb11ee34c', 1, 0, 0, 1796416216794);
INSERT INTO usage (id, at, terminal, session, agent, model, input, output, cache_read, cache_write, cost_usd, via, machine, channel) VALUES (1, 1796416216791, 'local', 'ee7582c5-9ff1-4194-be61-047fb11ee34c', 'claude', 'fake-model', 10, 1, 0, 0, 0.01, '', '', '');
INSERT INTO usage (id, at, terminal, session, agent, model, input, output, cache_read, cache_write, cost_usd, via, machine, channel) VALUES (2, 1796416217590, 'local', 'ee7582c5-9ff1-4194-be61-047fb11ee34c', 'claude', 'fake-model', 10, 1, 0, 0, 0.01, '', '', '');
INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone, said_in) VALUES ('agent-a0b1c2d3e4f5a6b7c', 40, 'terminal', '', 'user', 'typed at a terminal, outside Iridium', '', 'b:agent-a0b1c2d3e4f5a6b7c:0.0', '', 0, 1796416000000, 0, 0, '');
