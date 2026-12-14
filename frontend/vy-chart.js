import uPlot from 'uplot'

const cssVar = (name, fallback) => {
  const val = getComputedStyle(document.documentElement).getPropertyValue(name).trim()
  return val || fallback
}

const seriesDash = (label, index) => {
  if (/^(tx|transmit|upload)$/i.test(label)) return [6, 4]
  if (/^(rx|receive|download)$/i.test(label)) return []
  return [[], [6, 4], [2, 3], [8, 3, 2, 3], [10, 4]][index % 5]
}

const hexToRgba = (color, alpha) => {
  if (color.startsWith('#') && color.length === 7) {
    const r = parseInt(color.slice(1, 3), 16)
    const g = parseInt(color.slice(3, 5), 16)
    const b = parseInt(color.slice(5, 7), 16)
    return `rgba(${r}, ${g}, ${b}, ${alpha})`
  }
  return color
}

const formatBps = (v) => {
  if (v == null || Number.isNaN(v)) return '—'
  const a = Math.abs(v)
  if (a >= 1e9) return `${(a / 1e9).toFixed(2)} Gb/s`
  if (a >= 1e8) return `${(a / 1e6).toFixed(0)} Mb/s`
  if (a >= 1e6) return `${(a / 1e6).toFixed(1)} Mb/s`
  if (a >= 1e3) return `${(a / 1e3).toFixed(1)} kb/s`
  return `${Math.round(a)} b/s`
}

// unitParts splits a reading into number and unit so the stat panel can set
// the unit smaller than the figure.
const unitParts = (v, unit) => {
  if (v == null || Number.isNaN(v)) return ['—', '']
  if (unit === 'bps') {
    const [num, u] = formatBps(v).split(' ')
    return [num, u]
  }
  if (unit === '%') return [v.toFixed(1), '%']
  if (unit === 'W') return [v.toFixed(2), 'W']
  if (unit === '°C') return [v.toFixed(1), '°C']
  if (unit === 'ms') return [v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2), 'ms']
  return [v.toFixed(1), unit || '']
}

const formatUnit = (v, unit) => {
  const [num, u] = unitParts(v, unit)
  if (num === '—') return num
  return u === '%' ? `${num}%` : `${num} ${u}`.trim()
}

// formatTime names a timestamp precisely enough for the visible span.
const formatTime = (sec, spanSec) => {
  const d = new Date(sec * 1000)
  if (spanSec > 86400) {
    return d.toLocaleString([], { weekday: 'short', hour: '2-digit', minute: '2-digit', hour12: false })
  }
  if (spanSec > 3600) return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
  return d.toLocaleTimeString([], { hour12: false })
}

const formatAxisTick = (v, unit) => {
  if (v == null || Number.isNaN(v)) return ''
  if (unit === 'bps') {
    const a = Math.abs(v)
    if (a === 0) return '0'
    if (a >= 1e9) return `${(a / 1e9).toFixed(1)}G`
    if (a >= 1e6) return `${a >= 1e7 ? Math.round(a / 1e6) : (a / 1e6).toFixed(1)}M`
    if (a >= 1e3) return `${a >= 1e4 ? Math.round(a / 1e3) : (a / 1e3).toFixed(1)}k`
    return `${Math.round(a)}`
  }
  if (unit === '%') return `${Math.round(v)}%`
  if (unit === 'W') return `${v.toFixed(1)}W`
  if (unit === '°C') return `${Math.round(v)}°C`
  if (unit === 'ms') return `${v >= 10 ? Math.round(v) : v.toFixed(1)}ms`
  return String(v)
}

// niceSplits returns round ticks from 0 to max: 1, 2 or 5 times a power of ten.
const niceSplits = (max, count) => {
  if (!(max > 0)) return [0]
  const raw = max / count
  const mag = 10 ** Math.floor(Math.log10(raw))
  const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((m) => m >= raw)
  const out = []
  for (let v = 0; v <= max + step * 1e-9; v += step) out.push(v)
  return out
}

// Speed charts stack two lanes in one plot: bandwidth above, latency below.
const SPEED_BW_LANE = 0.66
const SPEED_MS_LANE = 0.26

