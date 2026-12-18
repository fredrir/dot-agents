import stripAnsi from "strip-ansi";
import control from "regenerate-unicode-properties/General_Category/Control.js";
import format from "regenerate-unicode-properties/General_Category/Format.js";
import lineSeparator from "regenerate-unicode-properties/General_Category/Line_Separator.js";
import paragraphSeparator from "regenerate-unicode-properties/General_Category/Paragraph_Separator.js";

// Unicode general categories that must not reach a terminal: Cc (controls),
// Cf (format: bidi, zero-width, tags), Zl/Zp (line/paragraph separators).
// Data comes from Babel's `regenerate-unicode-properties` (Unicode 18).
// Tab and LF stay; strip-ansi has already removed complete escape sequences.
const UNSAFE = control.characters
  .clone()
  .add(format.characters)
  .add(lineSeparator.characters)
  .add(paragraphSeparator.characters)
  .remove(0x09)
  .remove(0x0a)
  .toRegExp("gu");

export function sanitizeText(value: string): string {
  return stripAnsi(value).replace(UNSAFE, "");
}

export function sanitizeParts(parts: readonly string[]): string[] {
  return parts.map(sanitizeText);
}
