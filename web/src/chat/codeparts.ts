// A reply's code as the page tells it: what fromSatori, withoutFiles, withoutNameLines and
// gallery-lib's placed leave as written.

/** Text and what matches code in it, alternating (code at the odd places). */
function split(text: string, code: RegExp): string[] {
  const parts: string[] = [];
  let at = 0;
  for (const m of text.matchAll(code)) {
    parts.push(text.slice(at, m.index), m[0]);
    at = m.index + m[0].length;
  }
  parts.push(text.slice(at));
  return parts;
}

const FENCE = /^ {0,3}(?<fence>(?<mark>[`~])\k<mark>{2,})[^\n]*\n[\s\S]*?(?:^ {0,3}\k<fence>\k<mark>*[ \t]*$|(?![\s\S]))/gm;
const TICKS = /(?<!`)(?<ticks>`+)(?!`)[^\n]*?(?<!`)\k<ticks>(?!`)/g;

/** A message's text and its fenced code, alternating (code at the odd places): a fence (``` or
 *  ~~~) closed by one at least as long as its opener, or still open while it streams. The one way
 *  the page tells a reply's code (fromSatori, withoutFiles, withoutNameLines, gallery-lib placed). */
export const codeFences = (text: string): string[] => split(text, FENCE);

/** codeFences, and in the text between them each span of backticks as code too. */
export function codeParts(text: string): string[] {
  const out: string[] = [];
  let words = "";
  codeFences(text).forEach((part, i) => {
    if (i % 2) {
      out.push(words, part);
      words = "";
      return;
    }
    const inline = split(part, TICKS);
    inline.forEach((p, j) => {
      if (j % 2) {
        out.push(words, p);
        words = "";
      } else words += p;
    });
  });
  out.push(words);
  return out;
}

/** Whether a place of text (its offset) is in a fence (codeFences), the fence's own lines too:
 *  for those who go through it line by line (nickSpans, refSpans, prSpans, forward's inCode). */
export function fencedAt(text: string): (at: number) => boolean {
  const fences: [number, number][] = [];
  let pos = 0;
  codeFences(text).forEach((part, i) => {
    if (i % 2) fences.push([pos, pos + part.length]);
    pos += part.length;
  });
  return (at) => fences.some(([from, to]) => at >= from && at < to);
}

export type InlineCodeSpan = { from: number; to: number; innerFrom: number; innerTo: number };

/** Single-line inline backtick spans on a non-fenced line, paired by exact backtick count (TICKS). */
export function inlineCodeSpans(line: string): InlineCodeSpan[] {
  if (!line.includes("`")) return [];
  const out: InlineCodeSpan[] = [];
  for (const m of line.matchAll(TICKS)) {
    const from = m.index!;
    const ticks = m.groups!.ticks!.length;
    const to = from + m[0].length;
    out.push({ from, to, innerFrom: from + ticks, innerTo: to - ticks });
  }
  return out;
}
