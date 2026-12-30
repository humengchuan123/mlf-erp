export interface ApiResponse<T> {
  code: string
  message: string
  data: T
  request_id?: string
}

export class ApiError extends Error {
  constructor(
    public readonly code: string,
    message: string,
    public readonly status: number
  ) {
    super(message)
    this.name = 'ApiError'
  }
}

export interface RequestOptions {
  idempotencyKey?: string
}

let accessToken: string | null = null
let refreshToken: string | null = null
let unauthorizedHandler: (() => void) | null = null
let refreshHandler: (() => Promise<string | null>) | null = null
let permissionVersion: number | null = null
let pendingPermissionVersion: number | null = null
let permissionVersionHandler: ((version: number) => void | Promise<void>) | null = null
let permissionVersionSyncing = false
let permissionVersionResetEpoch = 0

export function setAuthTokens(access: string | null, refresh: string | null): void {
  accessToken = access || null
  refreshToken = refresh || null
}

export function getAccessToken(): string | null {
  return accessToken
}

export function getRefreshToken(): string | null {
  return refreshToken
}

export function clearAuthTokens(): void {
  accessToken = null
  refreshToken = null
}

export function setUnauthorizedHandler(handler: (() => void) | null): void {
  unauthorizedHandler = handler
}

export function setRefreshHandler(handler: (() => Promise<string | null>) | null): void {
  refreshHandler = handler
}

export function getPermissionVersion(): number | null {
  return permissionVersion
}

export function setPermissionVersion(version: number | null): void {
  const normalized =
    version !== null && Number.isFinite(version) && version > 0 ? Math.floor(version) : null
  // Every explicit call is authoritative (session login/reset or a completed
  // /auth/me refresh): drop pending work from any previous session and cancel
  // an in-flight handler, including equal/lower version replacements.
  permissionVersion = normalized
  pendingPermissionVersion = null
  permissionVersionResetEpoch += 1
}

export function setPermissionVersionHandler(
  handler: ((version: number) => void | Promise<void>) | null
): void {
  permissionVersionHandler = handler
}

function hasPendingPermissionVersion(): boolean {
  return (
    pendingPermissionVersion !== null &&
    (permissionVersion === null || pendingPermissionVersion > permissionVersion)
  )
}

async function drainPermissionVersion(): Promise<void> {
  if (permissionVersionSyncing) {
    return
  }
  if (!permissionVersionHandler) {
    if (pendingPermissionVersion !== null) {
      permissionVersion = Math.max(permissionVersion ?? 0, pendingPermissionVersion)
      pendingPermissionVersion = null
    }
    return
  }

  permissionVersionSyncing = true
  let restart = false
  try {
    while (hasPendingPermissionVersion()) {
      const resetEpoch = permissionVersionResetEpoch
      const target = pendingPermissionVersion as number
      let failed = false
      try {
        await permissionVersionHandler(target)
      } catch {
        failed = true
      }
      if (permissionVersionResetEpoch !== resetEpoch) {
        // A new session/version replaced local state while the handler ran.
        // If a newer response arrived in the meantime, continue for it even if
        // the old-session handler threw.
        restart = hasPendingPermissionVersion()
        break
      }
      if (failed) {
        // Keep the pending version so a later response retries the refresh.
        break
      }
      permissionVersion = Math.max(permissionVersion ?? 0, target)
      if (pendingPermissionVersion !== null && pendingPermissionVersion <= permissionVersion) {
        pendingPermissionVersion = null
      }
    }
  } finally {
    permissionVersionSyncing = false
  }
  if (restart && hasPendingPermissionVersion()) {
    void drainPermissionVersion()
  }
}

async function syncPermissionVersionFromHeader(header: string | null): Promise<void> {
  if (!header) {
    return
  }
  const parsed = Math.floor(Number(header))
  if (!Number.isFinite(parsed) || parsed <= 0) {
    return
  }
  if (permissionVersion === null) {
    permissionVersion = parsed
    return
  }
  if (parsed <= permissionVersion) {
    return
  }
  pendingPermissionVersion =
    pendingPermissionVersion === null ? parsed : Math.max(pendingPermissionVersion, parsed)
  // Reentrant calls (for example a refresh handler calling /auth/me) return
  // immediately so the outer loop can process any newer pending version.
  if (permissionVersionSyncing) {
    return
  }
  await drainPermissionVersion()
}

export class ApiClient {
  constructor(private readonly baseUrl = '/api/v1') {}

  async request<T>(path: string, init: RequestInit = {}, retried = false): Promise<T> {
    const headers = new Headers(init.headers)
    if (!headers.has('Content-Type')) {
      headers.set('Content-Type', 'application/json')
    }
    const requestAccessToken = accessToken
    if (requestAccessToken) {
      headers.set('Authorization', `Bearer ${requestAccessToken}`)
    }

    const response = await fetch(`${this.baseUrl}${path}`, {
      ...init,
      headers
    })

    const tokenUnchanged = accessToken === requestAccessToken
    const isPublicAuthPath = path.startsWith('/auth/login') || path.startsWith('/auth/refresh')

    if (response.status === 401 && !retried && !isPublicAuthPath && refreshHandler && tokenUnchanged) {
      const newAccessToken = await refreshHandler()
      if (newAccessToken) {
        return this.request<T>(path, init, true)
      }
    }

    if (response.status === 401 && !isPublicAuthPath && !retried && tokenUnchanged) {
      unauthorizedHandler?.()
    }

    if (tokenUnchanged) {
      await syncPermissionVersionFromHeader(response.headers.get('X-Permission-Version'))
    }

    const body = (await response.json()) as ApiResponse<T>
    if (!response.ok) {
      throw new ApiError(body.code ?? 'HTTP_ERROR', body.message ?? response.statusText, response.status)
    }
    return body.data
  }

  get<T>(path: string): Promise<T> {
    return this.request<T>(path)
  }

  post<T>(path: string, data?: unknown, options?: RequestOptions): Promise<T> {
    const headers: Record<string, string> = {}
    if (options?.idempotencyKey) {
      headers['Idempotency-Key'] = options.idempotencyKey
    }
    return this.request<T>(path, {
      method: 'POST',
      headers,
      body: data === undefined ? undefined : JSON.stringify(data)
    })
  }

  put<T>(path: string, data?: unknown): Promise<T> {
    return this.request<T>(path, {
      method: 'PUT',
      body: data === undefined ? undefined : JSON.stringify(data)
    })
  }

  delete<T>(path: string): Promise<T> {
    return this.request<T>(path, { method: 'DELETE' })
  }
}

export const api = new ApiClient()