// drawMarker paints one provider dot. Shapes, not only colours, tell
// providers apart; hollow marks the upload and jitter readings.
const drawMarker = (ctx, shape, x, y, r, fill, stroke, hollow, dpr) => {
  ctx.beginPath()
  switch (shape) {
    case 'square':
      ctx.rect(x - r * 0.85, y - r * 0.85, r * 1.7, r * 1.7)
      break
    case 'diamond':
      ctx.moveTo(x, y - r * 1.2)
      ctx.lineTo(x + r * 1.2, y)
      ctx.lineTo(x, y + r * 1.2)
      ctx.lineTo(x - r * 1.2, y)
      ctx.closePath()
      break
    case 'triangle':
      ctx.moveTo(x, y - r * 1.2)
      ctx.lineTo(x + r * 1.1, y + r * 0.8)
      ctx.lineTo(x - r * 1.1, y + r * 0.8)
      ctx.closePath()
      break
    case 'triangle-down':
      ctx.moveTo(x, y + r * 1.2)
      ctx.lineTo(x + r * 1.1, y - r * 0.8)
      ctx.lineTo(x - r * 1.1, y - r * 0.8)
      ctx.closePath()
      break
    case 'plus':
    case 'cross': {
      const a = shape === 'cross' ? Math.PI / 4 : 0
      const t = r * 0.42
      const pts = [[-t, -r], [t, -r], [t, -t], [r, -t], [r, t], [t, t], [t, r], [-t, r], [-t, t], [-r, t], [-r, -t], [-t, -t]]
      pts.forEach(([px, py], i) => {
        const rx = x + px * Math.cos(a) - py * Math.sin(a) * 1.15
        const ry = y + px * Math.sin(a) + py * Math.cos(a) * 1.15
        if (i === 0) ctx.moveTo(rx, ry)
        else ctx.lineTo(rx, ry)
      })
      ctx.closePath()
      break
    }
    default:
      ctx.arc(x, y, r, 0, Math.PI * 2)
  }
  if (hollow) {
    ctx.fillStyle = stroke
    ctx.fill()
    ctx.strokeStyle = fill
    ctx.lineWidth = 1.75 * dpr
    ctx.stroke()
  } else {
    ctx.fillStyle = fill
    ctx.fill()
    ctx.strokeStyle = stroke
    ctx.lineWidth = 1.5 * dpr
    ctx.stroke()
  }
}

class VyChart extends HTMLElement {
  connectedCallback() {
    if (this._mounted) return
    this._mounted = true
    const h = Number(this.dataset.height) || 220
    this.style.minHeight = `${h + 28}px`
    this._uplot = null
    this._data = null
    this._meta = null
    this._zoomed = false
    this._resizeObs = null
    this._onTick = (ev) => this._handleTick(ev.detail)
    window.addEventListener('vyview:tick', this._onTick)
    this._load()
  }

  disconnectedCallback() {
    // Defer teardown to a microtask so DOM moves never destroy an active uPlot canvas.
    queueMicrotask(() => {
      if (this.isConnected) return
      window.removeEventListener('vyview:tick', this._onTick)
      if (this._resizeObs) {
        this._resizeObs.disconnect()
        this._resizeObs = null
      }
      if (this._uplot) {
        this._uplot.destroy()
        this._uplot = null
      }
      this._mounted = false
    })
  }

  async _load() {
    const metric = this.dataset.metric
    const range = this.dataset.range || 'live'
    if (!metric) return
    try {
      const resp = await fetch(`/api/series?metric=${encodeURIComponent(metric)}&range=${encodeURIComponent(range)}`, {
        headers: { Accept: 'application/json' },
      })
      if (!resp.ok) return
      const payload = await resp.json()
      if (!this.isConnected) return
      this._initChart(payload)
    } catch {
      // Keep server-rendered SVG fallback visible if fetch fails.
    }
  }

