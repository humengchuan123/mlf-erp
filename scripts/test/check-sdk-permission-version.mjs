import { execFileSync } from 'node:child_process'
import { mkdirSync, renameSync, rmSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..')
const outDir = resolve(root, 'dist/sdk-permission-version')
rmSync(outDir, { recursive: true, force: true })
mkdirSync(outDir, { recursive: true })

const tsc = resolve(root, 'apps/web/node_modules/typescript/bin/tsc')
execFileSync(
  process.execPath,
  [
    tsc,
    resolve(root, 'packages/sdk/src/client.ts'),
    '--target',
    'es2020',
    '--module',
    'es2020',
    '--moduleResolution',
    'bundler',
    '--lib',
    'es2020,dom',
    '--skipLibCheck',
    '--outDir',
    outDir
  ],
  { stdio: 'pipe' }
)

const compiledClient = resolve(outDir, 'client.js')
const moduleClient = resolve(outDir, 'client.mjs')
renameSync(compiledClient, moduleClient)
const sdk = await import(pathToFileURL(moduleClient).href)

function jsonResponse(data, version) {
  const headers = { 'Content-Type': 'application/json' }
  if (version !== undefined) {
    headers['X-Permission-Version'] = String(version)
  }
  return new Response(JSON.stringify({ code: 'OK', message: 'ok', data }), {
    status: 200,
    headers
  })
}

function withTimeout(promise, label) {
  return Promise.race([
    promise,
    new Promise((_, reject) => setTimeout(() => reject(new Error(`${label} timed out`)), 1500))
  ])
}

const failures = []
function check(condition, message) {
  if (!condition) {
    failures.push(message)
  }
}

const pendingResponses = []
globalThis.fetch = async (url, init) => {
  const factory = pendingResponses.shift()
  if (!factory) {
    throw new Error('unexpected fetch without queued response')
  }
  return factory(url, init)
}

// 1. Reentrant refresh: handler calls /auth/me that returns a newer version.
sdk.setPermissionVersion(1)
const calls = []
sdk.setPermissionVersionHandler(async (version) => {
  calls.push(version)
  if (version === 2) {
    pendingResponses.push(() => jsonResponse({ user: { id: 'u1' }, permission_version: 3 }, 3))
    await sdk.api.get('/auth/me')
  }
})
pendingResponses.push(() => jsonResponse({ ok: true }, 2))
let data
try {
  data = await withTimeout(sdk.api.get('/probe'), 'reentrant version refresh')
} catch (error) {
  failures.push(`reentrant refresh failed: ${error.message}`)
}
check(data?.ok === true, 'original request data should be returned')
check(calls.join(',') === '2,3', `reentrant refresh calls = ${calls.join(',')}, want 2,3`)
check(sdk.getPermissionVersion() === 3, `version after reentrant refresh = ${sdk.getPermissionVersion()}, want 3`)

// 2. Failed refresh is retried by a later response with the same version.
sdk.setPermissionVersion(10)
let attempts = 0
sdk.setPermissionVersionHandler(async () => {
  attempts += 1
  if (attempts === 1) {
    throw new Error('transient failure')
  }
})
pendingResponses.push(() => jsonResponse({ ok: 1 }, 11))
try {
  await withTimeout(sdk.api.get('/first'), 'failed refresh first request')
} catch (error) {
  failures.push(`first request should resolve: ${error.message}`)
}
check(attempts === 1, `attempts after failure = ${attempts}, want 1`)
check(sdk.getPermissionVersion() === 10, `version after failed refresh = ${sdk.getPermissionVersion()}, want 10`)
pendingResponses.push(() => jsonResponse({ ok: 2 }, 11))
try {
  await withTimeout(sdk.api.get('/second'), 'failed refresh retry')
} catch (error) {
  failures.push(`retry request failed: ${error.message}`)
}
check(attempts === 2, `attempts after retry = ${attempts}, want 2`)
check(sdk.getPermissionVersion() === 11, `version after retry = ${sdk.getPermissionVersion()}, want 11`)

// 3. Concurrent responses with different versions serialize through the handler.
sdk.setPermissionVersion(20)
const concurrentCalls = []
let releaseFirst
const firstStarted = new Promise((resolveStarted) => {
  sdk.setPermissionVersionHandler(async (version) => {
    concurrentCalls.push(version)
    if (version === 21) {
      resolveStarted()
      await new Promise((resolveRelease) => {
        releaseFirst = resolveRelease
      })
    }
  })
})
const double = () => jsonResponse({ ok: true }, 22)
pendingResponses.push(() => jsonResponse({ ok: 'a' }, 21))
pendingResponses.push(double)
const firstRequest = sdk.api.get('/a')
await withTimeout(firstStarted, 'concurrent first handler start')
const secondRequest = sdk.api.get('/b')
releaseFirst()
try {
  await withTimeout(Promise.all([firstRequest, secondRequest]), 'concurrent version refresh')
} catch (error) {
  failures.push(`concurrent refresh failed: ${error.message}`)
}
check(
  concurrentCalls.join(',') === '21,22',
  `concurrent refresh calls = ${concurrentCalls.join(',')}, want 21,22`
)
check(sdk.getPermissionVersion() === 22, `version after concurrent refresh = ${sdk.getPermissionVersion()}, want 22`)

// 4. Reset clears pending state so an in-flight handler cannot resurrect a session version.
sdk.setPermissionVersion(30)
let releaseHandler
const started = new Promise((resolveStarted) => {
  sdk.setPermissionVersionHandler(async () => {
    resolveStarted()
    await new Promise((resolveRelease) => {
      releaseHandler = resolveRelease
    })
  })
})
pendingResponses.push(() => jsonResponse({ ok: true }, 31))
const inflight = sdk.api.get('/logout-race')
await withTimeout(started, 'reset handler start')
sdk.setPermissionVersion(null)
releaseHandler()
try {
  await withTimeout(inflight, 'reset in-flight refresh')
} catch (error) {
  failures.push(`reset in-flight request failed: ${error.message}`)
}
check(sdk.getPermissionVersion() === null, `version after reset = ${sdk.getPermissionVersion()}, want null`)

// 5. New session version replacement while an old handler is in flight does not
// get clobbered, and a new-session pending version is drained after the old
// handler settles.
sdk.setPermissionVersion(40)
const sessionCalls = []
let releaseOldSession
let resolveOldStarted
const oldSessionStarted = new Promise((resolveStarted) => {
  resolveOldStarted = resolveStarted
})
let resolveNewHandler
const newHandlerStarted = new Promise((resolveStarted) => {
  resolveNewHandler = resolveStarted
})
sdk.setPermissionVersionHandler(async (version) => {
  sessionCalls.push(version)
  if (version === 41) {
    resolveOldStarted()
    await new Promise((resolveRelease) => {
      releaseOldSession = resolveRelease
    })
    return
  }
  if (version === 51) {
    resolveNewHandler()
  }
})
pendingResponses.push(() => jsonResponse({ ok: 'old-session' }, 41))
const oldSessionRequest = sdk.api.get('/old-session')
await withTimeout(oldSessionStarted, 'new-session old handler start')
sdk.setPermissionVersion(50)
pendingResponses.push(() => jsonResponse({ ok: 'new-session' }, 51))
const newSessionRequest = sdk.api.get('/new-session')
releaseOldSession()
try {
  await withTimeout(newHandlerStarted, 'new-session pending drain')
  await withTimeout(Promise.all([oldSessionRequest, newSessionRequest]), 'new-session requests')
} catch (error) {
  failures.push(`new-session refresh failed: ${error.message}`)
}
await new Promise((resolveTick) => setTimeout(resolveTick, 0))
check(
  sessionCalls.join(',') === '41,51',
  `new-session refresh calls = ${sessionCalls.join(',')}, want 41,51`
)
check(sdk.getPermissionVersion() === 51, `version after new-session drain = ${sdk.getPermissionVersion()}, want 51`)

// 6. Lower-version session replacement cancels the old in-flight target and
// ignores its stale pending version.
sdk.setPermissionVersion(40)
const lowerCalls = []
let releaseLower
let resolveLowerStarted
const lowerStarted = new Promise((resolveStarted) => {
  resolveLowerStarted = resolveStarted
})
sdk.setPermissionVersionHandler(async (version) => {
  lowerCalls.push(version)
  if (version === 41) {
    resolveLowerStarted()
    await new Promise((resolveRelease) => {
      releaseLower = resolveRelease
    })
  }
})
pendingResponses.push(() => jsonResponse({ ok: 'lower-old' }, 41))
const lowerRequest = sdk.api.get('/lower-old')
await withTimeout(lowerStarted, 'lower-version old handler start')
sdk.setPermissionVersion(1)
releaseLower()
try {
  await withTimeout(lowerRequest, 'lower-version old request')
} catch (error) {
  failures.push(`lower-version old request failed: ${error.message}`)
}
await new Promise((resolveTick) => setTimeout(resolveTick, 0))
check(lowerCalls.join(',') === '41', `lower-version handler calls = ${lowerCalls.join(',')}, want 41`)
check(sdk.getPermissionVersion() === 1, `version after lower replacement = ${sdk.getPermissionVersion()}, want 1`)

// 7. Equal-version session replacement cancels the in-flight old handler and
// prevents it from committing its target.
sdk.setPermissionVersion(40)
const equalCalls = []
let releaseEqual
let resolveEqualStarted
const equalStarted = new Promise((resolveStarted) => {
  resolveEqualStarted = resolveStarted
})
sdk.setPermissionVersionHandler(async (version) => {
  equalCalls.push(version)
  if (version === 41) {
    resolveEqualStarted()
    await new Promise((resolveRelease) => {
      releaseEqual = resolveRelease
    })
  }
})
pendingResponses.push(() => jsonResponse({ ok: 'equal-old' }, 41))
const equalRequest = sdk.api.get('/equal-old')
await withTimeout(equalStarted, 'equal-version old handler start')
sdk.setPermissionVersion(40)
releaseEqual()
try {
  await withTimeout(equalRequest, 'equal-version old request')
} catch (error) {
  failures.push(`equal-version old request failed: ${error.message}`)
}
await new Promise((resolveTick) => setTimeout(resolveTick, 0))
check(equalCalls.join(',') === '41', `equal-version handler calls = ${equalCalls.join(',')}, want 41`)
check(sdk.getPermissionVersion() === 40, `version after equal replacement = ${sdk.getPermissionVersion()}, want 40`)

// 8. A failed old-session handler still drains a pending new-session version.
sdk.setPermissionVersion(60)
const failureCalls = []
let releaseFailure
let resolveFailureStarted
let resolveRetryHandler
const failureStarted = new Promise((resolveStarted) => {
  resolveFailureStarted = resolveStarted
})
const retryHandlerStarted = new Promise((resolveStarted) => {
  resolveRetryHandler = resolveStarted
})
sdk.setPermissionVersionHandler(async (version) => {
  failureCalls.push(version)
  if (version === 61) {
    resolveFailureStarted()
    await new Promise((resolveRelease) => {
      releaseFailure = resolveRelease
    })
    throw new Error('old session refresh failed')
  }
  if (version === 71) {
    resolveRetryHandler()
  }
})
pendingResponses.push(() => jsonResponse({ ok: 'old-failing' }, 61))
const oldFailingRequest = sdk.api.get('/old-failing')
await withTimeout(failureStarted, 'old failing handler start')
sdk.setPermissionVersion(70)
pendingResponses.push(() => jsonResponse({ ok: 'new-after-failure' }, 71))
const newAfterFailureRequest = sdk.api.get('/new-after-failure')
releaseFailure()
try {
  await withTimeout(retryHandlerStarted, 'new-session drain after old failure')
  await withTimeout(
    Promise.all([oldFailingRequest, newAfterFailureRequest]),
    'old failure/new-session requests'
  )
} catch (error) {
  failures.push(`old failure/new-session refresh failed: ${error.message}`)
}
await new Promise((resolveTick) => setTimeout(resolveTick, 0))
check(
  failureCalls.join(',') === '61,71',
  `old-failure/new-session calls = ${failureCalls.join(',')}, want 61,71`
)
check(
  sdk.getPermissionVersion() === 71,
  `version after old failure/new-session drain = ${sdk.getPermissionVersion()}, want 71`
)

// 9. App-like handler calls /auth/me and commits the returned version through
// commitPermissionVersion; this must not deadlock or trigger a second refresh.
sdk.setPermissionVersion(80)
const appCalls = []
sdk.setPermissionVersionHandler(async (version) => {
  appCalls.push(version)
  pendingResponses.push(() => jsonResponse({ permission_version: 81 }, 81))
  const me = await sdk.api.get('/auth/me')
  sdk.commitPermissionVersion(me.permission_version)
})
pendingResponses.push(() => jsonResponse({ ok: 'app-like' }, 81))
try {
  await withTimeout(sdk.api.get('/app-like-probe'), 'app-like refresh probe')
} catch (error) {
  failures.push(`app-like refresh probe failed: ${error.message}`)
}
await new Promise((resolveTick) => setTimeout(resolveTick, 0))
check(appCalls.join(',') === '81', `app-like handler calls = ${appCalls.join(',')}, want 81`)
check(sdk.getPermissionVersion() === 81, `version after app-like refresh = ${sdk.getPermissionVersion()}, want 81`)

// 10. A 401 refresh that loses the session race must not invoke the logout
// callback or sync the stale response header against the new session.
sdk.setAuthSession('OLD-TOKEN', 'OLD-REFRESH')
sdk.setPermissionVersion(50)
let staleUnauthorizedCalls = 0
sdk.setUnauthorizedHandler(() => {
  staleUnauthorizedCalls += 1
})
sdk.setRefreshHandler(async () => {
  sdk.setAuthSession('NEW-TOKEN', 'NEW-REFRESH')
  sdk.setPermissionVersion(60)
  return null
})
pendingResponses.push(
  () =>
    new Response(JSON.stringify({ code: 'UNAUTHORIZED', message: 'expired', data: null }), {
      status: 401,
      headers: { 'Content-Type': 'application/json', 'X-Permission-Version': '999' }
    })
)
let staleErrorStatus = 0
try {
  await withTimeout(sdk.api.get('/stale-401'), 'stale 401 probe')
} catch (error) {
  staleErrorStatus = error?.status ?? -1
}
check(staleUnauthorizedCalls === 0, `stale unauthorized calls = ${staleUnauthorizedCalls}, want 0`)
check(sdk.getAccessToken() === 'NEW-TOKEN', `access token after stale 401 = ${sdk.getAccessToken()}, want NEW-TOKEN`)
check(sdk.getPermissionVersion() === 60, `version after stale 401 = ${sdk.getPermissionVersion()}, want 60`)
check(staleErrorStatus === 401, `stale 401 error status = ${staleErrorStatus}, want 401`)
sdk.setUnauthorizedHandler(null)
sdk.setRefreshHandler(null)
sdk.setAuthSession(null, null)

// 11. Concurrent requests in the same session: a stale 401 arriving after
// another request refreshed the token retries with the current token.
sdk.setAuthSession('TOKEN-OLD', 'REFRESH-OLD')
sdk.setPermissionVersion(100)
let raceRefreshCalls = 0
let raceUnauthorizedCalls = 0
sdk.setUnauthorizedHandler(() => {
  raceUnauthorizedCalls += 1
})
sdk.setRefreshHandler(async () => {
  raceRefreshCalls += 1
  sdk.setAuthTokens('TOKEN-NEW', 'REFRESH-NEW')
  return 'TOKEN-NEW'
})
const expiredResponse = () =>
  new Response(JSON.stringify({ code: 'UNAUTHORIZED', message: 'expired', data: null }), {
    status: 401,
    headers: { 'Content-Type': 'application/json' }
  })
let resolveSecond401
const second401 = new Promise((resolveResponse) => {
  resolveSecond401 = resolveResponse
})
pendingResponses.push(expiredResponse)
pendingResponses.push(() => second401)
pendingResponses.push(() => jsonResponse({ ok: 'a-retried' }, 100))
pendingResponses.push(() => jsonResponse({ ok: 'b-retried' }, 100))
const raceRequestA = sdk.api.get('/race-a')
const raceRequestB = sdk.api.get('/race-b')
let raceResultA
let raceResultB
try {
  raceResultA = await withTimeout(raceRequestA, 'same-session race request A')
  resolveSecond401(expiredResponse())
  raceResultB = await withTimeout(raceRequestB, 'same-session race request B')
} catch (error) {
  failures.push(`same-session 401 race failed: ${error.message}`)
}
check(raceResultA?.ok === 'a-retried', `same-session race A = ${JSON.stringify(raceResultA)}, want retried`)
check(raceResultB?.ok === 'b-retried', `same-session race B = ${JSON.stringify(raceResultB)}, want retried`)
check(raceRefreshCalls === 1, `same-session race refresh calls = ${raceRefreshCalls}, want 1`)
check(raceUnauthorizedCalls === 0, `same-session race unauthorized calls = ${raceUnauthorizedCalls}, want 0`)
sdk.setUnauthorizedHandler(null)
sdk.setRefreshHandler(null)
sdk.setAuthSession(null, null)

// 12. commitPermissionVersion must preserve a higher pending version that
// arrived while the /auth/me refresh was in flight.
sdk.setAuthSession('TOKEN-COMMIT', 'REFRESH-COMMIT')
sdk.setPermissionVersion(200)
const commitCalls = []
sdk.setPermissionVersionHandler(async (version) => {
  commitCalls.push(version)
  if (version === 201) {
    pendingResponses.push(() => jsonResponse({ permission_version: 201 }, 202))
    await sdk.api.get('/newer-header')
    sdk.commitPermissionVersion(201)
  }
})
pendingResponses.push(() => jsonResponse({ ok: 'commit-probe' }, 201))
try {
  await withTimeout(sdk.api.get('/commit-probe'), 'commit pending probe')
} catch (error) {
  failures.push(`commit pending probe failed: ${error.message}`)
}
await new Promise((resolveTick) => setTimeout(resolveTick, 0))
check(
  commitCalls.join(',') === '201,202',
  `commit pending handler calls = ${commitCalls.join(',')}, want 201,202`
)
check(
  sdk.getPermissionVersion() === 202,
  `version after commit pending = ${sdk.getPermissionVersion()}, want 202`
)
sdk.setAuthSession(null, null)

// 13. A failed refresh that clears the session must still notify unauthorized
// so the app leaves protected pages.
sdk.setAuthSession('TOKEN-FAIL', 'REFRESH-FAIL')
sdk.setPermissionVersion(210)
let clearedRefreshUnauthorizedCalls = 0
sdk.setUnauthorizedHandler(() => {
  clearedRefreshUnauthorizedCalls += 1
})
sdk.setRefreshHandler(async () => {
  sdk.setAuthSession(null, null)
  return null
})
pendingResponses.push(expiredResponse)
let clearedRefreshErrorStatus = 0
try {
  await withTimeout(sdk.api.get('/cleared-401'), 'cleared session 401 probe')
} catch (error) {
  clearedRefreshErrorStatus = error?.status ?? -1
}
check(
  clearedRefreshUnauthorizedCalls === 1,
  `cleared refresh unauthorized calls = ${clearedRefreshUnauthorizedCalls}, want 1`
)
check(sdk.getAccessToken() === null, `access token after cleared refresh = ${sdk.getAccessToken()}, want null`)
check(sdk.getPermissionVersion() === 210, `version after cleared refresh = ${sdk.getPermissionVersion()}, want 210`)
check(clearedRefreshErrorStatus === 401, `cleared refresh error status = ${clearedRefreshErrorStatus}, want 401`)
sdk.setUnauthorizedHandler(null)
sdk.setRefreshHandler(null)
sdk.setAuthSession(null, null)
sdk.setPermissionVersion(null)

// 14. Stale refresh snapshots with a lower permission version must not
// overwrite newer permissions/field access.
check(
  sdk.shouldApplyPermissionSnapshot(101, 100) === false,
  'snapshot guard should reject lower version 100 after 101'
)
check(
  sdk.shouldApplyPermissionSnapshot(101, 101) === true,
  'snapshot guard should accept equal version 101'
)
check(
  sdk.shouldApplyPermissionSnapshot(101, 102) === true,
  'snapshot guard should accept newer version 102'
)
check(
  sdk.shouldApplyPermissionSnapshot(0, 100) === true,
  'snapshot guard should accept first version 100'
)
check(
  sdk.shouldApplyPermissionSnapshot(101, null) === false,
  'snapshot guard should reject missing version after 101'
)
sdk.setPermissionVersion(101)
sdk.commitPermissionVersion(100)
check(
  sdk.getPermissionVersion() === 101,
  `version after lower commit = ${sdk.getPermissionVersion()}, want 101`
)
sdk.setPermissionVersion(null)

// 15. Binary download returns blob/filename/content-type and syncs permission version.
sdk.setPermissionVersionHandler(null)
sdk.setAuthSession('TOKEN-DOWNLOAD', 'REFRESH-DOWNLOAD')
sdk.setPermissionVersion(41)
let downloadRequest = null
pendingResponses.push((url, init) => {
  downloadRequest = { url, init }
  return new Response(new Uint8Array([0xEF, 0xBB, 0xBF, 0x61]), {
    status: 200,
    headers: {
      'Content-Type': 'text/csv; charset=utf-8',
      'Content-Disposition': 'attachment; filename="report-sales-summary-20261231-100000.csv"',
      'X-Permission-Version': '42'
    }
  })
})
let downloaded
try {
  downloaded = await withTimeout(
    sdk.api.download('/reports/sales-summary/export?format=csv'),
    'binary download'
  )
} catch (error) {
  failures.push(`binary download failed: ${error.message}`)
}
check(
  downloaded?.filename === 'report-sales-summary-20261231-100000.csv',
  `download filename = ${downloaded?.filename}, want report-sales-summary-20261231-100000.csv`
)
check(
  downloaded?.contentType?.startsWith('text/csv') === true,
  `download content type = ${downloaded?.contentType}, want text/csv`
)
check(downloaded?.blob?.size === 4, `download blob size = ${downloaded?.blob?.size}, want 4`)
check(
  sdk.getPermissionVersion() === 42,
  `version after download = ${sdk.getPermissionVersion()}, want 42`
)
const downloadHeaders = new Headers(downloadRequest?.init?.headers)
check(
  downloadHeaders.get('Authorization') === 'Bearer TOKEN-DOWNLOAD',
  `download authorization = ${downloadHeaders.get('Authorization')}, want Bearer TOKEN-DOWNLOAD`
)
check(
  downloadRequest?.url === '/api/v1/reports/sales-summary/export?format=csv',
  `download url = ${downloadRequest?.url}`
)

// 16. Binary download maps JSON error envelopes to ApiError.
pendingResponses.push(
  () =>
    new Response(
      JSON.stringify({ code: 'REPORT_EXPORT_TOO_LARGE', message: 'report export exceeds 50000 rows' }),
      {
        status: 400,
        headers: { 'Content-Type': 'application/json' }
      }
    )
)
let downloadError
try {
  await withTimeout(
    sdk.api.download('/reports/sales-summary/export?format=csv'),
    'download error envelope'
  )
} catch (error) {
  downloadError = error
}
check(
  downloadError instanceof sdk.ApiError,
  `download error should be ApiError, got ${downloadError?.name}`
)
check(
  downloadError?.code === 'REPORT_EXPORT_TOO_LARGE',
  `download error code = ${downloadError?.code}, want REPORT_EXPORT_TOO_LARGE`
)
check(downloadError?.status === 400, `download error status = ${downloadError?.status}, want 400`)
check(
  downloadError?.message === 'report export exceeds 50000 rows',
  `download error message = ${downloadError?.message}`
)

// 17. Binary download refreshes an expired token once and retries.
sdk.setAuthSession('TOKEN-DL-EXPIRED', 'REFRESH-DL-EXPIRED')
sdk.setPermissionVersion(42)
let downloadRefreshCalls = 0
let downloadUnauthorizedCalls = 0
sdk.setUnauthorizedHandler(() => {
  downloadUnauthorizedCalls += 1
})
sdk.setRefreshHandler(async () => {
  downloadRefreshCalls += 1
  sdk.setAuthTokens('TOKEN-DL-FRESH', 'REFRESH-DL-FRESH')
  return 'TOKEN-DL-FRESH'
})
const downloadAttempts = []
pendingResponses.push((url, init) => {
  downloadAttempts.push(new Headers(init.headers).get('Authorization'))
  return expiredResponse()
})
pendingResponses.push((url, init) => {
  downloadAttempts.push(new Headers(init.headers).get('Authorization'))
  return new Response(new Uint8Array([0x50, 0x4b, 0x03, 0x04]), {
    status: 200,
    headers: {
      'Content-Type': 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
      'Content-Disposition': 'attachment; filename="report-sales-summary-20261231-100000.xlsx"',
      'X-Permission-Version': '43'
    }
  })
})
let retriedDownload
try {
  retriedDownload = await withTimeout(
    sdk.api.download('/reports/sales-summary/export?format=xlsx'),
    'download 401 retry'
  )
} catch (error) {
  failures.push(`download 401 retry failed: ${error.message}`)
}
check(downloadRefreshCalls === 1, `download refresh calls = ${downloadRefreshCalls}, want 1`)
check(
  downloadUnauthorizedCalls === 0,
  `download unauthorized calls = ${downloadUnauthorizedCalls}, want 0`
)
check(
  downloadAttempts.join(',') === 'Bearer TOKEN-DL-EXPIRED,Bearer TOKEN-DL-FRESH',
  `download retry attempts = ${downloadAttempts.join(',')}`
)
check(
  retriedDownload?.filename === 'report-sales-summary-20261231-100000.xlsx',
  `retried download filename = ${retriedDownload?.filename}`
)
check(
  retriedDownload?.contentType ===
    'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
  `retried download content type = ${retriedDownload?.contentType}`
)
check(
  sdk.getPermissionVersion() === 43,
  `version after download retry = ${sdk.getPermissionVersion()}, want 43`
)

// 18. A 401 download refresh that loses the session race must not retry the old
// download, invoke logout, or sync the stale response header.
sdk.setAuthSession('OLD-DL-TOKEN', 'OLD-DL-REFRESH')
sdk.setPermissionVersion(50)
let staleDownloadUnauthorizedCalls = 0
let staleDownloadRefreshCalls = 0
sdk.setUnauthorizedHandler(() => {
  staleDownloadUnauthorizedCalls += 1
})
sdk.setRefreshHandler(async () => {
  staleDownloadRefreshCalls += 1
  sdk.setAuthSession('NEW-DL-TOKEN', 'NEW-DL-REFRESH')
  sdk.setPermissionVersion(60)
  return null
})
pendingResponses.push(
  () =>
    new Response(JSON.stringify({ code: 'UNAUTHORIZED', message: 'expired', data: null }), {
      status: 401,
      headers: { 'Content-Type': 'application/json', 'X-Permission-Version': '999' }
    })
)
let staleDownloadErrorStatus = 0
try {
  await withTimeout(
    sdk.api.download('/reports/sales-summary/export?format=csv'),
    'stale download 401 probe'
  )
} catch (error) {
  staleDownloadErrorStatus = error?.status ?? -1
}
check(
  staleDownloadRefreshCalls === 1,
  `stale download refresh calls = ${staleDownloadRefreshCalls}, want 1`
)
check(
  staleDownloadUnauthorizedCalls === 0,
  `stale download unauthorized calls = ${staleDownloadUnauthorizedCalls}, want 0`
)
check(
  sdk.getAccessToken() === 'NEW-DL-TOKEN',
  `access token after stale download 401 = ${sdk.getAccessToken()}, want NEW-DL-TOKEN`
)
check(
  sdk.getPermissionVersion() === 60,
  `version after stale download 401 = ${sdk.getPermissionVersion()}, want 60`
)
check(
  staleDownloadErrorStatus === 401,
  `stale download 401 error status = ${staleDownloadErrorStatus}, want 401`
)
sdk.setUnauthorizedHandler(null)
sdk.setRefreshHandler(null)
sdk.setAuthSession(null, null)
sdk.setPermissionVersion(null)

sdk.setPermissionVersionHandler(null)
rmSync(outDir, { recursive: true, force: true })

if (failures.length > 0) {
  console.error('SDK permission-version check failed:')
  for (const failure of failures) {
    console.error(`- ${failure}`)
  }
  process.exit(1)
}
console.log('SDK permission-version check passed.')
