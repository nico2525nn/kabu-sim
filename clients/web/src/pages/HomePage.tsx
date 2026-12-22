import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import type { KeyboardEvent, MouseEvent } from 'react'
import {
  Button, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle,
  Field, Input, Select, Spinner, Tab, TabList, makeStyles, tokens,
} from '@fluentui/react-components'
import { AddRegular } from '@fluentui/react-icons'
import { accounts as accountsApi, commandRejected, newIdempotencyKey, portfolio } from '../api'
import { changeClass, formatMoney, formatPercent, modeLabel } from '../format'
import { useApp } from '../state'
import { ErrorNote, Kpi, PageHeader, Section } from '../components/ui'
import { HomeNotifications, HomeWatchlist } from './HomePanels'
import { readView, viewKey, writeView } from '../viewStorage'
import type { Currency, Mode, PortfolioAnalytics, PortfolioRange } from '../types'

const tabs = [
  { value: 'history', label: '推移' },
  { value: 'allocation', label: '構成' },
  { value: 'activity', label: '取引' },
] as const

const ranges = [
  { value: '1m', label: '過去1か月' },
  { value: '3m', label: '過去3か月' },
  { value: '1y', label: '過去1年' },
] as const

type AnalysisTab = typeof tabs[number]['value']
type HomeView = { tab: AnalysisTab; range: PortfolioRange }
const homeViewDefault: HomeView = { tab: 'history', range: '3m' }

