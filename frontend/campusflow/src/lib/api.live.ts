import type {
  AiReport,
  ApiProblem,
  CollegeAnalytics,
  EventData,
  EventFilters,
  EventPage,
  Group,
  GroupAnalytics,
  LoginInput,
  ManagedEvent,
  ParticipantList,
  Period,
  ProfileInput,
  PublicEvent,
  RegisterInput,
  Registration,
  RegistrationView,
  Session,
  StudentDetail,
  User,
} from '../domain/model'
import { mapParticipant, type BackendParticipant } from './participant-mapper'
import { buildParticipantsExportQuery, type ParticipantExportFilters } from './participant-export'
import { fetchAllPages } from './page-loader'
import { ApiError } from './api.mock'
import { downloadBlob } from './download'

type Envelope<T> = { data: T; pagination?: { totalItems?: number; page?: number; pageSize?: number; totalPages?: number } }
const API_PAGE_SIZE = 100
type BackendUser = User & { group?: string | null; groupId?: string | null; organizationId?: string | null; createdAt?: string }
type BackendEvent = {
  id: string; title: string; description: string; category?: string | null; location: string;
  startsAt: string; endsAt: string; capacity: number | null; posterKey?: string | null; status: ManagedEvent['status'] | 'completed';
  createdAt: string; updatedAt: string
}
type BackendRegistration = {
  id: string; eventId: string; status: 'active' | 'cancelled'; createdAt: string;
  updatedAt?: string; cancelledAt?: string | null; attended?: boolean; reviewSubmitted?: boolean; qrAttendedAt?: string;
  event?: { id: string; title: string; category?: string | null; startsAt: string; endsAt: string; location: string; status: string }
}
type BackendMetric = {
  studentCount: number; uniqueRegisteredCount: number; registeredCount: number; attendedCount: number;
  engagementRate: number | null; attendanceRate: number | null
}
type BackendEventAttendance = {
  eventId: string; eventTitle: string; category: string; eventStartsAt: string;
  registeredCount: number; attendedCount: number; attendanceRate: number | null
}
type BackendStudentAttendance = { id: string; fullName: string; createdAt?: string; registrations: number; visits: number }
type BackendGroupAttendance = BackendMetric & {
  id: string; name: string; events: BackendEventAttendance[]; students?: BackendStudentAttendance[]
}
type BackendAttendance = {
  statistics: BackendMetric & { groupCount: number }
  groups: BackendGroupAttendance[]
  events: BackendEventAttendance[]
}
type BackendCuratorDashboard = {
  curator: { id: string; fullName: string; email: string; createdAt: string }
  statistics: BackendMetric & { groupCount: number }
  groups: (BackendGroupAttendance & { students: BackendStudentAttendance[] })[]
}
type BackendStudentDetail = {
  student: { id: string; fullName: string; groupId: string }
  group: { id: string; name: string; program?: string }
  activity: { metrics: BackendMetric }
  history: (BackendRegistration & {
    userId: string; attended: boolean; reviewSubmitted: boolean;
    event: BackendEvent
  })[]
}

type RequestOptions = { method?: string; body?: unknown; signal?: AbortSignal; csrf?: boolean }

export type AdminOrganization = { id: string; name: string; organizerCount: number; createdAt: string; updatedAt: string }
export type AdminGroupCurator = { id: string; fullName: string; email: string }
export type AdminStudentGroup = { id: string; name: string; studentCount: number; curator: AdminGroupCurator | null; createdAt: string; updatedAt: string }
export type AdminCurator = { id: string; fullName: string; groupName: string; studentCount: number; createdAt: string }
export type AdminOrganizer = { id: string; fullName: string; email: string; organizationId: string | null; organizationName: string | null; createdAt: string }
export type AdminOrganizerInvite = {
  id: string; organizationId: string; organizationName: string; createdAt: string; expiresAt: string;
  usedAt: string | null; acceptedByUserId: string | null; revokedAt: string | null;
  status: 'active' | 'expired' | 'used' | 'revoked'
}
export type CreatedAdminOrganizerInvite = { invite: AdminOrganizerInvite; token: string }
export type OrganizerInvitePreview = { organizationId: string; organizationName: string; expiresAt: string }
export type OrganizerInvitePayload = { inviteToken: string; fullName: string; email: string; password: string }
export type VKAccountStatus = {
  linked: boolean
  profileUrl?: string
  pending: boolean
  pendingProfileUrl?: string
  pendingExpiresAt?: string
}
export type VKAccountVerification = {
  profileUrl: string
  verificationWord: string
  expiresAt: string
}

let csrfToken: string | null = null
let csrfFlight: Promise<string> | null = null
let currentUser: BackendUser | null = null

function fail(status: number, code: string, message: string, fields?: Record<string, string>): never {
  const problem: ApiProblem = { code, message, fieldErrors: fields }
  throw new ApiError(status, problem)
}

