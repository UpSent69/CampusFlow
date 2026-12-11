import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { boardPath } from '../../app/paths'
import { invalidateActivity, privateKey, publicKey, sessionKey, useRegistrations, useSession } from '../../app/data'
import { Button, CategoryBadge, ConfirmDialog, EmptyState, ErrorState, EventMeta, Field, Loading, Notice, PageHeading, fieldAria, usePageTitle } from '../../components/ui'
import { formatDate, formatTime } from '../../domain/dates'
import { canConfirmAttendance, eventPhase, registrationMatchesView } from '../../domain/event-phase'
import { DomainError, type RegistrationView, type User } from '../../domain/model'
import { profileInput } from '../../domain/validation'
import { api, fieldsOf, messageOf } from '../../lib/api'
import { updateStudentProfile } from './student-profile-api'
import { Poster } from '../events/Poster'
import styles from './student.module.css'
import { mockMode, vkBotUrl } from '../../lib/config'

function RegistrationRow({ item, cancel, markAttendance, attendancePending }: { item: RegistrationView; cancel?: () => void; markAttendance?: () => void; attendancePending?: boolean }) {
  const [showQR, setShowQR] = useState(false)
  const [qrFailed, setQRFailed] = useState(false)
  const certificate = useMutation({ mutationFn: () => api.downloadCertificate(item.eventId) })
  const phase = eventPhase(item.event)
  const registrationURL = `/api/v1/events/${encodeURIComponent(item.eventId)}/registrations/me`
  const canShowQR = !mockMode && item.status === 'active'
  const canDownloadCertificate = canShowQR && Boolean(item.qrAttendedAt) && phase === 'completed'
  return <li className={styles.registration}>
    <div className={styles.rowCopy}>
      <div className="row">
        <CategoryBadge category={item.event.category} />
        <span className={`badge ${item.attendance ? 'badge--green' : ''}`}>
          {item.status === 'cancelled' ? 'Отменена' : item.attendance ? 'Посещение подтверждено' : phase === 'completed' ? 'Без отметки' : 'Вы записаны'}
        </span>
      </div>
      <h3><Link to={`/events/${item.eventId}`}>{item.event.title}</Link></h3>
      <EventMeta date={item.event.startsAt} location={item.event.location} />
      {item.attendance?.checkedAt && <p className="small muted">Отмечено {formatDate(item.attendance.checkedAt, 'fullDate')}</p>}
    </div>
    {(cancel || markAttendance || canShowQR) && <div className="stack-compact">
      {canShowQR && <Button variant="secondary" onClick={() => { setQRFailed(false); setShowQR(true) }}>Показать QR-код</Button>}
      {canDownloadCertificate && <Button disabled={certificate.isPending} onClick={() => certificate.mutate()}>
        {certificate.isPending ? 'Получаем сертификат…' : 'Скачать сертификат'}
      </Button>}
      {certificate.isSuccess && <Notice tone="success">Загрузка сертификата началась.</Notice>}
      {certificate.isError && <Notice tone="danger">{messageOf(certificate.error)}</Notice>}
      {markAttendance && <Button variant="secondary" disabled={attendancePending} onClick={markAttendance}>Подтвердить посещение</Button>}
      {cancel && <Button variant="secondary" onClick={cancel}>Отменить запись</Button>}
    </div>}
    {showQR && <ConfirmDialog title="QR-код посещения" onCancel={() => setShowQR(false)}
      actions={(close) => <Button variant="secondary" onClick={close}>Закрыть</Button>}>
      <p>{item.event.title}</p>
      {qrFailed
        ? <Notice tone="danger">Не удалось загрузить QR-код. Проверьте, что запись на мероприятие действует.</Notice>
        : <img className={styles.attendanceQR} src={`${registrationURL}/qr.png`} width={320} height={320}
          alt="Персональный QR-код для отметки посещения" onError={() => setQRFailed(true)} />}
    </ConfirmDialog>}
  </li>
}