const useStyles = makeStyles({
  summary: { padding: '4px 0 12px' },
  totalLabel: { margin: '0 0 4px', fontSize: '14px', fontWeight: 600, lineHeight: '20px', color: tokens.colorNeutralForeground2 },
  total: { display: 'block', fontSize: 'clamp(32px, 7vw, 44px)', lineHeight: 1.12, fontWeight: 600, fontVariantNumeric: 'tabular-nums', overflowWrap: 'anywhere' },
  meta: { display: 'flex', gap: '16px', marginTop: '6px', fontSize: '13px', lineHeight: '18px', color: tokens.colorNeutralForeground2, flexWrap: 'wrap', overflowWrap: 'anywhere' },
  // Daily order: total, then the accounts (the usual next step), then the
  // analysis. Wide screens keep the chart in the wide column on the left and
  // the accounts beside it; both panels start on the same line.
  workspace: {
    display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gridTemplateAreas: '"accounts" "analysis"', gap: '16px', alignItems: 'start',
    '@media (min-width: 1000px)': { gridTemplateColumns: 'minmax(0, 1fr) minmax(256px, 320px)', gridTemplateAreas: '"analysis accounts"', gap: '24px' },
  },
  analysis: {
    gridArea: 'analysis',
    border: `1px solid ${tokens.colorNeutralStroke2}`, borderRadius: tokens.borderRadiusLarge,
    backgroundColor: tokens.colorNeutralBackground1, padding: '8px 12px 10px', minWidth: 0,
  },
  analysisHead: { display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: '8px', flexWrap: 'wrap' },
  chart: { display: 'flex', flexDirection: 'column', marginTop: '8px' },
  emptyChart: { minHeight: '150px', display: 'grid', placeItems: 'center', color: tokens.colorNeutralForeground3, fontSize: '13px', textAlign: 'center' },
  legend: { display: 'flex', flexWrap: 'wrap', gap: '16px', fontSize: '12px', lineHeight: '18px', color: tokens.colorNeutralForeground2 },
  legendItem: { display: 'inline-flex', alignItems: 'center', gap: '6px', whiteSpace: 'nowrap', fontVariantNumeric: 'tabular-nums' },
  plotRow: { display: 'flex', gap: '8px', height: 'clamp(144px, 21vw, 218px)', marginTop: '6px' },
  yAxis: { width: '48px', textAlign: 'right', display: 'flex', flexDirection: 'column', justifyContent: 'space-between', fontSize: '12px', lineHeight: '12px', color: tokens.colorNeutralForeground2, fontVariantNumeric: 'tabular-nums', overflowWrap: 'anywhere' },
  plot: { position: 'relative', flex: 1, minWidth: 0 },
  svg: { position: 'absolute', inset: 0, display: 'block', width: '100%', height: '100%', overflow: 'visible' },
  point: { position: 'absolute', width: '8px', height: '8px', marginLeft: '-4px', marginTop: '-4px', borderRadius: '50%', boxSizing: 'border-box' },
  xAxis: { display: 'flex', justifyContent: 'space-between', marginLeft: '56px', marginTop: '4px', fontSize: '12px', lineHeight: '14px', color: tokens.colorNeutralForeground2, fontVariantNumeric: 'tabular-nums' },
  note: { marginTop: '4px', fontSize: '11px', lineHeight: '15px', color: tokens.colorNeutralForeground3 },
  prefsError: { marginTop: '4px', fontSize: '11px', lineHeight: '15px', color: tokens.colorPaletteRedForeground1 },
  allocation: { display: 'flex', flexDirection: 'column', gap: '6px', marginTop: '10px' },
  allocationRow: { display: 'grid', gridTemplateColumns: '56px minmax(0, 1fr) 98px', gap: '10px', alignItems: 'center', fontSize: '12px', lineHeight: '18px' },
  allocationLabel: { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  allocationTrack: { position: 'relative', height: '20px', backgroundColor: tokens.colorNeutralBackground3, borderRadius: '3px', overflow: 'hidden' },
  allocationAxis: { position: 'absolute', top: 0, bottom: 0, width: '1px', backgroundColor: tokens.colorNeutralForeground3, zIndex: 1 },
  allocationBar: { position: 'absolute', top: '2px', bottom: '2px', borderRadius: '2px' },
  allocationAmount: { textAlign: 'right', fontVariantNumeric: 'tabular-nums', overflowWrap: 'anywhere' },
  activityLegend: { display: 'flex', flexWrap: 'wrap', gap: '16px', fontSize: '12px', lineHeight: '18px', color: tokens.colorNeutralForeground2 },
  activityChart: { display: 'flex', flex: 1, minHeight: '132px', marginTop: '6px', gap: '8px' },
  activityY: { width: '28px', display: 'flex', flexDirection: 'column', justifyContent: 'space-between', fontSize: '11px', lineHeight: '12px', color: tokens.colorNeutralForeground3, fontVariantNumeric: 'tabular-nums' },
  activityPlot: { position: 'relative', flex: 1, minWidth: 0, borderBottom: `1px solid ${tokens.colorNeutralStroke2}` },
  activityGrid: { position: 'absolute', inset: 0, display: 'flex', flexDirection: 'column', justifyContent: 'space-between', pointerEvents: 'none' },
  activityGridLine: { borderTop: `1px solid ${tokens.colorNeutralStroke3}` },
  activityDays: { position: 'absolute', inset: 0 },
  activityDay: { position: 'absolute', bottom: 0, height: '100%', display: 'flex', alignItems: 'flex-end', gap: 0 },
  buyBar: { flex: '1 1 50%', minWidth: 0, boxSizing: 'border-box', backgroundColor: tokens.colorBrandBackground },
  sellBar: { flex: '1 1 50%', minWidth: 0, boxSizing: 'border-box', border: `1px solid ${tokens.colorNeutralForeground3}`, backgroundImage: `repeating-linear-gradient(0deg, ${tokens.colorNeutralForeground3} 0 1px, transparent 1px 3px)` },
  accounts: {
    gridArea: 'accounts', display: 'flex', flexDirection: 'column', minWidth: 0,
    border: `1px solid ${tokens.colorNeutralStroke2}`, borderRadius: tokens.borderRadiusLarge,
    backgroundColor: tokens.colorNeutralBackground1, padding: '8px 16px 4px',
  },
  accountsHead: { display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: '12px', minHeight: '44px', borderBottom: `1px solid ${tokens.colorNeutralStroke2}` },
  accountsTitle: { margin: 0, fontSize: '16px', lineHeight: '24px', fontWeight: 600 },
  // The trailing edge of the add button lines up with the amounts and chevrons.
  addAccount: { minHeight: '44px', minWidth: 0, paddingInline: '4px', marginInlineEnd: '-4px' },
  row: {
    display: 'grid', gridTemplateColumns: 'minmax(0,1fr) minmax(0,auto) 16px', columnGap: '12px', alignItems: 'center',
    width: '100%', minHeight: '64px', padding: '10px 0', border: 0, borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
    background: 'transparent', color: 'inherit', textAlign: 'left', cursor: 'pointer', minWidth: 0,
    ':last-child': { borderBottom: 0 },
    ':hover': { backgroundColor: tokens.colorNeutralBackground1Hover },
    '@media (max-width: 320px)': { gridTemplateColumns: 'minmax(0,1fr) 16px', rowGap: '8px' },
  },
  chevron: {
    fontSize: '16px', color: tokens.colorNeutralForeground3, justifySelf: 'end',
    '@media (max-width: 320px)': { gridColumn: 2, gridRow: '1 / span 2' },
  },
  name: { display: 'block', fontSize: '15px', fontWeight: 600, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', minWidth: 0 },
  amount: { display: 'block', fontSize: '15px', fontWeight: 600, fontVariantNumeric: 'tabular-nums', textAlign: 'right', overflowWrap: 'anywhere' },
  sub: { display: 'flex', gap: '12px', marginTop: '4px', fontSize: '12px', lineHeight: '16px', color: tokens.colorNeutralForeground3, flexWrap: 'wrap', overflowWrap: 'anywhere' },
  value: { textAlign: 'right', fontVariantNumeric: 'tabular-nums', minWidth: 0, '@media (max-width: 320px)': { textAlign: 'left' } },
  form: { display: 'flex', flexDirection: 'column', gap: '12px' },
})

function jpyAmount(value: string | number): string {
  const n = Number(value)
  if (!Number.isFinite(n)) return '—'
  return `${n < 0 ? '-' : ''}${formatMoney(Math.abs(n), 'JPY')}`
}

function signedJpy(value: string | number): string {
  const n = Number(value)
  if (!Number.isFinite(n)) return '—'
  return `${n > 0 ? '+' : n < 0 ? '-' : ''}${formatMoney(Math.abs(n), 'JPY')}`
}

function compactJpy(value: number, digits = 0): string {
  const sign = value < 0 ? '-' : ''
  const n = Math.abs(value)
  if (n >= 100_000_000) return `${sign}${(n / 100_000_000).toFixed(1)}億`
  if (n >= 10_000) return `${sign}${(n / 10_000).toFixed(digits)}万`
  return `${sign}${Math.round(n)}`
}

function dateKey(date: string): number {
  const parsed = Date.parse(`${date.slice(0, 10)}T00:00:00+09:00`)
  return Number.isFinite(parsed) ? parsed : 0
}

function dateLabel(date: string): string {
  const raw = date.slice(0, 10)
  return raw.length >= 10 ? raw.slice(5).replace('-', '/') : raw
}

function midpointLabel(first: number, last: number): string {
  return new Intl.DateTimeFormat('ja-JP', {
    timeZone: 'Asia/Tokyo', month: '2-digit', day: '2-digit',
  }).format(new Date(first + (last - first) / 2))
}

const DAY_MS = 86_400_000

function chartWindow(data: PortfolioAnalytics, range: PortfolioRange) {
  const dates = [...data.history, ...data.activity].map((point) => dateKey(point.date))
  const now = Date.parse(data.asOf)
  const tokyoOffset = 9 * 3600 * 1000
  const today = Number.isFinite(now) ? Math.floor((now + tokyoOffset) / DAY_MS) * DAY_MS - tokyoOffset : Math.max(...dates)
  const days = range === '1y' ? 365 : range === '3m' ? 90 : 30
  return { first: Math.min(...dates, today - (days - 1) * DAY_MS), last: Math.max(...dates, today) }
}

const dateAt = (timestamp: number) => midpointLabel(timestamp, timestamp)

function useChartReading(positions: number[]) {
  const [index, setIndex] = useState<number | null>(null)
  const selection = index === null ? null : Math.min(index, positions.length - 1)
  const onClick = (event: MouseEvent<HTMLDivElement>) => {
    const bounds = event.currentTarget.getBoundingClientRect()
    const x = (event.clientX - bounds.left) / Math.max(bounds.width, 1) * 100
    setIndex(positions.reduce((nearest, position, at) => Math.abs(position - x) < Math.abs(positions[nearest] - x) ? at : nearest, 0))
  }
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'Escape') { setIndex(null); return }
    if (!['Home', 'End', 'ArrowLeft', 'ArrowRight', 'Enter'].includes(event.key)) return
    event.preventDefault()
    const current = selection ?? positions.length - 1
    setIndex(event.key === 'Home' ? 0 : event.key === 'End' ? positions.length - 1
      : Math.min(positions.length - 1, Math.max(0, current + (event.key === 'ArrowLeft' ? -1 : event.key === 'ArrowRight' ? 1 : 0))))
  }
  return { selection, handlers: { tabIndex: 0, onClick, onKeyDown } }
}

