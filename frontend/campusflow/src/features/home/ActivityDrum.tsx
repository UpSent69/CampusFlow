import { useQuery } from '@tanstack/react-query'
import { ArrowDownRight, ArrowLeft, ArrowRight, ArrowUpRight, CalendarDays, LayoutGrid, X } from 'lucide-react'
import { useCallback, useEffect, useRef, useState, type CSSProperties, type KeyboardEvent } from 'react'
import { flushSync } from 'react-dom'
import { Link } from 'react-router-dom'
import { accountPath, publicKey, useSession } from '../../app/data'
import { boardPath } from '../../app/paths'
import { BrandArtwork } from '../../components/BrandArtwork'
import { PixelTiles } from '../../components/PixelTiles'
import { usePixelDialog } from '../../components/usePixelDialog'
import { usePageTitle } from '../../components/ui'
import { formatDate, formatTime } from '../../domain/dates'
import { categories, type Cover, type PublicEvent } from '../../domain/model'
import { api } from '../../lib/api'
import { mockMode } from '../../lib/config'
import { CinemaPreview } from '../../prototypes/vektor/CinemaPreview'
import { Poster } from '../events/Poster'
import { mountDrumGlass } from './drumGlass'
import { useDrumMotion } from './useDrumMotion'
import styles from './home.module.css'

const filters = { scope: 'upcoming', sort: 'soon', page: 1, pageSize: 30 } as const
const newPosterCovers = new Set<Cover>([
  'podcast', 'chess', 'garden', 'night-photo', 'game-jam', 'fencing', 'print', 'ux', 'language', 'synth',
])
const digits = new Intl.NumberFormat('ru-RU', { minimumIntegerDigits: 2 })
const glyphs = 'АБВДЖИКЛМНПРСТФЧШЯ0123456789'

function selectGalleryEvents(events: PublicEvent[]) {
  const seen = new Set<Cover>()
  const featured: PublicEvent[] = []
  const other: PublicEvent[] = []
  for (const event of events) {
    if (seen.has(event.cover)) continue
    seen.add(event.cover)
    if (newPosterCovers.has(event.cover)) featured.push(event)
    else other.push(event)
  }
  return [...featured, ...other]
}

function indexAround(value: number, count: number) {
  return ((value % count) + count) % count
}

function cardOffset(index: number, position: number, count: number) {
  return indexAround(index - position + count / 2, count) - count / 2
}

function cardGeometry(offset: number) {
  const distance = Math.abs(offset)
  const blend = Math.min(1, Math.max(0, (distance - .35) / 2.45))
  const ease = blend * blend * (3 - 2 * blend)
  return { shift: offset, height: 1 - ease * .28, lift: -ease * 28 }
}

function eventPath(event: PublicEvent) {
  return `/events/${encodeURIComponent(event.id)}`
}

function ActivityHeader({ grid, onToggle, canToggle }: { grid: boolean; onToggle: () => void; canToggle: boolean }) {
  const { data: session } = useSession()
  return <header className={styles.header}>
    <nav className={styles.nav} aria-label="Основная навигация">
      <Link to={boardPath}>Каталог</Link>
      <Link to={`${boardPath}?view=agenda`}>По датам</Link>
      <Link to="/" className={styles.brand} aria-label="CampusFlow, афиша колледжа" aria-current="page">
        <BrandArtwork />
      </Link>
      <button type="button" className={styles.viewSwitch} aria-label="Сетка событий" aria-pressed={grid}
        disabled={!canToggle} onClick={onToggle}>
        <LayoutGrid size={12} aria-hidden="true" /> Сетка
      </button>
      <Link to={session ? accountPath[session.role] : '/login'}>{session ? 'Кабинет' : 'Войти'}</Link>
    </nav>
  </header>
}

function ActivityPreview({ event, onClose }: { event: PublicEvent; onClose: () => void }) {
  const { dialogRef, close } = usePixelDialog(onClose)

  return <dialog className={styles.dialog} data-pixel-dialog ref={dialogRef} aria-labelledby="drum-preview-title" onCancel={(event) => {
    event.preventDefault()
    close()
  }}>
    <button className={styles.close} type="button" onClick={close} autoFocus>
      Закрыть <X size={15} aria-hidden="true" />
    </button>
    <div className={styles.dialogLayout}>
      <div className={styles.dialogMedia}>
        <Poster cover={event.cover} className={styles.dialogPoster} priority sizes="(max-width: 700px) 68vw, 36vw" />
        <PixelTiles mode="drum" />
        {event.id === 'cinema' && event.cover === 'cinema' && <CinemaPreview />}
      </div>
      <div className={styles.dialogCopy}>
        <p className={styles.dialogCategory} data-category={event.category}>{categories[event.category].label}</p>
        <h2 id="drum-preview-title">{event.title}</h2>
        <p className={styles.eventFacts}><CalendarDays size={15} aria-hidden="true" />
          <time dateTime={event.startsAt}>{formatDate(event.startsAt)}, {formatTime(event.startsAt)}</time>
          <span>{event.location}</span>
        </p>
        <p className={styles.description}>{event.description}</p>
        <Link className={styles.action} to={eventPath(event)} state={{ back: '/' }}>
          {event.registrationOpen ? 'Подробнее и запись' : 'О событии'} <ArrowUpRight size={16} aria-hidden="true" />
        </Link>
      </div>
    </div>
  </dialog>
}

