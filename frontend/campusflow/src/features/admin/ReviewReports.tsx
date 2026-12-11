import { useMutation, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { privateKey, queryClient, useSession } from '../../app/data'
import { Button, EmptyState, ErrorState, Field, Loading, Notice, PageHeading, usePageTitle } from '../../components/ui'
import { api, ApiError, messageOf } from '../../lib/api'
import { api as liveApi, type ReviewReport } from '../../lib/api.live'

function ReportView({ report }: { report: ReviewReport }) {
  const statistics = report.statistics
  return <section className="card stack-compact" aria-label="Результат анализа отзывов">
    <p><strong>Тональность:</strong> {report.sentiment}</p>
    <p>{report.summary}</p>
    {statistics && <div className="stack-compact">
      <h3>Статистика</h3>
      <p><strong>Отзывов:</strong> {statistics.totalReviews} · <strong>Мероприятий:</strong> {statistics.eventCount} · <strong>Средняя оценка:</strong> {statistics.averageRating.toFixed(1)} из 5</p>
      <p><strong>Оценки:</strong> {statistics.ratingDistribution.filter((item) => item.count > 0)
        .map((item) => `${item.rating}★ — ${item.count}`).join(' · ') || 'Нет данных'}</p>
    </div>}
    <div className="stack-compact">
      <h3>Что понравилось и повторяется</h3>
      {report.themes.length
        ? <ul>{report.themes.map((item, index) => <li key={index}>{item}</li>)}</ul>
        : <p>Повторяющиеся темы не выявлены.</p>}
    </div>
    <div className="stack-compact">
      <h3>Что улучшить</h3>
      {report.issues.length
        ? <ul>{report.issues.map((item, index) => <li key={index}>{item}</li>)}</ul>
        : <p>Проблемные места не выявлены.</p>}
    </div>
  </section>
}

export function ReviewReports() {
  const { data: user } = useSession()
  const [selected, setSelected] = useState('')
  const allReviews = useMutation({
    mutationFn: () => liveApi.generateAllReviewsReport(),
  })
  usePageTitle('Аналитика отзывов', true)
  const events = useQuery({
    queryKey: [...privateKey, user?.id, 'managed-events'],
    queryFn: ({ signal }) => api.managedEvents(signal),
  })
  const eligible = events.data?.filter(({ status, working }) =>
    status === 'approved' && Boolean(working.endsAt && Date.parse(working.endsAt) <= Date.now())) ?? []
  const id = eligible.some((event) => event.id === selected) ? selected : eligible[0]?.id ?? ''
  const reportKey = [...privateKey, user?.id, 'review-report', id]
  const report = useQuery({
    queryKey: reportKey,
    queryFn: ({ signal }) => liveApi.reviewReport(id, signal),
    enabled: Boolean(id),
  })
  const generate = useMutation({
    mutationFn: (eventId: string) => liveApi.generateReviewReport(eventId),
    onSuccess: (result, eventId) => queryClient.setQueryData([...privateKey, user?.id, 'review-report', eventId], result),
  })

  return <div className="stack">
    <PageHeading title="Аналитика отзывов" subtitle="Краткие выводы по мероприятию или по всем отзывам колледжа." />
    <section className="card stack-compact">
      <h2>Все отзывы колледжа</h2>
      <p className="muted small">Qwen проверит каждый сохранённый отзыв по всем мероприятиям и покажет общую статистику.</p>
      <div>
        <Button onClick={() => allReviews.mutate()} disabled={allReviews.isPending}>
          {allReviews.isPending ? 'Анализируем все отзывы…' : 'Показать статистику по всем отзывам'}
        </Button>
      </div>
      {allReviews.isPending && <Loading />}
      {allReviews.isError && (allReviews.error instanceof ApiError && allReviews.error.problem.code === 'no_reviews'
        ? <EmptyState title="Отзывов пока нет" />
        : <Notice tone="danger">{messageOf(allReviews.error)}</Notice>)}
      {allReviews.data && <ReportView report={allReviews.data} />}
    </section>
    {events.isPending && <Loading />}
    {events.isError && <ErrorState error={events.error} retry={() => void events.refetch()} />}
    {events.isSuccess && !id && <EmptyState title="Прошедших мероприятий пока нет" />}
    {id && <section className="card stack-compact">
      <Field id="qwen-event" label="Мероприятие">
        <select id="qwen-event" className="control" value={id} disabled={generate.isPending}
          onChange={(event) => { setSelected(event.target.value); generate.reset() }}>
          {eligible.map((event) => <option key={event.id} value={event.id}>{event.working.title}</option>)}
        </select>
      </Field>
      <p className="muted small">Qwen анализирует все отзывы по выбранному мероприятию. Данные аккаунтов и контакты не передаются.</p>
      <div><Button onClick={() => generate.mutate(id)} disabled={generate.isPending || report.isFetching}>
        {generate.isPending ? 'Qwen анализирует отзывы…' : 'Запустить Qwen'}
      </Button></div>
      {report.isFetching && <Loading />}
      {report.isError && <ErrorState error={report.error} retry={() => void report.refetch()} />}
      {generate.isError && (generate.error instanceof ApiError && generate.error.problem.code === 'no_reviews'
        ? <EmptyState title="Отзывов пока нет" />
        : <Notice tone="danger">{messageOf(generate.error)}</Notice>)}
      {report.data && <div className="stack-compact">
        <h2>Отчёт по мероприятию</h2>
        <ReportView report={report.data} />
      </div>}
    </section>}
  </div>
}