function HistoryChart({ data }: { data: PortfolioAnalytics }) {
  const s = useStyles()
  const points = data.history
  const assets = points.map((p) => Number(p.totalAssetsJpy))
  const funding = points.map((p) => Number(p.fundingJpy))
  const all = [...assets, ...funding].filter(Number.isFinite)
  const rawLow = Math.min(...all)
  const rawHigh = Math.max(...all)
  const padding = rawLow === rawHigh ? Math.max(Math.abs(rawHigh) * 0.05, 1) : (rawHigh - rawLow) * 0.06
  const low = rawLow - padding
  const high = rawHigh + padding
  const span = high - low || 1
  const times = points.map((p) => dateKey(p.date))
  const first = Math.min(...times)
  const last = Math.max(...times)
  const timeSpan = last - first
  const x = (index: number) => timeSpan > 0 ? ((times[index] - first) / timeSpan) * 100 : 50
  const y = (value: number) => 100 - ((value - low) / span) * 100
  const { selection, handlers } = useChartReading(times.map((_, i) => x(i)))
  if (!points.length) return <div className={s.emptyChart}>記録がありません</div>
  const selected = selection === null ? null : points[selection]
  const hasEstimate = points.some((point) => point.quality === 'ESTIMATE')
  const series = [
    { key: 'assets', values: assets, color: tokens.colorBrandForeground1 },
    { key: 'funding', values: funding, color: tokens.colorPalettePurpleForeground2 },
  ]
  const firstLabel = dateAt(first)
  const lastLabel = dateAt(last)
  const middleLabel = midpointLabel(first, last)
  const showMiddle = middleLabel !== null && middleLabel !== firstLabel && middleLabel !== lastLabel
  // Close values ("580万" twice) get one more digit so the axis still reads as a range.
  const axisDigits = [0, 1, 2].find((d) => compactJpy(high, d) !== compactJpy(low, d)) ?? 2

  return (
    <div className={s.chart}>
      <div className={s.legend} aria-live="polite">
        {selected ? <span className={s.legendItem}>{dateLabel(selected.date)} · 総資産 {formatMoney(selected.totalAssetsJpy, 'JPY')} · 元本 {formatMoney(selected.fundingJpy, 'JPY')}{selected.quality === 'ESTIMATE' ? ' · 推定' : ''}</span> : <>
        <span className={s.legendItem}><i className="series-swatch solid" style={{ borderColor: tokens.colorBrandForeground1 }} />総資産</span>
        <span className={s.legendItem}><i className="series-swatch dashed" style={{ borderColor: tokens.colorPalettePurpleForeground2 }} />元本</span>
        {hasEstimate ? <span className={s.legendItem}>○ 推定評価</span> : null}
        </>}
      </div>
      <div className={s.plotRow}>
        <div className={s.yAxis} data-axis="history-y"><span>{compactJpy(high, axisDigits)}</span><span>{compactJpy(low, axisDigits)}</span></div>
        <div className={s.plot + ' interactive-plot'} {...handlers} role="img" aria-label={`資産推移 ${points.length}件 ${firstLabel}から${lastLabel}${hasEstimate ? ' 推定評価を含む' : ''}`}>
          <svg className={s.svg} viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
            {[0, 50, 100].map((top) => <line key={top} x1="0" y1={top} x2="100" y2={top} stroke={tokens.colorNeutralStroke3} strokeWidth="1" vectorEffect="non-scaling-stroke" />)}
            {series.flatMap(({ key, values, color }) => times.slice(1).map((time, index) => {
              if (time - times[index] > DAY_MS) return null
              return (
                <line
                  key={`${key}-${index}`}
                  data-series={key}
                  x1={x(index)} y1={y(values[index])} x2={x(index + 1)} y2={y(values[index + 1])}
                  stroke={color} strokeWidth="2" strokeDasharray={key === 'funding' ? '6 4' : undefined}
                  vectorEffect="non-scaling-stroke"
                />
              )
            }))}
            {selection !== null ? <line x1={x(selection)} x2={x(selection)} y1="0" y2="100" stroke={tokens.colorBrandStroke1} strokeDasharray="3 3" vectorEffect="non-scaling-stroke" /> : null}
          </svg>
          {series.flatMap(({ key, values, color }) => points.map((point, index) => {
            const estimate = point.quality === 'ESTIMATE'
            const overlap = key === 'funding' && values[index] === assets[index]
            return (
              <span
                key={`${key}-${index}`}
                className={s.point}
                data-point={key}
                data-estimate={estimate ? 'true' : 'false'}
                style={{
                  left: `${x(index)}%`, top: `${y(values[index])}%`,
                  backgroundColor: estimate || overlap ? tokens.colorNeutralBackground1 : color,
                  border: `2px solid ${overlap ? tokens.colorBrandForeground1 : color}`,
                }}
                title={`${dateLabel(point.date)} ${estimate ? '推定評価' : '評価'} ${formatMoney(values[index], 'JPY')}`}
              />
            )
          }))}
        </div>
      </div>
      <div className={s.xAxis} data-axis="history-x" >
        {first === last ? <span style={{ marginInline: 'auto' }}>{firstLabel}</span> : <>
          <span>{firstLabel}</span>
          {showMiddle ? <span>{middleLabel}</span> : null}
          <span>{lastLabel}</span>
        </>}
      </div>
      {points.length === 1 ? <div className={s.note}>推移は記録が増えると表示</div> : null}
    </div>
  )
}