function DrumScene({ events, grid }: { events: PublicEvent[]; grid: boolean }) {
  const [active, setActive] = useState(0)
  const [preview, setPreview] = useState<PublicEvent | null>(null)
  const cards = useRef<(HTMLElement | null)[]>([])
  const activeIndex = useRef(0)
  const readout = useRef<HTMLDivElement>(null)
  const scramble = useRef<HTMLSpanElement>(null)
  const lastScramble = useRef(0)
  const count = events.length
  const selected = events[active] ?? events[0]

  const frame = useCallback((position: number, moving: boolean) => {
    const next = indexAround(Math.round(position), count)
    if (next !== activeIndex.current) {
      activeIndex.current = next
      setActive(next)
    }

    for (let index = 0; index < count; index += 1) {
      const card = cards.current[index]
      if (!card) continue
      const offset = cardOffset(index, position, count)
      const geometry = cardGeometry(offset)
      const distance = Math.abs(offset)
      card.style.setProperty('--shift', geometry.shift.toFixed(3))
      card.style.setProperty('--height', geometry.height.toFixed(3))
      card.style.setProperty('--lift', `${geometry.lift.toFixed(1)}px`)
      const visible = String(distance < 3.42)
      if (card.dataset.visible !== visible) card.dataset.visible = visible
      card.dataset.offset = String(Math.round(distance * 100))
    }

    if (!readout.current || !scramble.current) return
    const now = performance.now()
    if (moving && (!readout.current.dataset.moving || now - lastScramble.current > 58)) {
      const block = (length: number) => Array.from({ length }, () => glyphs[Math.floor(Math.random() * glyphs.length)]).join('')
      scramble.current.textContent = `${block(3)} ${block(4)}`
      lastScramble.current = now
    }
    if (moving) readout.current.dataset.moving = 'true'
    else delete readout.current.dataset.moving
  }, [count])

  const { stageRef, step } = useDrumMotion({ count, enabled: !grid && !preview, frame })

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (grid || count < 2 || event.altKey || event.ctrlKey || event.metaKey) return
    const delta = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0
    if (!delta) return
    event.preventDefault()
    const index = indexAround(activeIndex.current + delta, count)
    step(delta, true)
    cards.current[index]?.querySelector('button')?.focus({ preventScroll: true })
  }

  function dismiss() {
    setPreview(null)
  }

  return <>
    <div className={grid ? styles.grid : styles.stage} ref={stageRef} data-drum-stage data-grid={grid}
      role="group" aria-label={grid ? 'Сетка событий' : 'Барабан активностей'} onKeyDown={onKeyDown}>
      {events.map((event, index) => {
        const offset = cardOffset(index, 0, count)
        const geometry = cardGeometry(offset)
        const css = {
          '--shift': geometry.shift,
          '--height': geometry.height,
          '--lift': `${geometry.lift}px`,
          viewTransitionName: `cf-activity-${index}`,
        } as CSSProperties
        return <article className={styles.card} key={event.id} ref={(node) => { cards.current[index] = node }}
          style={css} data-index={index} data-offset={Math.abs(offset) * 100}
          data-visible={grid || Math.abs(offset) < 3.42} data-drum-optic={!grid ? '' : undefined} data-category={event.category}>
          <span className={styles.cardDate} aria-hidden="true">
            <time dateTime={event.startsAt}>{formatDate(event.startsAt, 'shortDate')}</time>
            <span>{categories[event.category].label}</span>
          </span>
          <div className={styles.art}>
            <Poster cover={event.cover} className={styles.artImage} sizes="(max-width: 700px) 56vw, 18vw" priority={index === 0} />
            <PixelTiles mode="drum" key={grid ? 'grid' : 'drum'} />
          </div>
          <h2 className={styles.gridTitle}>{event.title}</h2>
          <button type="button" className={styles.cardHit} tabIndex={grid || active === index ? 0 : -1}
            aria-current={!grid && active === index ? 'true' : undefined}
            aria-label={`Событие «${event.title}», ${formatDate(event.startsAt)}`}
            onClick={() => setPreview(event)} />
        </article>
      })}
    </div>
    {!grid && <>
      <div className={styles.emblemRow}>
        <button type="button" className={styles.emblemButton} onClick={() => step(count > 4 ? 3 : 1)}
          disabled={count < 2} aria-label="Перейти на несколько событий вперёд">
          <span className={styles.emblem} aria-hidden="true"><span /><span /></span>
        </button>
      </div>
      <div className={styles.readout} ref={readout}>
        <div className={styles.eventReadout} aria-live="polite">
          <h2 className={styles.eventTitle} style={{ '--title-length': selected.title.length } as CSSProperties}>
            <span className={styles.titleText}>{selected.title}</span>
            <span className={styles.scramble} ref={scramble} aria-hidden="true" />
          </h2>
          <p className={styles.eventFacts} data-category={selected.category}>
            <span className={styles.eventCategory}>{categories[selected.category].label}</span>
            <time dateTime={selected.startsAt}>{formatDate(selected.startsAt)}, {formatTime(selected.startsAt)}</time>
            <span>{selected.location}</span>
          </p>
        </div>
        <div className={styles.readoutActions}>
          <div className={styles.pager}>
            <button type="button" className={styles.pagerButton} onClick={() => step(-1)} disabled={count < 2} aria-label="Предыдущее событие"><ArrowLeft size={17} aria-hidden="true" /></button>
            <div className={styles.position}>
              <span className={styles.progress} aria-hidden="true"
                style={{ '--tick': `${count > 1 ? active / (count - 1) * 100 : 0}%` } as CSSProperties} />
              <span aria-label={`${active + 1} из ${count}`}>{digits.format(active + 1)} / {digits.format(count)}</span>
            </div>
            <button type="button" className={styles.pagerButton} onClick={() => step(1)} disabled={count < 2} aria-label="Следующее событие"><ArrowRight size={17} aria-hidden="true" /></button>
          </div>
          <button className={styles.action} type="button" onClick={() => setPreview(selected)}>О событии <ArrowUpRight size={15} aria-hidden="true" /></button>
        </div>
      </div>
    </>}
    {preview && <ActivityPreview event={preview} onClose={dismiss} />}
  </>
}