  _initChart(payload) {
    this._meta = payload
    const unit = payload.unit || this.dataset.unit || ''
    const mode = payload.mode || this.dataset.mode || 'line'
    const ts = Array.isArray(payload.timestamps) ? payload.timestamps.slice() : []
    const vals = Array.isArray(payload.values) ? payload.values.map((arr) => arr.slice()) : []
    if (vals.length === 0) return

    const isBtop = mode === 'btop' || mode === 'mirrored'
    const isSpeed = mode === 'speed'
    this._isSpeed = isSpeed
    if (isBtop && vals.length >= 2) {
      vals[1] = vals[1].map((v) => (v == null ? null : -Math.abs(v)))
    }
    this._data = [ts, ...vals]
    this._unit = unit
    // RX/TX pairs keep their fixed order; other series sort by value.
    this._fixedOrder = isBtop || mode === 'dual' || isSpeed
    this._thresholds = (Array.isArray(payload.thresholds) ? payload.thresholds : [])
      .filter((t) => t && Number.isFinite(t.value))

    const seriesMeta = payload.series || []
    const defaultTokens = ['--chart-1', '--chart-2', '--chart-3', '--chart-4', '--chart-5']
    this._colors = vals.map((_, i) => cssVar((seriesMeta[i] || {}).color || defaultTokens[i % defaultTokens.length], '#22d3ee'))
    this._labels = vals.map((_, i) => (seriesMeta[i] || {}).label || `Series ${i + 1}`)
    this._smeta = vals.map((_, i) => seriesMeta[i] || {})
    this._units = this._smeta.map((m) => m.unit || unit)
    this._markers = this._smeta.map((m) => m.style === 'markers')

    this.innerHTML = ''
    const header = document.createElement('div')
    header.className = 'vy-chart-bar'
    const legend = document.createElement('div')
    legend.className = 'vy-chart-readout'
    const legendSeen = new Set()
    for (let i = 0; i < vals.length; i++) {
      // Series sharing a legend key (one provider's four readings) get one entry.
      const key = this._smeta[i].legend
      if (key && legendSeen.has(key)) continue
      if (key) legendSeen.add(key)
      const item = document.createElement('span')
      item.className = 'vy-ro-item'
      item.append(this._swatch(i), key || this._labels[i])
      legend.append(item)
    }
    const actions = document.createElement('span')
    actions.className = 'vy-chart-actions'
    const resetBtn = document.createElement('button')
    resetBtn.type = 'button'
    resetBtn.className = 'vy-chart-reset'
    resetBtn.textContent = 'Reset zoom'
    resetBtn.hidden = true
    resetBtn.addEventListener('click', () => {
      this._zoomed = false
      resetBtn.hidden = true
      if (this._uplot && this._data) this._uplot.setData(this._data, true)
    })
    actions.append(resetBtn)
    const expMetric = this.dataset.metric || ''
    const expRange = this.dataset.range || 'live'
    if (expMetric) {
      for (const fmt of ['csv', 'json']) {
        const a = document.createElement('a')
        a.className = 'vy-chart-export'
        a.href = `/api/export?metric=${encodeURIComponent(expMetric)}&range=${encodeURIComponent(expRange)}&format=${fmt}`
        a.textContent = fmt.toUpperCase()
        a.title = `Export ${expMetric} (${expRange}) as ${fmt.toUpperCase()}`
        actions.append(a)
      }
    }
    header.append(legend, actions)

    const body = document.createElement('div')
    body.className = 'vy-chart-body'
    const host = document.createElement('div')
    host.className = 'vy-chart-canvas'
    const stats = document.createElement('dl')
    stats.className = isSpeed ? 'vy-chart-stats vy-chart-stats-quad' : 'vy-chart-stats'
    // The panel carries the headline series: those flagged as such, the RX/TX
    // pair, otherwise the first.
    const headline = [...vals.keys()].filter((i) => this._smeta[i].headline)
    this._statSeries = headline.length ? headline : this._fixedOrder ? [...vals.keys()].slice(0, 2) : [0]
    this._statEls = this._statSeries.map((i) => {
      const group = document.createElement('div')
      group.className = 'vy-stat'
      const dt = document.createElement('dt')
      dt.append(this._swatch(i), this._labels[i])
      const value = document.createElement('dd')
      value.className = 'vy-stat-value'
      const num = document.createElement('span')
      const u = document.createElement('small')
      value.append(num, u)
      const note = document.createElement('dd')
      note.className = 'vy-stat-note'
      group.append(dt, value, note)
      stats.append(group)
      return { num, u, note }
    })
    body.append(host, stats)
    this.append(header, body)
    this._resetBtn = resetBtn

    const gridColor = cssVar('--chart-grid', '#22304d')
    const axisColor = cssVar('--chart-axis', '#93a1b8')
    const surface = cssVar('--surface', '#111a2e')
    const spline = uPlot.paths.spline()

    const seriesOpts = [{ label: 'Time' }]
    for (let i = 0; i < vals.length; i++) {
      const stroke = this._colors[i]
      const scale = this._smeta[i].scale || 'y'
      if (this._markers[i]) {
        // Dots are painted by the draw hook; uPlot only tracks the values.
        seriesOpts.push({ label: this._labels[i], stroke, scale, width: 0, paths: () => null, points: { show: false } })
        continue
      }
      const showFill = i === 0 || (!isSpeed && i === 1 && (mode === 'dual' || isBtop))
      const negative = isBtop && i === 1
      seriesOpts.push({
        label: this._labels[i],
        stroke,
        scale,
        dash: this._dash(i),
        width: isBtop ? 1.75 : isSpeed ? (scale === 'y' ? 2.25 : 1.75) : (i === 0 || vals.length <= 2 ? 2 : 1.25),
        paths: spline,
        fill: showFill ? (u) => this._gradient(u, stroke, negative) : undefined,
        points: payload.points === true ? { show: true, size: 6, width: 1.5 } : { show: false },
        spanGaps: payload.points === true || isSpeed,
      })
    }

    const height = Math.max(Number(this.dataset.height) || 220, isSpeed ? 320 : 0)
    const width = Math.max(260, Math.floor(host.clientWidth || this.clientWidth || 640))
    const thresholdMax = Math.max(0, ...this._thresholds.map((t) => t.value))

    const yScale = { auto: true }
    let msScale = null
    if (isSpeed) {
      // Zero sits on the lane boundary; negative bandwidth and latency above
      // its lane peak are never drawn, they only make room for the other lane.
      yScale.range = (_u, _dataMin, dataMax) => {
        const hi = Math.max(dataMax || 0, 1e6) * 1.12
        this._bwTop = hi
        return [-hi * (1 - SPEED_BW_LANE) / SPEED_BW_LANE, hi]
      }
      msScale = {
        auto: true,
        range: (_u, _dataMin, dataMax) => {
          const hi = Math.max(dataMax || 0, 1) * 1.15
          this._msTop = hi
          return [0, hi / SPEED_MS_LANE]
        },
      }
    } else if (unit === '%') {
      yScale.auto = false
      yScale.range = [0, 100]
    } else if (isBtop) {
      yScale.range = (_u, dataMin, dataMax) => {
        const peak = Math.max(Math.abs(dataMin || 0), Math.abs(dataMax || 0), 1000)
        return [-peak * 1.15, peak * 1.15]
      }
    } else {
      // A threshold stays in view so the headroom to it is visible.
      yScale.range = (_u, _dataMin, dataMax) => {
        const hi = Math.max(dataMax || 0, thresholdMax * 1.05, unit === 'bps' ? 1000 : 1)
        return [0, hi * 1.15]
      }
    }

    const drawHooks = []
    if (isSpeed) {
      drawHooks.push((u) => this._drawLanes(u))
      drawHooks.push((u) => this._drawMarkers(u, surface))
    }
    if (isBtop) {
      drawHooks.push((u) => {
        const y0 = Math.round(u.valToPos(0, 'y', true)) + 0.5
        const ctx = u.ctx
        ctx.save()
        ctx.strokeStyle = cssVar('--border-strong', '#475569')
        ctx.lineWidth = 1
        ctx.beginPath()
        ctx.moveTo(u.bbox.left, y0)
        ctx.lineTo(u.bbox.left + u.bbox.width, y0)
        ctx.stroke()
        ctx.restore()
      })
    }
    if (this._thresholds.length > 0) {
      const warn = cssVar('--warn', '#f5a524')
      drawHooks.push((u) => this._drawThresholds(u, warn))
    }

    const axis = {
      stroke: axisColor,
      grid: { stroke: gridColor, width: 1, dash: [3, 4] },
      ticks: { show: false },
      font: '12px "IBM Plex Sans", sans-serif',
    }
    const opts = {
      width,
      height,
      legend: { show: false },
      cursor: {
        y: false,
        drag: { x: true, y: false },
        sync: { key: 'vyview-charts' },
        points: {
          // Provider dots are already markers; only the curves get a cursor dot.
          size: (_u, si) => (this._markers[si - 1] ? 0 : 9),
          width: 2,
          stroke: () => surface,
          fill: (_u, si) => this._colors[si - 1],
        },
      },
      scales: msScale ? { x: { time: true }, y: yScale, ms: msScale } : { x: { time: true }, y: yScale },
      axes: [
        { ...axis },
        {
          ...axis,
          size: 52,
          splits: isSpeed ? () => niceSplits(this._bwTop / 1.12, 4) : undefined,
          values: (_u, splits) => splits.map((v) => formatAxisTick(v, unit)),
        },
        ...(isSpeed
          ? [{
            ...axis,
            scale: 'ms',
            side: 1,
            size: 48,
            grid: { show: false },
            splits: () => niceSplits(this._msTop / 1.15, 2),
            values: (_u, splits) => splits.map((v) => formatAxisTick(v, 'ms')),
          }]
          : []),
      ],
      series: seriesOpts,
      hooks: {
        draw: drawHooks,
        setSelect: [
          (u) => {
            if (u.select.width > 2) {
              this._zoomed = true
              this._resetBtn.hidden = false
            }
          },
        ],
        setCursor: [(u) => this._updateTip(u)],
      },
    }

    this._uplot = new uPlot(opts, this._data, host)
    this._tip = document.createElement('div')
    this._tip.className = 'vy-chart-tip mono'
    this._tip.hidden = true
    this._uplot.over.append(this._tip)
    this._updateStats()

    this._resizeObs = new ResizeObserver((entries) => {
      for (const entry of entries) {
        const w = Math.floor(entry.contentRect.width)
        if (w > 100 && this._uplot) {
          this._uplot.setSize({ width: w, height })
        }
      }
    })
    this._resizeObs.observe(host)
  }