function AllocationChart({ data }: { data: PortfolioAnalytics }) {
  const s = useStyles()
  const items = data.allocation.filter((item) => item.valueJpy !== '')
  if (!items.length) return <div className={s.emptyChart}>構成データがありません</div>

  const values = items.map((item) => Number(item.valueJpy))
  const negatives = values.filter((value) => value < 0).reduce((sum, value) => sum + Math.abs(value), 0)
  const positives = values.filter((value) => value > 0).reduce((sum, value) => sum + value, 0)
  const total = negatives + positives
  const zeroPercent = total > 0 ? negatives / total * 100 : 0
  const maxPositive = Math.max(...values.filter((value) => value > 0), 0)
  const maxNegative = Math.max(...values.filter((value) => value < 0).map((value) => Math.abs(value)), 0)
  const positiveSpace = 100 - zeroPercent
  const valuePerPercent = Math.max(
    positiveSpace > 0 ? maxPositive / positiveSpace : 0,
    zeroPercent > 0 ? maxNegative / zeroPercent : 0,
    1e-9,
  )
  const patterns: Record<string, string | undefined> = {
    cash: undefined,
    spot: `repeating-linear-gradient(45deg, ${tokens.colorNeutralForegroundOnBrand}66 0 2px, transparent 2px 6px)`,
    margin: `repeating-linear-gradient(0deg, ${tokens.colorNeutralForegroundOnBrand}66 0 2px, transparent 2px 6px)`,
  }
  const colors: Record<string, string> = {
    cash: tokens.colorBrandBackground,
    spot: tokens.colorPaletteGreenBackground3,
    margin: tokens.colorPalettePurpleBackground2,
  }

  return (
    <div className={s.allocation}>
      {items.map((item, index) => {
        const value = values[index]
        const width = Math.abs(value) / valuePerPercent
        const left = value < 0 ? zeroPercent - width : zeroPercent
        return (
          <div className={s.allocationRow} key={`${item.id}-${item.label}`}>
            <span className={s.allocationLabel} title={`${item.label} ${jpyAmount(item.valueJpy)}`}>{item.label || item.id}</span>
            <div className={s.allocationTrack} role="img" aria-label={`${item.label}: ${jpyAmount(item.valueJpy)}`}>
              <span className={s.allocationAxis} style={{ left: `${zeroPercent}%` }} />
              {value !== 0 ? <span data-bar={item.id} className={s.allocationBar} style={{ left: `${left}%`, width: `${width}%`, backgroundColor: colors[item.id] ?? tokens.colorBrandBackground, backgroundImage: patterns[item.id] }} /> : null}
            </div>
            <strong className={s.allocationAmount}>{jpyAmount(item.valueJpy)}</strong>
          </div>
        )
      })}
      {negatives > 0 ? <div className={s.note}>縦線より左がマイナス</div> : null}
    </div>
  )
}

