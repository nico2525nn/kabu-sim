import { useMemo, useRef, useState } from 'react'
import type { BarsResult, ChartPoint, ChartPrefs, Drawing, Mode } from '../types'
import { movingAverage, niceTicks, numericBars, rsi as rsiSeries } from '../chart'
import { formatNumber, formatTime, priceBasisLabel } from '../format'
import { Button, Select, ToggleButton } from '@fluentui/react-components'
import { DismissRegular } from '@fluentui/react-icons'
import { ErrorNote, Segmented, Spinner } from './ui'

const W = 1000
const H = 470
const PAD = { left: 12, right: 72, top: 20, bottom: 24 }

type Tool = 'none' | 'horizontal' | 'trend'

export function PriceChart({
  data, prefs, mode, loading, error, range, interval, onQuery, onPrefs,
}: {
  data: BarsResult | null
  prefs: ChartPrefs
  mode: Mode
  loading: boolean
  error: string | null
  range: string
  interval: string
  onQuery: (range: string, interval: string) => void
  onPrefs: (prefs: ChartPrefs) => void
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
  const svgRef = useRef<SVGSVGElement | null>(null)

  const bars = useMemo(() => numericBars(data?.bars ?? []).slice(-160), [data])
  const closes = bars.map((b) => b.c)
  const ma = useMemo(() => new Map(maPeriods.map((p) => [p, movingAverage(closes, p)])), [closes, maPeriods.join(',')])
  const rsiValues = useMemo(() => (showRSI ? rsiSeries(closes, 14) : []), [closes, showRSI])

  const priceH = showRSI ? 260 : 330
  const volumeTop = PAD.top + priceH + 18
  const volumeH = showRSI ? 58 : 76
  const rsiTop = volumeTop + volumeH + 14
  const plotW = W - PAD.left - PAD.right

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
  const y = (price: number) => PAD.top + ((high - price) / (high - low || 1)) * priceH
  const priceAtY = (py: number) => high - ((py - PAD.top) / priceH) * (high - low)
  const pointAtEvent = (e: React.MouseEvent<SVGSVGElement>): { point: ChartPoint; index: number } | null => {
    const svg = svgRef.current
    if (!svg || !bars.length) return null
    const rect = svg.getBoundingClientRect()
    const vx = ((e.clientX - rect.left) / rect.width) * W
    const vy = ((e.clientY - rect.top) / rect.height) * H
    if (vx < PAD.left || vx > PAD.left + plotW || vy < PAD.top || vy > PAD.top + priceH) return null
    const idx = Math.max(0, Math.min(bars.length - 1, Math.round(((vx - PAD.left) / plotW) * (bars.length - 1))))
    return { point: { t: bars[idx].t, price: priceAtY(vy) }, index: idx }
  }

  const update = (patch: Partial<ChartPrefs>) => onPrefs({ ...prefs, display, ma: maPeriods, rsi: showRSI, drawings, range, interval, ...patch })
  const toggleMA = (period: number) => update({ ma: maPeriods.includes(period) ? maPeriods.filter((p) => p !== period) : [...maPeriods, period].sort((a, b) => a - b) })
  const toggleRSI = () => update({ rsi: !showRSI })
  const addDrawing = (d: Drawing) => update({ drawings: [...drawings, d] })
  const removeDrawing = (index: number) => update({ drawings: drawings.filter((_, i) => i !== index) })

  const onChartClick = (e: React.MouseEvent<SVGSVGElement>) => {
    if (tool === 'none') return
    const hit = pointAtEvent(e)
    if (!hit) return
    if (tool === 'horizontal') {
      addDrawing({ type: 'horizontal', price: hit.point.price })
      setTool('none')
    } else if (tool === 'trend') {
      if (!trendStart) setTrendStart(hit.point)
      else {
        addDrawing({ type: 'trend', points: [trendStart, hit.point] })
        setTrendStart(null)
        setTool('none')
      }
    }
  }

  const last = bars[bars.length - 1]
  const hovered = hover !== null ? bars[hover] : last
  const timeTicks = bars.length ? [0, Math.floor((bars.length - 1) / 3), Math.floor(((bars.length - 1) * 2) / 3), bars.length - 1] : []
  const yTicks = niceTicks(low, high, 5)

  return (
    <div className="chart-shell">
      <div className="chart-toolbar">
        <div className="chart-tools">
          <Segmented value={display} onChange={(v) => update({ display: v })} options={[{ value: 'line', label: 'ライン' }, { value: 'candles', label: 'ローソク' }]} />
          <ToggleButton size="small" style={{ minHeight: 44 }} checked={settingsOpen} aria-expanded={settingsOpen} aria-controls="chart-advanced" onClick={() => setSettingsOpen(!settingsOpen)}>指標・描画</ToggleButton>
          {settingsOpen ? <span id="chart-advanced" className="chart-advanced">
            {[5, 25, 75].map((p) => <ToggleButton key={p} size="small" style={{ minHeight: 44 }} checked={maPeriods.includes(p)} onClick={() => toggleMA(p)}>MA{p}</ToggleButton>)}
            <ToggleButton size="small" style={{ minHeight: 44 }} checked={showRSI} onClick={toggleRSI}>RSI</ToggleButton>
            <ToggleButton size="small" style={{ minHeight: 44 }} checked={tool === 'horizontal'} onClick={() => { setTool(tool === 'horizontal' ? 'none' : 'horizontal'); setTrendStart(null) }}>水平</ToggleButton>
            <ToggleButton size="small" style={{ minHeight: 44 }} checked={tool === 'trend'} onClick={() => { setTool(tool === 'trend' ? 'none' : 'trend'); setTrendStart(null) }}>トレンド</ToggleButton>
          </span> : null}
        </div>
        <div className="chart-tools">
          <Select size="small" className="chart-select" style={{ minHeight: 44 }} value={range} onChange={(e) => onQuery(e.target.value, interval)} aria-label="期間">
            <option value="1d">1日</option><option value="5d">5日</option><option value="1mo">1か月</option>
            <option value="3mo">3か月</option><option value="6mo">6か月</option><option value="1y">1年</option><option value="5y">5年</option>
          </Select>
          <Select size="small" className="chart-select" style={{ minHeight: 44 }} value={interval} onChange={(e) => onQuery(range, e.target.value)} aria-label="足">
            <option value="1m">1分</option><option value="5m">5分</option><option value="15m">15分</option>
            <option value="30m">30分</option><option value="60m">60分</option><option value="1d">日</option><option value="1wk">週</option>
          </Select>
        </div>
      </div>
      {loading ? <Spinner label="チャート" /> : null}
      {error ? <ErrorNote>{error}</ErrorNote> : null}
      {!loading && !bars.length && !error ? <div className="empty">ローソクがありません</div> : null}
      {bars.length ? (
        <div className="chart-frame">
          <div className="chart-legend">
            <span>{data?.currency}</span>
            <span>{priceBasisLabel(data?.priceBasis ?? '')}</span>
            {hovered ? <span>{formatTime(hovered.t)} O {formatNumber(hovered.o)} H {formatNumber(hovered.h)} L {formatNumber(hovered.l)} C {formatNumber(hovered.c)}</span> : null}
            {data?.stale ? <span className="warn">古いデータ</span> : null}
          </div>
          <svg ref={svgRef} viewBox={`0 0 ${W} ${H}`} className={`price-chart tool-${tool}`} onClick={onChartClick}
            onMouseMove={(e) => { const hit = pointAtEvent(e); setHover(hit ? hit.index : null) }}
            onMouseLeave={() => setHover(null)} role="img" aria-label="価格チャート">
            {yTicks.map((t) => (
              <g key={`y-${t}`}>
                <line x1={PAD.left} x2={PAD.left + plotW} y1={y(t)} y2={y(t)} className="grid-line" />
                <text x={PAD.left + plotW + 8} y={y(t) + 4} className="axis-text">{formatNumber(t, 1)}</text>
              </g>
            ))}
            {timeTicks.map((i) => (
              <text key={`x-${i}`} x={x(i)} y={H - 6} textAnchor={i === 0 ? 'start' : i === bars.length - 1 ? 'end' : 'middle'} className="axis-text">
                {formatTime(bars[i]?.t)}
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
              const i1 = bars.findIndex((b) => b.t === p1.t)
              const i2 = bars.findIndex((b) => b.t === p2.t)
              if (i1 < 0 || i2 < 0) return null
              return (
                <g key={`d-${i}`} className="drawing">
                  <line x1={x(i1)} y1={y(p1.price)} x2={x(i2)} y2={y(p2.price)} />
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
            <span>{tool === 'trend' && trendStart ? '2点目を選択' : tool !== 'none' ? 'チャートをクリック' : ''}</span>
          </div>
        </div>
      ) : null}
    </div>
  )
}