  _dash(i) {
    const dash = this._smeta && this._smeta[i].dash
    return Array.isArray(dash) ? dash : seriesDash(this._labels[i], i)
  }

  _swatch(i) {
    const m = this._smeta[i]
    if (m.style === 'markers') return this._markerSwatch(i)
    const swatch = document.createElementNS('http://www.w3.org/2000/svg', 'svg')
    swatch.setAttribute('class', 'vy-ro-dot')
    swatch.setAttribute('viewBox', '0 0 24 12')
    swatch.setAttribute('aria-hidden', 'true')
    const line = document.createElementNS('http://www.w3.org/2000/svg', 'path')
    line.setAttribute('d', 'M0 6H24')
    line.setAttribute('stroke', this._colors[i])
    line.setAttribute('stroke-width', '3')
    line.setAttribute('stroke-dasharray', this._dash(i).join(' ') || 'none')
    swatch.append(line)
    return swatch
  }

  // _markerSwatch draws the provider's dot shape on a tiny canvas.
  _markerSwatch(i) {
    const m = this._smeta[i]
    const c = document.createElement('canvas')
    const dpr = window.devicePixelRatio || 1
    c.className = 'vy-ro-dot vy-ro-mark'
    c.width = 14 * dpr
    c.height = 14 * dpr
    c.setAttribute('aria-hidden', 'true')
    const ctx = c.getContext('2d')
    if (ctx) {
      drawMarker(ctx, m.shape, 7 * dpr, 7 * dpr, 4.5 * dpr, this._colors[i], cssVar('--surface', '#111a2e'), m.hollow, dpr)
    }
    return c
  }