function activityGroups(data: PortfolioAnalytics, range: PortfolioRange, first: number, last: number) {
  const groups = new Map<number, { date: string; first: number; last: number; buyFills: number; sellFills: number }>()
  for (const day of data.activity) {
    const date = dateKey(day.date)
    let start = date
    let end = date
    if (range === '3m') {
      const weekday = new Date(date + 9 * 3600 * 1000).getUTCDay()
      start = date - (weekday + 6) % 7 * DAY_MS
      end = start + 6 * DAY_MS
    } else if (range === '1y') {
      const month = new Date(date + 9 * 3600 * 1000)
      start = Date.UTC(month.getUTCFullYear(), month.getUTCMonth(), 1) - 9 * 3600 * 1000
      end = Date.UTC(month.getUTCFullYear(), month.getUTCMonth() + 1, 1) - 9 * 3600 * 1000 - DAY_MS
    }
    const group = groups.get(start) ?? { date: day.date, first: Math.max(first, start), last: Math.min(last, end), buyFills: 0, sellFills: 0 }
    group.buyFills += day.buyFills
    group.sellFills += day.sellFills
    groups.set(start, group)
  }
  return [...groups.values()].sort((left, right) => left.first - right.first)
}

function ActivityChart({ data, range }: { data: PortfolioAnalytics; range: PortfolioRange }) {
  const s = useStyles()
  const { first: firstTime, last: lastTime } = chartWindow(data, range)
  const activity = activityGroups(data, range, firstTime, lastTime)
  const maxCount = Math.max(...activity.flatMap((day) => [day.buyFills, day.sellFills]), 1)
  const totalBuy = activity.reduce((sum, day) => sum + day.buyFills, 0)
  const totalSell = activity.reduce((sum, day) => sum + day.sellFills, 0)
  const firstLabel = dateAt(firstTime)
  const lastLabel = dateAt(lastTime)
  const middleLabel = midpointLabel(firstTime, lastTime)
  const showMiddle = middleLabel !== firstLabel && middleLabel !== lastLabel
  const dayCount = Math.max(Math.round((lastTime - firstTime) / DAY_MS) + 1, 1)
  const centers = activity.map((group) => (((group.first + group.last) / 2 - firstTime) / DAY_MS + 0.5) / dayCount * 100)
  const { selection, handlers } = useChartReading(centers)
  if (!activity.length) return <div className={s.emptyChart}>約定がありません</div>
  const selected = selection === null ? null : activity[selection]
  const unit = range === '1y' ? '月別' : range === '3m' ? '週別' : '日別'
  const groupLabel = (group: typeof activity[number]) => group.first === group.last
    ? dateAt(group.first) : `${dateAt(group.first)}〜${dateAt(group.last)}`
  return (
    <div className={s.chart}>
      <div className={s.activityLegend} aria-live="polite">
        {selected ? <span>{groupLabel(selected)} · 買付 {selected.buyFills}件 · 売付 {selected.sellFills}件</span> : <>
        <span className={s.legendItem}><i className="series-swatch block" style={{ backgroundColor: tokens.colorBrandBackground }} />買付 <strong>{totalBuy}件</strong></span>
        <span className={s.legendItem}><i className="series-swatch block hatched" style={{ color: tokens.colorNeutralForeground3 }} />売付 <strong>{totalSell}件</strong></span><span>{unit}</span>
        </>}
      </div>
      <div className={s.activityChart}>
        <div className={s.activityY}><span>{maxCount}</span><span>0</span></div>
        <div className={s.activityPlot + ' interactive-plot'} {...handlers} role="img" aria-label={`${unit}約定件数 買付${totalBuy}件 売付${totalSell}件`}>
          <div className={s.activityGrid} aria-hidden="true">{[0, 1, 2].map((n) => <span key={n} className={s.activityGridLine} />)}</div>
          <div className={s.activityDays}>
            {activity.map((day, index) => {
              const center = centers[index]
              const barGroupWidth = Math.min(((day.last - day.first) / DAY_MS + 1) / dayCount * 70, 12)
              return (
                <div
                  className={s.activityDay}
                  data-date={day.date}
                  key={day.date}
                  style={{ left: `${center - barGroupWidth / 2}%`, width: `${barGroupWidth}%`, opacity: selected && selected !== day ? 0.55 : 1 }}
                  title={`${groupLabel(day)} 買付${day.buyFills}件 売付${day.sellFills}件`}
                >
                  {day.buyFills ? <span className={s.buyBar} style={{ height: `${day.buyFills / maxCount * 100}%` }} /> : null}
                  {day.sellFills ? <span className={s.sellBar} style={{ height: `${day.sellFills / maxCount * 100}%` }} /> : null}
                </div>
              )
            })}
          </div>
        </div>
      </div>
      <div className={s.xAxis} data-axis="activity-x" style={{
        marginLeft: '36px', position: 'relative', display: 'block', height: '14px', whiteSpace: 'nowrap',
      }}>
        <span style={{ position: 'absolute', left: 0 }}>{firstLabel}</span>
        {showMiddle ? <span style={{ position: 'absolute', left: '50%', transform: 'translateX(-50%)' }}>{middleLabel}</span> : null}
        <span style={{ position: 'absolute', right: 0 }}>{lastLabel}</span>
      </div>
    </div>
  )
}

