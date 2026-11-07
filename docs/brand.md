# Brand

dot-agents is a terminal coding-agent harness. The brand behaves like the product: precise, quiet, technical, and out of the way. Agents are trusted to work; the interface does not hover over them.

Beauty comes from proportion and restraint, not decoration. One mark, one accent, no gradients, no mascots.

## Name

| Context                | Use                  | Never                                                 |
| ---------------------- | -------------------- | ----------------------------------------------------- |
| Product, repo, command | `dot-agents`         | `Dot Agents`, `DotAgents`, `dot agents`, `Dot-Agents` |
| Start of a sentence    | `dot-agents`         | `Dot-agents`                                          |
| Possessive             | `dot-agents' config` | `dot-agent's`, `dot-agents's`                         |
| Alt text               | `dot-agents`         | `dot agents logo`                                     |
| Expansion              | none                 | spelling out "dot agents" as two words                |

Lowercase is deliberate, including at the start of a sentence. If that reads badly, rewrite the sentence. The binary and repository use the same spelling.

## Voice

Few words, factual, calm. State what happened and what to do next. Nothing is cute, exclamatory, or impressed with itself.

| Situation   | Write                                          | Never                         |
| ----------- | ---------------------------------------------- | ----------------------------- |
| Ready       | `ready`, `no model configured`                 | `Ready to go! 🚀`             |
| Running     | `running`, `reading 3 files`                   | `Working hard...`             |
| Done        | `work finished`, `done`                        | `Successfully completed!`     |
| Failed      | `work failed: exit 1`                          | `Oops! Something went wrong.` |
| Blocked     | `needs your input`                             | `I need your help!`           |
| Confirm     | `delete session?`                              | `Are you absolutely sure?`    |
| Hint        | omit unless blocked: `set a model in init.lua` | `Pro tip: ...`                |
| Agent prose | fact, then next action                         | `I'd be happy to help!`       |

Rules:

- No exclamation marks anywhere in product copy.
- No emoji, emoticons, or ASCII faces.
- No `please`, `just`, `simply`, `let's`, `great`, `awesome`, `oops`, `uh-oh`.
- No `successfully`; the state already says it. No self-praise or cheerleading.
- No rhetorical questions, no anthropomorphic feelings, no `I think`.
- Lowercase labels and statuses; sentence case for prose. No all caps.
- Labels ≤3 words; buttons 1 word when the action can be named; errors ≤2 lines.
- Prefer verbs: `retry`, `cancel`, `delete session`. Avoid `OK` and `Yes`.
- No trailing full stop on labels or statuses. Use full stops in prose.
- Apologize only for a real product fault, once, without drama.
- Hints exist only when the next action is blocked. No tips, no tours, no "did you know".

Calm confidence reads as: `interrupt`, not `stop everything`; `running`, not `working hard`; `no model configured`, not `something is missing`.

## Mark

The mark is a prompt and a point: the chevron opens, the dot is the agent. They never touch; the gap is the pause between asking and acting. It is built on a 24-unit grid and has no text, gradient, or background dependency.

| Property     | Value                                                                    |
| ------------ | ------------------------------------------------------------------------ |
| Grid         | 24 × 24, ink centered on 12,12                                           |
| Chevron      | 70° aperture, 2.55 stroke, round caps and joins                          |
| Dot          | r 2.8, centered on the chevron axis                                      |
| Gap          | 1.48 units, 0.53 × dot radius                                            |
| Ink bounds   | 17.3 × 13.25 units; 3.35 horizontal / 5.38 vertical margin in the frame  |
| Minimum size | 16 px mark, 24 px preferred; 24 px tile; 320 px horizontal lockup        |
| Clearspace   | minimum one dot radius (2.8 units) on all sides; prefer one dot diameter |

At 16 px the chevron stroke is 1.7 px, the dot 3.7 px, and the gap 1.0 px. Keep the mark on a flat surface; do not add a tile behind the standalone SVG unless using `logo-dark.svg`.

### Lockup

Horizontal only: mark left, wordmark right, optical centers aligned to the x-height. Use a gap of 1.5 dot diameters. The mark may stand alone; the wordmark may stand alone. Never stack, rotate, or add a third element.

| File                             | Surface             | Use                                          |
| -------------------------------- | ------------------- | -------------------------------------------- |
| `assets/logo.svg`                | dark or transparent | primary mark; README/docs on dark            |
| `assets/logo-light.svg`          | light               | white and light surfaces                     |
| `assets/logo-mono.svg`           | any                 | one ink via `currentColor`; stamps, diagrams |
| `assets/logo-dark.svg`           | dark tile           | avatar, favicon source, app tile             |
| `assets/logo.png`, `logo@2x.png` | dark                | 512/1024 transparent raster                  |
| `assets/wordmark.svg`            | any                 | outlined lowercase wordmark                  |

