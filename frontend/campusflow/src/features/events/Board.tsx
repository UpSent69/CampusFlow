import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { CalendarDays, ChevronLeft, ChevronRight, LayoutGrid, List, Search } from 'lucide-react'
import { Link, useLocation, useSearchParams } from 'react-router-dom'
import { type FormEvent, type MouseEvent, useState } from 'react'
import { publicKey, queryClient } from '../../app/data'
import { boardPath } from '../../app/paths'
import { Button, CategoryBadge, EmptyState, ErrorState, EventMeta, Loading, Notice, usePageTitle } from '../../components/ui'
import { formatDate, formatTime, isDay, localDay, today, weekRange } from '../../domain/dates'
import { categories, categoryKeys, type EventFilters, type PublicEvent } from '../../domain/model'
import { isCategory } from '../../domain/validation'
import { api } from '../../lib/api'
import { PixelTiles } from '../../components/PixelTiles'
import { Poster } from './Poster'
import styles from './events.module.css'

type ParamChanges = Record<string, string | undefined>
const plural = new Intl.PluralRules('ru-RU')

function eventCount(total: number) {
  const word = { one: 'событие', few: 'события', many: 'событий', zero: 'событий', two: 'события', other: 'события' }
  return `${total} ${word[plural.select(total)]}`
}

function saveEventToCache(event: PublicEvent) {
  queryClient.setQueryData([...publicKey, 'event', event.id], event)
}

function linkProps(event: PublicEvent, back: string) {
  return {
    to: `/events/${event.id}`,
    state: { back },
    onClick: (click: MouseEvent) => {
      if (!click.metaKey && !click.ctrlKey && !click.shiftKey && !click.altKey) saveEventToCache(event)
    },
    viewTransition: true,
  }
}

function FeaturedEvent({ event, back }: { event: PublicEvent; back: string }) {
  return <article className={styles.featured} aria-labelledby="featured-title" data-pixel-card data-pixel-entry>
    <Poster cover={event.cover} className={styles.featuredPoster} priority revealOnScroll transitionId={event.id} sizes="(min-width: 3000px) 34vw, (max-width: 760px) 95vw, (max-width: 1400px) 59vw, 855px">
      <div className={styles.posterCopy}>
        <span className={styles.posterLabel}>{event.organizerName}</span>
        <h2 id="featured-title">{event.id === 'cinema' && event.title === 'Кино после пар'
          ? <>Кино<br />после пар</> : event.title}</h2>
      </div>
    </Poster>
    <div className={styles.featuredInfo}>
      <div className={styles.featuredLabels}>
        <span className={styles.featuredLabel}>Событие недели</span><CategoryBadge category={event.category} />
      </div>
      <EventMeta date={event.startsAt} location={event.location} />
      <p className={styles.featuredDescription}>{event.description}</p>
      <Link className="button button--primary" {...linkProps(event, back)} aria-label={`О событии «${event.title}»`}>О событии</Link>
    </div>
  </article>
}

function EventCard({ event, back }: { event: PublicEvent; back: string }) {
  const facts = `card-facts-${event.id}`
  const place = `card-place-${event.id}`
  return <article className={styles.eventCard} data-pixel-card data-pixel-entry>
    <Poster cover={event.cover} className={styles.cardPoster} transitionId={event.id} thumbnail revealOnScroll
      sizes="(min-width: 4200px) 20vw, (min-width: 3000px) 600px, (max-width: 520px) 94vw, (max-width: 900px) 46vw, 380px"
    />
    <div className={styles.cardCopy}>
      <div className={styles.cardTop} id={facts}>
        <CategoryBadge category={event.category} />
        <time dateTime={event.startsAt}>{formatDate(event.startsAt, 'shortDate')}</time>
      </div>
      <h3><Link {...linkProps(event, back)} className={styles.eventCardLink} data-pixel-card-link aria-describedby={`${facts} ${place}`}>{event.title}</Link></h3>
      <div className={styles.cardPlace} id={place}><span>{formatTime(event.startsAt)}</span><span>{event.location}</span></div>
      <p className={styles.cardDescription}>{event.description}</p>
      <div className={styles.cardBottom}>
        <span className={event.registrationOpen ? styles.available : 'muted'}>{event.completed ? 'Завершено' : event.registrationOpen ? 'Запись открыта' : 'Запись закрыта'}</span>
      </div>
    </div>
  </article>
}

