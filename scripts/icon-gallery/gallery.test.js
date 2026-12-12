const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { readInventory, readCandidates, catalogue, artwork, findMatch } = require('../build-icon-gallery')

function fixture(t) {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'vyview-icon-gallery-test-'))
  t.after(() => fs.rmSync(directory, { recursive: true, force: true }))
  return (name, contents = '') => {
    const file = path.join(directory, name)
    fs.mkdirSync(path.dirname(file), { recursive: true })
    fs.writeFileSync(file, contents)
    return file
  }
}

test('every inventory slot has explicit candidates, and inventory prose is not parsed as slots', () => {
  const slots = readInventory()
  const candidates = readCandidates(slots)
  assert.equal(Object.keys(candidates).length, slots.length)
  assert.ok(slots.every((slot) => slot.category && slot.meaning && slot.placement))
  assert.ok(slots.every((slot) => candidates[slot.id].length > 0))
  assert.throws(() => readCandidates([...slots, { id: 'icon-new-unmapped-feature' }]), /Missing candidate row/)
  assert.throws(() => readCandidates(slots.slice(1)), /has no inventory slot/)
})

test('native-size selection prefers 16 px without conflating filled or different artwork', (t) => {
  const write = fixture(t)
  const root = path.dirname(write('marker'))
  write('svg/32/router.svg')
  write('svg/16/router.svg')
  write('svg/20/router.svg')
  const carbon = catalogue({ id: 'carbon', directory: 'svg' }, root)
  assert.equal(carbon.get('router').rank, 16)
  write('octicons/cpu-24.svg')
  write('octicons/cpu-16.svg')
  const octicons = catalogue({ id: 'octicons', directory: 'octicons' }, root)
  assert.ok(octicons.get('cpu').file.endsWith('cpu-16.svg'))
  write('remix/copy-line.svg')
  write('remix/copy-fill.svg')
  write('remix/link.svg')
  const remix = catalogue({ id: 'remix', directory: 'remix' }, root)
  assert.ok(remix.get('copy').file.endsWith('copy-line.svg'))
  assert.ok(remix.has('link'), 'Native unsuffixed Remix line artwork must not disappear')
  assert.ok(!remix.has('copy-fill'))
  write('material/router.svg')
  write('material/router-fill.svg')
  const material = catalogue({ id: 'material', directory: 'material' }, root)
  assert.ok(material.has('router'))
  assert.ok(!material.has('router-fill'))
})

test('embedded artwork preserves original geometry and rejects active or external SVG resources', (t) => {
  const write = fixture(t)
  const svg = '<svg viewBox="0 -960 960 960" fill="none" stroke="currentColor"><path d="M1 1L4 4" stroke-width="2"/></svg>'
  const result = artwork(write('valid.svg', svg))
  assert.equal(result.viewBox, '0 -960 960 960')
  assert.equal(Buffer.from(result.uri.split(',')[1], 'base64').toString(), svg)
  assert.match(result.sha256, /^[a-f0-9]{64}$/)
  for (const unsafe of [
    '<svg viewBox="0 0 16 16"><script>alert(1)</script></svg>',
    '<svg viewBox="0 0 16 16"><image href="https://example.com/image.png"/></svg>',
    '<svg viewBox="0 0 16 16" onload="alert(1)"></svg>',
    '<svg viewBox="0 0 16 16"><path fill="url(https://example.com)"/></svg>',
  ]) {
    assert.throws(() => artwork(write('invalid.svg', unsafe)), /Unsupported active\/external/)
  }
  assert.throws(() => artwork(write('no-viewbox.svg', '<svg></svg>')), /Invalid SVG viewBox/)
})

test('curated meaning takes precedence over an ambiguous same-name glyph, with no silent fallback', () => {
  const icons = new Map([['overview', { name: 'overview' }], ['dashboard', { name: 'dashboard' }]])
  assert.equal(findMatch({ id: 'icon-overview' }, { 'icon-overview': ['dashboard'] }, icons).name, 'dashboard')
  assert.equal(findMatch({ id: 'icon-missing' }, { 'icon-missing': ['nonexistent'] }, icons), undefined)
  assert.equal(findMatch({ id: 'icon-overview' }, { 'icon-overview': ['dashboard'] }, undefined), undefined)
})