async function request<T>(path: string, options: RequestOptions = {}, retriedCSRF = false): Promise<Envelope<T> | undefined> {
  const method = options.method ?? 'GET'
  const headers = new Headers({ Accept: 'application/json' })
  if (options.body !== undefined) headers.set('Content-Type', 'application/json')
  const sentCSRF = options.csrf ? await getCSRFToken() : null
  if (sentCSRF) headers.set('X-CSRF-Token', sentCSRF)

  let response: Response
  try {
    response = await fetch('/api/v1' + path, {
      method,
      headers,
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      credentials: 'include',
      cache: 'no-store',
      signal: options.signal,
    })
  } catch {
    fail(0, 'network_error', 'Не удалось связаться с сервером. Проверьте подключение и повторите попытку.')
  }

  if (response.status === 204) return undefined
  const payload = await response.json().catch(() => undefined) as Envelope<T> & { error?: { code?: string; message?: string; details?: { fields?: Record<string, string> } } } | undefined
  if (!response.ok) {
    const error = payload?.error
    // Another tab can rotate the token for the shared session. A CSRF rejection
    // occurs before the mutation runs, so it can safely be retried once.
    if (sentCSRF && !retriedCSRF && response.status === 403 && error?.code === 'csrf_failed') {
      if (csrfToken === sentCSRF) csrfToken = null
      return request<T>(path, options, true)
    }
    if (response.status === 401) { csrfToken = null; csrfFlight = null; currentUser = null }
    fail(
      response.status,
      error?.code ?? 'http_error',
      error?.message ?? 'Сервер не смог выполнить запрос.',
      error?.details?.fields,
    )
  }
  if (!payload || !Object.prototype.hasOwnProperty.call(payload, 'data')) {
    fail(502, 'invalid_response', 'Сервер вернул ответ в неизвестном формате.')
  }
  return payload
}

async function getCSRFToken(): Promise<string> {
  if (csrfToken) return csrfToken
  if (!csrfFlight) {
    csrfFlight = request<{ csrfToken: string }>('/auth/csrf').then((response) => {
      const token = response?.data?.csrfToken
      if (typeof token !== 'string' || !token) fail(502, 'invalid_response', 'Сервер не вернул CSRF-токен.')
      csrfToken = token
      return token
    }).finally(() => { csrfFlight = null })
  }
  return csrfFlight
}

