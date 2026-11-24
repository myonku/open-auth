export class ApiError extends Error {
  constructor(readonly status: number, readonly code?: string, readonly requestId?: string) {
    super(code || `HTTP ${status}`);
  }
}

async function request(path: string, init?: RequestInit) {
  const response = await fetch('/v1' + path, { credentials: 'same-origin', cache: 'no-store', ...init });
  if (!response.ok) {
    const body = await response.json().catch(() => null);
    throw new ApiError(response.status, body?.error?.code, body?.request_id);
  }
  return response;
}

export async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await request(path, { signal });
  return response.json();
}

export async function getDocument(path: string, signal: AbortSignal) {
  const response = await request(path, { signal });
  if (!response.headers.get('Content-Type')?.startsWith('text/markdown')) throw new ApiError(502);
  return response.text();
}

export async function post<T>(path: string, data: object, key: string = crypto.randomUUID()): Promise<T> {
  const csrf = document.cookie.match(/(?:^|;\s*)(?:__Host-)?open_auth_csrf=([^;]*)/)?.[1] ?? '';
  const response = await request(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf, 'Idempotency-Key': key },
    body: JSON.stringify(data),
  });
  return response.status === 204 ? undefined as T : response.json();
}