function Agenda({ events, back }: { events: PublicEvent[]; back: string }) {
  const days = new Map<string, PublicEvent[]>()
  for (const event of events) {
    const date = localDay(event.startsAt)
    const day = days.get(date) ?? []
    day.push(event)
    days.set(date, day)
  }
  return <div className={styles.agenda}>
    {[...days].map(([day, items]) => <section key={day} className={styles.agendaDay} data-pixel-entry>
      <PixelTiles mode="scroll" />
      <h3><time dateTime={day}>{formatDate(items[0].startsAt)}</time></h3>
      <ul>
        {items.map((event) => <li key={event.id}>
          <time dateTime={event.startsAt}>{formatTime(event.startsAt)}</time>
          <div>
            <Link {...linkProps(event, back)}>{event.title}</Link>
            <p className="muted small">{event.location}{event.completed ? ' · Завершено' : !event.registrationOpen && ' · Запись закрыта'}</p>
          </div>
          <CategoryBadge category={event.category} />
        </li>)}
      </ul>
    </section>)}
  </div>
}

function SearchBox({ initial, submit }: { initial: string; submit: (value: string) => void }) {
  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    submit(String(new FormData(event.currentTarget).get('q') ?? '').trim())
  }
  return <form className={styles.heroSearch} role="search" onSubmit={onSubmit}>
    <label className="sr-only" htmlFor="events-search">Поиск событий</label>
    <input id="events-search" type="search" name="q" maxLength={100} defaultValue={initial} placeholder="Название, место или тема" />
    <button type="submit" className="icon-button" aria-label="Найти"><Search size={20} aria-hidden="true" /></button>
  </form>
}

function CustomDates({ from, to, apply }: { from: string; to: string; apply: (from: string, to: string) => void }) {
  const [error, setError] = useState('')
  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const data = new FormData(event.currentTarget)
    const start = String(data.get('from') ?? '')
    const end = String(data.get('to') ?? '')
    if (!isDay(start) || !isDay(end) || start > end) {
      setError('Укажите даты начала и окончания в правильном порядке.')
      return
    }
    setError('')
    apply(start, end)
  }
  return <form className={styles.customDates} onSubmit={onSubmit}>
    <label className="field"><span>Дата с</span><input name="from" type="date" className="control" required defaultValue={from} /></label>
    <label className="field"><span>Дата по</span><input name="to" type="date" className="control" required defaultValue={to} /></label>
    <Button type="submit" variant="secondary">Применить даты</Button>
    {error && <Notice tone="danger">{error}</Notice>}
  </form>
}