  // _drawLanes labels the bandwidth and latency lanes of a speed chart.
  _drawLanes(u) {
    const ctx = u.ctx
    const dpr = window.devicePixelRatio || 1
    const { left, top, width, height } = u.bbox
    const y0 = Math.round(u.valToPos(0, 'y', true)) + 0.5
    const msTop = Math.round(top + height * (1 - SPEED_MS_LANE)) + 0.5
    ctx.save()
    ctx.strokeStyle = cssVar('--border-strong', '#475569')
    ctx.lineWidth = dpr
    for (const y of [y0, top + height - 0.5]) {
      ctx.beginPath()
      ctx.moveTo(left, y)
      ctx.lineTo(left + width, y)
      ctx.stroke()
    }
    ctx.strokeStyle = cssVar('--chart-grid', '#22304d')
    ctx.setLineDash([3 * dpr, 4 * dpr])
    ctx.beginPath()
    ctx.moveTo(left, msTop)
    ctx.lineTo(left + width, msTop)
    ctx.stroke()
    ctx.setLineDash([])
    ctx.fillStyle = cssVar('--chart-axis', '#93a1b8')
    ctx.font = `600 ${10 * dpr}px "IBM Plex Sans", sans-serif`
    ctx.textAlign = 'left'
    ctx.textBaseline = 'top'
    ctx.fillText('BANDWIDTH', left + 6 * dpr, top + 4 * dpr)
    ctx.fillText('LATENCY', left + 6 * dpr, msTop + 4 * dpr)
    ctx.restore()
  }