export function ActivityDrum() {
  usePageTitle('Барабан активностей')
  const scene = useRef<HTMLDivElement>(null)
  const glass = useRef<HTMLCanvasElement>(null)
  const [grid, setGrid] = useState(false)
  const events = useQuery({ queryKey: [...publicKey, 'events', filters], queryFn: ({ signal }) => api.events(filters, signal) })
  const items = selectGalleryEvents(events.data?.items ?? [])

  useEffect(() => {
    if (scene.current && glass.current) return mountDrumGlass(scene.current, glass.current)
  }, [])

  function toggle() {
    const update = () => setGrid((current) => !current)
    if (document.startViewTransition && !matchMedia('(prefers-reduced-motion: reduce)').matches) {
      document.startViewTransition(() => flushSync(update))
    } else update()
  }

  return <div className={styles.shell} ref={scene} data-view={grid ? 'grid' : 'drum'}>
    <canvas className={styles.glass} ref={glass} aria-hidden="true" />
    <ActivityHeader grid={grid} onToggle={toggle} canToggle={items.length > 0} />
    <main id="main" tabIndex={-1} className={styles.main}>
      <h1 className="sr-only">Афиша колледжа</h1>
      {items.length > 0 ? <DrumScene key={items.map((item) => item.id).join('/')} events={items} grid={grid} />
        : <div className={styles.notice}>
          {events.isPending ? <p role="status">Загружаем активности…</p>
            : events.isError ? <><p role="alert">Активности не загрузились.</p><button className={styles.action} type="button"
              onClick={() => void events.refetch()}>Повторить <ArrowUpRight size={15} aria-hidden="true" /></button></>
              : <><p>Ближайших активностей пока нет.</p><Link className={styles.action} to={`${boardPath}?when=past`}>
                Прошедшие события <ArrowUpRight size={15} aria-hidden="true" /></Link></>}
        </div>}
    </main>
    <footer className={styles.footer}>
      <Link to={boardPath}>Вся афиша <ArrowDownRight size={13} aria-hidden="true" /></Link>
      {mockMode ? <span>Демо CampusFlow</span> : <span>CampusFlow</span>}
    </footer>
  </div>
}
