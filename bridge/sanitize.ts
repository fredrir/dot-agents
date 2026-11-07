// Inbox bodies, agent names and tool labels are untrusted: a child model (or a
// file it read) can embed terminal escape sequences, OSC/DCS strings, C1
// controls or bidirectional overrides. pi renders Markdown and labels directly
// into the user's terminal, so remove control characters and whole escape
// sequences before the text reaches a renderer.
//
// Newline and tab are the only C0 controls kept: transcripts and agent messages
// legitimately use them, and neither can address the terminal. Cf characters
// (bidi embeddings, zero-width joiners, BOM, line/paragraph separators) are
// also removed because they make a label display differently from its bytes.
function isUnsafe(codepoint: number): boolean {
  if (codepoint === 0x09 || codepoint === 0x0a) return false;
  if (codepoint < 0x20) return true;
  if (codepoint >= 0x7f && codepoint <= 0x9f) return true;
  if (codepoint === 0x061c || codepoint === 0xfeff) return true;
  if (codepoint >= 0x200b && codepoint <= 0x200f) return true;
  if (codepoint >= 0x2028 && codepoint <= 0x202e) return true;
  if (codepoint >= 0x2060 && codepoint <= 0x2064) return true;
  return codepoint >= 0x2066 && codepoint <= 0x206f;
}

// escapeEnd returns the index just past the ANSI sequence introduced by the ESC
// at start - 1. Dropping the ESC alone would leave the sequence body as
// visible text, so the whole sequence goes.
function escapeEnd(value: string, start: number): number {
  if (start >= value.length) return start;
  const kind = value[start];
  if (kind === "[") {
    // CSI: parameter/intermediate bytes, then one final byte 0x40-0x7e.
    let index = start + 1;
    while (index < value.length) {
      const code = value.charCodeAt(index);
      if (code >= 0x40 && code <= 0x7e) return index + 1;
      index++;
    }
    return index;
  }
  if (
    kind === "]" ||
    kind === "P" ||
    kind === "X" ||
    kind === "^" ||
    kind === "_"
  ) {
    // OSC, DCS, SOS, PM and APC end at BEL or ST (ESC \\ or C1 ST).
    let index = start + 1;
    while (index < value.length) {
      const character = value[index];
      if (character === "\u0007" || character === "\u009c") return index + 1;
      if (character === "\u001b" && value[index + 1] === "\\") return index + 2;
      index++;
    }
    return index;
  }
  return start + 1;
}

export function sanitizeText(value: string): string {
  let clean = "";
  for (let index = 0; index < value.length; index++) {
    const codepoint = value.codePointAt(index) ?? 0;
    if (codepoint === 0x1b) {
      index = escapeEnd(value, index + 1) - 1;
      continue;
    }
    if (codepoint > 0xffff) index++;
    if (!isUnsafe(codepoint)) clean += String.fromCodePoint(codepoint);
  }
  return clean;
}

// sanitizeParts is the hot path for an inbox message: a few short strings that
// go straight into sendMessage.
export function sanitizeParts(parts: readonly string[]): string[] {
  return parts.map(sanitizeText);
}