  // _drawMarkers paints every provider reading at its test time.
  _drawMarkers(u, surface) {
    const ctx = u.ctx
    const dpr = window.devicePixelRatio || 1
    const ts = this._data[0]
    const { left, top, width, height } = u.bbox
    ctx.save()
    ctx.setLineDash([])
    ctx.beginPath()
    ctx.rect(left - 6 * dpr, top - 6 * dpr, width + 12 * dpr, height + 12 * dpr)
    ctx.clip()
    for (let i = 0; i < this._markers.length; i++) {
      if (!this._markers[i] || u.series[i + 1].show === false) continue
      const m = this._smeta[i]
      const col = this._data[i + 1]
      for (let k = 0; k < col.length; k++) {
        if (col[k] == null) continue
        const x = u.valToPos(ts[k], 'x', true)
        if (x < left || x > left + width) continue
        drawMarker(ctx, m.shape, x, u.valToPos(col[k], m.scale || 'y', true), 4 * dpr, this._colors[i], surface, m.hollow, dpr)
      }
    }
    ctx.restore()
  }

  // _gradient fades an area from the line toward the zero baseline.
  _gradient(u, color, negative) {
    const { top, height } = u.bbox
    const y0 = Math.min(Math.max(u.valToPos(0, 'y', true), top), top + height)
    const g = negative ? u.ctx.createLinearGradient(0, top + height, 0, y0) : u.ctx.createLinearGradient(0, top, 0, y0)
    g.addColorStop(0, hexToRgba(color, 0.32))
    g.addColorStop(1, hexToRgba(color, 0.02))
    return g
  }

  _drawThresholds(u, color) {
    const ctx = u.ctx
    const { left, top, width } = u.bbox
    const dpr = window.devicePixelRatio || 1
    ctx.save()
    for (const t of this._thresholds) {
      const y = Math.round(u.valToPos(t.value, 'y', true)) + 0.5
      if (y < top || y > top + u.bbox.height) continue
      ctx.fillStyle = hexToRgba(color, 0.07)
      ctx.fillRect(left, top, width, y - top)
      ctx.strokeStyle = color
      ctx.lineWidth = dpr
      ctx.setLineDash([5 * dpr, 4 * dpr])
      ctx.beginPath()
      ctx.moveTo(left, y)
      ctx.lineTo(left + width, y)
      ctx.stroke()
      ctx.setLineDash([])
      ctx.fillStyle = color
      ctx.font = `${11 * dpr}px "IBM Plex Mono", monospace`
      ctx.textAlign = 'right'
      ctx.textBaseline = 'top'
      ctx.fillText(`${t.label ? `${t.label} ` : ''}${formatUnit(t.value, this._unit)}`, left + width - 4 * dpr, y + 3 * dpr)
    }
    ctx.restore()
  }

  _span() {
    const ts = this._data[0]
    return ts.length > 1 ? ts[ts.length - 1] - ts[0] : 0
  }

  // _updateStats shows each headline series' latest reading and its peak in view.
  _updateStats() {
    if (!this._statEls || !this._data) return
    const ts = this._data[0]
    const span = this._span()
    this._statSeries.forEach((si, k) => {
      const el = this._statEls[k]
      const col = this._data[si + 1]
      let last = null
      let peak = null
      let peakAt = 0
      for (let i = 0; i < col.length; i++) {
        const v = col[i]
        if (v == null) continue
        last = Math.abs(v)
        if (peak == null || Math.abs(v) > peak) {
          peak = Math.abs(v)
          peakAt = ts[i]
        }
      }
      const unit = this._units[si]
      const [num, u] = unitParts(last, unit)
      el.num.textContent = num
      el.u.textContent = u
      if (this._isSpeed) {
        el.note.textContent = last == null ? (this._meta.emptyText || 'No tests yet') : this._bestNote(si)
        return
      }
      let note = last == null ? (this._meta.emptyText || 'Waiting for samples') : `peak ${formatUnit(peak, unit)} at ${formatTime(peakAt, span)}`
      if (k === 0 && this._thresholds.length > 0) {
        note += ` · ${this._thresholds[0].label || 'threshold'} ${formatUnit(this._thresholds[0].value, this._unit)}`
      }
      el.note.textContent = note
    })
  }

