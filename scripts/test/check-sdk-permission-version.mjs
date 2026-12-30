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
globalThis.fetch = async () => {
  const factory = pendingResponses.shift()
  if (!factory) {
    throw new Error('unexpected fetch without queued response')
  }
  return factory()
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
