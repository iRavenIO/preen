# iRaven design system

One look for Odin, Aviary, Preen, Skein and the website. A raven drawn with one line, one calm family of colour for each product, large plain words, and one orange that is rare.

The website and the two apps on it (Aviary and Preen in the browser) are built with this system. Where a rule here is unclear, look there.

## What makes it ours

1. **Each product has its own family of colour.** Aviary is deep sea, Preen is plum, Odin is mist, Skein is lagoon. The family is in every surface: sidebar, ground, card and what floats are small steps of it.
2. **One accent, rarely.** Orange, the colour of the beak, fills the one main action of a view. Because nothing else is orange, it is strong. The word on it is ink, never white.
3. **Flat.** No gradient, no glow, no glass, no light edge. A card has a line. Only what floats has a shadow.
4. **Plain words.** Short sentences, the same word for the same thing, a number instead of an adjective.

## Colour

The names are the same in every product and in both appearances. The values are in Colors, one theme for each product and appearance.

| Use | Token |
|---|---|
| Behind everything | `ground`: softly tinted in light, never plain white |
| Sidebar | `side`: the darkest surface in dark |
| Card, table, panel | `card` with a soft `line` around it |
| Dialog, menu, popover | `raised` with `shadow-dialog` or `shadow-menu` |
| Field | `field` with `line-strong` around it |
| Text | `text`, `text-2`, `text-3` |
| The one main action | `accent` with `on-accent` on it |
| Chosen place, tab, segment, filter, row | `chosen` with `text` on it, semibold |
| Tick, radio button, switch that is on, slider, progress, icon of the chosen place | `mark` |
| Chart, meter, usage bar | `data-1` to `data-4`, strongest first |
| Kind of thing | `kind`: a quiet ground and a word or icon in its own colour |
| Links | `link` |
| Keyboard focus | `focus`, 2 px, 2 px away from the thing |

### The rules of colour

1. **One filled orange thing in a view at most**, the main action. If several actions have equal weight, none is filled. In a list of problems only the first has the filled button. A dialog is a view of its own.
2. **What is chosen is not orange.** It has the ground `chosen`, the colour `text` and semibold. Only the icon of the chosen place in the sidebar takes `mark`.
3. **Icons in the sidebar have no tile.** They are line icons of 16 to 18 px in `text-3`, all in one weight. The same holds for the icons of number cards and of chips.
4. **Surfaces are steps of one family:** `side`, `ground`, `card`, `raised`. A card stands where things belong together. Never a card inside a card.
5. **Ticks, radio buttons, switches, sliders and progress use `mark`.** A usage bar is `data-1` and becomes `warn` or `bad` only near or over its limit.
6. **Charts use `data-1` to `data-4` in this order.** `bad` is only for what failed or was refused. More than four series: the rest is "Other", or the chart is split. `data-2` and `data-3` have a label or a value beside them.
7. **Kinds use only the six kinds:** `sea`, `violet`, `green`, `sand`, `rose`, `slate`, with other values in dark. A kind is never a state. If a word already says it, no colour is used.
8. **Four states:** `good`, `warn`, `bad`, `info`, always with an icon and a word. Their ground is the state colour at 10 to 14 percent over the surface. A whole page or a wide band is never filled with one.
9. **The brand colours** (deep sea, plum, coral, sky) stay in the app icon, the installer, the first start and the website. They are not used inside a working page.
10. **No new colour.** If something seems to need one, solve it with space, size, weight or a line.

The accent is never text and never a thin line. `text-3` stands on `side`, `ground` and `card`; on `chosen` and on a pressed control the quiet text is `text-2`. Every pair of text and ground has at least 4.5 to 1, and every shape that carries meaning at least 3 to 1; a test checks all pairs. If a value fails in real use, it is changed by the smallest step that passes, in the token file only, and the change is written down.

### Light and dark

Both are complete. Neither is made from the other by inverting.

- The person chooses: System, Light or Dark. System is the default.
- Light has a softly tinted ground and white cards. Dark has the darkest sidebar, and each step up is lighter. Both stay in the hue of the product, and nothing in dark glares.
- A picture, a map, a chart, an icon in a list and an email are seen in both before they are done.
- A terminal inside a product is dark in both.

## Type