The PNG logo carries the dark-surface ink (`#D5D8DE` chevron, `#7AA2F7` dot). Do not place it on white. Use `logo-light.svg` there.

### Don't

| Don't                                                   | Why                                  |
| ------------------------------------------------------- | ------------------------------------ |
| Rotate, skew, stretch, or outline                       | breaks the 24-unit grid and dot axis |
| Add gradient, shadow, glow, or texture                  | the mark is flat and quiet           |
| Move the dot, close the gap, or resize it independently | the pause is the mark                |
| Recolor outside Text/Accent or one-color mono           | color is semantic                    |
| Place on a mid-tone photo or busy pattern               | contrast collapses                   |
| Retype or capitalize the wordmark                       | the outlines are the wordmark        |
| Add a full stop or tagline inside the lockup            | the name is the lockup               |
| Use the mark as a bullet, button, or prompt glyph       | it is a brand mark, not UI chrome    |
| Animate it                                              | no motion, ever                      |

## Color

Canonical values live in [`internal/tui/theme/theme.go`](../internal/tui/theme/theme.go); this is the brand view. Asset colors are always truecolor. ANSI and 256 columns are the terminal fallbacks, not asset values.

| Token   | Dark (truecolor / ANSI / 256) | Light (truecolor / ANSI / 256) | Role                                |
| ------- | ----------------------------- | ------------------------------ | ----------------------------------- |
| Canvas  | `#1D2025` / 0 / 234           | `#FFFFFF` / 15 / 255           | asset background only               |
| Surface | `#22252B` / 0 / 235           | `#F4F5F7` / 15 / 255           | overlays, bands, selection base     |
| Rule    | `#33373F` / 8 / 240           | `#E3E5E9` / 7 / 253            | hairlines; never the only boundary  |
| Text    | `#D5D8DE` / 15 / 255          | `#2B2F36` / 0 / 234            | primary text, mark chevron          |
| Muted   | `#A6AEBC` / 7 / 252           | `#575D68` / 8 / 238            | secondary text                      |
| Faint   | `#969EAC` / 8 / 250           | `#626873` / 8 / 240            | metadata, disabled, hints           |
| Accent  | `#7AA2F7` / 14 / 111          | `#2D58BF` / 4 / 25             | selection, primary action, mark dot |
| Agent   | `#B79CF2` / 13 / 147          | `#6A42B8` / 5 / 91             | agent identity and nesting          |
| Success | `#98C379` / 10 / 114          | `#2C7428` / 2 / 22             | success                             |
| Warning | `#E5C07B` / 11 / 180          | `#815600` / 3 / 58             | warning                             |
| Error   | `#EF7A85` / 9 / 210           | `#B42B3D` / 1 / 124            | error                               |

Contrast measured against the asset canvas; terminals own the real background:

| Pair                     | Ratio  | Target                          |
| ------------------------ | ------ | ------------------------------- |
| Text / Canvas            | 11.4:1 | 7:1 for body                    |
| Muted / Canvas           | 7.3:1  | 4.5:1                           |
| Faint / Canvas           | 6.0:1  | 4.5:1                           |
| Accent / Canvas          | 6.5:1  | 4.5:1                           |
| Agent / Canvas           | 7.0:1  | 4.5:1                           |
| Success / Canvas         | 8.1:1  | 4.5:1                           |
| Warning / Canvas         | 9.5:1  | 4.5:1                           |
| Error / Canvas           | 6.1:1  | 4.5:1                           |
| Light Text / `#FFFFFF`   | 13.4:1 | 7:1 for body                    |
| Light Muted / `#FFFFFF`  | 6.6:1  | 4.5:1                           |
| Light Faint / `#FFFFFF`  | 5.6:1  | 4.5:1                           |
| Light Accent / `#FFFFFF` | 6.4:1  | 4.5:1                           |
| Rule / Canvas            | 1.4:1  | decorative; never sole boundary |

Color rules:

- Color is never the sole signal. Pair every status with a glyph or a word, usually both.
- Accent is for selection, focus, the primary action, and the mark dot. Not decoration.
- Agent color marks agent identity. Never use it for success, warning, or error.
- Keep to one accent and at most two status colors on screen at once.
- No gradients, glows, shadows, tinted panels, or rainbow charts.
- In `NO_COLOR`, every meaning must survive through glyph, word, and position.
- Monochrome: one ink. Text is the default foreground; use bold for the primary action, and separate muted/faint with spacing rather than gray. The mark uses `logo-mono.svg`.

## Typography

