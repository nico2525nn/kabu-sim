import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import {
  Button as FButton, Dialog as FDialog, DialogBody, DialogContent, DialogSurface,
  DialogTitle, Field as FField, Input as FInput, Select as FSelect, Tab, TabList, ToggleButton,
} from '@fluentui/react-components'
import { ChevronLeftRegular, DismissRegular } from '@fluentui/react-icons'
import { Link } from 'react-router-dom'

export function Card({ children, className = '', onClick }: { children: ReactNode; className?: string; onClick?: () => void }) {
  return <section className={`card ${className}`} onClick={onClick}>{children}</section>
}

/** Page title row: optional back link, title, badges, and a command bar. */
export function PageHeader({ title, back, badges, meta, actions }: {
  title: ReactNode
  back?: { to: string; label: string; state?: unknown }
  badges?: ReactNode
  meta?: ReactNode
  actions?: ReactNode
}) {
  return (
    <header className="page-header">
      <div className="page-title">
        {back ? <Link className="page-back" to={back.to} state={back.state}><ChevronLeftRegular aria-hidden="true" />{back.label}</Link> : null}
        <div className="page-title-row"><h1>{title}</h1>{badges}</div>
        {meta ? <div className="page-meta">{meta}</div> : null}
      </div>
      {actions ? <div className="page-actions">{actions}</div> : null}
    </header>
  )
}

/** Card with a header (title, optional count/meta, trailing actions). */
export function Section({ title, meta, actions, children, className = '', flush = false, label }: {
  title: ReactNode
  meta?: ReactNode
  actions?: ReactNode
  children?: ReactNode
  className?: string
  flush?: boolean
  label?: string
}) {
  return (
    <section className={`card section ${flush ? 'flush' : ''} ${className}`} aria-label={label}>
      <div className="section-head">
        <h2>{title}</h2>
        {meta !== undefined && meta !== null ? <span className="section-meta">{meta}</span> : null}
        {actions ? <div className="section-actions">{actions}</div> : null}
      </div>
      {children}
    </section>
  )
}

/** One headline number in a KPI strip. */
export function Kpi({ label, value, sub, tone, large }: { label: string; value: ReactNode; sub?: ReactNode; tone?: string; large?: boolean }) {
  return (
    <div className={`kpi${large ? ' kpi-large' : ''}`}>
      <span className="kpi-label">{label}</span>
      <span className={`kpi-value ${tone ?? ''}`}>{value}</span>
      {sub ? <span className="kpi-sub">{sub}</span> : null}
    </div>
  )
}

export function Button({
  children, onClick, variant = 'primary', disabled, type = 'button', className = '', title,
}: {
  children: ReactNode
  onClick?: () => void
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger' | 'sell'
  disabled?: boolean
  type?: 'button' | 'submit'
  className?: string
  title?: string
}) {
  const appearance = variant === 'primary' || variant === 'danger' ? 'primary' : variant === 'ghost' ? 'subtle' : variant === 'sell' ? 'outline' : 'secondary'
  return (
    <FButton appearance={appearance} className={className} onClick={onClick} disabled={disabled} type={type} title={title}>
      {children}
    </FButton>
  )
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return <FField label={label} hint={hint}>{children}</FField>
}

/** Full-width digits, separators and spaces typed with a Japanese IME, as plain ASCII numerals. */
export function normalizeNumberText(value: string): string {
  return value
    .replace(/[０-９]/g, (c) => String.fromCharCode(c.charCodeAt(0) - 0xfee0))
    .replace(/[．。]/g, '.')
    .replace(/[－ー−‐]/g, '-')
    .replace(/[,，\s　]/g, '')
}

export function Input(props: React.InputHTMLAttributes<HTMLInputElement>) {
  const numeric = props.inputMode === 'decimal' || props.inputMode === 'numeric'
  if (!numeric || !props.onChange) return <FInput {...(props as any)} className={props.className} />
  const { onChange, onCompositionEnd } = props
  // Normalise numbers as they are typed, but never mid-composition: rewriting the value
  // under an active IME breaks it. The composition's final text is normalised on commit.
  const commit = (el: HTMLInputElement, event: React.SyntheticEvent<HTMLInputElement>) => {
    const next = normalizeNumberText(el.value)
    if (next === el.value) return false
    el.value = next
    // Callers use either (event) => event.target.value or Fluent's (event, data) => data.value.
    ;(onChange as (e: unknown, d: { value: string }) => void)({ ...event, target: el, currentTarget: el }, { value: next })
    return true
  }
  return <FInput {...(props as any)} className={props.className}
    onChange={(event: React.ChangeEvent<HTMLInputElement>, data: { value: string }) => {
      if ((event.nativeEvent as InputEvent).isComposing || !commit(event.target, event)) (onChange as (e: unknown, d: unknown) => void)(event, data)
    }}
    onCompositionEnd={(event: React.CompositionEvent<HTMLInputElement>) => {
      commit(event.currentTarget, event)
      onCompositionEnd?.(event)
    }} />
}

