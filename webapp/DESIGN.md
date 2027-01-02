# Design of the web app

Liquid Glass is for controls only. Content is plain: a white page (black in dark), lists with
thin lines, and no cards. One page is written once with the components in `src/lib/ui`, and they
differ between the three layouts: `phone`, `pad`, and `mac` (`data-ui` on `<html>`).

## Rules

- **No cards, no pills, no boxes around content.** A list has lines that start at the text.
  A work card in a chat (`WorkCard`) is the one exception.
- **One status for each row, in colored words.** Color means a status and nothing else: `--run`
  blue, `--wait` amber, `--stop` red, `--ok` green. The words must say it without the color.
- **The four slashes** are Code, Checks, Review, Merge. On a case page the track is Intake,
  Investigate, Answer, Closed. Only `src/lib/slashes.ts` works them out. What is not known is
  not started, and never passed.
- **How far a pull request is** comes from `facts` on the row, through `slashes.ts`: `shipWork`,
  `trackedWork`, `sessionWork`, `runWork`, `scheduleWork`, `hitWork`, or `factsWork` for facts alone.
  Never show the server's `checks` text, which is written in signs: use the counts.
- **Numbers in the navigation** are in `shell.counts`, `shell.running`, and `shell.openPRs`. Do not
  ask for them again on a page.
- **Never**: middots between facts, arrows in text, labels in capitals, monospace for small
  labels, gradients as decoration. Monospace is for code, commits, branches, and paths.
- Times in rows are short: `ago(at, true)` gives 6h. Pages of one record say "6 hours ago".
- Write `webapp#128` for a pull request or an issue, and `#128` where the repository is clear.
  `refName` in `format.ts` makes the name, and `shortRef` takes the owner off the server's
  `acme/webapp#128`. Simple words, and only the first word has a capital.
- The main action of a phone page is at the bottom, near the thumb (`main` of `Page`). Rare
  actions go in the menu. Nothing that people can do may go away.
- Contrast is at least 4.5:1, icons have a label, and touch targets are 44px on phone and pad.
  Animations and glass respect reduced motion and reduced transparency (`app.css` does both).

## Tokens (`src/app.css`)

`--bg --ink --inv --sec --line --fill --off --pick`, the four colors above, `--glass --tint --menu
--blur --lift` for glass, `--text` (17px, 14px on the Mac), `--sub` for a second line, `--gutter`
for the margin of a page. Names such as `--cell`, `--blue`, and `--ter` are from before the redesign:
they still work, but replace them when you change a view.

`--bleed` is how far a list goes past its column, so that lines reach the screen's edge. `Page`
sets it on phone and pad. A list of your own needs `margin-right: calc(-1 * var(--bleed))` and its
rows `padding-right: var(--bleed)`. `Section` and `Board` do it already.

Global classes: `.glass` (with `.tint`), `.facts`, `.notice`, `.talk` and `.bubble`, `.log`,
`.stack`, `.hrow`, `.record`, `.record-grid`, `.record-title`, `.sec`, `.small`, `.mono`, `.add`,
`.del`.

## What to use

| For | Use |
| --- | --- |
| A page | `Page`. `subtitle` says what is in it, `actions` holds `Act` and `Menu`, `main` the main `Btn`s, `bottom` a composer. A record's page sets `inline late`: the small title shows `subtitle` until the reader scrolls past the real one. |
| A list with its heading | `Section` with `title` and `count` |
| A session, pull request, case, or run in a list | `WorkRow` with `work` from `slashes.ts`, or `SessionRows`, `ShipRows`, `PullRows`, `RunRows` in `src/lib/views`. In a list beside its detail, `side` and `selected`. |
| Another row | `Row`: `title`, `status` and `tone`, `sub`, `trail`, and `end` for a button |
| A row with two places to go | Two links side by side, never one in the other: the row, then a button of 44px or more whose label names the row, such as `info` in `AgentList` |
| Several facts in a line | `.facts` with one `<span>` for each, and `<Status>`. The commas come from CSS. |
| Name and value | `KV` |
| The state of one record | `Track` with `prTrack` or `caseTrack` |
| A table with many columns | `Board`: a table on the Mac, a list elsewhere |
| List and detail | `Page` with `side` (and `split`), or `Split` when both are pages. The record is named by `sel` in the address, because on a desktop the close button and Escape take that away |
| Filters | `Chips` with counts, `Segmented` for two to four views, `Pop` for a long list, `Menu` in the header for many |
| On or off | `Toggle`. Many people or things by many rights: `TickGrid` |
| A share of something | `FigureBar` |
| Somebody | `Avatar` beside their name, with their account `id`, or the GitHub `login` of a comment; `Person` in a `KV`. It is for conversations, comments, details, and lists of people. Not in long lists of work (Ship, Sessions, Today, Cases), where the same few faces repeat on every row. Without a picture it is a grey letter, never a color. |
| A form | `Field`, `MultiSelect`, and `FormSheet` or a page with its button in `main` |
| Files that go along | `Composer` with `attach`, or `Attach` in a form. Both are `FilePick` (every way to add one) and `FileChips`. On touch, their button opens a menu with **Paste photo**, so that nobody has to find the long press in a text box; what is in `copiedPhoto` has to stay in the tap itself. Once sent they are `SessionFiles` under the bubble, with `sent`. |
| A list or button at a text box | `ui/keys.ts`. Place what floats with `seen`: with the keyboard open, iOS counts `top` of a fixed element from another place than `getBoundingClientRect`. Put `keepKeys` on the button: it leaves the keyboard open, and iOS gives no click for a tap close to the cursor. Try both on an iPhone, since no desktop browser shows either. |
| One message from a page that is not its chat | `AskBar`: a glass bar over the phone's tab bar that opens a `Sheet` with `head` and a `Composer` with `sheet`. It uses the draft name of the chat. |
| A diff | `DiffPage`, `DiffView`, `DiffFile` |
| Nothing to show, loading, an error | `Empty` (say what to do about it), `State` |

`flush` of `Page` and `icon` of `Empty` do nothing any more.

## Screenshots

Look at each page that you change at 390x844, 1180x820, and 1360x900, in light and dark.

1. `bun run check && bun run build`, then start the preview from the repository's root:
   `GROKWORK_WEB_PREVIEW=1 GROKWORK_WEB_PREVIEW_PORT=18790 go test ./internal/web -run TestPreviewServer -timeout 0`.
   The binary holds the built app, so build again and restart after a change. With
   `GROKWORK_WEB_PREVIEW_AUTH=1` the log has a cookie that signs you in.
2. Drive headless Chrome with `--remote-debugging-port` and the DevTools protocol. `--screenshot`
   alone hangs on the live stream.
3. `Emulation.setDeviceMetricsOverride` sets the size. For phone and pad also
   `Emulation.setTouchEmulationEnabled`, or the page takes the Mac layout.
   `Emulation.setEmulatedMedia` with `prefers-color-scheme` gives dark.
