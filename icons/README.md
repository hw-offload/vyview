# Icon sources

Every icon in the vyview UI has one editable SVG in this directory and one
provenance entry in [manifest.json](manifest.json). The build turns them into
the single embedded sprite `internal/demo/templates/icons.html`; never edit
that generated file. Rules for choosing and drawing icons are in the
[Design System](../docs/ui/design-system.md#4-iconography).

The file name is the semantic ID without its `icon-` prefix: `icon-router` is
`router.svg`. Templates and Go code refer only to the ID (`<use href="#icon-router">`),
so artwork can change without touching the UI.

## Commands

```bash
node scripts/build-icons.js import icon-sfp ~/sfp.svg --author "Name"   # new original art
node scripts/build-icons.js import icon-router ~/router-edited.svg      # edit an existing icon
node scripts/build-icons.js carbon icon-switch switch-layer-2           # seed or reset from Carbon
make icons                                                              # validate and regenerate the sprite
npm run icons:sheet                                                     # review page: dist/icon-sheet.html
npm run test:icons                                                      # builder tests and a staleness check of the shipped sprite
```

`import` accepts an export from any SVG editor. A file that already meets the
contract is kept as drawn; anything else is cleaned with the pinned SVGO, which
converts every colour to `currentColor`. It rejects anything outside the
contract below, writes a normalized file here and updates the manifest. Small
hand edits to a file here are fine too; `make icons` validates them.

The npm overrides keep SVGO on a patched CSS selector parser. Remove them when
SVGO's own dependency ranges resolve to patched versions without overrides.

## Drawing contract

- Artboard and `viewBox` are exactly `0 0 32 32`. Keep about 2 units of
  padding and snap to whole or half units.
- Match the optical weight of the rest of the set: Carbon draws 2-unit
  strokes, converted to filled outlines. Stroked art is accepted
  (`fill="none" stroke="currentColor"`), but outlines render most
  consistently.
- Colour is `currentColor` or `none` only; the theme supplies the colour.
- Allowed elements: `path`, `circle`, `ellipse`, `rect`, `line`, `polygon`,
  `polyline` and `g`, with geometry, `transform`, fill/stroke and fill-rule
  attributes. IDs, other classes, `style`, text, comments, `use`, images,
  gradients, masks, clip paths, scripts, event attributes and external
  references fail the build.
- Motion hooks: a shape or group may carry `class="motion-a"` or
  `class="motion-b"` to mark a part that animates. The hooks are not part of
  the drawing, so they do not count as a Carbon modification. Sprite icons
  render as `<use>` clones, which page selectors cannot reach; `app.css`
  animates a tagged part only through the inherited `--icon-motion-a` and
  `--icon-motion-b` custom properties, set by the control's own state (for
  example `:hover`) and only under `prefers-reduced-motion: no-preference`.
  Record where the keyframes came from in the icon's `note`.
- Check the result at 16, 20 and 32 px on dark and light surfaces with
  `npm run icons:sheet` before staging it.

## Provenance

Each manifest entry records where its drawing came from:

| `origin` | Fields | Meaning |
| --- | --- | --- |
| `carbon` | `source`, `version`, `sha256`, `modified` | Started from that drawing in the pinned `@carbon/icons`. `sha256` is the upstream geometry, recorded by `carbon`; do not edit it. The build fails unless `modified` truthfully says whether the file still matches it, and `npm run test:icons` (part of `make check`) re-derives every hash from the installed package. |
| `original` | `author`, `license` | Drawn for vyview. The license must be `Apache-2.0`. |

An optional `note` can explain a choice. Carbon is Apache-2.0: keep
`CARBON-LICENSE.txt` here while any icon derives from Carbon, and the build
lists unmodified and modified Carbon-derived icons in the sprite's notice.
Original art must be drawn independently: never trace or copy Font Awesome
Pro or vendor artwork, and never add files from `icons/pro/`, which is
ignored by Git.

The build also fails when the UI references an ID with no source, or a source
is not used by the UI, so the sprite ships only icons that are on screen.