export function HomePage() {
  const { accounts, accountsStatus, refreshAccounts, selectAccount, booting, user, ordersRevision } = useApp()
  const navigate = useNavigate()
  const s = useStyles()
  const view = useRef<HomeView>((() => {
    const stored = readView<Partial<HomeView>>(viewKey(user?.id, 'home-analysis'), {})
    return { ...homeViewDefault, ...stored }
  })())
  const [tab, setTab] = useState<AnalysisTab>(view.current.tab)
  const [range, setRange] = useState<PortfolioRange>(view.current.range)
  const [analyticsByRange, setAnalyticsByRange] = useState<Partial<Record<PortfolioRange, PortfolioAnalytics>>>({})
  const [loadingRange, setLoadingRange] = useState<PortfolioRange | null>(null)
  const [errorByRange, setErrorByRange] = useState<Partial<Record<PortfolioRange, string>>>({})
  const [retry, setRetry] = useState(0)
  const [refreshTick, setRefreshTick] = useState(0)
  const [prefsError, setPrefsError] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)
  const [name, setName] = useState('')
  const [mode, setMode] = useState<Mode>('EASY')
  const [funds, setFunds] = useState('2000000')
  const [currency, setCurrency] = useState<Currency>('JPY')
  const [busy, setBusy] = useState(false)
  const [createError, setCreateError] = useState<string | null>(null)

  const total = accounts.reduce((sum, a) => sum + Number(a.totalAssetsJpy), 0)
  const funding = accounts.reduce((sum, a) => sum + Number(a.fundingJpy), 0)
  const pnl = total - funding
  const hasAccounts = accounts.length > 0
  const summarySignature = accounts.map((a) => [
    a.id, a.totalAssetsJpy, a.fundingJpy, a.holdingsValueJpy, a.investmentPnlJpy,
    ...a.cash.map((c) => `${c.currency}:${c.valueJpy}`),
  ].join(':')).join('|')
  const owner = user?.id ?? ''
  const lastSignature = useRef<string | null>(null)
  const lastRevision = useRef(ordersRevision)
  const lastOwner = useRef(owner)
  const analytics = analyticsByRange[range] ?? null
  const loading = loadingRange === range && !analytics
  const error = errorByRange[range] ?? null
  const refreshing = loadingRange === range && analytics !== null

  useEffect(() => {
    if (!hasAccounts) {
      setAnalyticsByRange({}); setErrorByRange({}); setLoadingRange(null)
      return
    }
    const controller = new AbortController()
    setLoadingRange(range)
    setErrorByRange((previous) => {
      const next = { ...previous }
      delete next[range]
      return next
    })
    portfolio.analytics(range, controller.signal)
      .then((result) => {
        if (controller.signal.aborted) return
        setAnalyticsByRange((previous) => ({ ...previous, [range]: result }))
        setLoadingRange(null)
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        setErrorByRange((previous) => ({ ...previous, [range]: err instanceof Error ? err.message : '分析を取得できません' }))
        setLoadingRange(null)
      })
    return () => controller.abort()
  }, [range, retry, refreshTick, hasAccounts, owner])

  // One refresh per real change of an account summary or an order revision.
  // The initial load and route re-entry do not count as a change.
  useEffect(() => {
    if (!hasAccounts) { lastSignature.current = null; return }
    if (lastSignature.current === null) { lastSignature.current = summarySignature; return }
    if (lastSignature.current !== summarySignature) {
      lastSignature.current = summarySignature
      setRefreshTick((n) => n + 1)
    }
  }, [summarySignature, hasAccounts])

  useEffect(() => {
    if (lastRevision.current === ordersRevision) return
    lastRevision.current = ordersRevision
    if (hasAccounts) setRefreshTick((n) => n + 1)
  }, [ordersRevision, hasAccounts])

  useEffect(() => {
    if (lastOwner.current === owner) return
    lastOwner.current = owner
    lastSignature.current = null
    setAnalyticsByRange({}); setErrorByRange({})
    const stored = readView<Partial<HomeView>>(viewKey(owner, 'home-analysis'), {})
    setTab(stored.tab ?? homeViewDefault.tab)
    setRange(stored.range ?? homeViewDefault.range)
  }, [owner])

  const saveView = (next: HomeView) => {
    const key = viewKey(user?.id, 'home-analysis')
    writeView(key, next)
    let persisted = false
    try {
      const raw = key ? localStorage.getItem(key) : null
      const stored = raw ? JSON.parse(raw) as Partial<HomeView> : null
      persisted = stored?.tab === next.tab && stored?.range === next.range
    } catch {
      persisted = false
    }
    setPrefsError(persisted ? null : '表示設定を保存できません')
  }

  const createAttempt = useRef<{ content: string; key: string } | null>(null)
  const create = async () => {
    setBusy(true); setCreateError(null)
    const body = { name: name.trim() || undefined, mode, initialFunds: funds, currency }
    const content = JSON.stringify(body)
    // The same input after a lost response is the same request, not a second account.
    if (createAttempt.current?.content !== content) createAttempt.current = { content, key: newIdempotencyKey() }
    try {
      const result = await accountsApi.create(body, createAttempt.current.key)
      createAttempt.current = null
      selectAccount(result.account.id); setCreating(false); setName('')
      navigate(`/accounts/${result.account.id}`)
      void refreshAccounts().catch(() => {})
    } catch (err) {
      setCreateError(err instanceof Error ? err.message : '口座を作成できません')
      // It may have been created all the same; show the current list behind the dialog.
      if (!commandRejected(err)) void refreshAccounts().catch(() => {})
    }
    finally { setBusy(false) }
  }
  if (booting || (!hasAccounts && accountsStatus === 'loading')) return <Spinner label="口座を読み込み中" />
  if (!hasAccounts && accountsStatus === 'error') {
    return <div className="page">
      <ErrorNote>口座を取得できません</ErrorNote>
      <Button appearance="subtle" onClick={() => void refreshAccounts().catch(() => undefined)}>再試行</Button>
    </div>
  }

  const holdingsValue = accounts.reduce((sum, a) => sum + Number(a.holdingsValueJpy), 0)
  const cashValue = accounts.reduce((sum, a) => sum + a.cash.reduce((c, x) => c + Number(x.valueJpy), 0), 0)
  const marginValue = accounts.reduce((sum, a) => sum + Number(a.marginEquityJpy), 0)
  const pnlPercent = funding > 0 ? pnl / funding * 100 : null
  const calls = accounts.filter((a) => a.marginCall.callStatus === 'CALL')

  return (
    <div className="page home-page">
      <PageHeader title="ホーム" meta={hasAccounts ? <span>{accounts.length}口座の合計</span> : null}
        actions={<Button appearance="subtle" icon={<AddRegular />} onClick={() => setCreating(true)}>口座を追加</Button>} />
      {calls.length ? <div className="error-note" role="alert">追証が発生しています: {calls.map((a) => a.name).join('、')}</div> : null}
      {hasAccounts && accountsStatus === 'error' ? <div className="warn-note" role="status">
        前回の資産を表示中 <Button appearance="subtle" size="small" onClick={() => void refreshAccounts().catch(() => undefined)}>再試行</Button>
      </div> : null}
      <section className="card kpi-strip home-kpis" aria-label="資産サマリー">
        <Kpi large label="総資産" value={hasAccounts ? formatMoney(total, 'JPY') : '—'} />
        {hasAccounts ? <>
        <Kpi label="運用損益" tone={changeClass(pnl)} value={hasAccounts ? signedJpy(pnl) : '—'}
          sub={hasAccounts ? `元本 ${formatMoney(funding, 'JPY')}${pnlPercent !== null ? ` · ${formatPercent(pnlPercent)}` : ''}` : undefined} />
        <Kpi label="株式評価額" value={hasAccounts ? formatMoney(holdingsValue, 'JPY') : '—'} sub={hasAccounts && total > 0 ? `構成比 ${(holdingsValue / total * 100).toFixed(1)}%` : undefined} />
        <Kpi label="現金残高" value={hasAccounts ? formatMoney(cashValue, 'JPY') : '—'} sub={hasAccounts && total > 0 ? `構成比 ${(cashValue / total * 100).toFixed(1)}%` : undefined} />
        {marginValue !== 0 ? <Kpi label="信用純資産" value={formatMoney(marginValue, 'JPY')} /> : null}
        </> : null}
      </section>
      <div className="grid grid-main-side">
        {hasAccounts ? <section className="card chart-card" aria-label="資産分析" aria-busy={loading || refreshing}>
          <div className="analysis-head">
            <TabList aria-label="分析" selectedValue={tab} onTabSelect={(_, d) => { const next = d.value as AnalysisTab; setTab(next); saveView({ tab: next, range }) }}>
              {tabs.map((item) => <Tab key={item.value} value={item.value}>{item.label}</Tab>)}
            </TabList>
            {tab !== 'allocation' ? (
              <Select aria-label="期間" value={range} onChange={(event) => { const next = event.target.value as PortfolioRange; setRange(next); saveView({ tab, range: next }) }}>
                {ranges.map((item) => <option key={item.value} value={item.value}>{item.label}</option>)}
              </Select>
            ) : null}
          </div>
          {loading ? <div className={s.emptyChart}><Spinner label="分析を読み込み中" /></div>
              : error && !analytics ? <div className={s.emptyChart}><div><div>{error}</div><Button appearance="subtle" onClick={() => setRetry((n) => n + 1)}>再試行</Button></div></div>
                : !analytics ? <div className={s.emptyChart}>分析データがありません</div>
                    : tab === 'history' ? <HistoryChart data={analytics} />
                    : tab === 'allocation' ? <AllocationChart data={analytics} />
                      : <ActivityChart data={analytics} range={range} />}
          {error && analytics ? <div className={s.note} role="status">前回の分析を表示中 <Button appearance="subtle" onClick={() => setRetry((n) => n + 1)}>再試行</Button></div> : null}
          {prefsError ? <div className={s.prefsError} role="status">{prefsError}</div> : null}
        </section> : null}
        <Section title="口座" meta={`${accounts.length}`} flush label="口座">
          <div className="table-wrap">
            <table className="data-grid account-table">
              <thead><tr><th>口座</th><th className="num">評価額</th><th className="num">損益</th></tr></thead>
              <tbody>
                {accounts.map((a) => (
                  <tr key={a.id} className="clickable" onClick={() => { selectAccount(a.id); navigate(`/accounts/${a.id}`) }}>
                    <td className="name">
                      <a className="cell-link" href={`/accounts/${a.id}`} onClick={(e) => { e.preventDefault(); e.stopPropagation(); selectAccount(a.id); navigate(`/accounts/${a.id}`) }}>
                        <span className="cell-title">{a.name}</span>
                        <span className="cell-sub">{modeLabel(a.mode)} · {a.holdingsCount}銘柄{a.marginCall.callStatus === 'CALL' ? ' · ' : ''}{a.marginCall.callStatus === 'CALL' ? <span className="danger-text">追証</span> : null}</span>
                      </a>
                    </td>
                    <td className="num"><strong>{formatMoney(a.totalAssetsJpy, 'JPY')}</strong></td>
                    <td className="num">
                      <span className={`block ${changeClass(a.investmentPnlJpy)}`}>{signedJpy(a.investmentPnlJpy)}</span>
                      <span className={`cell-sub ${changeClass(a.returnPercent)}`}>{a.returnPercent != null ? formatPercent(a.returnPercent) : '—'}</span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Section>
      </div>
      <div className="grid grid-halves">
        <HomeWatchlist />
        <HomeNotifications />
      </div>
      <Dialog open={creating} onOpenChange={(_, d) => setCreating(d.open)}>
        <DialogSurface>
          <DialogBody>
            <DialogTitle>口座を追加</DialogTitle>
            <DialogContent>
              <div className={s.form}>
                <Field label="名前"><Input value={name} onChange={(_, d) => setName(d.value)} placeholder="メイン口座" /></Field>
                <Field label="モード"><Select value={mode} onChange={(e) => setMode(e.target.value as Mode)}><option value="EASY">かんたん</option><option value="FULL">本格</option></Select></Field>
                <Field label="初期資金"><Input inputMode="decimal" value={funds} onChange={(_, d) => setFunds(d.value)} /></Field>
                <Field label="通貨"><Select value={currency} onChange={(e) => setCurrency(e.target.value as Currency)}><option value="JPY">円</option><option value="USD">USD</option></Select></Field>
                {createError ? <div className="danger-text">{createError}</div> : null}
              </div>
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={() => setCreating(false)}>閉じる</Button>
              <Button appearance="primary" onClick={() => void create()} disabled={busy}>{busy ? '作成中…' : '作成'}</Button>
            </DialogActions>
          </DialogBody>
        </DialogSurface>
      </Dialog>
    </div>
  )
}
