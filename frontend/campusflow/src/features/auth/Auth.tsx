import { useMutation, useQuery } from '@tanstack/react-query'
import { useRef, type FormEvent } from 'react'
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import { CalendarDays, ChartNoAxesColumn, UsersRound } from 'lucide-react'
import { accountPath, establishSession, publicKey, registrationDestination } from '../../app/data'
import { boardPath, eventBackPath } from '../../app/paths'
import { Button, Field, Notice, fieldAria, focusInvalid, usePageTitle } from '../../components/ui'
import { demoAccounts, demoPassword, roleLabels, type RegisterInput, type Role } from '../../domain/model'
import { api, fieldsOf, messageOf } from '../../lib/api'
import { api as liveApi } from '../../lib/api.live'
import { mockMode } from '../../lib/config'
import styles from './auth.module.css'

const liveDemoIdentifiers: Record<Role, string> = {
  ...demoAccounts,
  curator: 'curator@campusflow.test',
  organizer: 'organizer@campusflow.test',
}

const demoRoles = [
  { role: 'student', icon: CalendarDays, description: 'Афиша и мои записи' },
  { role: 'organizer', icon: CalendarDays, description: 'Создание мероприятий и отзывы' },
  { role: 'curator', icon: UsersRound, description: 'Студенты и активность группы' },
  { role: 'admin', icon: ChartNoAxesColumn, description: 'События, модерация и аналитика' },
] as const

