import { useEffect, useMemo, useRef, useState } from 'react'
import type { BarsResult, ChartPoint, ChartPrefs, Currency, Drawing, Mode } from '../types'
import { intervalForRange, movingAverage, niceTicks, numericBars, rsi as rsiSeries, validChartInterval } from '../chart'
import { formatNumber, formatPrice, formatTime } from '../format'
import { Button, Select, ToggleButton } from '@fluentui/react-components'
import { DismissRegular, OptionsRegular } from '@fluentui/react-icons'
import { ErrorNote, Spinner } from './ui'

const PAD = { left: 8, right: 64, top: 16, bottom: 24 }
const axisDate = new Intl.DateTimeFormat('ja-JP', { month: 'numeric', day: 'numeric' })
const axisMonth = new Intl.DateTimeFormat('ja-JP', { year: '2-digit', month: 'numeric' })
const axisTime = new Intl.DateTimeFormat('ja-JP', { hour: '2-digit', minute: '2-digit' })

type Tool = 'none' | 'horizontal' | 'trend'
const intervals = [
  ['1m', '1分'], ['5m', '5分'], ['15m', '15分'], ['30m', '30分'],
  ['60m', '60分'], ['1d', '日足'], ['1wk', '週足'],
]

export function PriceChart({
  data, currency, prefs, mode, loading, error, range, interval, onQuery, onPrefs, onRetry, settingsBusy, scope,
}: {
  data: BarsResult | null
  currency: Currency
  prefs: ChartPrefs
  mode: Mode
  loading: boolean
  error: string | null
  range: string
  interval: string
  onQuery: (range: string, interval: string) => void
  onPrefs: (prefs: ChartPrefs) => void
  onRetry?: () => void
  settingsBusy?: boolean
  scope?: string
}) {
  const defaultDisplay = mode === 'EASY' ? 'line' : 'candles'
  const display = prefs.display ?? defaultDisplay
  const maPeriods = prefs.ma ?? (mode === 'FULL' ? [5, 25, 75] : [])
  const showRSI = prefs.rsi ?? false
  const drawings = prefs.drawings ?? []
  const [tool, setTool] = useState<Tool>('none')
  const [trendStart, setTrendStart] = useState<ChartPoint | null>(null)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [hover, setHover] = useState<number | null>(null)
  const [width, setWidth] = useState(320)
  const frameRef = useRef<HTMLDivElement | null>(null)
  const svgRef = useRef<SVGSVGElement | null>(null)

  useEffect(() => {
    setTool('none'); setTrendStart(null); setHover(null)
  }, [range, interval, scope])

  useEffect(() => {
    const frame = frameRef.current
    if (!frame) return
    const measure = () => setWidth(Math.max(1, Math.floor(frame.getBoundingClientRect().width)))
    measure()
    if (typeof ResizeObserver !== 'undefined') {
      const observer = new ResizeObserver(measure)
      observer.observe(frame)
      return () => observer.disconnect()
    }
    window.addEventListener('resize', measure)
    return () => window.removeEventListener('resize', measure)
  }, [])

  const bars = useMemo(() => numericBars(data?.bars ?? []), [data])
  const closes = useMemo(() => bars.map((b) => b.c), [bars])
  const ma = useMemo(() => new Map(maPeriods.map((p) => [p, movingAverage(closes, p)])), [closes, maPeriods.join(',')])
  const rsiValues = useMemo(() => (showRSI ? rsiSeries(closes, 14) : []), [closes, showRSI])

  const priceH = width < 350 ? 168 : width < 480 ? 216 : 336
  const volumeTop = PAD.top + priceH + 18
  const volumeH = width < 350 ? 33 : width < 480 ? 42 : 58
  const rsiTop = volumeTop + volumeH + 14
  const height = (showRSI ? rsiTop + 70 : volumeTop + volumeH) + PAD.bottom
  const plotW = Math.max(1, width - PAD.left - PAD.right)

  const { low, high } = useMemo(() => {
    if (!bars.length) return { low: 0, high: 1 }
    let lo = Math.min(...bars.map((b) => b.l))
    let hi = Math.max(...bars.map((b) => b.h))
    for (const series of ma.values()) for (const v of series) if (v !== null) { lo = Math.min(lo, v); hi = Math.max(hi, v) }
    const pad = (hi - lo) * 0.06 || hi * 0.02 || 1
    return { low: lo - pad, high: hi + pad }
  }, [bars, ma])

  const indicatorPath = (values: Array<number | null>) => {
    let d = ''
    let pen = false
    values.forEach((v, i) => {
      if (v === null || !Number.isFinite(v)) { pen = false; return }
      d += `${pen ? 'L' : 'M'}${x(i)},${y(v)} `
      pen = true
    })
    return d.trim()
  }
  const maxVol = Math.max(1, ...bars.map((b) => b.v))
  const x = (i: number) => PAD.left + (bars.length <= 1 ? plotW / 2 : (i / (bars.length - 1)) * plotW)
  const xAtTime = (value: string) => {
    const target = Date.parse(value)
    if (!Number.isFinite(target) || !bars.length || target < +bars[0].time || target > +bars[bars.length - 1].time) return null
    const right = bars.findIndex((bar) => +bar.time >= target)
    if (right <= 0 || +bars[right].time === target) return x(Math.max(0, right))
    const leftTime = +bars[right - 1].time
    return x(right - 1 + (target - leftTime) / (+bars[right].time - leftTime))
  }
  const y = (price: number) => PAD.top + ((high - price) / (high - low || 1)) * priceH
  const priceAtY = (py: number) => high - ((py - PAD.top) / priceH) * (high - low)
  const pointAtEvent = (e: React.MouseEvent<SVGSVGElement> | React.PointerEvent<SVGSVGElement>): { point: ChartPoint; index: number } | null => {
    const svg = svgRef.current
    if (!svg || !bars.length) return null
    const rect = svg.getBoundingClientRect()
    const vx = ((e.clientX - rect.left) / rect.width) * width
    const vy = ((e.clientY - rect.top) / rect.height) * height
    if (vx < PAD.left || vx > PAD.left + plotW || vy < PAD.top || vy > PAD.top + priceH) return null
    const idx = Math.max(0, Math.min(bars.length - 1, Math.round(((vx - PAD.left) / plotW) * (bars.length - 1))))
    return { point: { t: bars[idx].t, price: priceAtY(vy) }, index: idx }
  }

  const update = (patch: Partial<ChartPrefs>) => { if (!settingsBusy) onPrefs(patch) }
  const toggleMA = (period: number) => update({ ma: maPeriods.includes(period) ? maPeriods.filter((p) => p !== period) : [...maPeriods, period].sort((a, b) => a - b) })
  const toggleRSI = () => update({ rsi: !showRSI })
  const addDrawing = (d: Drawing) => update({ drawings: [...drawings, d] })
  const removeDrawing = (index: number) => update({ drawings: drawings.filter((_, i) => i !== index) })

  const placeDrawingPoint = (point: ChartPoint) => {
    if (tool === 'none') return
    if (tool === 'horizontal') {
      addDrawing({ type: 'horizontal', price: point.price })
      setTool('none')
    } else if (tool === 'trend') {
      if (!trendStart) setTrendStart(point)
      else {
        addDrawing({ type: 'trend', points: [trendStart, point] })
        setTrendStart(null)
        setTool('none')
      }
    }
  }

  const last = bars[bars.length - 1]
  const hovered = hover !== null ? bars[hover] : last
  const timeCount = Math.min(bars.length, Math.max(2, Math.min(5, Math.floor(plotW / 70))))
  const timeTicks = Array.from({ length: timeCount }, (_, i) => timeCount === 1 ? 0 : Math.round(i * (bars.length - 1) / (timeCount - 1)))
  const timeFormat = range === '1d' && interval.endsWith('m') ? axisTime : range === '1y' || range === '5y' ? axisMonth : axisDate
  const yTicks = niceTicks(low, high, 5)
  const tickGap = (yTicks[1] ?? high) - (yTicks[0] ?? low)
  const axisPrecision = Math.min(6, Math.max(0, Math.ceil(-Math.log10(Math.abs(tickGap) || 1))))

  return (
    <div className="chart-shell">
      <div className="chart-toolbar">
          <Select size="small" className="chart-select" value={display} aria-label="チャートの表示形式" disabled={settingsBusy}
            onChange={(event) => update({ display: event.target.value as ChartPrefs['display'] })}>
            <option value="line">ライン</option><option value="candles">ローソク</option>
          </Select>
          <Select size="small" className="chart-select" style={{ minHeight: 44 }} value={range} onChange={(e) => onQuery(e.target.value, intervalForRange(e.target.value, interval))} aria-label="期間" disabled={settingsBusy}>
            <option value="1d">1日</option><option value="5d">5日</option><option value="1mo">1か月</option>
            <option value="3mo">3か月</option><option value="6mo">6か月</option><option value="1y">1年</option><option value="5y">5年</option>
          </Select>
          <Select size="small" className="chart-select" style={{ minHeight: 44 }} value={interval} onChange={(e) => onQuery(range, e.target.value)} aria-label="足" disabled={settingsBusy}>
            {intervals.filter(([value]) => validChartInterval(range, value)).map(([value, label]) => <option value={value} key={value}>{label}</option>)}
          </Select>
          <ToggleButton appearance="subtle" icon={<OptionsRegular />} className="chart-settings" title="指標・描画"
            aria-label="指標・描画" checked={settingsOpen} aria-expanded={settingsOpen} aria-controls="chart-advanced"
            onClick={() => setSettingsOpen(!settingsOpen)} disabled={settingsBusy} />
      </div>
      {settingsOpen && !settingsBusy ? <div id="chart-advanced" className="chart-advanced">
        {[5, 25, 75].map((p) => <ToggleButton key={p} size="small" checked={maPeriods.includes(p)} onClick={() => toggleMA(p)}>MA{p}</ToggleButton>)}
        <ToggleButton size="small" checked={showRSI} onClick={toggleRSI}>RSI</ToggleButton>
        <ToggleButton size="small" checked={tool === 'horizontal'} onClick={() => { setTool(tool === 'horizontal' ? 'none' : 'horizontal'); setTrendStart(null) }}>水平</ToggleButton>
        <ToggleButton size="small" checked={tool === 'trend'} onClick={() => { setTool(tool === 'trend' ? 'none' : 'trend'); setTrendStart(null) }}>トレンド</ToggleButton>
      </div> : null}
      <div className="chart-frame" ref={frameRef}>
        {!bars.length ? <div className="chart-empty">{loading ? <Spinner label="チャート" />
          : error ? <><ErrorNote>{error}</ErrorNote>{onRetry ? <Button appearance="subtle" onClick={onRetry}>再試行</Button> : null}</>
            : <span>価格履歴がありません</span>}</div> : null}
        {bars.length ? <>
          <svg ref={svgRef} viewBox={`0 0 ${width} ${height}`} className={`price-chart tool-${tool}`}
            onClick={(event) => { const hit = pointAtEvent(event); if (hit) placeDrawingPoint(hit.point) }}
            onKeyDown={(event) => {
              const index = Math.min(hover ?? bars.length - 1, bars.length - 1)
              if (event.key === 'ArrowLeft' || event.key === 'ArrowRight' || event.key === 'Home' || event.key === 'End') {
                event.preventDefault()
                setHover(event.key === 'Home' ? 0 : event.key === 'End' ? bars.length - 1 : Math.min(bars.length - 1, Math.max(0, index + (event.key === 'ArrowLeft' ? -1 : 1))))
              } else if (event.key === 'Enter' && tool !== 'none') {
                event.preventDefault()
                placeDrawingPoint({ t: bars[index].t, price: bars[index].c })
              } else if (event.key === 'Escape' && tool !== 'none') {
                event.preventDefault()
                setTool('none')
                setTrendStart(null)
              }
            }}
            onPointerMove={(event) => { if (event.pointerType !== 'touch') setHover(pointAtEvent(event)?.index ?? null) }}
            onPointerUp={(event) => { if (event.pointerType === 'touch' && tool === 'none') setHover(pointAtEvent(event)?.index ?? null) }}
            onPointerLeave={(event) => { if (event.pointerType !== 'touch' && document.activeElement !== svgRef.current) setHover(null) }}
            tabIndex={0} role="group" aria-label="価格チャート。左右キーで足を選択、Enterで描画点を確定">
            {yTicks.map((t) => (
              <g key={`y-${t}`}>
                <line x1={PAD.left} x2={PAD.left + plotW} y1={y(t)} y2={y(t)} className="grid-line" />
                <text x={PAD.left + plotW + 8} y={y(t) + 4} className="axis-text">{formatNumber(t, axisPrecision)}</text>
              </g>
            ))}
            {timeTicks.map((i) => (
              <text key={`x-${i}`} x={x(i)} y={height - 6} textAnchor={timeTicks.length === 1 ? 'middle' : i === 0 ? 'start' : i === bars.length - 1 ? 'end' : 'middle'} className="axis-text">
                {timeFormat.format(bars[i].time)}
              </text>
            ))}
            <line x1={PAD.left} x2={PAD.left + plotW} y1={PAD.top + priceH} y2={PAD.top + priceH} className="grid-line strong" />
            {display === 'candles' ? bars.map((b, i) => {
              const up = b.c >= b.o
              const cx = x(i)
              const bodyW = Math.max(2, plotW / bars.length * 0.55)
              return (
                <g key={`c-${b.t}`} className={up ? 'candle up' : 'candle down'}>
                  <line x1={cx} x2={cx} y1={y(b.h)} y2={y(b.l)} />
                  <rect x={cx - bodyW / 2} y={Math.min(y(b.o), y(b.c))} width={bodyW} height={Math.max(1, Math.abs(y(b.o) - y(b.c)))} />
                </g>
              )
            }) : (
              <path className="price-line" d={bars.map((b, i) => `${i === 0 ? 'M' : 'L'}${x(i)},${y(b.c)}`).join(' ')} />
            )}
            {Array.from(ma.entries()).map(([period, series]) => {
              const d = indicatorPath(series)
              return d ? <path key={`ma-${period}`} className={`ma ma-${period}`} d={d} /> : null
            })}
            {drawings.map((d, i) => {
              if (d.type === 'horizontal') {
                return (
                  <g key={`d-${i}`} className="drawing">
                    <line x1={PAD.left} x2={PAD.left + plotW} y1={y(d.price)} y2={y(d.price)} />
                    <text x={PAD.left + 4} y={y(d.price) - 4} className="drawing-label">{formatNumber(d.price)}</text>
                  </g>
                )
              }
              const p1 = d.points[0], p2 = d.points[1]
              const x1 = xAtTime(p1.t)
              const x2 = xAtTime(p2.t)
              if (x1 === null || x2 === null) return null
              return (
                <g key={`d-${i}`} className="drawing">
                  <line x1={x1} y1={y(p1.price)} x2={x2} y2={y(p2.price)} />
                </g>
              )
            })}
            {hover !== null && bars[hover] ? (
              <g className="crosshair">
                <line x1={x(hover)} x2={x(hover)} y1={PAD.top} y2={PAD.top + priceH} />
              </g>
            ) : null}
            {trendStart ? <circle cx={x(bars.findIndex((b) => b.t === trendStart.t))} cy={y(trendStart.price)} r={4} className="anchor" /> : null}
            {/* Volume */}
            <text x={PAD.left} y={volumeTop - 5} className="axis-text">出来高</text>
            {bars.map((b, i) => {
              const h = (b.v / maxVol) * volumeH
              return <rect key={`v-${b.t}`} x={x(i) - Math.max(1, plotW / bars.length * 0.28)} y={volumeTop + volumeH - h}
                width={Math.max(2, plotW / bars.length * 0.56)} height={h} className="volume-bar" />
            })}
            {showRSI ? <g>
              <text x={PAD.left} y={rsiTop - 5} className="axis-text">RSI14</text>
              <line x1={PAD.left} x2={PAD.left + plotW} y1={rsiTop + 70 * 0.3} y2={rsiTop + 70 * 0.3} className="grid-line" />
              <line x1={PAD.left} x2={PAD.left + plotW} y1={rsiTop + 70 * 0.7} y2={rsiTop + 70 * 0.7} className="grid-line" />
              <path className="rsi-line" d={(() => {
                let d = ''; let pen = false
                rsiValues.forEach((v, i) => {
                  if (v === null || !Number.isFinite(v)) { pen = false; return }
                  d += `${pen ? 'L' : 'M'}${x(i)},${rsiTop + (1 - v / 100) * 70} `
                  pen = true
                })
                return d.trim()
              })()} />
            </g> : null}
            {last ? <line x1={PAD.left} x2={PAD.left + plotW} y1={y(last.c)} y2={y(last.c)} className="last-line" /> : null}
          </svg>
          <div className="chart-legend" aria-live="polite">
            {hover !== null && hovered && data ? <span>{formatTime(hovered.t)} · 終値 {formatPrice(hovered.c, currency)}
              {display === 'candles' ? ` · 始 ${formatNumber(hovered.o)} · 高 ${formatNumber(hovered.h)} · 安 ${formatNumber(hovered.l)}` : ''}</span> : null}
            {data?.stale ? <span>保存データ · {formatTime(data.fetchedAt)}</span> : null}
          </div>
          {drawings.length ? (
            <div className="drawing-list">
              {drawings.map((d, i) => (
                <Button key={`dl-${i}`} size="small" appearance="subtle" icon={<DismissRegular />} onClick={() => removeDrawing(i)}>
                  {d.type === 'horizontal' ? `水平 ${formatNumber(d.price)}` : 'トレンド'}
                </Button>
              ))}
            </div>
          ) : null}
          <div className="chart-foot">
            <span>更新 {formatTime(data?.fetchedAt)}</span>
            {tool !== 'none' ? <span>{trendStart ? '2点目を選択' : 'チャート上で選択'}</span> : null}
          </div>
        </> : null}
      </div>
    </div>
  )
}
