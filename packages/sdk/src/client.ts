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

export interface DownloadFile {
  blob: Blob
  filename: string
  contentType: string
}

function filenameFromDisposition(header: string | null): string {
  if (!header) {
    return 'report-export'
  }
  const utf8 = /filename\*=UTF-8''([^;]+)/i.exec(header)
  if (utf8?.[1]) {
    try {
      return decodeURIComponent(utf8[1].trim().replace(/^"|"$/g, ''))
    } catch {
      // fall through to plain filename
    }
  }
  const plain = /filename="?([^";]+)"?/i.exec(header)
  return plain?.[1]?.trim() || 'report-export'
}

let accessToken: string | null = null
let refreshToken: string | null = null
let authSessionGeneration = 0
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

// Switches the auth session (login, logout, cross-tab token replacement) and
// invalidates stale in-flight responses from the previous session.
export function setAuthSession(access: string | null, refresh: string | null): void {
  authSessionGeneration += 1
  setAuthTokens(access, refresh)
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
  // Authoritative session login/reset: drop pending work from any previous
  // session and cancel an in-flight handler, including equal/lower versions.
  permissionVersion = normalized
  pendingPermissionVersion = null
  permissionVersionResetEpoch += 1
}

// Completes a same-session permission refresh without discarding a newer
// pending version that arrived while the refresh was in flight.
export function commitPermissionVersion(version: number | null): void {
  const normalized =
    version !== null && Number.isFinite(version) && version > 0 ? Math.floor(version) : null
  if (normalized === null) {
    return
  }
  if (permissionVersion === null || normalized > permissionVersion) {
    permissionVersion = normalized
  }
  if (pendingPermissionVersion !== null && pendingPermissionVersion <= permissionVersion) {
    pendingPermissionVersion = null
  }
}

// Guards session snapshots (permissions/field access) against a stale response
// carrying an older permission_version than the one already applied.
export function shouldApplyPermissionSnapshot(
  currentVersion: number,
  incomingVersion: number | null | undefined
): boolean {
  const current =
    Number.isFinite(currentVersion) && currentVersion > 0 ? Math.floor(currentVersion) : 0
  const incoming =
    incomingVersion !== null &&
    incomingVersion !== undefined &&
    Number.isFinite(incomingVersion) &&
    incomingVersion > 0
      ? Math.floor(incomingVersion)
      : 0
  return !(current > 0 && incoming < current)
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
    const requestSessionGeneration = authSessionGeneration
    if (requestAccessToken) {
      headers.set('Authorization', `Bearer ${requestAccessToken}`)
    }

    const response = await fetch(`${this.baseUrl}${path}`, {
      ...init,
      headers
    })

    const sameSession = authSessionGeneration === requestSessionGeneration
    const isPublicAuthPath = path.startsWith('/auth/login') || path.startsWith('/auth/refresh')

    if (response.status === 401 && !retried && !isPublicAuthPath && sameSession) {
      // Another request in the same session already refreshed the access
      // token; retry with the current token instead of surfacing a 401.
      if (accessToken && accessToken !== requestAccessToken) {
        return this.request<T>(path, init, true)
      }
      if (refreshHandler && accessToken === requestAccessToken) {
        const newAccessToken = await refreshHandler()
        if (authSessionGeneration === requestSessionGeneration) {
          if (newAccessToken) {
            return this.request<T>(path, init, true)
          }
          unauthorizedHandler?.()
        } else if (!accessToken) {
          // The refresh failed or the session was cleared while the refresh
          // was awaited; still notify the app so it leaves protected pages.
          // Switching to another live session stays silent.
          unauthorizedHandler?.()
        }
      } else if (!refreshHandler) {
        unauthorizedHandler?.()
      }
    }

    if (authSessionGeneration === requestSessionGeneration) {
      await syncPermissionVersionFromHeader(response.headers.get('X-Permission-Version'))
    }

    const body = (await response.json()) as ApiResponse<T>
    if (!response.ok) {
      throw new ApiError(body.code ?? 'HTTP_ERROR', body.message ?? response.statusText, response.status)
    }
    return body.data
  }

  async download(path: string, init: RequestInit = {}, retried = false): Promise<DownloadFile> {
    const headers = new Headers(init.headers)
    const requestAccessToken = accessToken
    const requestSessionGeneration = authSessionGeneration
    if (requestAccessToken) {
      headers.set('Authorization', `Bearer ${requestAccessToken}`)
    }
    const response = await fetch(`${this.baseUrl}${path}`, { ...init, headers })
    const sameSession = authSessionGeneration === requestSessionGeneration

    if (response.status === 401 && !retried && sameSession) {
      if (accessToken && accessToken !== requestAccessToken) {
        return this.download(path, init, true)
      }
      if (refreshHandler && accessToken === requestAccessToken) {
        const newAccessToken = await refreshHandler()
        if (authSessionGeneration === requestSessionGeneration) {
          if (newAccessToken) {
            return this.download(path, init, true)
          }
          unauthorizedHandler?.()
        } else if (!accessToken) {
          unauthorizedHandler?.()
        }
      } else if (!refreshHandler) {
        unauthorizedHandler?.()
      }
    }

    if (authSessionGeneration === requestSessionGeneration) {
      await syncPermissionVersionFromHeader(response.headers.get('X-Permission-Version'))
    }

    if (!response.ok) {
      let code = 'HTTP_ERROR'
      let message = response.statusText || 'request failed'
      try {
        const body = (await response.json()) as ApiResponse<unknown>
        if (body?.code) code = body.code
        if (body?.message) message = body.message
      } catch {
        // non-JSON error body
      }
      throw new ApiError(code, message, response.status)
    }

    const blob = await response.blob()
    return {
      blob,
      filename: filenameFromDisposition(response.headers.get('Content-Disposition')),
      contentType: response.headers.get('Content-Type') ?? blob.type ?? 'application/octet-stream'
    }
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
