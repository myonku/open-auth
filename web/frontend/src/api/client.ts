export class ApiError extends Error {
  constructor(readonly status: number, readonly code?: string, readonly requestId?: string) {
    super(code || `HTTP ${status}`);
  }
}

export const sessionExpiredEvent = 'open-auth-session-expired';

async function request(path: string, init?: RequestInit) {
  const response = await fetch(path, { credentials: 'same-origin', cache: 'no-store', ...init });
  if (!response.ok) {
    if (response.status === 401 && !init?.signal?.aborted && path !== '/v1/management/me' &&
      /^\/v1\/(management\/|profile(?:[/?]|$)|platform\/)/.test(path)) {
      window.dispatchEvent(new Event(sessionExpiredEvent));
    }
    const body = await response.json().catch(() => null);
    throw new ApiError(response.status, body?.error?.code, body?.request_id);
  }
  return response;
}

export async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
  return getJSON<T>('/v1' + path, signal);
}

export async function getJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await request(path, { signal });
  return response.json();
}

export async function getDocument(path: string, signal: AbortSignal) {
  const response = await request(path, { signal });
  if (!response.headers.get('Content-Type')?.startsWith('text/markdown')) throw new ApiError(502);
  return response.text();
}

export async function post<T>(path: string, data: object, key: string = crypto.randomUUID()): Promise<T> {
  return write<T>('POST', path, data, key);
}

export async function write<T>(method: 'POST' | 'PATCH', path: string, data: object, key: string, signal?: AbortSignal): Promise<T> {
  return mutation<T>(path, method, key, JSON.stringify(data), { 'Content-Type': 'application/json' }, signal);
}

export async function avatarMutation<T>(file: File | undefined, version: string, key: string): Promise<T> {
  return mutation<T>('/profile/avatar', file ? 'PUT' : 'DELETE', key, file, {
    'If-Match': '"' + version + '"',
    ...(file ? { 'Content-Type': file.type } : {}),
  });
}

async function mutation<T>(path: string, method: string, key: string, body: BodyInit | undefined, headers: Record<string, string>, signal?: AbortSignal) {
  const csrf = document.cookie.match(/(?:^|;\s*)(?:__Host-)?open_auth_csrf=([^;]*)/)?.[1] ?? '';
  const response = await request('/v1' + path, {
    method, body, signal,
    headers: { ...headers, 'X-CSRF-Token': csrf, 'Idempotency-Key': key },
  });
  return response.status === 204 ? undefined as T : response.json();
}

export async function getCSV(path: string, signal: AbortSignal) {
  const response = await request('/v1' + path, { signal });
  if (!response.headers.get('Content-Type')?.startsWith('text/csv')) throw new ApiError(502);
  return { data: await response.text(), cursor: response.headers.get('X-Next-Cursor') };
}