| Role              | Face                                  | Setting                                                 |
| ----------------- | ------------------------------------- | ------------------------------------------------------- |
| Wordmark          | Hack Nerd Font Mono Regular, outlined | 0.085em tracking; tighter around the hyphen; paths only |
| UI                | the host terminal's monospace         | host default size; one cell; no bundled font            |
| Labels and status | same mono                             | lowercase, ≤3 words                                     |
| Docs              | system sans, GitHub default           | monospace for commands and paths                        |
| Splash            | same terminal mono                    | two lines, one accent                                   |

- Never retype or re-letterspace the wordmark; use `assets/wordmark.svg`. Minimum width 120 px.
- Do not add a period, tagline, or extra word to the wordmark.
- Hierarchy comes from color, weight, and a blank line before it comes from size. Do not shrink text to make room.
- Line length ≤84 cells, matching the welcome screen. No all caps, no faux bold, no condensed or extended faces.
- Commands, paths, identifiers, and numbers stay monospace. Tables of numbers align right.
- No emoji and no icon fonts in prose. No webfonts in docs or the terminal.

The wordmark outlines are derived from Hack Nerd Font Mono (MIT / Bitstream Vera); the font is not shipped and is not a runtime dependency. `wordmark.svg` and `logo-mono.svg` are one ink through `currentColor`; their root color defaults to `#2B2F36` and can be overridden.

## Iconography

One glyph, one space, one label. Glyphs are one cell wide and sit in a two-cell gutter. A state always has a word; a glyph or a color alone is not enough.

| Glyph | Meaning               | ASCII fallback |
| ----- | --------------------- | -------------- |
| `›`   | prompt, selected row  | `>`            |
| `●`   | working, unread       | `*`            |
| `○`   | notice, unticked task | `o`            |
| `◆`   | agent                 | `*`            |
| `◇`   | interrupted agent     | `o`            |
| `✓`   | completed task        | `x`            |
| `$`   | shell                 | `$`            |
| `→`   | read                  | `>`            |
| `⌕`   | search                | `?`            |
| `✎`   | edit                  | `~`            |
| `◷`   | wait                  | `~`            |
| `☰`  | task                  | `=`            |
| `⌖`   | pin                   | `+`            |

- The mark is not an icon. Do not replace `›` with the logo or use the logo as a bullet.
- No emoji and no Nerd Font private-use glyphs in core UI. Use a plain Unicode glyph with an ASCII fallback.
- Destructive actions get a word, never a lone icon or a red tint.
- If a new glyph is needed: one cell, monochrome-safe, two-cell gutter, ASCII fallback, and a text label.

## Motion

Motion is state, not personality.

| Surface            | Allowed                                            | Static fallback           |
| ------------------ | -------------------------------------------------- | ------------------------- |
| TUI                | a spinner while a tool runs; streaming text append | static `●` plus `running` |
| Web/export         | none beyond an instant focus change                | always static             |
| Logo, banner, docs | none                                               | always static             |
| Notifications      | none                                               | always static             |

- No animated logo, no blinking status, no pulsing color, no bouncing, sliding, or fading panels.
- The spinner is the only repeating animation. It stops when the work stops. Do not use indeterminate progress bars; show the action label instead.
- Do not animate anything that finishes in under ~150 ms; a flash is noise.
- Reduced motion: web surfaces must honor `prefers-reduced-motion: reduce`; the TUI honors the `reducedMotion` preference by freezing spinner frames and disabling continuous animation. The screen-reader presentation also freezes the spinner and uses ASCII-safe glyphs.
- The input cursor may blink because the terminal blinks it. That is not brand motion, and the brand never adds its own blink.

## Density

Whitespace first, rules second, boxes last.

| Principle   | Do                                                        | Avoid                                                   |
| ----------- | --------------------------------------------------------- | ------------------------------------------------------- |
| Whitespace  | one blank line between sections; center the welcome block | rules and boxes to separate everything                  |
| Rules       | one 1-cell rule per section when needed                   | a rule under every row                                  |
| Boxes       | overlays and modals only                                  | permanent panes, nested boxes, double borders           |
| Chrome      | state plus the next action                                | legends, status bars, badges, branding inside a session |
| Disclosure  | detail behind `?`, `ctrl+o`, `/`                          | every option at once                                    |
| Actions     | one primary action per dialog                             | three equal buttons, `OK`                               |
| Color       | one accent, at most two status colors                     | accents as decoration                                   |
| Alignment   | labels left, values aligned, numbers right                | centered columns of prose                               |
| Empty state | one sentence and one key                                  | mascots, quotes, tips                                   |
| Error       | state, cause, fix, ≤2 lines                               | stack trace in the headline                             |