export function Board() {
  usePageTitle('Афиша колледжа')
  const [params, setParams] = useSearchParams()
  const { search, hash } = useLocation()
  const rawCategory = params.get('category') ?? ''
  const category = isCategory(rawCategory) ? rawCategory : undefined
  const q = (params.get('q') ?? '').slice(0, 100)
  const when = params.get('when') ?? 'upcoming'
  const scope = params.get('scope') === 'past' ? 'past' : 'upcoming'
  const sort = params.get('sort') === 'latest' ? 'latest' : 'soon'
  const view = params.get('view') === 'agenda' ? 'agenda' : 'cards'
  const page = Math.max(1, Number(params.get('page')) || 1)
  const currentDay = today()
  const bounds = when === 'today' ? { from: currentDay, to: currentDay }
    : when === 'week' ? weekRange(currentDay)
    : when === 'range' ? { from: params.get('from') || undefined, to: params.get('to') || undefined }
    : {}
  const filters: EventFilters = {
    category, q: q || undefined, ...bounds, page, sort, scope,
  }
  const results = useQuery({
    queryKey: [...publicKey, 'events', filters],
    queryFn: ({ signal }) => api.events(filters, signal),
    placeholderData: keepPreviousData,
  })

  function change(values: ParamChanges, replace = false) {
    const next = new URLSearchParams(params)
    for (const [key, value] of Object.entries(values)) {
      if (value) next.set(key, value)
      else next.delete(key)
    }
    setParams(next, { preventScrollReset: true, replace })
  }

  const featured = scope === 'upcoming' && !category && !q && when === 'upcoming' && sort === 'soon' && view === 'cards'
    && results.data?.page === 1 && !results.isPlaceholderData
    ? results.data.items.find((event) => event.featured)
    : undefined
  const events = results.data?.items.filter((event) => event.id !== featured?.id) ?? []
  const activeFilters = Boolean(category || q || when !== 'upcoming' || scope !== 'upcoming' || sort !== 'soon')
  const back = `${boardPath}${search}${hash}`
  const pages = Math.ceil((results.data?.total ?? 0) / (results.data?.pageSize ?? 9))
  const reset = () => setParams(view === 'agenda' ? { view: 'agenda' } : {}, { preventScrollReset: true })

  return <div className={`container ${styles.board}`}>
    <div className={styles.boardHead} data-pixel-entry>
      <h1>Афиша колледжа</h1>
      <SearchBox key={q} initial={q} submit={(value) => change({ q: value, page: undefined })} />
    </div>
    {featured && <FeaturedEvent event={featured} back={back} />}
    {results.isPending && !activeFilters && view === 'cards' && <Loading label="Загрузка афиши" kind="hero" />}
    <section className={styles.browse} id="afisha-filters" aria-labelledby="events-title">
      <div className={styles.browseHead}>
        <div>
          <h2 id="events-title">{scope === 'past' ? 'Прошедшие события' : activeFilters ? 'Найденные события' : 'Ближайшие события'}</h2>
          {q && <p className="muted small">Поиск по запросу «{q}»</p>}
        </div>
        <div className={styles.viewSwitch} aria-label="Вид списка" role="group">
          <button type="button" className="icon-button" aria-label="Карточки" aria-pressed={view === 'cards'}
            onClick={() => change({ view: undefined })}><LayoutGrid size={18} aria-hidden="true" /></button>
          <button type="button" className="icon-button" aria-label="По датам" aria-pressed={view === 'agenda'}
            onClick={() => change({ view: 'agenda' })}><List size={20} aria-hidden="true" /></button>
        </div>
      </div>
      <div className={styles.filterBar}>
        <div className={styles.categoryFilters} aria-label="Категории мероприятий" role="group">
          <button type="button" className={styles.categoryButton} aria-pressed={!category} onClick={() => change({ category: undefined, page: undefined })}>Все категории</button>
          {categoryKeys.map((key) => <button key={key} type="button" aria-pressed={category === key}
            className={`${styles.categoryButton} ${styles[categories[key].color]}`} onClick={() => change({ category: key, page: undefined })}>
            <span className={styles.categoryDot} aria-hidden="true" />{categories[key].plural}
          </button>)}
        </div>
        <div className={styles.filterSelects}>
          <label className={styles.filterSelect}>
            <CalendarDays size={17} aria-hidden="true" />
            <span className="sr-only">Период афиши</span>
            <select className="control" value={when} onChange={(event) => change({
              when: event.target.value === 'upcoming' ? undefined : event.target.value,
              from: undefined, to: undefined, page: undefined,
            })}>
              <option value="upcoming">Любая дата</option><option value="today">Сегодня</option>
              <option value="week">На этой неделе</option><option value="range">Свой диапазон</option>
            </select>
          </label>
          <label className={styles.filterSelect}>
            <span className="sr-only">Тип мероприятий</span>
            <select className="control" value={scope} onChange={(event) => change({
              scope: event.target.value === 'upcoming' ? undefined : event.target.value, page: undefined,
            })}>
              <option value="upcoming">Будущие мероприятия</option><option value="past">Прошедшие мероприятия</option>
            </select>
          </label>
          <label className={`field ${styles.filterSelect}`}>
            <span className="sr-only">Сортировка событий</span>
            <select className="control" value={sort} onChange={(event) =>
              change({ sort: event.target.value === 'soon' ? undefined : event.target.value, page: undefined })}>
              <option value="soon">По дате: сначала ранние</option><option value="latest">По дате: сначала поздние</option>
            </select>
          </label>
        </div>
      </div>
      {when === 'range' && <CustomDates
        key={`${bounds.from}-${bounds.to}`}
        from={bounds.from ?? ''} to={bounds.to ?? ''}
        apply={(from, to) => change({ from, to, page: undefined })}
      />}
      <div className={styles.resultsMeta} data-pixel-busy={results.isFetching}>
        <div className={styles.resultStatus}>
          <PixelTiles key={`${search}-${results.dataUpdatedAt}`} mode="results" />
          <p className="muted small" role="status" aria-label="Результаты афиши">{!results.isPending && !results.isError && !results.isPlaceholderData && eventCount(results.data.total)}</p>
        </div>
        {activeFilters && <Button variant="quiet" onClick={reset}>Сбросить фильтры</Button>}
      </div>
      {results.isError ? <ErrorState error={results.error} retry={() => void results.refetch()} />
        : results.isPending ? (activeFilters || view === 'agenda' ? <Loading /> : null)
          : results.data.total === 0 ? <EmptyState title="Событий не найдено"
            action={activeFilters && <Button variant="secondary" onClick={reset}>Показать ближайшие</Button>}>
            <p>Попробуйте изменить период, категорию или поисковый запрос.</p>
          </EmptyState> : events.length ? view === 'agenda'
            ? <Agenda events={events} back={back} />
            : <div className={styles.eventsGrid}>{events.map((event) => <EventCard key={event.id} event={event} back={back} />)}</div>
            : null}
      {pages > 1 && results.data && <nav className={styles.pagination} aria-label="Страницы афиши">
        <Button variant="secondary" disabled={results.data.page <= 1} aria-label="Предыдущая страница"
          onClick={() => change({ page: String(results.data.page - 1) })}><ChevronLeft size={17} aria-hidden="true" /></Button>
        <span>Страница {results.data.page} из {pages}</span>
        <Button variant="secondary" disabled={results.data.page >= pages} aria-label="Следующая страница"
          onClick={() => change({ page: String(results.data.page + 1) })}><ChevronRight size={17} aria-hidden="true" /></Button>
      </nav>}
    </section>
  </div>
}
