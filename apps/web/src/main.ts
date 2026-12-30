import { createApp } from 'vue'
import { createPinia } from 'pinia'
import ElementPlus, { ElMessage } from 'element-plus'
import 'element-plus/dist/index.css'
import {
  ApiError,
  setPermissionVersionHandler,
  setRefreshHandler,
  setUnauthorizedHandler
} from '@mlf-erp/sdk'
import App from './App.vue'
import router from './router'
import { useAuthStore } from './stores/auth'
import './styles/index.css'

const app = createApp(App)
const pinia = createPinia()

app.use(pinia)
app.use(router)
app.use(ElementPlus)

const authStore = useAuthStore(pinia)
setRefreshHandler(() => authStore.refreshSession())
setUnauthorizedHandler(() => {
  authStore.clear()
  if (router.currentRoute.value.name !== 'login') {
    router.push({ name: 'login' })
  }
})
function currentRoutePermissionDenied(): boolean {
  const meta = router.currentRoute.value.meta
  const required = meta.permission as string | undefined
  if (required && !authStore.hasPermission(required)) {
    return true
  }
  const anyOf = meta.permissionsAny as string[] | undefined
  return Boolean(
    anyOf &&
      anyOf.length > 0 &&
      !anyOf.some((code) => authStore.hasPermission(code))
  )
}

setPermissionVersionHandler(async () => {
  if (!authStore.hasToken) {
    return
  }
  try {
    const applied = await authStore.loadMe()
    if (!applied) {
      return
    }
    ElMessage.info('权限已更新，菜单与字段权限已刷新')
    if (currentRoutePermissionDenied()) {
      await router.replace({ name: 'forbidden' })
    }
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) {
      authStore.clear()
      if (router.currentRoute.value.name !== 'login') {
        await router.push({ name: 'login' })
      }
      return
    }
    // Rethrow transient failures so the SDK keeps the pending permission
    // version and retries on a later protected response.
    throw error
  }
})

window.addEventListener('storage', (event) => {
  if (event.key !== 'mlf_access_token' && event.key !== 'mlf_refresh_token') {
    return
  }
  authStore.restoreFromStorage()
  if (authStore.hasToken) {
    authStore.loadMe().catch((error) => {
      if (error instanceof ApiError && error.status === 401) {
        authStore.clear()
      }
    })
  } else {
    authStore.clear()
  }
})

app.mount('#app')