export function StudentHome() {
  usePageTitle('Кабинет студента', true)
  const { data: user } = useSession()
  const registrations = useRegistrations(user?.id)
  const active = registrations.data?.filter((item) => item.status === 'active') ?? []
  const upcoming = active.filter((item) => item.event.registrationOpen)
  const next = upcoming[0]
  return <>
    <PageHeading title="Кабинет студента" subtitle={user?.fullName} />
    {registrations.isPending ? <Loading /> : registrations.isError
      ? <ErrorState error={registrations.error} retry={() => void registrations.refetch()} />
      : <div className="stack">
        <dl className={styles.studentStats}>
          <div><dt>Предстоящие записи</dt><dd>{upcoming.length}</dd></div>
          <div><dt>Подтверждённые посещения</dt><dd>{active.filter((item) => item.attendance).length}</dd></div>
          <div><dt>Всего активных записей</dt><dd>{active.length}</dd></div>
        </dl>
        <section className="stack-compact" aria-labelledby="next-event">
          <h2 id="next-event">Ближайшее событие</h2>
          {next ? <article className={styles.nextEvent}>
            <Poster cover={next.event.cover} className={styles.nextPoster} sizes="(max-width: 580px) 90vw, 290px" />
            <div className="stack-compact">
              <CategoryBadge category={next.event.category} />
              <h3>{next.event.title}</h3>
              <EventMeta date={next.event.startsAt} location={next.event.location} />
              <Link className="text-link" to={`/events/${next.eventId}`}>О событии</Link>
            </div>
          </article> : <EmptyState title="Предстоящих записей нет"
            action={<Link className="button button--primary" to={boardPath}>Открыть афишу</Link>} />}
        </section>
        <div className="form-actions"><Link className="button button--secondary" to="/student/registrations">Мои записи и посещения</Link></div>
      </div>}
  </>
}

const tabs = [
  { id: 'upcoming', label: 'Предстоящие' },
  { id: 'current', label: 'Текущие' },
  { id: 'attendance', label: 'Посещения' },
  { id: 'past', label: 'Прошедшие мероприятия' },
  { id: 'cancelled', label: 'Отменённые' },
] as const

export function StudentRegistrations() {
  usePageTitle('Мои события', true)
  const [params, setParams] = useSearchParams()
  const view = tabs.find((tab) => tab.id === params.get('view'))?.id ?? 'upcoming'
  const { data: user } = useSession()
  const [chosen, setChosen] = useState<RegistrationView>()
  const [notice, setNotice] = useState('')
  const registrations = useRegistrations(user?.id)
  const attendance = useQuery({
    queryKey: [...privateKey, user?.id, 'attendance'],
    queryFn: ({ signal }) => api.attendance(signal),
    enabled: view === 'attendance' && Boolean(user),
  })
  const cancellation = useMutation({
    mutationFn: ({ registrationId, eventId }: { registrationId: string; eventId: string }) => api.cancel(registrationId, eventId),
    onSuccess: async () => {
      setNotice('Запись отменена.')
      await invalidateActivity()
    },
  })
  const attendanceMark = useMutation({
    mutationFn: (eventId: string) => api.markAttendance(eventId),
    onSuccess: async () => {
      setNotice('Посещение подтверждено.')
      await invalidateActivity()
    },
  })
  const result = view === 'attendance' ? attendance : registrations
  const now = Date.now()
  const items = (result.data ?? []).filter((item) => {
    if (view === 'attendance') return Boolean(item.attendance)
    return registrationMatchesView(item, view, now)
  })
  if (view !== 'upcoming') items.reverse()

  return <>
    <PageHeading title="Мои события" subtitle="Записи на мероприятия и подтверждённые посещения." />
    <div className={`stack ${styles.registrations}`}>
      <div className={styles.tabs} role="group" aria-label="Список моих событий">
        {tabs.map((tab) => <Button key={tab.id} variant={view === tab.id ? 'primary' : 'secondary'}
          aria-pressed={view === tab.id} onClick={() => setParams(tab.id === 'upcoming' ? {} : { view: tab.id }, { preventScrollReset: true })}>
          {tab.label}
        </Button>)}
      </div>
      {notice && <Notice tone="success">{notice}</Notice>}
      {attendanceMark.isError && <Notice tone="danger">{messageOf(attendanceMark.error)}</Notice>}
      {result.isError ? <ErrorState error={result.error} retry={() => void result.refetch()} />
        : result.isPending ? <Loading />
          : items.length ? <ul className={styles.registrationList}>
            {items.map((item) => <RegistrationRow key={item.id} item={item}
              cancel={view === 'upcoming' ? () => { cancellation.reset(); setNotice(''); setChosen(item) } : undefined}
              markAttendance={view === 'past' && !mockMode && item.status === 'active' && !item.attendance && canConfirmAttendance(item.event, now) ? () => attendanceMark.mutate(item.eventId) : undefined}
              attendancePending={attendanceMark.isPending} />)}
          </ul> : <EmptyState title={view === 'attendance' ? 'Подтверждённых посещений нет' : 'В этом списке пока нет записей'}
            action={<Link className="button button--secondary" to={boardPath}>К афише</Link>} />}
    </div>
    {chosen && <ConfirmDialog title="Отменить запись?" onCancel={() => setChosen(undefined)} busy={cancellation.isPending} closing={cancellation.isSuccess}
      actions={(close) => <>
        <Button variant="secondary" disabled={cancellation.isPending} onClick={close}>Оставить запись</Button>
        <Button variant="danger" disabled={cancellation.isPending} onClick={() => cancellation.mutate({ registrationId: chosen.id, eventId: chosen.eventId })}>
          {cancellation.isPending ? 'Отменяем…' : 'Отменить запись'}
        </Button>
      </>}>
      <div className="stack-compact">
        <p>{chosen.event.title}</p>
        {cancellation.isError && <Notice tone="danger">{messageOf(cancellation.error)}</Notice>}
      </div>
    </ConfirmDialog>}
  </>
}