- **Schibsted Grotesk**, bold: the name of the product, titles of pages and dialogs, large numbers. On web pages also the text.
- **Text in an app** is the font of the system (SF Pro on a Mac). In the console it is Inter.
- **JetBrains Mono** or SF Mono: commands, paths, ids, logs.
- No capital letters for section names, no wide spacing between letters. Badges keep their capital letters only where the log uses them.
- Nothing is smaller than 12 px, except a tick mark on an axis (11 px).
- At most three sizes of text in one view beside the title. Numbers in columns are right aligned with digits of equal width.
- All three fonts are under the SIL Open Font License and are shipped with the product. No font is loaded from another host.

## Shape and space

- Only these steps: 4, 8, 12, 16, 24, 32, 48, 64. Inside a group 8 to 12, between groups 24 to 32.
- One column of alignment for each page: title, filters, cards and tables begin at the same x.
- Buttons, chips, tabs and the chosen place in the sidebar are fully round. Rows and fields 10, cards 16, dialogs 20.
- One shape for one part: all buttons of a view have the same height and radius.
- Lines and shadows are soft. A card has either a line or a difference of ground, not both strong.
- A control is 32 px high with a pointer and 44 px for a finger.
- A line of reading text is at most 560 px in an app and 68 letters on a page.

## The raven

- The mark is the raven as one line with a filled beak. The line is `ink` on light and white on dark. The beak is orange; on coral and sky it is the darker `#C8421A`.
- It looks to the right. **Preen's looks to the left**, that is its own form.
- Free space around it: at least a quarter of its height. Smallest size 16 px. Up to 32 px use the drawing with the thicker line (`*-small.svg`).
- The menu bar of a Mac gets the one-colour template (`raven-template.svg`).
- Never: a gradient in the line, a shadow, another colour for the beak, a rotated or filled bird.
- App icon: the bird on the flat ground of the product.

## Icons

Line icons with a stroke of 2 to 2.2 at 24, round ends, one colour. In the Mac apps SF Symbols, on the web Lucide (ISC licence). SF Symbols are never used on the web. One family, one stroke, optically centred, and no tile behind them.

## Movement

- 120 ms for the pointer, 200 ms for what opens, 300 ms for what moves. It starts fast and ends slowly.
- Movement shows where something came from or that work goes on. Nothing moves to decorate.
- With Reduce Motion everything appears at once, and what goes on is shown in words.

## Every width

| Width | What happens |
|---|---|
| From 1180 | Sidebar with words, content, and a side panel where there is one |
| 900 to 1179 | The side panel closes and opens with a button |
| 760 to 899 | The sidebar becomes a rail of icons with their names on hover |
| Under 760 (web only) | One column. The places are a bar at the bottom, at most five and the rest under "All". Dialogs fill the width and stand at the bottom. A table becomes cards. Controls are 44 px |

- The page never scrolls sideways. Code, a log and a wide chart scroll inside their own frame.
- Test at 360, 390, 768, 1024, 1280 and 1600, with text at 200 percent, and with words one and a half times as long.

## Every view has all its states

First use, loading, a few, thousands, nothing found, failed, no permission, offline. Loading shows the shape of what comes, after 400 ms. A failure says what happened, what was not lost, and what to do now. An empty page is composed: a sentence, what to do and one action, on the same grid as the full page.

A table has a quiet head in `text-2`, one hairline between rows, a hover on the whole row and no line around each cell. Everything that can be pressed has rest, hover, pressed, focus, off and busy, in light and in dark.

## Rules for a good page

1. The first line answers why the person came: a number, a state or a question.
2. One main action. It stands at the same place in every view.
3. Numbers before charts, charts before tables.
4. What is dangerous says what will be lost, before it happens, in the button's own words.
5. The safest answer is the easiest one. The widest permission is never the main button.
6. Settings are chosen well from the start. A choice is only shown where it matters.
7. Everything works with the keyboard and is named for a screen reader.
8. Nothing important is only in a tooltip or only in a colour.

## Installer and first start

- The window of a disk image: the flat ground of the product, its name and the raven, an arrow between the two places. No sentence, because the arrow says it.
- The names under the icons stand on a middle tone, because the Mac writes them in black or white.
- The macOS installer: its own light and dark picture. The text is one sentence on what is installed and where.
- The first start asks for one thing at a time, says why, and always has a way to go on without it.
- Odin's installer: one step on a page, the steps at the side, a test button for each resource, and the result in words.

## Words

- Say what happens: "Clean 18.0 GB", "Deny", "Open the log". Not "OK", "Yes", "Submit".
- Say what is true: "Built, not released". No "powerful", "seamless", "smart".
- Name the thing the person knows: "the machine", not "the guest".
- English in the products. Dates as 24 December 2026, times in the zone of the person.
