import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '@/shared/api/errors';
import type { ApiRequestOptions } from '@/shared/api/client';
import type { ApiSuccess } from '@/shared/api/types';
import {
  authErrorMessage,
  createAuthSessionClient,
  type AuthRequester,
} from '@/features/auth/auth-session';
import type { User } from '@/shared/types/common';

const student: User = {
  id: 'student-1',
  email: 'student@example.edu',
  fullName: 'Иван Иванов',
  group: 'ИС-21',
  role: 'student',
  createdAt: '2026-12-09T08:00:00Z',
};

function createRequester(
  handler: (path: string, options?: Parameters<AuthRequester>[1]) => Promise<unknown>,
) {
  const calls: Array<{ path: string; options?: Parameters<AuthRequester>[1] }> = [];
  const requester: AuthRequester = async <T>(path: string, options?: ApiRequestOptions) => {
    calls.push({ path, options });
    return await handler(path, options) as ApiSuccess<T> | undefined;
  };
  return { requester, calls };
}

describe('auth session client initialization', () => {
  it('shares one initialization and one rotating CSRF request across repeated calls', async () => {
    const { requester, calls } = createRequester(async (path) => {
      if (path === '/auth/me') return { data: { user: student } };
      if (path === '/auth/csrf') return { data: { csrfToken: 'csrf-once' } };
      throw new Error(`Unexpected endpoint: ${path}`);
    });
    const client = createAuthSessionClient(requester);

    const first = client.initialize();
    const second = client.initialize();
    expect(second).toBe(first);

    await expect(Promise.all([first, second])).resolves.toEqual([
      { user: student, csrfToken: 'csrf-once', error: null },
      { user: student, csrfToken: 'csrf-once', error: null },
    ]);
    expect(calls.map((call) => call.path)).toEqual(['/auth/me', '/auth/csrf']);
  });

  it('deduplicates parallel CSRF requests and caches the result only in memory', async () => {
    let finishRequest: ((value: unknown) => void) | undefined;
    const { requester, calls } = createRequester(async () => new Promise((resolve) => {
      finishRequest = resolve;
    }));
    const client = createAuthSessionClient(requester);

    const first = client.getCSRFToken();
    const second = client.getCSRFToken();
    expect(second).toBe(first);
    finishRequest?.({ data: { csrfToken: 'csrf-memory-only' } });

    await expect(Promise.all([first, second])).resolves.toEqual([
      'csrf-memory-only',
      'csrf-memory-only',
    ]);
    await expect(client.getCSRFToken()).resolves.toBe('csrf-memory-only');
    expect(calls).toHaveLength(1);
  });

  it('treats a 401 as a guest session', async () => {
    const { requester } = createRequester(async () => {
      throw new ApiError(401, { code: 'unauthorized', message: 'Unauthorized' });
    });
    const client = createAuthSessionClient(requester);

    await expect(client.initialize()).resolves.toEqual({
      user: null,
      csrfToken: null,
      error: null,
    });
  });

  it('does not convert a network error into an unauthenticated guest', async () => {
    const { requester } = createRequester(async () => {
      throw new ApiError(0, { code: 'network_error', message: 'Network unavailable' });
    });
    const client = createAuthSessionClient(requester);

    const result = await client.initialize();
    expect(result.user).toBeNull();
    expect(result.error).toContain('сервером');
  });

  it('keeps the authenticated user when CSRF retrieval temporarily fails', async () => {
    const { requester } = createRequester(async (path) => {
      if (path === '/auth/me') return { data: { user: student } };
      throw new ApiError(0, { code: 'network_error', message: 'Network unavailable' });
    });
    const client = createAuthSessionClient(requester);

    const result = await client.initialize();
    expect(result.user).toEqual(student);
    expect(result.csrfToken).toBeNull();
    expect(result.error).toContain('сервером');
  });
});