export function Select(props: React.SelectHTMLAttributes<HTMLSelectElement>) {
  return <FSelect {...(props as any)} className={props.className} />
}

export function Segmented<T extends string>({ value, onChange, options }: {
  value: T
  onChange: (value: T) => void
  options: Array<{ value: T; label: string }>
}) {
  return (
    <TabList selectedValue={value} onTabSelect={(_, d) => onChange(d.value as T)}>
      {options.map((o) => <Tab key={o.value} value={o.value}>{o.label}</Tab>)}
    </TabList>
  )
}

export function Chips<T extends string>({ value, onChange, options }: {
  value: T
  onChange: (value: T) => void
  options: Array<{ value: T; label: string }>
}) {
  return (
    <div className="chips">
      {options.map((o) => (
        <ToggleButton key={o.value} size="medium" appearance={value === o.value ? 'primary' : 'subtle'} checked={value === o.value} onClick={() => onChange(o.value)}>
          {o.label}
        </ToggleButton>
      ))}
    </div>
  )
}

export function Spinner({ label = '読み込み中' }: { label?: string }) {
  return <div className="spinner" role="status"><span className="spinner-dot" />{label}</div>
}
export function Empty({ children }: { children: ReactNode }) { return <div className="empty">{children}</div> }
export function ErrorNote({ children }: { children: ReactNode }) { return <div className="error-note" role="alert">{children}</div> }
export function InfoNote({ children }: { children: ReactNode }) { return <div className="info-note">{children}</div> }

export function Stat({ label, value, sub, tone }: { label: string; value: ReactNode; sub?: ReactNode; tone?: 'gain' | 'loss' | 'muted' }) {
  return (
    <div className="stat">
      <span className="stat-label">{label}</span>
      <span className={`stat-value ${tone ?? ''}`}>{value}</span>
      {sub ? <span className="stat-sub">{sub}</span> : null}
    </div>
  )
}

export function Dialog({ open, onClose, title, children, wide = false, busy = false }: {
  open: boolean
  onClose: () => void
  title: string
  children: ReactNode
  wide?: boolean
  busy?: boolean
}) {
  return (
    <FDialog open={open} onOpenChange={(_, d) => { if (!d.open && !busy) onClose() }}>
      <DialogSurface className={wide ? 'dialog-wide' : 'dialog-normal'}>
        <DialogBody>
          <DialogTitle action={<FButton appearance="subtle" icon={<DismissRegular />} aria-label="閉じる" onClick={onClose} disabled={busy} />}>{title}</DialogTitle>
          <DialogContent>{children}</DialogContent>
        </DialogBody>
      </DialogSurface>
    </FDialog>
  )
}

export function useResource<T>(loader: () => Promise<T>, deps: unknown[], refreshKey?: unknown): {
  data: T | null; loading: boolean; error: string | null; reload: () => void
} {
  // The deps key is also the request identity: data from an old account or
  // order must never be rendered or acted on under a new identity while a
  // slower request is still in flight.
  const key = deps.map((dep) => dep === null ? 'null' : dep === undefined ? 'undefined' : String(dep)).join('\u0001')
  const [state, setState] = useState<{ key: string; data: T | null; loading: boolean; error: string | null }>({
    key, data: null, loading: true, error: null,
  })
  const [tick, setTick] = useState(0)
  const loaderRef = useRef(loader)
  loaderRef.current = loader
  useEffect(() => {
    let alive = true
    setState((previous) => ({ key, data: previous.key === key ? previous.data : null, loading: true, error: null }))
    loaderRef.current().then((value) => {
      if (alive) setState({ key, data: value, loading: false, error: null })
    }).catch((err: unknown) => {
      if (alive) setState({ key, data: null, loading: false, error: err instanceof Error ? err.message : '取得できません' })
    })
    return () => { alive = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, tick, refreshKey])
  const current = state.key === key ? state : { data: null, loading: true, error: null }
  return { data: current.data, loading: current.loading, error: current.error, reload: () => setTick((n) => n + 1) }
}

export function useInterval(fn: () => void, ms: number) {
  const ref = useRef(fn)
  ref.current = fn
  useEffect(() => { const id = window.setInterval(() => ref.current(), ms); return () => window.clearInterval(id) }, [ms])
}
