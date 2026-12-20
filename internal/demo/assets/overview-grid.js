// Overview vital card grid: edit mode, moves, and saving the layout
// (docs/ui/pages/01-overview.md §6). Strict CSP: no inline styles or eval;
// card positions are classes, and only the drag ghost uses CSSOM offsets.
'use strict'
;(() => {
  const MIN = 5
  const MAX = 10
  // Version 2 layouts know the health and port cards; an older one gives way
  // to the default layout once.
  const VERSION = 2
  const DEFAULT = { version: VERSION, cols: 6, rows: 8, dock: 'side' }
  const LOCAL_KEY = 'vyview.overview'
  // The router verdict is fixed on the first two boxes of row 1 (overview_layout.go).
  const FIXED_CELLS = ['0,0', '1,0']
  const SAVE_IDLE = 2000 // write after 2 s without a change
  const SAVE_GAP = 6000 // and at most 10 writes a minute

  const root = () => document.querySelector('[data-ov]')
  if (!root()) return

  const body = document.body
  let state = null
  let editing = false
  let selected = null
  let picked = false
  let drag = null
  let saveTimer = null
  let lastSave = 0
  let inFlight = false
  let dirty = false
  let resetPending = false
  let hintTimer = null

  const q = (sel, from = root()) => from.querySelector(sel)
  const qa = (sel, from = root()) => Array.from(from.querySelectorAll(sel))
  const gridEl = () => q('[data-ov-grid]')
  const stackEl = () => q('[data-ov-stack]')
  const cards = () => qa('.ov-card')
  const cardOf = id => cards().find(c => c.dataset.id === id)
  const spanOf = card => [Number(card.dataset.w) || 1, Number(card.dataset.h) || 1]
  const locked = card => card.classList.contains('is-locked')
  const title = card => card.querySelector('h3')?.textContent.trim() || card.dataset.id

  const validLayout = l => l && l.version === VERSION && Number.isInteger(l.cols) && Number.isInteger(l.rows) &&
    l.cols >= MIN && l.cols <= MAX && l.rows >= MIN && l.rows <= MAX &&
    (l.dock === 'side' || l.dock === 'bottom') && l.cards && typeof l.cards === 'object' && l.parked && typeof l.parked === 'object'

  const copy = l => ({ version: VERSION, cols: l.cols, rows: l.rows, dock: l.dock, cards: { ...l.cards }, parked: { ...l.parked } })

  const cellsOf = (id, at) => {
    const card = cardOf(id)
    const [w, h] = card ? spanOf(card) : [1, 1]
    const out = []
    for (let x = 0; x < w; x++) for (let y = 0; y < h; y++) out.push(`${at[0] + x},${at[1] + y}`)
    return out
  }

  const occupied = (except, lay = state.cards) => {
    const used = new Set(FIXED_CELLS)
    for (const [id, at] of Object.entries(lay)) {
      if (id !== except) for (const cell of cellsOf(id, at)) used.add(cell)
    }
    return used
  }

  const fitsIn = (id, at, used, cols, rows) => {
    const card = cardOf(id)
    if (!card) return false
    const [w, h] = spanOf(card)
    if (at[0] < 0 || at[1] < 0 || at[0] + w > cols || at[1] + h > rows) return false
    return cellsOf(id, at).every(cell => !used.has(cell))
  }

  const fits = (id, at) => fitsIn(id, at, occupied(id), state.cols, state.rows)

  // reconcile places a stored layout on the cards this page has readings for,
  // the way the server does for a signed-in user.
  const reconcile = saved => {
    const next = { version: VERSION, cols: saved.cols, rows: saved.rows, dock: saved.dock, cards: {}, parked: {} }
    const ids = new Set(cards().map(c => c.dataset.id))
    const usable = id => ids.has(id) && !locked(cardOf(id))
    for (const id of Object.keys(saved.cards).sort((a, b) => a.localeCompare(b))) {
      if (!ids.has(id)) continue
      if (usable(id)) {
        if (fitsIn(id, saved.cards[id], occupied(null, next.cards), next.cols, next.rows)) next.cards[id] = saved.cards[id]
      } else next.parked[id] = saved.cards[id]
    }
    for (const id of Object.keys(saved.parked).sort((a, b) => a.localeCompare(b))) {
      if (!ids.has(id) || id in next.cards) continue
      if (!usable(id)) next.parked[id] = saved.parked[id]
      else if (fitsIn(id, saved.parked[id], occupied(null, next.cards), next.cols, next.rows)) next.cards[id] = saved.parked[id]
    }
    return next
  }

  // defaultLayout builds the server's default layout (overview_grid.go): the
  // health row, two rows of ports, then the clusters. A cluster continues on
  // the last row of the one before it when all its cards fit there, otherwise
  // it starts a new row. Cards that do not fit stay in the stack.
  const defaultLayout = () => {
    const next = { ...DEFAULT, cards: {}, parked: {} }
    const firstFit = (id, from, to) => {
      for (let r = from; r < Math.min(to, next.rows); r++) {
        for (let c = 0; c < next.cols; c++) {
          if (fitsIn(id, [c, r], occupied(null, next.cards), next.cols, next.rows)) {
            next.cards[id] = [c, r]
            return r
          }
        }
      }
      return -1
    }
    let start = 0
    let lastRow = -1
    for (const group of qa('[data-ov-group]')) {
      const band = Number(group.dataset.ovBand) || 0
      const members = cards().filter(c => c.dataset.cluster === group.dataset.ovGroup && !locked(c))
        .sort((a, b) => Number(a.dataset.order) - Number(b.dataset.order))
      if (band) {
        for (const card of members) firstFit(card.dataset.id, start, start + band)
        start += band
        lastRow = -1
        continue
      }
      if (!members.length) continue
      let end = start
      let joined = lastRow >= 0
      if (joined) {
        const done = []
        for (const card of members) {
          if (firstFit(card.dataset.id, lastRow, lastRow + 1) < 0) { joined = false; break }
          done.push(card.dataset.id)
          end = Math.max(end, lastRow + spanOf(card)[1])
        }
        if (!joined) {
          for (const id of done) delete next.cards[id]
          end = start
        }
      }
      if (!joined) {
        for (const card of members) {
          const r = firstFit(card.dataset.id, start, Infinity)
          if (r >= 0) end = Math.max(end, r + spanOf(card)[1])
        }
      }
      start = end
      lastRow = end - 1
    }
    for (const card of cards().filter(locked)) {
      if (state?.parked[card.dataset.id]) next.parked[card.dataset.id] = state.parked[card.dataset.id]
    }
    return next
  }

  const setPosition = (card, at) => {
    card.classList.remove(...Array.from(card.classList).filter(c => /^ovc-/.test(c)))
    if (!at) return
    const [w, h] = spanOf(card)
    card.classList.add(`ovc-c${at[0] + 1}`, `ovc-r${at[1] + 1}`)
    if (w > 1) card.classList.add(`ovc-w${w}`)
    if (h > 1) card.classList.add(`ovc-h${h}`)
  }

  const setGridSize = (el, cols, rows) => {
    el.classList.remove(...Array.from(el.classList).filter(c => /^ov-(cols|rows)-/.test(c)))
    el.classList.add(`ov-cols-${cols}`, `ov-rows-${rows}`)
  }

  // apply moves every card to the grid or its stack group to match state.
  const apply = () => {
    const grid = gridEl()
    const stack = stackEl()
    if (!grid || !stack) return
    setGridSize(grid, state.cols, state.rows)
    const slots = q('[data-ov-slots]')
    if (slots) setGridSize(slots, state.cols, state.rows)
    const placed = []
    for (const card of cards()) {
      const id = card.dataset.id
      if (id in state.cards) {
        setPosition(card, state.cards[id])
        placed.push(card)
      } else {
        setPosition(card, null)
        const list = q(`[data-ov-group="${card.dataset.cluster}"] [data-ov-stack-list]`, stack)
        if (list && card.parentElement !== list) list.appendChild(card)
      }
    }
    placed.sort((a, b) => {
      const pa = state.cards[a.dataset.id]
      const pb = state.cards[b.dataset.id]
      return pa[1] - pb[1] || pa[0] - pb[0]
    })
    for (const card of placed) grid.appendChild(card)
    for (const list of qa('[data-ov-stack-list]', stack)) {
      Array.from(list.children)
        .sort((a, b) => (locked(a) - locked(b)) || (Number(a.dataset.order) - Number(b.dataset.order)))
        .forEach(c => list.appendChild(c))
    }
    body.dataset.ovDock = state.dock
    syncControls()
    if (editing) decorate()
  }

  const syncControls = () => {
    const out = name => q(`[data-ov-out="${name}"]`)
    if (out('cols')) out('cols').value = out('cols').textContent = String(state.cols)
    if (out('rows')) out('rows').value = out('rows').textContent = String(state.rows)
    for (const b of qa('[data-ov-step]')) {
      const v = state[b.dataset.ovStep] + Number(b.dataset.delta)
      b.disabled = v < MIN || v > MAX
    }
    for (const b of qa('[data-ov-dock-to]')) b.setAttribute('aria-pressed', String(b.dataset.ovDockTo === state.dock))
  }

  const hint = (text, sticky = false) => {
    const el = q('[data-ov-hint]')
    if (!el) return
    clearTimeout(hintTimer)
    el.textContent = text
    if (!sticky && text) hintTimer = setTimeout(() => { el.textContent = editing ? editHint() : '' }, 5000)
  }

  const editHint = () => 'Drag a card, or select it and then a free box. Delete or Remove sends it to the stack.'

  // decorate adds the edit-mode boxes, remove buttons and keyboard access.
  const decorate = () => {
    const grid = gridEl()
    let slots = q('[data-ov-slots]')
    if (!slots) {
      slots = document.createElement('div')
      slots.className = 'ov-slots'
      slots.dataset.ovSlots = ''
      grid.parentElement.insertBefore(slots, grid)
    }
    setGridSize(slots, state.cols, state.rows)
    slots.replaceChildren()
    for (let r = 0; r < state.rows; r++) {
      for (let c = 0; c < state.cols; c++) {
        const b = document.createElement('button')
        b.type = 'button'
        b.className = `ov-slot ovc-c${c + 1} ovc-r${r + 1}`
        b.dataset.col = String(c)
        b.dataset.row = String(r)
        b.setAttribute('aria-label', `Column ${c + 1}, row ${r + 1}`)
        slots.appendChild(b)
      }
    }
    for (const a of qa('[data-fixed] a')) a.tabIndex = -1
    for (const card of cards()) {
      const onGrid = card.parentElement === grid
      card.tabIndex = locked(card) ? -1 : 0
      for (const a of card.querySelectorAll('a')) a.tabIndex = -1
      const at = state.cards[card.dataset.id]
      card.setAttribute('aria-label', locked(card)
        ? `${title(card)}: ${card.querySelector('.ov-locked')?.textContent || 'locked'}`
        : onGrid ? `${title(card)}, column ${at[0] + 1}, row ${at[1] + 1}. Enter to pick up, Delete to remove.`
          : `${title(card)}, in the card stack. Enter to select, then choose a free box.`)
      let x = card.querySelector('.ov-x')
      if (onGrid && !x) {
        x = document.createElement('button')
        x.type = 'button'
        x.className = 'ov-x'
        x.textContent = '×'
        x.setAttribute('aria-label', `Remove ${title(card)}`)
        x.title = 'Back to the card stack'
        card.appendChild(x)
      } else if (!onGrid && x) x.remove()
    }
  }

  const undecorate = () => {
    q('[data-ov-slots]')?.remove()
    for (const a of qa('[data-fixed] a')) a.removeAttribute('tabindex')
    for (const card of cards()) {
      card.removeAttribute('tabindex')
      card.removeAttribute('aria-label')
      card.classList.remove('is-selected', 'is-dragging')
      card.querySelector('.ov-x')?.remove()
      for (const a of card.querySelectorAll('a')) a.removeAttribute('tabindex')
    }
  }

  const select = card => {
    for (const c of cards()) c.classList.toggle('is-selected', c === card)
    selected = card ? card.dataset.id : null
    picked = false
    if (card) hint(`${title(card)} selected. Choose a free box${card.parentElement === gridEl() ? ', or Remove' : ''}.`, true)
    else hint(editHint(), true)
  }

  // changed records a layout change and schedules saving it.
  const changed = () => {
    dirty = true
    resetPending = false
    apply()
    scheduleSave()
  }

  const moveTo = (id, at) => {
    if (!fits(id, at)) {
      hint(`${title(cardOf(id))} does not fit there.`)
      return false
    }
    delete state.parked[id]
    state.cards[id] = at
    changed()
    return true
  }

  const remove = id => {
    if (!(id in state.cards)) return
    delete state.cards[id]
    changed()
    hint(`${title(cardOf(id))} moved to the card stack.`)
  }

  const resize = (cols, rows) => {
    if (cols < MIN || cols > MAX || rows < MIN || rows > MAX) return
    const order = Object.keys(state.cards).sort((a, b) => state.cards[a][1] - state.cards[b][1] || state.cards[a][0] - state.cards[b][0])
    const next = {}
    const out = []
    for (const id of order) {
      if (fitsIn(id, state.cards[id], occupied(null, next), cols, rows)) next[id] = state.cards[id]
      else out.push(id)
    }
    const toStack = []
    for (const id of out) {
      let done = false
      for (let r = 0; r < rows && !done; r++) {
        for (let c = 0; c < cols && !done; c++) {
          if (fitsIn(id, [c, r], occupied(null, next), cols, rows)) { next[id] = [c, r]; done = true }
        }
      }
      if (!done) toStack.push(id)
    }
    state.cols = cols
    state.rows = rows
    state.cards = next
    changed()
    if (toStack.length) hint(`${toStack.length} card${toStack.length > 1 ? 's' : ''} moved to the card stack: ${toStack.map(id => title(cardOf(id))).join(', ')}`)
  }

  // Saving: settings.json for a signed-in user, else this browser.
  const scheduleSave = () => {
    if (root().dataset.store !== 'server') {
      try { localStorage.setItem(LOCAL_KEY, JSON.stringify(state)) } catch {}
      dirty = false
      return
    }
    clearTimeout(saveTimer)
    const wait = Math.max(SAVE_IDLE, lastSave + SAVE_GAP - Date.now())
    saveTimer = setTimeout(save, wait)
  }

  const save = async () => {
    clearTimeout(saveTimer)
    saveTimer = null
    if (!dirty && !resetPending) return
    if (inFlight) { saveTimer = setTimeout(save, 500); return }
    inFlight = true
    dirty = false
    lastSave = Date.now()
    const payload = { overview: resetPending ? null : state }
    try {
      const res = await fetch('/api/preferences', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', 'X-Vyview-Action': 'preferences', 'X-CSRF-Token': root().dataset.csrf || '' },
        body: JSON.stringify(payload),
      })
      if (res.status === 429) {
        dirty = true
        const retry = Number(res.headers.get('Retry-After')) || 60
        saveTimer = setTimeout(save, retry * 1000)
        hint('Layout saving paused for a minute: too many changes.')
      } else if (!res.ok) {
        let msg = `HTTP ${res.status}`
        try { msg = (await res.json()).error || msg } catch {}
        hint(`Layout not saved: ${msg}`, true)
      } else {
        resetPending = false
      }
    } catch {
      dirty = true
      hint('Layout not saved: the router did not answer. It will try again.', true)
      saveTimer = setTimeout(save, SAVE_GAP)
    } finally {
      inFlight = false
    }
  }

  const setEditing = on => {
    editing = on
    const btn = q('[data-ov-edit]')
    if (on) {
      body.dataset.ovEditing = ''
      btn.textContent = 'Done'
      btn.setAttribute('aria-pressed', 'true')
      apply()
      hint(editHint(), true)
      // Bring the whole grid into view at once, so nothing moves under the next click.
      q('.ov-head')?.scrollIntoView({ block: 'start', behavior: 'instant' })
    } else {
      delete body.dataset.ovEditing
      btn.textContent = 'Edit layout'
      btn.setAttribute('aria-pressed', 'false')
      select(null)
      undecorate()
      hint('')
      if (dirty || resetPending) void save() // save handles its own errors
    }
  }

  const load = () => {
    let l = null
    try { l = JSON.parse(root().dataset.layout || 'null') } catch {}
    if (!validLayout(l)) l = { ...DEFAULT, cards: {}, parked: {} }
    state = copy(l)
    if (root().dataset.store === 'local') {
      let saved = null
      try { saved = JSON.parse(localStorage.getItem(LOCAL_KEY) || 'null') } catch {}
      if (validLayout(saved)) {
        state = reconcile(saved)
        apply()
      }
    }
    body.dataset.ovDock = state.dock
    syncControls()
  }

  // Live updates re-render the page from the server; a layout only this
  // browser knows (or one not saved yet) is applied again afterwards.
  document.addEventListener('vyview:morphed', () => {
    if (!root() || editing) return
    if (root().dataset.store === 'local' || dirty || inFlight || saveTimer) apply()
    else {
      try {
        const l = JSON.parse(root().dataset.layout || 'null')
        if (validLayout(l)) state = copy(l)
      } catch {}
    }
  })

  document.addEventListener('click', event => {
    const ov = root()
    if (!ov || !ov.contains(event.target)) return
    const t = event.target
    if (t.closest('[data-ov-edit]')) { setEditing(!editing); return }
    if (!editing) return
    const step = t.closest('[data-ov-step]')
    if (step) {
      const d = Number(step.dataset.delta)
      if (step.dataset.ovStep === 'cols') resize(state.cols + d, state.rows)
      else resize(state.cols, state.rows + d)
      return
    }
    const dock = t.closest('[data-ov-dock-to]')
    if (dock) { state.dock = dock.dataset.ovDockTo; changed(); return }
    if (t.closest('[data-ov-clear]')) {
      state.cards = {}
      state.parked = {}
      changed()
      hint('All cards moved to the card stack.')
      return
    }
    if (t.closest('[data-ov-reset]')) {
      state = defaultLayout()
      dirty = true
      apply()
      resetPending = true
      scheduleSave()
      hint('Default layout restored.')
      return
    }
    if (t.closest('[data-fixed]')) { hint('The router verdict always stays in the first two boxes.'); return }
    const x = t.closest('.ov-x')
    if (x) { remove(x.closest('.ov-card').dataset.id); return }
    const slot = t.closest('.ov-slot')
    if (slot) {
      if (selected && moveTo(selected, [Number(slot.dataset.col), Number(slot.dataset.row)])) select(null)
      return
    }
    const card = t.closest('.ov-card')
    if (card) {
      event.preventDefault()
      if (locked(card)) { hint(`${title(card)}: ${card.querySelector('.ov-locked')?.textContent || 'not available'}.`); return }
      select(selected === card.dataset.id ? null : card)
      return
    }
    if (t.closest('[data-ov-stack]') && selected && selected in state.cards) {
      remove(selected)
      select(null)
    }
  })

  document.addEventListener('keydown', event => {
    if (!editing) return
    const card = event.target.closest?.('.ov-card')
    if (event.key === 'Escape') { select(null); return }
    if (!card || !root().contains(card) || locked(card)) return
    const id = card.dataset.id
    const at = state.cards[id]
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault()
      if (selected === id && picked) { select(null); card.focus(); return }
      select(card)
      picked = Boolean(at)
      if (picked) hint(`${title(card)} picked up. Arrow keys move it; Enter or Escape drops it.`, true)
      return
    }
    if ((event.key === 'Delete' || event.key === 'Backspace') && at) {
      event.preventDefault()
      remove(id)
      select(null)
      return
    }
    const moves = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }
    if (picked && selected === id && at && moves[event.key]) {
      event.preventDefault()
      const [dx, dy] = moves[event.key]
      if (moveTo(id, [at[0] + dx, at[1] + dy])) {
        const moved = cardOf(id)
        moved.classList.add('is-selected')
        selected = id
        picked = true
        moved.focus()
        const now = state.cards[id]
        hint(`${title(moved)}: column ${now[0] + 1}, row ${now[1] + 1}.`, true)
      }
    }
  })

  // Pointer dragging (mouse, pen and touch), only in edit mode.
  const cellAt = (x, y) => {
    const rect = gridEl().getBoundingClientRect()
    if (x < rect.left || x > rect.right || y < rect.top || y > rect.bottom) return null
    const gap = Number.parseFloat(getComputedStyle(gridEl()).columnGap) || 0
    const cw = (rect.width + gap) / state.cols
    const rh = (rect.height + gap) / state.rows
    return [Math.min(state.cols - 1, Math.floor((x - rect.left) / cw)), Math.min(state.rows - 1, Math.floor((y - rect.top) / rh))]
  }

  const clearMarks = () => {
    for (const s of qa('.ov-slot.is-ok, .ov-slot.is-no')) s.classList.remove('is-ok', 'is-no')
    stackEl()?.classList.remove('is-drop')
  }

  document.addEventListener('pointerdown', event => {
    if (!editing || event.button !== 0) return
    const card = event.target.closest('.ov-card')
    if (!card || !root().contains(card) || locked(card) || event.target.closest('.ov-x')) return
    drag = { id: card.dataset.id, card, x0: event.clientX, y0: event.clientY, ghost: null, off: [0, 0], target: null }
  })

  document.addEventListener('pointermove', event => {
    if (!drag) return
    if (!drag.ghost) {
      if (Math.hypot(event.clientX - drag.x0, event.clientY - drag.y0) < 6) return
      const rect = drag.card.getBoundingClientRect()
      const at = state.cards[drag.id]
      const cell = at ? cellAt(drag.x0, drag.y0) : null
      drag.off = cell ? [cell[0] - at[0], cell[1] - at[1]] : [0, 0]
      drag.dx = drag.x0 - rect.left
      drag.dy = drag.y0 - rect.top
      drag.ghost = drag.card.cloneNode(true)
      drag.ghost.classList.add('ov-ghost')
      drag.ghost.removeAttribute('data-key')
      drag.ghost.setAttribute('aria-hidden', 'true')
      drag.ghost.style.width = `${rect.width}px`
      drag.ghost.style.height = `${rect.height}px`
      document.body.appendChild(drag.ghost)
      drag.card.classList.add('is-dragging')
    }
    event.preventDefault()
    drag.ghost.style.left = `${event.clientX - drag.dx}px`
    drag.ghost.style.top = `${event.clientY - drag.dy}px`
    clearMarks()
    drag.target = null
    const st = stackEl().getBoundingClientRect()
    if (drag.id in state.cards && event.clientX >= st.left && event.clientX <= st.right && event.clientY >= st.top && event.clientY <= st.bottom) {
      stackEl().classList.add('is-drop')
      drag.target = 'stack'
      return
    }
    const cell = cellAt(event.clientX, event.clientY)
    if (!cell) return
    const at = [cell[0] - drag.off[0], cell[1] - drag.off[1]]
    const ok = fits(drag.id, at)
    for (const key of cellsOf(drag.id, at)) {
      const [c, r] = key.split(',')
      q(`.ov-slot[data-col="${c}"][data-row="${r}"]`)?.classList.add(ok ? 'is-ok' : 'is-no')
    }
    if (ok) drag.target = at
  })

  const endDrag = commit => {
    if (!drag) return
    const { id, ghost, target, card } = drag
    drag = null
    clearMarks()
    if (!ghost) return // a click, handled by the click listener
    ghost.remove()
    card.classList.remove('is-dragging')
    // Swallow the click that follows a drag, if one does.
    const swallow = e => { e.stopPropagation(); e.preventDefault() }
    document.addEventListener('click', swallow, { capture: true, once: true })
    setTimeout(() => document.removeEventListener('click', swallow, { capture: true }), 0)
    if (!commit) return
    if (target === 'stack') remove(id)
    else if (Array.isArray(target)) moveTo(id, target)
    select(null)
  }
  // A card's link would start the browser's own drag and cancel ours.
  document.addEventListener('dragstart', event => {
    if (editing && root()?.contains(event.target)) event.preventDefault()
  })
  document.addEventListener('pointerup', () => endDrag(true))
  document.addEventListener('pointercancel', () => endDrag(false))

  load()
})()