- No permanent "on" chrome. A panel earns its border only while it is interactive or modal.
- No more than one primary action per dialog. Secondary actions are quiet text. Destructive actions are named, not colored red as the only signal.
- Do not ask for confirmation twice. Confirm only irreversible actions.
- Progressive disclosure is the default: the screen shows state and the primary action, not a manual.
- Keep the welcome screen's 84-cell measure and two-cell gutters. When in doubt, remove a line.
- An agent that is working should look unbothered: no pulsing, no repeated status lines, no "still working" chatter.

## Notifications

Only three events are worth an interruption. Everything else is visible in the transcript.

| Kind   | Title              | Body                           |
| ------ | ------------------ | ------------------------------ |
| Done   | `work finished`    | the result, one sentence       |
| Failed | `work failed`      | the cause and the next action  |
| Input  | `needs your input` | the question, without preamble |

- Titles are lowercase; the agent name is appended as ` - name` by the notifier.
- No exclamation marks, emoji, or persona. No `I`. One sentence, ≤200 characters.
- Do not notify routine steps, tool calls, or progress. The app intentionally sends one terminal bell plus one OSC 9 sequence; do not add OSC 777 or a second notification path.
- The notifier package supports an opt-in desktop command, but the app leaves desktop notifications off. Use one terminal channel at a time. The per-kind rate limit is 3 seconds.
- Good: `work failed` / `provider returned 401: check the API key`.
- Bad: `Uh-oh! The agent hit a snag 😬` / `Don't worry, I'll try again!`

## Splash

Optional, two lines, only on a screen that would otherwise be empty. On the welcome screen, replace the existing header rather than adding a second title; if the header is shown, omit the splash. No animation, no ASCII art beyond this.

```text
dot-agents
› •
```

- `dot-agents` in Text; `›` in Muted; `•` in Accent. No bold and no second accent.
- ASCII fallback, for terminals that cannot render `›` or `•`:

```text
dot-agents
> .
```

The UTF-8 source is [`assets/splash.txt`](../assets/splash.txt). Keep it two lines with no trailing spaces. It is not wired into the TUI yet.

## README

Place the banner directly under the `# dot-agents` heading. The banner already contains the name; do not add a second logo.

```html
<p align="center">
  <img src="assets/banner.png" alt="dot-agents" width="640" />
</p>
```

Optional docs link: `[brand](docs/brand.md)`. The banner is 1280 × 320 and works on light and dark READMEs; `width="640"` keeps it calm. Do not use `logo.svg` on GitHub light: its ink is for dark surfaces. Use the banner PNG or `logo-light.svg`.

## Assets

All asset paths in this table are under `assets/`.

| File             | Size        | Bytes  | Use                               |
| ---------------- | ----------- | ------ | --------------------------------- |
| `logo.svg`       | 24 × 24     | 428    | primary mark, dark/transparent    |
| `logo-light.svg` | 24 × 24     | 428    | light surfaces                    |
| `logo-mono.svg`  | 24 × 24     | 454    | one ink via `currentColor`        |
| `logo-dark.svg`  | 64 × 64     | 582    | dark tile, favicon source         |
| `wordmark.svg`   | 656 × 103   | 4,760  | outlined lowercase wordmark       |
| `banner.svg`     | 1280 × 320  | 5,020  | banner source                     |
| `logo.png`       | 512 × 512   | 11,297 | transparent raster, dark surfaces |
| `logo@2x.png`    | 1024 × 1024 | 24,920 | transparent raster, dark surfaces |
| `favicon.png`    | 64 × 64     | 1,373  | dark tile favicon                 |
| `banner.png`     | 1280 × 320  | 14,284 | README banner                     |
| `splash.txt`     | 2 lines     | 19     | optional terminal splash          |
| `build.sh`       | —           | 594    | regenerate PNGs and validate      |

All SVGs are XML-valid, contain a `<title>`, and use paths/shapes only: no external fonts, images, or stylesheets. The wordmark is outlined; the banner embeds the same paths.

```sh
assets/build.sh
xmllint --noout assets/*.svg
identify assets/*.png
```

`build.sh` needs `rsvg-convert`, ImageMagick 7 (`magick`), and `xmllint`. It renders every PNG from the committed SVG, strips metadata, and re-checks the SVGs.

## Gaps

- The splash and some ASCII glyph fallbacks remain guidance; reduced motion and the screen-reader presentation are wired in the TUI. This document does not change Go behavior.
- There is no light banner PNG and no 1280 × 640 social preview. Both can be generated from `banner.svg`.
- There is no SVG favicon link; `favicon.png` is the only favicon asset.
- `logo.png` is dark-surface ink. Use `logo-light.svg` on white.
- The mark has been checked at 16, 24, and 32 px, and the tile at 16, 32, and 64 px, with `rsvg-convert`; other renderers may hint differently.