  // _bestNote names the best single provider reading in view for a headline
  // series: the fastest rate, or the lowest latency.
  _bestNote(si) {
    const field = this._labels[si].split(' ')[0].toLowerCase()
    const unit = this._units[si]
    const lower = unit === 'ms'
    let best = null
    for (let i = 0; i < this._labels.length; i++) {
      if (!this._markers[i] || !this._labels[i].endsWith(` ${field}`)) continue
      const col = this._data[i + 1]
      for (let k = 0; k < col.length; k++) {
        const v = col[k]
        if (v != null && (best == null || (lower ? v < best.v : v > best.v))) best = { v, i, k }
      }
    }
    if (!best) return 'mean of the last 24 h'
    return `best ${formatUnit(best.v, unit)} · ${this._smeta[best.i].legend}`
  }

  // _updateTip follows the crosshair with the time and every series' value.
  _updateTip(u) {
    const tip = this._tip
    if (!tip) return
    const idx = u.cursor.idx
    if (idx == null || u.cursor.left == null || u.cursor.left < 0 || !this._data[0].length) {
      tip.hidden = true
      return
    }
    const rows = []
    for (let s = 1; s < this._data.length; s++) {
      const v = this._data[s][idx]
      if (v != null) rows.push({ s: s - 1, v: Math.abs(v) })
    }
    if (!this._fixedOrder) rows.sort((a, b) => b.v - a.v)
    const time = document.createElement('div')
    time.className = 'vy-tip-time'
    time.textContent = formatTime(this._data[0][idx], this._span())
    const lines = rows.slice(0, 8).map((r) => {
      const line = document.createElement('div')
      line.className = 'vy-tip-row'
      const value = document.createElement('strong')
      value.textContent = formatUnit(r.v, this._units[r.s])
      line.append(this._swatch(r.s), `${this._labels[r.s]}: `, value)
      return line
    })
    if (rows.length > 8) {
      const more = document.createElement('div')
      more.className = 'vy-tip-time'
      more.textContent = `+${rows.length - 8} more`
      lines.push(more)
    }
    tip.replaceChildren(time, ...lines)
    tip.hidden = false
    const w = u.over.clientWidth
    const h = u.over.clientHeight
    const gap = 14
    const x = u.cursor.left + gap + tip.offsetWidth > w ? u.cursor.left - gap - tip.offsetWidth : u.cursor.left + gap
    const y = Math.min(Math.max((u.cursor.top ?? h / 2) - tip.offsetHeight / 2, 0), Math.max(h - tip.offsetHeight, 0))
    tip.style.transform = `translate(${Math.round(Math.max(x, 0))}px, ${Math.round(y)}px)`
  }

  _handleTick(tick) {
    if (!tick || !tick.metrics || !this._uplot || !this._data || !this._meta) return
    const metric = this.dataset.metric
    const vals = tick.metrics[metric]
    if (!Array.isArray(vals) || vals.length === 0) return

    const ts = Number(tick.ts)
    if (!Number.isFinite(ts)) return

    const tsArr = this._data[0]
    if (tsArr.length > 0 && ts <= tsArr[tsArr.length - 1]) return

    const mode = this._meta.mode || this.dataset.mode || 'line'
    const isBtop = mode === 'btop' || mode === 'mirrored'
    tsArr.push(ts)
    for (let s = 1; s < this._data.length; s++) {
      let v = s - 1 < vals.length ? vals[s - 1] : null
      if (v != null && isBtop && s === 2) {
        v = -Math.abs(v)
      }
      this._data[s].push(v)
    }

    // Keep sliding window bounded in live mode (and cap historical arrays).
    const range = this.dataset.range || 'live'
    const windowSec = this._meta.windowSec || 300
    if (range === 'live') {
      const cutoff = ts - windowSec
      while (tsArr.length > 2 && tsArr[0] < cutoff) {
        tsArr.shift()
        for (let s = 1; s < this._data.length; s++) this._data[s].shift()
      }
    } else if (tsArr.length > 1200) {
      tsArr.shift()
      for (let s = 1; s < this._data.length; s++) this._data[s].shift()
    }

    if (!this._zoomed) {
      this._uplot.setData(this._data, true)
    }
    this._updateStats()
  }
}

if (!customElements.get('vy-chart')) {
  customElements.define('vy-chart', VyChart)
}