function categoryFromBackend(value?: string | null): EventData['category'] {
  if (value === 'educational' || value === 'study') return 'study'
  if (value === 'sports') return 'sports'
  if (value === 'cultural' || value === 'culture') return 'culture'
  if (value === 'career') return 'career'
  return 'other'
}
function categoryToBackend(value: EventData['category']): string {
  if (value === 'study') return 'educational'
  if (value === 'sports') return 'sports'
  if (value === 'culture') return 'cultural'
  if (value === 'career') return 'career'
  return fail(422, 'invalid_category', 'Выберите одну из доступных категорий мероприятия.')
}
function coverFor(category: EventData['category']): EventData['cover'] {
  if (category === 'sports') return 'court'
  if (category === 'culture') return 'cinema'
  if (category === 'career') return 'career'
  if (category === 'other') return 'photo'
  return 'lab'
}
const posterKeys = ['cinema', 'lab', 'court', 'career', 'photo', 'sensor', 'portfolio', 'podcast', 'chess', 'garden', 'night-photo', 'game-jam', 'fencing', 'print', 'ux', 'language', 'synth'] as const
function posterFromBackend(value: string | null | undefined, category: EventData['category']): EventData['cover'] {
  return value && (posterKeys as readonly string[]).includes(value) ? value as EventData['cover'] : coverFor(category)
}
function eventOpen(startsAt: string): boolean {
  return Date.parse(startsAt) > Date.now()
}
function mapEvent(event: BackendEvent): PublicEvent {
  const category = categoryFromBackend(event.category)
  const completed = event.status === 'completed'
  return {
    id: event.id, title: event.title, description: event.description,
    startsAt: event.startsAt, endsAt: event.endsAt || undefined,
    location: event.location, category, cover: posterFromBackend(event.posterKey, category),
    organizerName: 'Не указано в публичных данных', featured: false,
    registrationOpen: !completed && eventOpen(event.startsAt), completed,
  }
}
function mapManaged(event: BackendEvent): ManagedEvent {
  const item = mapEvent(event)
  const status: ManagedEvent['status'] = event.status === 'completed' ? 'approved' : event.status
  return {
    id: event.id, status, working: item,
    published: status === 'approved' ? item : undefined,
    createdBy: currentUser?.id ?? '', updatedAt: event.updatedAt, history: [],
  }
}
function mapUser(user: BackendUser): BackendUser {
  return { ...user, group: user.group ?? null, groupId: user.groupId ?? null, organizationId: user.organizationId ?? null }
}
function dateBoundary(value: string, end = false): string {
  if (value.includes('T')) return value
  return value + (end ? 'T23:59:59+03:00' : 'T00:00:00+03:00')
}
function queryString(values: Record<string, string | number | undefined>): string {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(values)) {
    if (value !== undefined && value !== '') query.set(key, String(value))
  }
  return query.size ? '?' + query.toString() : ''
}
function mapSummaryRegistration(item: BackendRegistration): RegistrationView {
  const summary = item.event ?? {
    id: item.eventId, title: 'Мероприятие', startsAt: item.createdAt, endsAt: item.createdAt,
    location: 'Место проведения', status: 'approved',
  }
  const category = categoryFromBackend(summary.category)
  return {
    id: item.id, userId: currentUser?.id ?? '', eventId: item.eventId,
    createdAt: item.createdAt, status: item.status,
    event: {
      id: summary.id, title: summary.title, description: '',
      startsAt: summary.startsAt, endsAt: summary.endsAt || undefined,
      location: summary.location, category, cover: coverFor(category),
      organizerName: 'Организатор', featured: false, registrationOpen: eventOpen(summary.startsAt),
    },
    attendance: item.attended ? { registrationId: item.id, checkedAt: item.qrAttendedAt } : undefined,
    qrAttendedAt: item.qrAttendedAt,
  }
}
function mapMetrics(source: BackendMetric) {
  return {
    studentCount: source.studentCount,
    uniqueRegistered: source.uniqueRegisteredCount,
    registrations: source.registeredCount,
    visits: source.attendedCount,
    engagement: source.engagementRate,
    attendanceRate: source.attendanceRate,
  }
}
function mapBuckets(events: BackendEventAttendance[]) {
  const formatter = new Intl.DateTimeFormat('ru-RU', { day: '2-digit', month: 'short' })
  const buckets = new Map<string, { label: string; registrations: number; visits: number }>()
  for (const event of events) {
    const label = formatter.format(new Date(event.eventStartsAt))
    const current = buckets.get(label) ?? { label, registrations: 0, visits: 0 }
    current.registrations += event.registeredCount
    current.visits += event.attendedCount
    buckets.set(label, current)
  }
  return [...buckets.values()]
}
function mapCategories(events: BackendEventAttendance[]) {
  const labels: Record<EventData['category'], string> = {
    study: 'Учебные', sports: 'Спортивные', culture: 'Культурные', career: 'Карьерные', other: 'Другие',
  }
  const totals = new Map<EventData['category'], { category: EventData['category']; label: string; registrations: number; visits: number }>()
  for (const event of events) {
    const category = categoryFromBackend(event.category)
    const current = totals.get(category) ?? { category, label: labels[category], registrations: 0, visits: 0 }
    current.registrations += event.registeredCount
    current.visits += event.attendedCount
    totals.set(category, current)
  }
  return [...totals.values()]
}
function mapGroupAnalytics(group: BackendGroupAttendance, period: Period, students: BackendStudentAttendance[] = []): GroupAnalytics {
  const events = group.events ?? []
  return {
    period,
    group: { id: group.id, name: group.name, program: '' },
    metrics: mapMetrics(group),
    trend: mapBuckets(events),
    categories: mapCategories(events),
    students: students.map((student) => ({ id: student.id, fullName: student.fullName, registrations: student.registrations, visits: student.visits })),
  }
}
function mapCollegeAnalytics(source: BackendAttendance, period: Period): CollegeAnalytics {
  const events = source.events ?? []
  return {
    period,
    metrics: mapMetrics(source.statistics),
    trend: mapBuckets(events),
    categories: mapCategories(events),
    students: [],
    groups: source.groups.map((group) => ({ group: { id: group.id, name: group.name, program: '' }, metrics: mapMetrics(group) })),
  }
}
function eventPayload(data: EventData) {
  return {
    title: data.title, description: data.description, category: categoryToBackend(data.category),
    location: data.location, posterKey: data.cover, startsAt: data.startsAt,
    endsAt: data.endsAt || data.startsAt,
    capacity: null,
  }
}
function mapHistory(items: { id: string; toStatus: string; comment: string | null; createdAt: string }[]) {
  return items.map((item) => ({
    id: item.id,
    decision: item.toStatus === 'approved' ? 'approved' as const : 'rejected' as const,
    reason: item.comment ?? undefined, createdAt: item.createdAt, actorName: 'Сотрудник',
  }))
}

export type EventReview = { rating: number; advantages: string; disadvantages: string; wishes: string }

export type ReviewRatingCount = { rating: number; count: number }
export type ReviewStatistics = {
  totalReviews: number
  eventCount: number
  averageRating: number
  ratingDistribution: ReviewRatingCount[]
}
export type ReviewReport = {
  sentiment: string
  themes: string[]
  summary: string
  issues: string[]
  statistics?: ReviewStatistics
}