function AuthPage({ mode }: { mode: 'login' | 'register' }) {
  const isRegister = mode === 'register'
  const title = isRegister ? 'Создать аккаунт' : 'Войти в CampusFlow'
  const navigate = useNavigate()
  const { state } = useLocation()
  const [params] = useSearchParams()
  const returnTo = registrationDestination(params.get('returnTo'))
  const returnState = returnTo ? { back: eventBackPath((state as { back?: unknown } | null)?.back) } : undefined
  const suffix = returnTo ? `?returnTo=${encodeURIComponent(returnTo)}` : ''
  const form = useRef<HTMLFormElement>(null)
  const groupList = useQuery({ queryKey: [...publicKey, 'groups'], queryFn: ({ signal }) => api.groups(signal), enabled: isRegister })
  const demoAvailability = useQuery({ queryKey: [...publicKey, 'demo-availability'], queryFn: ({ signal }) => liveApi.demoAvailable(signal), enabled: !mockMode })
  const busy = useRef(false)
  usePageTitle(title, true)

  const auth = useMutation({
    mutationFn: ({ data, demo }: { data: RegisterInput; demo: boolean }) => isRegister && !demo ? api.register(data) : api.login(data),
    onSuccess: async (session) => {
      await establishSession(session)
      const destination = session.user.role === 'student' && returnTo ? returnTo : accountPath[session.user.role]
      void navigate(destination, { replace: true, state: destination === returnTo ? returnState : undefined })
    },
    onError: () => {
      if (form.current) {
        form.current.querySelectorAll<HTMLInputElement>('input[type="password"]').forEach((input) => { input.value = '' })
        focusInvalid(form.current)
      }
    },
    onSettled: () => { busy.current = false },
  })

  function run(data: RegisterInput, demo = false) {
    if (busy.current) return
    busy.current = true
    auth.mutate({ data, demo })
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const data = new FormData(event.currentTarget)
    const get = (key: string) => String(data.get(key) ?? '')
    run({ email: get(isRegister ? 'email' : 'identifier'), password: get('password'), fullName: get('fullName'), groupId: get('groupId'), confirmation: get('confirmation') })
  }

  function demo(role: Role) {
    const email = mockMode && role !== 'organizer' ? demoAccounts[role] : liveDemoIdentifiers[role]
    run({ email, password: mockMode ? demoPassword : 'CampusDemo2026!', fullName: '', confirmation: '', groupId: '' }, true)
  }

  const fields = fieldsOf(auth.error)

  return <div className={`container page-space ${styles.auth}`}>
    <Link className={styles.back} to={returnTo?.split('?')[0] ?? boardPath} state={returnState}>{returnTo ? 'К событию' : 'К афише'}</Link>
    <div className={styles.authGrid} data-pixel-entry>
      <section className={styles.formCard} aria-labelledby="auth-title">
        <h1 id="auth-title">{title}</h1>
        <p className="muted">{isRegister ? 'Студенческий аккаунт для записи на мероприятия.' : returnTo ? 'Войдите как студент, чтобы продолжить запись на мероприятие.' : 'Войдите в личный кабинет.'}</p>
        {mockMode && <Notice>Используйте вымышленные данные. Вход работает в демонстрационном режиме.</Notice>}
        <form className="form" ref={form} onSubmit={submit} noValidate aria-busy={auth.isPending}>
          {isRegister && <>
            <Field id="auth-name" label="Имя и фамилия" error={fields.fullName}>
              <input id="auth-name" name="fullName" className="control" required maxLength={100} autoComplete="off"
                {...fieldAria('auth-name', fields.fullName)} />
            </Field>
            <Field id="auth-group" label="Группа" error={fields.groupId}>
              <select id="auth-group" name="groupId" className="control" defaultValue="" required
                disabled={groupList.isPending || groupList.isError} {...fieldAria('auth-group', fields.groupId)}>
                <option value="">{groupList.isPending ? 'Загрузка групп…' : 'Выберите группу'}</option>
                {groupList.data?.map((group) => <option key={group.id} value={group.id}>{group.name}{group.program ? ' — ' + group.program : ''}</option>)}
              </select>
            </Field>
            {groupList.isError && <Notice tone="danger">
              Не удалось загрузить группы. <Button variant="quiet" onClick={() => void groupList.refetch()}>Повторить</Button>
            </Notice>}
          </>}
          <Field id={isRegister ? 'auth-email' : 'auth-identifier'}
            label={isRegister ? 'Электронная почта' : 'Электронная почта или ФИО'}
            error={isRegister ? fields.email : fields.identifier}>
            <input id={isRegister ? 'auth-email' : 'auth-identifier'}
              name={isRegister ? 'email' : 'identifier'} type={isRegister ? 'email' : 'text'}
              className="control" autoComplete="username" maxLength={isRegister ? 150 : 254} required
              placeholder={isRegister ? 'name@example.test' : 'ФИО куратора или name@example.test'}
              {...fieldAria(isRegister ? 'auth-email' : 'auth-identifier', isRegister ? fields.email : fields.identifier)} />
          </Field>
          <Field id="auth-password" label={mockMode ? 'Демопароль' : 'Пароль'} error={fields.password}
            hint={isRegister ? 'Минимум 12 символов.' : undefined}>
            <input id="auth-password" type="password" name="password" className="control"
              autoComplete={isRegister ? 'new-password' : 'current-password'} maxLength={128} required
              {...fieldAria('auth-password', fields.password, isRegister)} />
          </Field>
          {isRegister && <Field id="auth-confirm" label="Повторите пароль" error={fields.confirmation}>
            <input id="auth-confirm" type="password" name="confirmation" className="control" autoComplete="new-password"
              maxLength={128} required {...fieldAria('auth-confirm', fields.confirmation)} />
          </Field>}
          {auth.isError && <Notice tone="danger">{messageOf(auth.error)}</Notice>}
          <Button type="submit" disabled={auth.isPending || (isRegister && !groupList.isSuccess)}>
            {auth.isPending ? 'Проверяем данные…' : isRegister ? 'Создать аккаунт' : 'Войти'}
          </Button>
        </form>
        <p className="small">{isRegister ? 'Уже есть аккаунт? ' : 'Впервые на CampusFlow? '}
          <Link className="text-link" to={`${isRegister ? '/login' : '/register'}${suffix}`} state={returnState}>
            {isRegister ? 'Войти' : 'Создать студенческий аккаунт'}
          </Link>
        </p>
      </section>
      {((mockMode && !isRegister) || demoAvailability.data) && <aside className={styles.demoCard}>
        <h2>Быстрый демо-вход</h2>
        <p>Выберите роль и откройте её кабинет.</p>
        <div className={styles.demoRoles}>
          {demoRoles.filter(({ role }) => !mockMode || role !== 'organizer').map(({ role, icon: Icon, description }) => <button
            type="button" className={styles.roleButton} key={role} onClick={() => demo(role)} disabled={auth.isPending}
          >
            <span className={styles.roleIcon}><Icon size={20} aria-hidden="true" /></span>
            <span><strong>{roleLabels[role]}</strong><small>{description}</small></span>
          </button>)}
        </div>
      </aside>}
    </div>
  </div>
}

export function Login() {
  return <AuthPage mode="login" />
}

export function Register() {
  return <AuthPage mode="register" />
}