describe('login, registration and logout API integration', () => {
  it('sends only the registration contract fields and obtains CSRF after registration', async () => {
    const { requester, calls } = createRequester(async (path) => {
      if (path === '/auth/register') return { data: { user: student } };
      if (path === '/auth/csrf') return { data: { csrfToken: 'csrf-after-register' } };
      throw new Error(`Unexpected endpoint: ${path}`);
    });
    const client = createAuthSessionClient(requester);

    await expect(client.register({
      fullName: 'Иван Иванов',
      group: 'ИС-21',
      email: 'student@example.edu',
      password: 'correct-horse-123',
    })).resolves.toEqual({ user: student, csrfToken: 'csrf-after-register' });

    expect(calls[0]?.path).toBe('/auth/register');
    expect(calls[0]?.options?.body).toEqual({
      fullName: 'Иван Иванов',
      group: 'ИС-21',
      email: 'student@example.edu',
      password: 'correct-horse-123',
    });
    expect(calls[1]?.path).toBe('/auth/csrf');
  });

  it('posts login credentials and requests a fresh CSRF token', async () => {
    const { requester, calls } = createRequester(async (path) => {
      if (path === '/auth/login') return { data: { user: student } };
      if (path === '/auth/csrf') return { data: { csrfToken: 'csrf-after-login' } };
      throw new Error(`Unexpected endpoint: ${path}`);
    });
    const client = createAuthSessionClient(requester);

    await expect(client.login('student@example.edu', 'correct-horse-123')).resolves.toEqual({
      user: student,
      csrfToken: 'csrf-after-login',
    });
    expect(calls[0]?.options?.body).toEqual({
      email: 'student@example.edu',
      password: 'correct-horse-123',
    });
  });

  it('treats an expired server session as an already completed logout', async () => {
    const unauthorized = () => new ApiError(401, {
      code: 'unauthorized',
      message: 'Authentication is required.',
    });
    const { requester, calls } = createRequester(async (path) => {
      if (path === '/auth/login') return { data: { user: student } };
      if (path === '/auth/csrf') return { data: { csrfToken: 'csrf-active' } };
      if (path === '/auth/logout' || path === '/auth/me') throw unauthorized();
      throw new Error(`Unexpected endpoint: ${path}`);
    });
    const client = createAuthSessionClient(requester);

    await client.login('student@example.edu', 'correct-horse-123');
    await expect(client.logout()).resolves.toBeUndefined();
    await expect(client.initialize()).resolves.toEqual({
      user: null,
      csrfToken: null,
      error: null,
    });
    expect(calls.filter((call) => call.path === '/auth/logout')).toHaveLength(1);
  });

  it('completes logout when the session is already unavailable during CSRF retrieval', async () => {
    const { requester, calls } = createRequester(async (path) => {
      if (path === '/auth/csrf') {
        throw new ApiError(401, { code: 'unauthorized', message: 'Authentication is required.' });
      }
      throw new Error(`Unexpected endpoint: ${path}`);
    });
    const client = createAuthSessionClient(requester);

    await expect(client.logout()).resolves.toBeUndefined();
    expect(calls.map((call) => call.path)).toEqual(['/auth/csrf']);
  });

  it('refreshes a rejected CSRF token and retries logout once', async () => {
    let logoutCalls = 0;
    let csrfCalls = 0;
    const { requester, calls } = createRequester(async (path) => {
      if (path === '/auth/login') return { data: { user: student } };
      if (path === '/auth/csrf') {
        csrfCalls += 1;
        return { data: { csrfToken: csrfCalls === 1 ? 'csrf-initial' : 'csrf-refreshed' } };
      }
      if (path === '/auth/logout') {
        logoutCalls += 1;
        if (logoutCalls === 1) {
          throw new ApiError(403, { code: 'csrf_failed', message: 'CSRF token is missing or invalid.' });
        }
        return undefined;
      }
      throw new Error(`Unexpected endpoint: ${path}`);
    });
    const client = createAuthSessionClient(requester);

    await client.login('student@example.edu', 'correct-horse-123');
    await expect(client.logout('csrf-stale')).resolves.toBeUndefined();

    const logoutCallsWithTokens = calls
      .filter((call) => call.path === '/auth/logout')
      .map((call) => call.options?.csrfToken);
    expect(logoutCallsWithTokens).toEqual(['csrf-stale', 'csrf-refreshed']);
    expect(csrfCalls).toBe(2);
  });

  it('does not clear local session state when logout fails', async () => {
    let logoutShouldFail = true;
    const { requester, calls } = createRequester(async (path) => {
      if (path === '/auth/login') return { data: { user: student } };
      if (path === '/auth/csrf') return { data: { csrfToken: 'csrf-active' } };
      if (path === '/auth/logout' && logoutShouldFail) {
        throw new ApiError(500, { code: 'internal_error', message: 'Server error' });
      }
      if (path === '/auth/logout') return undefined;
      throw new Error(`Unexpected endpoint: ${path}`);
    });
    const client = createAuthSessionClient(requester);
    await client.login('student@example.edu', 'correct-horse-123');

    await expect(client.logout()).rejects.toBeInstanceOf(ApiError);
    await expect(client.getCSRFToken()).resolves.toBe('csrf-active');
    expect(calls.find((call) => call.path === '/auth/logout')?.options?.csrfToken).toBe('csrf-active');

    logoutShouldFail = false;
    await expect(client.logout()).resolves.toBeUndefined();
    await expect(client.getCSRFToken()).resolves.toBe('csrf-active');
    expect(calls.filter((call) => call.path === '/auth/csrf')).toHaveLength(2);
  });
});

describe('auth session storage policy', () => {
  it('does not read or write localStorage or sessionStorage', async () => {
    const localStorage = { getItem: vi.fn(), setItem: vi.fn(), removeItem: vi.fn() };
    const sessionStorage = { getItem: vi.fn(), setItem: vi.fn(), removeItem: vi.fn() };
    vi.stubGlobal('localStorage', localStorage);
    vi.stubGlobal('sessionStorage', sessionStorage);

    const { requester } = createRequester(async (path) => {
      if (path === '/auth/me') return { data: { user: student } };
      return { data: { csrfToken: 'memory-only' } };
    });
    const client = createAuthSessionClient(requester);
    await client.initialize();

    expect(localStorage.getItem).not.toHaveBeenCalled();
    expect(localStorage.setItem).not.toHaveBeenCalled();
    expect(sessionStorage.getItem).not.toHaveBeenCalled();
    expect(sessionStorage.setItem).not.toHaveBeenCalled();
    vi.unstubAllGlobals();
  });
});


describe('backend authentication errors', () => {
  it('explains invalid credentials and rate limiting', () => {
    expect(authErrorMessage(new ApiError(401, {
      code: 'invalid_credentials',
      message: 'Email or curator full name and password are incorrect.',
    }))).toBe('Неверный email/ФИО куратора или пароль.');
    expect(authErrorMessage(new ApiError(429, {
      code: 'rate_limited',
      message: 'Too many authentication attempts.',
    }))).toContain('позже');
  });
});