export const api = {
  async downloadCertificate(id: string): Promise<void> {
    const response = await fetch(`/api/v1/events/${encodeURIComponent(id)}/registrations/me/certificate.svg`, {
      credentials: 'include', cache: 'no-store',
    })
    if (!response.ok) {
      const body = await response.json().catch(() => undefined) as { error?: { code?: string; message?: string } } | undefined
      fail(response.status, body?.error?.code ?? 'certificate_failed', body?.error?.message ?? 'Не удалось скачать сертификат.')
    }
    if (!response.headers.get('Content-Type')?.startsWith('image/svg+xml')) {
      fail(502, 'invalid_response', 'Сервер не вернул сертификат.')
    }
    downloadBlob(await response.blob(), 'certificate.svg')
  },
  async ownReview(id: string, signal?: AbortSignal): Promise<EventReview | null> {
    return (await request<EventReview | null>(`/events/${encodeURIComponent(id)}/reviews/me`, { signal }))?.data ?? null
  },
  async submitEventReview(id: string, body: EventReview): Promise<void> {
    await request(`/events/${encodeURIComponent(id)}/reviews/me`, { method: 'POST', csrf: true, body })
  },
  async reviewReport(id: string, signal?: AbortSignal): Promise<ReviewReport | null> {
    return (await request<ReviewReport | null>(`/events/${encodeURIComponent(id)}/review-report`, { signal }))?.data ?? null
  },
  async generateReviewReport(id: string): Promise<ReviewReport> {
    const response = await request<ReviewReport>(`/events/${encodeURIComponent(id)}/review-report`, { method: 'POST', csrf: true })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул отчёт.')
    return response.data
  },
  async generateAllReviewsReport(): Promise<ReviewReport> {
    const response = await request<ReviewReport>('/admin/reviews/report', { method: 'POST', csrf: true })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул общую статистику отзывов.')
    return response.data
  },
  async me(signal?: AbortSignal): Promise<User | null> {
    try {
      const response = await request<{ user: BackendUser }>('/auth/me', { signal })
      if (!response?.data?.user) return null
      currentUser = mapUser(response.data.user)
      try { await getCSRFToken() } catch { /* authenticated reads remain available during temporary CSRF failure */ }
      return currentUser
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) {
        currentUser = null; csrfToken = null; csrfFlight = null
        return null
      }
      throw error
    }
  },

  async groups(signal?: AbortSignal): Promise<Group[]> {
    const response = await request<{ id: string; name: string }[]>('/groups', { signal })
    return (response?.data ?? []).map((group) => ({ ...group, program: '' }))
  },

  async login(data: LoginInput): Promise<Session> {
    const response = await request<{ user: BackendUser }>('/auth/login', { method: 'POST', body: { identifier: data.email, password: data.password } })
    if (!response?.data?.user) fail(502, 'invalid_response', 'Сервер не вернул пользователя.')
    csrfToken = null; csrfFlight = null
    currentUser = mapUser(response.data.user)
    const token = await getCSRFToken()
    return { user: currentUser, token }
  },

  async register(data: RegisterInput): Promise<Session> {
    const groups = await this.groups()
    const group = groups.find((item) => item.id === data.groupId)
    if (!group) fail(422, 'invalid_group', 'Выберите группу из списка.')
    const response = await request<{ user: BackendUser }>('/auth/register', {
      method: 'POST',
      body: { email: data.email, password: data.password, fullName: data.fullName, group: group.name },
    })
    if (!response?.data?.user) fail(502, 'invalid_response', 'Сервер не вернул пользователя.')
    csrfToken = null; csrfFlight = null
    currentUser = mapUser(response.data.user)
    const token = await getCSRFToken()
    return { user: currentUser, token }
  },

  async logout(): Promise<{ ok: boolean }> {
    try {
      await request<void>('/auth/logout', { method: 'POST', csrf: true })
    } catch (error) {
      if (!(error instanceof ApiError) || error.status !== 401) throw error
    }
    csrfToken = null; csrfFlight = null; currentUser = null
    return { ok: true }
  },

  async profile(data: ProfileInput): Promise<User> {
    const response = await request<{ user: BackendUser }>('/auth/me', {
      method: 'PATCH', body: data, csrf: true,
    })
    if (!response?.data?.user) fail(502, 'invalid_response', 'Сервер не вернул обновлённый профиль.')
    currentUser = mapUser(response.data.user)
    return currentUser
  },

  async events(filters: EventFilters, signal?: AbortSignal): Promise<EventPage> {
    const pageSize = filters.pageSize ?? 9
    const query = queryString({
      scope: filters.scope,
      q: filters.q, category: filters.category ? categoryToBackend(filters.category) : undefined,
      dateFrom: filters.from ? dateBoundary(filters.from) : undefined,
      dateTo: filters.to ? dateBoundary(filters.to, true) : undefined,
      page: filters.page ?? 1, pageSize,
      sort: filters.scope === 'past' ? 'startsAt' : filters.sort === 'latest' ? 'createdAt' : 'startsAt',
      order: filters.scope === 'past' || filters.sort === 'latest' ? 'desc' : 'asc',
    })
    const response = await request<BackendEvent[]>('/events' + query, { signal })
    return {
      items: (response?.data ?? []).map(mapEvent),
      total: response?.pagination?.totalItems ?? 0,
      page: response?.pagination?.page ?? filters.page ?? 1,
      pageSize: response?.pagination?.pageSize ?? pageSize,
    }
  },

  async event(id: string, signal?: AbortSignal): Promise<PublicEvent> {
    const response = await request<BackendEvent>('/events/' + encodeURIComponent(id), { signal })
    if (!response?.data) fail(404, 'not_found', 'Мероприятие не найдено.')
    return mapEvent(response.data)
  },

  async vkAccountStatus(signal?: AbortSignal): Promise<VKAccountStatus> {
    const response = await request<VKAccountStatus>('/me/vk-account', { signal })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул статус привязки ВКонтакте.')
    return response.data
  },

  async startVKAccountLink(profileUrl: string): Promise<VKAccountVerification> {
    const response = await request<VKAccountVerification>('/me/vk-account', {
      method: 'POST', body: { profileUrl: profileUrl.trim() }, csrf: true,
    })
    if (!response?.data?.verificationWord) fail(502, 'invalid_response', 'Сервер не вернул проверочное слово.')
    return response.data
  },

  async unlinkVKAccount(): Promise<void> {
    await request<{ unlinked: boolean }>('/me/vk-account', { method: 'DELETE', csrf: true })
  },

  async registrations(signal?: AbortSignal): Promise<RegistrationView[]> {
    const rows = await fetchAllPages(
      (page) => request<BackendRegistration[]>(
        '/me/registrations' + queryString({ page, pageSize: API_PAGE_SIZE, sort: 'createdAt', order: 'desc' }),
        { signal },
      ),
      (item) => item.id,
    )
    return rows.map(mapSummaryRegistration)
  },

  async attendance(signal?: AbortSignal): Promise<RegistrationView[]> {
    const rows = await this.registrations(signal)
    return rows.filter((item) => Boolean(item.attendance))
  },

  async markAttendance(eventId: string): Promise<void> {
    const response = await request<BackendRegistration>('/events/' + encodeURIComponent(eventId) + '/attendance/me', { method: 'POST', csrf: true })
    if (!response?.data?.attended) fail(502, 'invalid_response', 'Сервер не подтвердил посещение мероприятия.')
  },

  async join(id: string): Promise<Registration> {
    const response = await request<BackendRegistration>('/events/' + encodeURIComponent(id) + '/registrations', { method: 'POST', csrf: true })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул данные записи.')
    return { id: response.data.id, userId: currentUser?.id ?? '', eventId: id, createdAt: response.data.createdAt, status: response.data.status }
  },

  async cancel(_registrationId: string, eventId: string): Promise<Registration> {
    const response = await request<BackendRegistration>('/events/' + encodeURIComponent(eventId) + '/registrations/me', { method: 'DELETE', csrf: true })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул отменённую запись.')
    return { id: response.data.id, userId: currentUser?.id ?? '', eventId, createdAt: response.data.createdAt, status: response.data.status }
  },

  async overview(groupId: string, period: Period, signal?: AbortSignal): Promise<GroupAnalytics> {
    const common = {
      dateFrom: dateBoundary(period.from), dateTo: dateBoundary(period.to, true),
      category: period.category ? categoryToBackend(period.category) : undefined,
    }
    if (currentUser?.role === 'curator') {
      const response = await request<BackendCuratorDashboard>('/curator/dashboard' + queryString(common), { signal })
      const groups = response?.data?.groups ?? []
      if (groupId === 'all') {
        const events = groups.flatMap((group) => group.events ?? [])
        return {
          period,
          group: { id: 'all', name: 'Закреплённые группы', program: '' },
          metrics: mapMetrics(response?.data?.statistics ?? { studentCount: 0, uniqueRegisteredCount: 0, registeredCount: 0, attendedCount: 0, engagementRate: null, attendanceRate: null }),
          trend: mapBuckets(events),
          categories: mapCategories(events),
          students: groups.flatMap((group) => (group.students ?? []).map((student) => ({
            id: student.id, fullName: student.fullName, groupId: group.id, groupName: group.name,
            registrations: student.registrations, visits: student.visits,
          }))),
          groups: groups.map((group) => ({ group: { id: group.id, name: group.name, program: '' }, metrics: mapMetrics(group) })),
        }
      }
      const selected = groups.find((group) => group.id === groupId) ?? groups[0]
      if (!selected) fail(404, 'group_not_found', 'За вашей учётной записью не закреплена группа.')
      return mapGroupAnalytics(selected, period, selected.students)
    }
    const response = await request<BackendAttendance>('/admin/attendance' + queryString({ ...common, groupId }), { signal })
    const selected = response?.data?.groups?.find((group) => group.id === groupId)
    if (!selected) fail(404, 'group_not_found', 'Группа не найдена.')
    return mapGroupAnalytics(selected, period, selected.students ?? [])
  },

  async student(groupId: string, studentId: string, period: Period, signal?: AbortSignal): Promise<StudentDetail> {
    const curator = currentUser?.role === 'curator'
    const path = curator ? '/curator/groups/' : '/admin/groups/'
    const query = queryString({
      dateFrom: dateBoundary(period.from), dateTo: dateBoundary(period.to, true),
      category: period.category ? categoryToBackend(period.category) : undefined,
    })
    const response = await request<BackendStudentDetail>(
      path + encodeURIComponent(groupId) + '/students/' + encodeURIComponent(studentId) + query,
      { signal },
    )
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул историю студента.')
    const source = response.data
    const history: RegistrationView[] = source.history.map((item) => {
      const event = mapEvent(item.event)
      return {
        id: item.id, userId: item.userId, eventId: item.eventId,
        createdAt: item.createdAt, status: item.status,
        event,
        attendance: item.attended ? { registrationId: item.id } : undefined,
      }
    })
    const eventsForMetrics: BackendEventAttendance[] = history.map((item) => ({
      eventId: item.eventId, eventTitle: item.event.title,
      category: categoryToBackend(item.event.category),
      eventStartsAt: item.event.startsAt,
      registeredCount: item.status === 'active' ? 1 : 0,
      attendedCount: item.attendance ? 1 : 0,
      attendanceRate: item.status === 'active' ? (item.attendance ? 100 : 0) : null,
    }))
    return {
      student: source.student,
      group: { ...source.group, program: source.group.program ?? '' },
      activity: {
        period,
        metrics: mapMetrics(source.activity.metrics),
        trend: mapBuckets(eventsForMetrics),
        categories: mapCategories(eventsForMetrics),
        students: [],
      },
      history,
    }
  },

  async college(period: Period, signal?: AbortSignal): Promise<CollegeAnalytics> {
    const query = queryString({
      dateFrom: dateBoundary(period.from), dateTo: dateBoundary(period.to, true),
      category: period.category ? categoryToBackend(period.category) : undefined,
      groupId: period.groupId,
    })
    const response = await request<BackendAttendance>('/admin/attendance' + query, { signal })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул статистику посещаемости.')
    return mapCollegeAnalytics(response.data, period)
  },

  async adminGroups(signal?: AbortSignal): Promise<Group[]> {
    const response = await request<{ id: string; name: string; studentCount?: number }[]>('/admin/groups', { signal })
    return (response?.data ?? []).map((group) => ({ id: group.id, name: group.name, program: '' }))
  },

  async managedEvents(signal?: AbortSignal): Promise<ManagedEvent[]> {
    const isOrganizer = currentUser?.role === 'organizer'
    if (isOrganizer) {
      const rows = await fetchAllPages(
        (page) => request<BackendEvent[]>(
          '/organizer/events' + queryString({ page, pageSize: API_PAGE_SIZE, sort: 'updatedAt', order: 'desc' }),
          { signal },
        ),
        (event) => event.id,
      )
      return rows.map(mapManaged)
    }
    const statuses: ManagedEvent['status'][] = ['draft', 'pending', 'approved', 'rejected']
    // At most four requests run concurrently (one per status); pages within each
    // status are loaded sequentially by fetchAllPages.
    const statusRows = await Promise.all(statuses.map((status) => fetchAllPages(
      (page) => request<BackendEvent[]>(
        '/admin/events' + queryString({ status, page, pageSize: API_PAGE_SIZE, sort: 'updatedAt', order: 'desc' }),
        { signal },
      ),
      (event) => event.id,
    )))
    const unique = new Map<string, BackendEvent>()
    for (const rows of statusRows) for (const event of rows) unique.set(event.id, event)
    return [...unique.values()].map(mapManaged)
  },

  async managedEvent(id: string, signal?: AbortSignal): Promise<ManagedEvent> {
    const isOrganizer = currentUser?.role === 'organizer'
    const path = (isOrganizer ? '/organizer/events/' : '/admin/events/') + encodeURIComponent(id)
    const response = await request<BackendEvent>(path, { signal })
    if (!response?.data) fail(404, 'not_found', 'Мероприятие не найдено.')
    const result = mapManaged(response.data)
    if (!isOrganizer) {
      try {
        const logs = await fetchAllPages(
          (page) => request<{ id: string; toStatus: string; comment: string | null; createdAt: string }[]>(
            '/admin/events/' + encodeURIComponent(id) + '/moderation-logs' +
              queryString({ page, pageSize: API_PAGE_SIZE, sort: 'createdAt', order: 'asc' }),
            { signal },
          ),
          (log) => log.id,
        )
        result.history = mapHistory(logs)
      } catch { /* the event remains readable if history is temporarily unavailable */ }
    }
    return result
  },

  async pending(signal?: AbortSignal): Promise<ManagedEvent[]> {
    const rows = await fetchAllPages(
      (page) => request<BackendEvent[]>(
        '/admin/events' + queryString({ status: 'pending', page, pageSize: API_PAGE_SIZE, sort: 'createdAt', order: 'asc' }),
        { signal },
      ),
      (event) => event.id,
    )
    return rows.map(mapManaged)
  },

  async demoAvailable(signal?: AbortSignal): Promise<boolean> {
    return (await request<boolean>('/demo/availability', { signal }))?.data === true
  },

  async saveEvent(data: EventData, id?: string): Promise<ManagedEvent> {
    const role = currentUser?.role
    if (role !== 'organizer' && !(role === 'admin' && !id)) fail(403, 'forbidden', 'Действие недоступно для вашей роли.')
    const prefix = role === 'admin' ? '/admin/events' : '/organizer/events'
    const path = id ? `${prefix}/${encodeURIComponent(id)}` : prefix
    const response = await request<BackendEvent>(path, { method: id ? 'PATCH' : 'POST', body: eventPayload(data), csrf: true })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул мероприятие.')
    return mapManaged(response.data)
  },

  async review(id: string, action: 'submit' | 'approve' | 'reject', reason?: string): Promise<ManagedEvent> {
    const organizer = action === 'submit'
    const path = organizer
      ? '/organizer/events/' + encodeURIComponent(id) + '/submit'
      : '/admin/events/' + encodeURIComponent(id) + '/' + action
    const response = await request<BackendEvent>(path, {
      method: 'POST', body: action === 'reject' ? { reason } : undefined, csrf: true,
    })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул обновлённый статус.')
    return mapManaged(response.data)
  },

  async participants(id: string, signal?: AbortSignal): Promise<ParticipantList> {
    const organizer = currentUser?.role === 'organizer'
    const prefix = organizer ? '/organizer/events/' : '/admin/events/'
    const [active, cancelled, event] = await Promise.all([
      fetchAllPages(
        (page) => request<BackendParticipant[]>(
          prefix + encodeURIComponent(id) + '/registrations' +
            queryString({ page, pageSize: API_PAGE_SIZE, status: 'active', sort: 'createdAt', order: 'asc' }),
          { signal },
        ),
        (item) => item.id,
      ),
      fetchAllPages(
        (page) => request<BackendParticipant[]>(
          prefix + encodeURIComponent(id) + '/registrations' +
            queryString({ page, pageSize: API_PAGE_SIZE, status: 'cancelled', sort: 'createdAt', order: 'asc' }),
          { signal },
        ),
        (item) => item.id,
      ),
      this.managedEvent(id, signal),
    ])
    const unique = new Map<string, BackendParticipant>()
    for (const item of [...active, ...cancelled]) unique.set(item.id, item)
    const items = [...unique.values()].map((item) => mapParticipant(item, id))
    return { event, items, attendanceOpen: Date.now() >= Date.parse(event.working.endsAt ?? event.working.startsAt) }
  },

  async mark(): Promise<never> {
    fail(501, 'not_supported', 'Отметка посещения администратором пока не предоставлена серверным API.')
  },

  async exportParticipants(id: string, filters: ParticipantExportFilters): Promise<number> {
    const organizer = currentUser?.role === 'organizer'
    const prefix = organizer ? '/organizer/events/' : '/admin/events/'
    const query = buildParticipantsExportQuery(filters)
    const response = await fetch('/api/v1' + prefix + encodeURIComponent(id) + '/registrations/export.csv?' + query, { credentials: 'include', cache: 'no-store' })
    if (!response.ok) {
      const error = await response.json().catch(() => undefined) as { error?: { code?: string; message?: string } } | undefined
      fail(response.status, error?.error?.code ?? 'export_failed', error?.error?.message ?? 'Не удалось скачать CSV.')
    }
    const countHeader = response.headers.get('X-Export-Count')
    const exportedCount = countHeader === null ? Number.NaN : Number(countHeader)
    if (!Number.isSafeInteger(exportedCount) || exportedCount < 0) {
      fail(502, 'invalid_response', 'Сервер не вернул количество строк CSV.')
    }
    const blob = await response.blob()
    const url = URL.createObjectURL(blob)
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = 'campus-event-participants.csv'
    anchor.click()
    URL.revokeObjectURL(url)
    return exportedCount
  },


  async adminOrganizations(signal?: AbortSignal): Promise<AdminOrganization[]> {
    const response = await request<AdminOrganization[]>('/admin/organizations', { signal })
    return response?.data ?? []
  },

  async createAdminOrganization(name: string): Promise<AdminOrganization> {
    const response = await request<AdminOrganization>('/admin/organizations', { method: 'POST', body: { name: name.trim() }, csrf: true })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул созданную организацию.')
    return response.data
  },

  async updateAdminOrganization(id: string, name: string): Promise<AdminOrganization> {
    const response = await request<AdminOrganization>('/admin/organizations/' + encodeURIComponent(id), {
      method: 'PATCH', body: { name: name.trim() }, csrf: true,
    })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул обновлённую организацию.')
    return response.data
  },

  async adminGroupDirectory(signal?: AbortSignal): Promise<AdminStudentGroup[]> {
    const response = await request<AdminStudentGroup[]>('/admin/groups', { signal })
    return response?.data ?? []
  },

  async createAdminGroup(name: string): Promise<AdminStudentGroup> {
    const response = await request<AdminStudentGroup>('/admin/groups', { method: 'POST', body: { name: name.trim() }, csrf: true })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул созданную учебную группу.')
    return response.data
  },

  async updateAdminGroup(id: string, name: string): Promise<AdminStudentGroup> {
    const response = await request<AdminStudentGroup>('/admin/groups/' + encodeURIComponent(id), {
      method: 'PATCH', body: { name: name.trim() }, csrf: true,
    })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул обновлённую учебную группу.')
    return response.data
  },

  async adminCurators(signal?: AbortSignal): Promise<AdminCurator[]> {
    const response = await request<AdminCurator[]>('/admin/curators', { signal })
    return response?.data ?? []
  },

  async createAdminCurator(fullName: string, groupName: string, password: string): Promise<AdminCurator> {
    const response = await request<AdminCurator>('/admin/curators', {
      method: 'POST', body: { fullName: fullName.trim(), groupName: groupName.trim(), password }, csrf: true,
    })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул созданную учётную запись куратора.')
    return response.data
  },

  async assignAdminGroupCurator(groupId: string, curatorId: string): Promise<AdminStudentGroup> {
    const response = await request<AdminStudentGroup>('/admin/groups/' + encodeURIComponent(groupId) + '/curator', {
      method: 'PUT', body: { curatorId }, csrf: true,
    })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул назначение куратора.')
    return response.data
  },

  async removeAdminGroupCurator(groupId: string): Promise<void> {
    await request<void>('/admin/groups/' + encodeURIComponent(groupId) + '/curator', { method: 'DELETE', csrf: true })
  },

  async adminOrganizers(signal?: AbortSignal): Promise<AdminOrganizer[]> {
    const response = await request<AdminOrganizer[]>('/admin/organizers', { signal })
    return response?.data ?? []
  },

  async assignAdminOrganizerOrganization(organizerId: string, organizationId: string): Promise<AdminOrganizer> {
    const response = await request<AdminOrganizer>('/admin/organizers/' + encodeURIComponent(organizerId) + '/organization', {
      method: 'PUT', body: { organizationId }, csrf: true,
    })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул привязку организатора к организации.')
    return response.data
  },

  async adminOrganizerInvites(signal?: AbortSignal): Promise<AdminOrganizerInvite[]> {
    const response = await request<AdminOrganizerInvite[]>('/admin/organizer-invites', { signal })
    return response?.data ?? []
  },

  async createAdminOrganizerInvite(organizationId: string, expiresInHours: number): Promise<CreatedAdminOrganizerInvite> {
    const response = await request<CreatedAdminOrganizerInvite>('/admin/organizer-invites', {
      method: 'POST', body: { organizationId, expiresInHours }, csrf: true,
    })
    if (!response?.data?.invite?.id || !response.data.token) fail(502, 'invalid_response', 'Сервер не вернул ссылку приглашения.')
    return response.data
  },

  async revokeAdminOrganizerInvite(inviteId: string): Promise<void> {
    await request<void>('/admin/organizer-invites/' + encodeURIComponent(inviteId), { method: 'DELETE', csrf: true })
  },

  async inspectOrganizerInvite(inviteToken: string, signal?: AbortSignal): Promise<OrganizerInvitePreview> {
    const response = await request<OrganizerInvitePreview>('/auth/organizer-invites/inspect', {
      method: 'POST', body: { inviteToken }, signal,
    })
    if (!response?.data) fail(502, 'invalid_response', 'Сервер не вернул сведения о приглашении.')
    return response.data
  },

  async acceptOrganizerInvite(payload: OrganizerInvitePayload): Promise<Session> {
    const response = await request<{ user: BackendUser }>('/auth/organizer-invites/accept', { method: 'POST', body: payload })
    if (!response?.data?.user) fail(502, 'invalid_response', 'Сервер не вернул данные нового организатора.')
    csrfToken = null
    csrfFlight = null
    currentUser = mapUser(response.data.user)
    const token = await getCSRFToken()
    return { user: currentUser, token }
  },

  async ai(_data: Period & { groupId?: string }, _signal: AbortSignal): Promise<AiReport> {
    void _data
    void _signal
    fail(501, 'not_supported', 'AI-рекомендации пока не подключены к серверному API.')
  },

  async reset(): Promise<{ ok: boolean }> {
    fail(501, 'not_supported', 'Сброс демоданных недоступен в рабочем режиме.')
  },
}
