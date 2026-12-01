import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import {
  Button as FButton, Dialog as FDialog, DialogBody, DialogContent, DialogSurface,
  DialogTitle, Field as FField, Input as FInput, Select as FSelect, Tab, TabList, ToggleButton,
} from '@fluentui/react-components'
import { DismissRegular } from '@fluentui/react-icons'

export function Card({ children, className = '', onClick }: { children: ReactNode; className?: string; onClick?: () => void }) {
  return <section className={`card ${className}`} onClick={onClick}>{children}</section>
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

export function Input(props: React.InputHTMLAttributes<HTMLInputElement>) {
  return <FInput {...(props as any)} className={props.className} />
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
        <ToggleButton key={o.value} size="small" checked={value === o.value} style={{ minHeight: 44 }} onClick={() => onChange(o.value)}>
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

export function Dialog({ open, onClose, title, children, wide = false }: {
  open: boolean
  onClose: () => void
  title: string
  children: ReactNode
  wide?: boolean
}) {
  return (
    <FDialog open={open} onOpenChange={(_, d) => { if (!d.open) onClose() }}>
      <DialogSurface style={wide ? { maxWidth: 760 } : undefined}>
        <DialogBody>
          <DialogTitle action={<FButton appearance="subtle" icon={<DismissRegular />} aria-label="閉じる" style={{ minWidth: 44, minHeight: 44 }} onClick={onClose} />}>{title}</DialogTitle>
          <DialogContent>{children}</DialogContent>
        </DialogBody>
      </DialogSurface>
    </FDialog>
  )
}

export function useResource<T>(loader: () => Promise<T>, deps: unknown[]): {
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
    setState({ key, data: null, loading: true, error: null })
    loaderRef.current().then((value) => {
      if (alive) setState({ key, data: value, loading: false, error: null })
    }).catch((err: unknown) => {
      if (alive) setState({ key, data: null, loading: false, error: err instanceof Error ? err.message : '取得できません' })
    })
    return () => { alive = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, tick])
  const current = state.key === key ? state : { data: null, loading: true, error: null }
  return { data: current.data, loading: current.loading, error: current.error, reload: () => setTick((n) => n + 1) }
}

export function useInterval(fn: () => void, ms: number) {
  const ref = useRef(fn)
  ref.current = fn
  useEffect(() => { const id = window.setInterval(() => ref.current(), ms); return () => window.clearInterval(id) }, [ms])
}