function ProfileForm({ user }: { user: User }) {
  const groups = useQuery({ queryKey: [...publicKey, 'groups'], queryFn: ({ signal }) => api.groups(signal) })
  const group = groups.data?.find((item) => item.id === user.groupId)
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState(false)
  const [fullName, setFullName] = useState(user.fullName)
  const [email, setEmail] = useState(user.email)
  const [validationErrors, setValidationErrors] = useState<Record<string, string>>({})
  const save = useMutation({
    mutationFn: updateStudentProfile,
    onSuccess: async (updatedUser) => {
      queryClient.setQueryData(sessionKey, updatedUser)
      setFullName(updatedUser.fullName)
      setEmail(updatedUser.email)
      setValidationErrors({})
      setEditing(false)
      await queryClient.invalidateQueries({ queryKey: privateKey })
    },
  })
  const errors = { ...validationErrors, ...fieldsOf(save.error) }

  function cancelEdit() {
    setFullName(user.fullName)
    setEmail(user.email)
    setValidationErrors({})
    save.reset()
    setEditing(false)
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    try {
      const validated = profileInput({ fullName, email })
      setValidationErrors({})
      save.mutate(validated)
    } catch (error) {
      setValidationErrors(error instanceof DomainError ? error.fieldErrors ?? {} : {})
    }
  }

  return <section className={`card stack ${styles.profile}`} aria-label="Данные профиля">
    {editing ? <form className="form" onSubmit={submit} noValidate aria-busy={save.isPending}>
      <Field id="profile-full-name" label="ФИО" error={errors.fullName}>
        <input id="profile-full-name" name="fullName" className="control" autoComplete="name"
          maxLength={100} required value={fullName} onChange={(event) => setFullName(event.target.value)}
          {...fieldAria('profile-full-name', errors.fullName)} />
      </Field>
      <Field id="profile-email" label="Электронная почта" error={errors.email}>
        <input id="profile-email" name="email" type="email" className="control" autoComplete="email"
          maxLength={150} required value={email} onChange={(event) => setEmail(event.target.value)}
          {...fieldAria('profile-email', errors.email)} />
      </Field>
      {save.isError && <Notice tone="danger">{messageOf(save.error)}</Notice>}
      <div className="form-actions">
        <Button type="submit" disabled={save.isPending}>{save.isPending ? 'Сохраняем…' : 'Сохранить изменения'}</Button>
        <Button type="button" variant="secondary" disabled={save.isPending} onClick={cancelEdit}>Отмена</Button>
      </div>
    </form> : <>
      <dl className={styles.profileGroup}>
        <div><dt>ФИО</dt><dd>{user.fullName}</dd></div>
        <div><dt>Электронная почта</dt><dd>{user.email}</dd></div>
        {group && <div><dt>Учебная группа</dt><dd>{group.name}</dd></div>}
      </dl>
      <div className="form-actions">
        <Button variant="secondary" onClick={() => { save.reset(); setEditing(true) }}>Редактировать профиль</Button>
      </div>
    </>}
  </section>
}
function VKAccountSection({ userId }: { userId: string }) {
  const queryClient = useQueryClient()
  const [profileUrl, setProfileUrl] = useState('')
  const [verification, setVerification] = useState<Awaited<ReturnType<typeof api.startVKAccountLink>>>()
  const [copyNotice, setCopyNotice] = useState('')
  const queryKey = [...privateKey, userId, 'vk-account']
  const status = useQuery({
    queryKey,
    queryFn: ({ signal }) => api.vkAccountStatus(signal),
  })
  const start = useMutation({
    mutationFn: (value: string) => api.startVKAccountLink(value),
    onSuccess: async (value) => {
      setVerification(value)
      setProfileUrl(value.profileUrl)
      setCopyNotice('')
      await queryClient.invalidateQueries({ queryKey })
    },
  })
  const unlink = useMutation({
    mutationFn: () => api.unlinkVKAccount(),
    onSuccess: async () => {
      setVerification(undefined)
      setProfileUrl('')
      setCopyNotice('')
      await queryClient.invalidateQueries({ queryKey })
    },
  })

  async function copyWord() {
    if (!verification) return
    try {
      await navigator.clipboard.writeText(verification.verificationWord)
      setCopyNotice('Проверочное слово скопировано.')
    } catch {
      setCopyNotice('Не удалось скопировать. Выделите слово и скопируйте его вручную.')
    }
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    start.mutate(profileUrl)
  }

  return <section className="card stack" aria-labelledby="vk-link-heading">
    <div className="stack-compact">
      <h2 id="vk-link-heading">Привязка ВКонтакте</h2>
      <p className="muted">После подтверждения бот будет отправлять сюда персональные QR-коды всех ваших активных записей.</p>
    </div>
    {status.isPending ? <Loading /> : status.isError
      ? <ErrorState error={status.error} retry={() => void status.refetch()} />
      : status.data?.linked
        ? <Notice tone="success">ВКонтакте привязан: <a href={status.data.profileUrl} target="_blank" rel="noreferrer">{status.data.profileUrl}</a></Notice>
        : <Notice>Аккаунт ВКонтакте пока не привязан.</Notice>}
    {status.data?.pending && !verification && <Notice>
      Для этой ссылки уже создано проверочное слово. После перезагрузки страницы оно не показывается повторно — создайте новое слово ниже.
    </Notice>}
    <form className="form" onSubmit={submit}>
      <Field id="vk-profile-url" label="Ссылка на ваш профиль ВКонтакте">
        <input id="vk-profile-url" name="vkProfileUrl" className="control" type="url"
          placeholder="https://vk.com/id123456" autoComplete="url" required maxLength={512}
          value={profileUrl} onChange={(event) => setProfileUrl(event.target.value)} />
      </Field>
      {start.isError && <Notice tone="danger">{messageOf(start.error)}</Notice>}
      <Button type="submit" disabled={start.isPending || !profileUrl.trim()}>
        {start.isPending ? 'Проверяем профиль…' : 'Сохранить ссылку и получить слово'}
      </Button>
    </form>
    {verification && <div className="stack-compact" aria-live="polite">
      <Notice tone="success">Профиль найден. Проверочное слово действует до {formatDate(verification.expiresAt, 'fullDate')} в {formatTime(verification.expiresAt)}.</Notice>
      <div className="card stack-compact">
        <span className="small muted">Отправьте боту это слово отдельным сообщением</span>
        <strong className="title-large" style={{ overflowWrap: 'anywhere' }}>{verification.verificationWord}</strong>
        <Button variant="secondary" onClick={() => void copyWord()}>Скопировать проверочное слово</Button>
        {copyNotice && <p className="small muted">{copyNotice}</p>}
      </div>
      {vkBotUrl
        ? <p><a className="text-link" href={vkBotUrl} target="_blank" rel="noreferrer">Открыть бота CAMPUS во ВКонтакте</a></p>
        : <p className="small muted">Откройте раздел «Бот в ВК» в боковом меню кабинета.</p>}
      <p className="small muted">Нажмите «Начать», если раньше не писали боту, затем отправьте проверочное слово без дополнительного текста. После подтверждения бот пришлёт QR-коды ваших активных записей.</p>
    </div>}
    {status.data?.linked && <div className="form-actions">
      <Button variant="danger" disabled={unlink.isPending} onClick={() => unlink.mutate()}>
        {unlink.isPending ? 'Отвязываем…' : 'Отвязать ВКонтакте'}
      </Button>
      {unlink.isError && <Notice tone="danger">{messageOf(unlink.error)}</Notice>}
    </div>}
  </section>
}

export function StudentProfile() {
  usePageTitle('Профиль', true)
  const { data: user } = useSession()
  return <>
    <PageHeading title="Профиль" subtitle={mockMode ? 'Данные вашего демонстрационного аккаунта.' : 'Данные учётной записи CAMPUS.'} />
    {user ? <><ProfileForm key={user.id} user={user} />{!mockMode && <VKAccountSection userId={user.id} />}</> : <Loading />}
  </>
}
