import { useEffect, useId, type ButtonHTMLAttributes, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { AlertCircle, CalendarDays, Check, MapPin } from 'lucide-react'
import { boardPath } from '../app/paths'
import { formatDate, formatTime, localDay } from '../domain/dates'
import { categories, type Category } from '../domain/model'
import { ApiError, messageOf } from '../lib/api'
import { PixelTiles } from './PixelTiles'
import { usePixelDialog } from './usePixelDialog'

type ButtonVariant = 'primary' | 'secondary' | 'quiet' | 'danger'

export function Button({
  variant = 'primary', className = '', type = 'button', ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: ButtonVariant }) {
  return <button type={type} className={`button button--${variant} ${className}`} {...props} />
}

export function Notice({ children, tone = 'info' }: { children: ReactNode; tone?: 'info' | 'danger' | 'success' }) {
  const Icon = tone === 'danger' ? AlertCircle : tone === 'success' ? Check : undefined
  return <div className={`notice notice--${tone}`} role={tone === 'danger' ? 'alert' : 'status'}>
    {Icon && <Icon aria-hidden="true" size={18} />}
    <div>{children}</div>
    <PixelTiles mode="notice" />
  </div>
}

export function Loading({ label = 'Загрузка данных', kind = 'panel' }: { label?: string; kind?: 'hero' | 'panel' }) {
  return <div className={`loading loading--${kind}`} role="status" aria-label={label}>
    <div aria-hidden="true" />
    <div aria-hidden="true" />
    <div aria-hidden="true" />
    <PixelTiles mode="loading" />
  </div>
}

export function EmptyState({ title, children, action }: { title: string; children?: ReactNode; action?: ReactNode }) {
  return <section className="empty">
    <PixelTiles mode="empty" />
    <h2>{title}</h2>
    {children && <div className="muted">{children}</div>}
    {action}
  </section>
}

export function ErrorState({ error, retry }: { error: unknown; retry?: () => void }) {
  const status = error instanceof ApiError ? error.status : 0
  const title = status === 403 ? 'Доступ ограничен' : status === 404 ? 'Страница не найдена' : 'Не удалось загрузить данные'
  return <section className="empty" role="alert">
    <PixelTiles mode="empty" />
    <h2>{title}</h2>
    <p className="muted">{messageOf(error)}</p>
    {status === 403 || status === 404
      ? <Link className="button button--secondary" to={boardPath}>К афише</Link>
      : retry && <Button variant="secondary" onClick={retry}>Повторить</Button>}
  </section>
}

export function CategoryBadge({ category }: { category: Category }) {
  return <span className={`badge badge--${categories[category].color} badge--category`}>{categories[category].label}</span>
}

export function EventMeta({ date, end, location, full = false }: { date: string; end?: string; location: string; full?: boolean }) {
  const endLabel = end && (localDay(end) === localDay(date) ? formatTime(end) : `${formatDate(end)}, ${formatTime(end)}`)
  return <div className="event-meta">
    <span><CalendarDays size={17} aria-hidden="true" />
      <span><time dateTime={date}>{formatDate(date, full ? 'fullDate' : 'date')}, {formatTime(date)}</time>
        {end && <>{localDay(end) === localDay(date) ? '–' : ' – '}<time dateTime={end}>{endLabel}</time></>}
      </span>
    </span>
    <span><MapPin size={17} aria-hidden="true" />{location}</span>
  </div>
}

export function PageHeading({ title, subtitle, action }: { title: string; subtitle?: string; action?: ReactNode }) {
  return <div className="page-heading" data-pixel-entry>
    <div><h1>{title}</h1>{subtitle && <p className="muted">{subtitle}</p>}</div>
    {action}
  </div>
}

export function usePageTitle(title: string, privatePage = false) {
  useEffect(() => {
    document.title = `${title} — CampusFlow`
    const meta = document.querySelector<HTMLMetaElement>('meta[name="robots"]') ?? document.createElement('meta')
    meta.name = 'robots'
    meta.content = privatePage ? 'noindex, nofollow' : 'index, follow'
    if (!meta.isConnected) document.head.append(meta)
  }, [title, privatePage])
}

export function Field({
  id, label, error, hint, children,
}: { id: string; label: string; error?: string; hint?: string; children: ReactNode }) {
  return <div className="field">
    <label htmlFor={id}>{label}</label>
    {children}
    {hint && <div className="field-hint" id={`${id}-hint`}>{hint}</div>}
    {error && <div className="field-error" id={`${id}-error`}>{error}</div>}
  </div>
}

export function fieldAria(id: string, error?: string, hint = false) {
  return {
    'aria-invalid': error ? true : undefined,
    'aria-describedby': [hint && `${id}-hint`, error && `${id}-error`].filter(Boolean).join(' ') || undefined,
  }
}

export function focusInvalid(form: HTMLFormElement | null) {
  requestAnimationFrame(() => form?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus())
}

export function ConfirmDialog({
  title, children, onCancel, actions, busy = false, closing = false,
}: {
  title: string
  children: ReactNode
  onCancel: () => void
  actions: (close: () => void) => ReactNode
  busy?: boolean
  closing?: boolean
}) {
  const { dialogRef, close } = usePixelDialog(onCancel)
  const id = useId()
  useEffect(() => {
    if (closing) close()
  }, [closing, close])
  return <dialog className="dialog" data-pixel-dialog ref={dialogRef} aria-labelledby={id} onCancel={(event) => {
    event.preventDefault()
    if (!busy) close()
  }}>
    <h2 id={id}>{title}</h2>
    <div className="dialog-body">{children}</div>
    <div className="form-actions">{actions(close)}</div>
  </dialog>
}
