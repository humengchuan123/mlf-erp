import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import {
  authApi,
  commitPermissionVersion,
  setAuthSession,
  setAuthTokens,
  setPermissionVersion,
  shouldApplyPermissionSnapshot,
  type CurrentUser,
  type FieldAccess,
  type LoginResponse
} from '@mlf-erp/sdk'

const ACCESS_TOKEN_KEY = 'mlf_access_token'
const REFRESH_TOKEN_KEY = 'mlf_refresh_token'

export const useAuthStore = defineStore('auth', () => {
  const user = ref<CurrentUser | null>(null)
  const roles = ref<string[]>([])
  const permissions = ref<string[]>([])
  const permissionVersion = ref(0)
  const fieldAccess = ref<FieldAccess[]>([])
  const accessToken = ref('')
  const refreshToken = ref('')
  let refreshPromise: Promise<string | null> | null = null
  let sessionEpoch = 0
  let loadMeSequence = 0

  const hasToken = computed(() => Boolean(accessToken.value))
  const isAuthenticated = computed(() => Boolean(user.value))
  const isSuperAdmin = computed(() => user.value?.is_super_admin === true)

  function hasPermission(code: string): boolean {
    return isSuperAdmin.value || permissions.value.includes(code)
  }

  function fieldEntry(resource: string, field: string): FieldAccess | undefined {
    return fieldAccess.value.find((entry) => entry.resource === resource && entry.field === field)
  }

  function fieldMode(resource: string, field: string): 'allow' | 'mask' | 'deny' {
    if (isSuperAdmin.value) {
      return 'allow'
    }
    const entry = fieldEntry(resource, field)
    return entry?.read_mode ?? 'allow'
  }

  function canReadField(resource: string, field: string): boolean {
    return fieldMode(resource, field) !== 'deny'
  }

  function canWriteField(resource: string, field: string): boolean {
    if (isSuperAdmin.value) {
      return true
    }
    const entry = fieldEntry(resource, field)
    if (!entry) {
      return true
    }
    return entry.write_protected === true && entry.write_allowed
  }

  function canWriteAllFields(resource: string): boolean {
    if (isSuperAdmin.value) {
      return true
    }
    return fieldAccess.value
      .filter((entry) => entry.resource === resource && entry.write_protected)
      .every((entry) => entry.write_allowed)
  }

  async function login(username: string, password: string, tenantId?: string): Promise<void> {
    const result = await authApi.login({
      username,
      password,
      ...(tenantId ? { tenant_id: tenantId } : {})
    })
    sessionEpoch += 1
    loadMeSequence += 1
    refreshPromise = null
    applySession(result, true)
  }

  async function loadMe(): Promise<boolean> {
    if (!accessToken.value) {
      return false
    }
    const epoch = sessionEpoch
    const request = ++loadMeSequence
    try {
      const result = await authApi.me()
      if (sessionEpoch !== epoch || !accessToken.value || request !== loadMeSequence) {
        return false
      }
      const incomingVersion = result.permission_version ?? 0
      if (!shouldApplyPermissionSnapshot(permissionVersion.value, incomingVersion)) {
        return false
      }
      user.value = result.user
      roles.value = result.roles
      permissions.value = result.permissions
      permissionVersion.value = incomingVersion
      fieldAccess.value = result.field_access ?? []
      commitPermissionVersion(incomingVersion)
      return true
    } catch (error) {
      if (sessionEpoch !== epoch || request !== loadMeSequence) {
        return false
      }
      throw error
    }
  }

  async function refreshSession(): Promise<string | null> {
    if (!refreshToken.value) {
      return null
    }

    if (!refreshPromise) {
      const currentRefreshToken = refreshToken.value
      const epoch = sessionEpoch
      refreshPromise = (async () => {
        try {
          const response = await fetch('/api/v1/auth/refresh', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ refresh_token: currentRefreshToken })
          })
          if (!response.ok) {
            if (sessionEpoch !== epoch) {
              return null
            }
            const storedRefreshToken = localStorage.getItem(REFRESH_TOKEN_KEY)
            if (storedRefreshToken && storedRefreshToken !== currentRefreshToken) {
              restoreFromStorage()
              return accessToken.value || null
            }
            clear()
            return null
          }
          if (sessionEpoch !== epoch) {
            return null
          }
          const body = (await response.json()) as { data: LoginResponse }
          if (sessionEpoch !== epoch) {
            return null
          }
          applySession(body.data)
          return body.data.access_token
        } catch {
          if (sessionEpoch === epoch) {
            clear()
          }
          return null
        } finally {
          if (sessionEpoch === epoch) {
            refreshPromise = null
          }
        }
      })()
    }

    return refreshPromise
  }

  async function logout(): Promise<void> {
    const currentRefreshToken = refreshToken.value
    const currentAccessToken = accessToken.value

    if (currentRefreshToken) {
      try {
        await fetch('/api/v1/auth/logout', {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            ...(currentAccessToken ? { Authorization: `Bearer ${currentAccessToken}` } : {})
          },
          body: JSON.stringify({ refresh_token: currentRefreshToken })
        })
      } catch {
        // Local logout should still succeed when the server is unavailable.
      }
    }

    clear()
  }

  function resetSessionState(): void {
    user.value = null
    roles.value = []
    permissions.value = []
    permissionVersion.value = 0
    fieldAccess.value = []
    setPermissionVersion(null)
  }

  function restoreFromStorage(): void {
    sessionEpoch += 1
    loadMeSequence += 1
    refreshPromise = null
    const previousAccessToken = accessToken.value
    const previousRefreshToken = refreshToken.value
    const nextAccessToken = localStorage.getItem(ACCESS_TOKEN_KEY) ?? ''
    const nextRefreshToken = localStorage.getItem(REFRESH_TOKEN_KEY) ?? ''

    accessToken.value = nextAccessToken
    refreshToken.value = nextRefreshToken

    if (nextAccessToken && nextRefreshToken) {
      if (
        nextAccessToken !== previousAccessToken ||
        nextRefreshToken !== previousRefreshToken
      ) {
        resetSessionState()
        setAuthSession(nextAccessToken, nextRefreshToken)
      } else {
        setAuthTokens(nextAccessToken, nextRefreshToken)
      }
      return
    }

    setAuthSession(null, null)
    resetSessionState()
  }

  function clear(): void {
    sessionEpoch += 1
    loadMeSequence += 1
    refreshPromise = null
    accessToken.value = ''
    refreshToken.value = ''
    setAuthSession(null, null)
    resetSessionState()
    localStorage.removeItem(ACCESS_TOKEN_KEY)
    localStorage.removeItem(REFRESH_TOKEN_KEY)
  }

  function applySession(result: LoginResponse, newSession = false): void {
    accessToken.value = result.access_token
    refreshToken.value = result.refresh_token
    const incomingVersion = result.permission_version ?? 0
    // A refresh computed at an older permission_version must not overwrite a
    // newer /auth/me snapshot; tokens are still rotated.
    if (newSession || shouldApplyPermissionSnapshot(permissionVersion.value, incomingVersion)) {
      user.value = result.user
      roles.value = result.roles
      permissions.value = result.permissions
      permissionVersion.value = incomingVersion
      fieldAccess.value = result.field_access ?? []
    }
    if (newSession) {
      setAuthSession(result.access_token, result.refresh_token)
      setPermissionVersion(result.permission_version ?? null)
    } else {
      setAuthTokens(result.access_token, result.refresh_token)
      commitPermissionVersion(result.permission_version ?? null)
    }
    localStorage.setItem(ACCESS_TOKEN_KEY, result.access_token)
    localStorage.setItem(REFRESH_TOKEN_KEY, result.refresh_token)
  }

  restoreFromStorage()

  return {
    user,
    roles,
    permissions,
    permissionVersion,
    fieldAccess,
    accessToken,
    refreshToken,
    hasToken,
    isAuthenticated,
    isSuperAdmin,
    hasPermission,
    fieldMode,
    canReadField,
    canWriteField,
    canWriteAllFields,
    login,
    loadMe,
    refreshSession,
    logout,
    restoreFromStorage,
    clear
  }
})
