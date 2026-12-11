import { ApiError } from '@/shared/api/errors';
import { apiRequest, type ApiRequestOptions } from '@/shared/api/client';
import type { ApiSuccess } from '@/shared/api/types';
import type { User } from '@/shared/types/common';

export type RegisterPayload = {
  fullName: string;
  group: string;
  email: string;
  password: string;
};

export type AuthRequester = <T>(
  path: string,
  options?: ApiRequestOptions,
) => Promise<ApiSuccess<T> | undefined>;

export type AuthSessionState = {
  user: User | null;
  csrfToken: string | null;
  error: string | null;
};

export type AuthenticatedSession = {
  user: User;
  csrfToken: string;
};

export class SessionEstablishmentError extends Error {
  readonly user: User;
  readonly originalError: unknown;

  constructor(user: User, originalError: unknown) {
    super(authErrorMessage(originalError));
    this.name = 'SessionEstablishmentError';
    this.user = user;
    this.originalError = originalError;
  }
}

const defaultRequester: AuthRequester = apiRequest;

function isUnauthorized(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401;
}

function isCSRFRejected(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403 && error.code === 'csrf_failed';
}

function readUser(data: { user?: User } | undefined): User {
  if (!data?.user || !data.user.id || !data.user.role) {
    throw new ApiError(502, {
      code: 'invalid_response',
      message: 'Сервер вернул некорректные данные пользователя.',
    });
  }
  return data.user;
}

export function authErrorMessage(error: unknown): string {
  if (!(error instanceof ApiError)) {
    return 'Не удалось выполнить запрос. Попробуйте ещё раз.';
  }

  switch (error.code) {
    case 'network_error':
      return 'Не удалось связаться с сервером. Проверьте подключение и повторите попытку.';
    case 'rate_limited':
      return 'Слишком много попыток. Пожалуйста, попробуйте позже.';
    case 'invalid_credentials':
      return 'Неверный email/ФИО куратора или пароль.';
    case 'email_already_exists':
      return 'Аккаунт с таким email уже существует.';
    case 'invalid_group':
      return 'Группа не найдена или за ней не закреплён куратор. Проверьте номер группы.';
    case 'validation_error':
      return 'Проверьте правильность заполнения полей.';
    case 'unauthorized':
      return 'Сессия истекла. Войдите в аккаунт ещё раз.';
    default:
      return error.message || 'Не удалось выполнить запрос. Попробуйте ещё раз.';
  }
}

export function createAuthSessionClient(request: AuthRequester = defaultRequester) {
  let csrfToken: string | null = null;
  let csrfFlight: Promise<string> | null = null;
  let initializationFlight: Promise<AuthSessionState> | null = null;
  let generation = 0;

  function clearCSRFToken(): void {
    generation += 1;
    csrfToken = null;
    csrfFlight = null;
  }

  function getCSRFToken(): Promise<string> {
    if (csrfToken) return Promise.resolve(csrfToken);
    if (csrfFlight) return csrfFlight;

    const currentGeneration = generation;
    const flight = request<{ csrfToken: string }>('/auth/csrf', {
      method: 'GET',
      cache: 'no-store',
    }).then((response) => {
      const token = response?.data?.csrfToken;
      if (!token || typeof token !== 'string') {
        throw new ApiError(502, {
          code: 'invalid_response',
          message: 'Сервер не вернул CSRF-токен.',
        });
      }
      if (currentGeneration === generation) csrfToken = token;
      return token;
    }).finally(() => {
      if (currentGeneration === generation && csrfFlight === flight) {
        csrfFlight = null;
      }
    });

    csrfFlight = flight;
    return flight;
  }

  async function loadCurrentSession(): Promise<AuthSessionState> {
    let user: User;
    try {
      const response = await request<{ user: User }>('/auth/me', {
        method: 'GET',
        cache: 'no-store',
      });
      user = readUser(response?.data);
    } catch (error) {
      if (isUnauthorized(error)) {
        clearCSRFToken();
        return { user: null, csrfToken: null, error: null };
      }
      return { user: null, csrfToken: null, error: authErrorMessage(error) };
    }

    try {
      const token = await getCSRFToken();
      return { user, csrfToken: token, error: null };
    } catch (error) {
      if (isUnauthorized(error)) {
        clearCSRFToken();
        return { user: null, csrfToken: null, error: null };
      }
      // /me already confirmed the session. A transient CSRF failure must not
      // turn an authenticated user into a guest.
      return { user, csrfToken: null, error: authErrorMessage(error) };
    }
  }

  async function establishSession(
    path: '/auth/login' | '/auth/register',
    body: { email: string; password: string } | RegisterPayload,
  ): Promise<AuthenticatedSession> {
    const response = await request<{ user: User }>(path, {
      method: 'POST',
      body,
    });
    const user = readUser(response?.data);

    // Login/register replaced the browser's HttpOnly cookie. Never reuse a
    // CSRF token from an earlier session.
    clearCSRFToken();
    initializationFlight = null;
    try {
      const token = await getCSRFToken();
      return { user, csrfToken: token };
    } catch (error) {
      throw new SessionEstablishmentError(user, error);
    }
  }

  return {
    initialize(): Promise<AuthSessionState> {
      // A module-level client is shared by StrictMode's mount/unmount/remount.
      // The CSRF rotation endpoint therefore runs once during initial startup.
      if (!initializationFlight) initializationFlight = loadCurrentSession();
      return initializationFlight;
    },

    refresh(): Promise<AuthSessionState> {
      initializationFlight = loadCurrentSession();
      return initializationFlight;
    },

    getCSRFToken,

    login(email: string, password: string): Promise<AuthenticatedSession> {
      return establishSession('/auth/login', { email, password });
    },

    register(payload: RegisterPayload): Promise<AuthenticatedSession> {
      return establishSession('/auth/register', payload);
    },

    async logout(token?: string): Promise<void> {
      const finishLogout = () => {
        clearCSRFToken();
        initializationFlight = null;
      };

      try {
        let csrf = token ?? await getCSRFToken();
        try {
          await request<void>('/auth/logout', {
            method: 'POST',
            csrfToken: csrf,
            cache: 'no-store',
          });
        } catch (error) {
          if (!isCSRFRejected(error)) throw error;

          // The server may have rotated the CSRF token in another request.
          // Fetch the current token and retry logout once.
          clearCSRFToken();
          csrf = await getCSRFToken();
          await request<void>('/auth/logout', {
            method: 'POST',
            csrfToken: csrf,
            cache: 'no-store',
          });
        }
      } catch (error) {
        if (isUnauthorized(error)) {
          // An expired or already-revoked session is already logged out on
          // the server. Authentication middleware also clears its cookie.
          finishLogout();
          return;
        }
        throw error;
      }

      finishLogout();
    },

    clearCSRFToken,
  };
}

export const authSessionClient = createAuthSessionClient();
