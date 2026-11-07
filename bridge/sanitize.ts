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

function escapeEnd(value: string, start: number): number {
  if (start >= value.length) return start;
  const kind = value[start];
  if (kind === "[") {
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

export function sanitizeParts(parts: readonly string[]): string[] {
  return parts.map(sanitizeText);
}
