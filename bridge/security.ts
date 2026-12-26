import stripAnsi from "strip-ansi";
import type { Charset } from "regexp-util";
import unicode from "unicode-regex";

class Sanitize {
  private readonly control = unicode({ General_Category: ["Control"] });
  private readonly format = unicode({ General_Category: ["Format"] });

  private readonly keep: Charset = this.control
    .intersect(unicode({ Binary_Property: ["White_Space"] }))
    .intersect(unicode({ Line_Break: ["Line_Feed", "Break_After"] }));

  private readonly invisible: Charset = unicode({
    Binary_Property: ["Default_Ignorable_Code_Point"],
  }).subtract(unicode({ Binary_Property: ["Variation_Selector"] }));

  private readonly unsafe: Charset = this.control
    .union(
      this.format,
      this.invisible,
      unicode({ General_Category: ["Line_Separator", "Paragraph_Separator"] }),
    )
    .subtract(this.keep);

  private readonly surrogate: Charset = unicode({
    General_Category: ["Surrogate"],
  });

  private readonly unsafe_re = this.unsafe.toRegExp("gu");
  private readonly surrogate_re = this.surrogate.toRegExp("gu");

  markdown(value: string): string {
    return stripAnsi(value)
      .replace(/\r\n?/g, "\n")
      .replace(this.surrogate_re, "\uFFFD")
      .replace(this.unsafe_re, "");
  }

  text(value: string): string {
    return this.markdown(value).replace(/\s+/g, " ").trim();
  }

  parts(parts: readonly string[]): string[] {
    return parts.map((part) => this.markdown(part));
  }
}

export const sanitize = new Sanitize();
