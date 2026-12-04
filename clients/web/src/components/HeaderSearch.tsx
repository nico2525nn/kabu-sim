import { useEffect, useId, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { SearchRegular } from '@fluentui/react-icons'
import { market as marketApi } from '../api'
import { changeClass, formatPercent, formatPrice } from '../format'
import type { SearchRow } from '../types'

function changeOf(row: SearchRow): number | null {
  const p = Number(row.quote?.price)
  const prev = Number(row.quote?.previousClose)
  return Number.isFinite(p) && Number.isFinite(prev) && p > 0 && prev > 0 ? (p / prev - 1) * 100 : null
}

// Office-style search box in the app header: type a code or company name,
// pick a match with the arrow keys, Enter opens it (or the full results).
export function HeaderSearch() {
  const navigate = useNavigate()
  const listId = useId()
  const [query, setQuery] = useState('')
  const [rows, setRows] = useState<SearchRow[]>([])
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(-1)
  const [state, setState] = useState<'idle' | 'loading' | 'error'>('idle')
  const box = useRef<HTMLDivElement | null>(null)
  const trimmed = query.trim()

  useEffect(() => {
    if (!trimmed) { setRows([]); setState('idle'); return }
    const controller = new AbortController()
    setState('loading')
    const timer = window.setTimeout(() => {
      marketApi.search(trimmed, undefined, controller.signal)
        .then((r) => { if (!controller.signal.aborted) { setRows(r.results.slice(0, 8)); setState('idle'); setActive(-1) } })
        .catch(() => { if (!controller.signal.aborted) { setRows([]); setState('error') } })
    }, 250)
    return () => { controller.abort(); window.clearTimeout(timer) }
  }, [trimmed])

  useEffect(() => {
    const close = (event: MouseEvent) => { if (!box.current?.contains(event.target as Node)) setOpen(false) }
    document.addEventListener('mousedown', close)
    return () => document.removeEventListener('mousedown', close)
  }, [])

  const go = (row?: SearchRow) => {
    setOpen(false)
    if (row) { setQuery(''); navigate(`/instruments/${encodeURIComponent(row.instrument.id)}`) }
    else if (trimmed) navigate(`/market?q=${encodeURIComponent(trimmed)}`)
  }

  return (
    <div className="hsearch" ref={box}>
      <SearchRegular className="hsearch-icon" aria-hidden="true" />
      <input
        className="hsearch-input" type="search" value={query} placeholder="銘柄コード・企業名で検索"
        aria-label="銘柄を検索" role="combobox" aria-expanded={open && Boolean(trimmed)} aria-controls={listId}
        aria-activedescendant={active >= 0 ? `${listId}-${active}` : undefined} autoComplete="off"
        onChange={(e) => { setQuery(e.target.value); setOpen(true) }}
        onFocus={() => setOpen(true)}
        onKeyDown={(e) => {
          // Enter that commits an IME conversion (e.g. とよた → トヨタ) must not navigate.
          if (e.nativeEvent.isComposing || e.keyCode === 229) return
          if (e.key === 'ArrowDown') { e.preventDefault(); setOpen(true); setActive((i) => Math.min(rows.length - 1, i + 1)) }
          else if (e.key === 'ArrowUp') { e.preventDefault(); setActive((i) => Math.max(-1, i - 1)) }
          else if (e.key === 'Enter') { e.preventDefault(); go(active >= 0 ? rows[active] : rows.length === 1 ? rows[0] : undefined) }
          else if (e.key === 'Escape') { setOpen(false); (e.target as HTMLInputElement).blur() }
        }}
      />
      {open && trimmed ? (
        <div className="hsearch-pop" id={listId} role="listbox" aria-label="検索候補">
          {rows.map((row, i) => {
            const change = changeOf(row)
            return (
              <div key={row.instrument.id} id={`${listId}-${i}`} role="option" aria-selected={i === active}
                className={`hsearch-row${i === active ? ' active' : ''}`}
                onMouseDown={(e) => { e.preventDefault(); go(row) }} onMouseEnter={() => setActive(i)}>
                <span className="hsearch-code">{row.instrument.localSymbol}</span>
                <span className="hsearch-name">{row.instrument.name}</span>
                <span className="hsearch-market">{row.instrument.market === 'JP' ? '日本' : '米国'}</span>
                <span className="hsearch-price num">{row.quote ? formatPrice(row.quote.price, row.instrument.currency) : ''}</span>
                <span className={`hsearch-change num ${changeClass(change)}`}>{change === null ? '' : formatPercent(change)}</span>
              </div>
            )
          })}
          {state === 'loading' && !rows.length ? <div className="hsearch-note">検索中…</div> : null}
          {state === 'error' ? <div className="hsearch-note">検索できません</div> : null}
          {state === 'idle' && !rows.length ? <div className="hsearch-note">該当する銘柄がありません</div> : null}
          <button type="button" className="hsearch-all" onMouseDown={(e) => { e.preventDefault(); go() }}>「{trimmed}」をマーケットで検索</button>
        </div>
      ) : null}
    </div>
  )
}
