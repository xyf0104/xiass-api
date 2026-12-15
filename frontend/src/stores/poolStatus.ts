import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'
import { useAuthStore } from './auth'
import { poolStatusAPI, type PoolScope } from '@/api/poolStatus'

// Only the scope list is shared with the sidebar. No account snapshots are persisted.
export const usePoolStatusStore = defineStore('poolStatus', () => {
  const auth = useAuthStore()
  const viewer = computed(() => {
    const user = auth.user
    if (!auth.isAuthenticated || !user || !['user', 'workbench_admin', 'admin'].includes(user.role)) return null
    return `${user.role}:${user.id}`
  })
  const scopes = ref<PoolScope[]>([])
  const loading = ref(false)
  const failed = ref(false)
  let pending: AbortController | undefined
  let request: Promise<void> | undefined

  function refresh() {
    if (!viewer.value) return Promise.resolve()
    if (request) return request
    const ctrl = new AbortController()
    pending = ctrl
    loading.value = true
    failed.value = false
    request = load(ctrl)
    return request
  }

  async function load(ctrl: AbortController) {
    try {
      const items = await poolStatusAPI.scopes(ctrl.signal)
      if (!ctrl.signal.aborted) scopes.value = items
    } catch {
      if (!ctrl.signal.aborted) {
        scopes.value = []
        failed.value = true
      }
    } finally {
      if (pending === ctrl) {
        pending = undefined
        request = undefined
        loading.value = false
      }
    }
  }

  async function hasGrant(id: number) {
    if (!viewer.value || auth.isAdmin || !Number.isSafeInteger(id) || id <= 0) return false
    const identity = viewer.value
    await refresh()
    return identity === viewer.value && scopes.value.some(scope => scope.id === id)
  }

  watch(viewer, () => {
    pending?.abort()
    request = undefined
    scopes.value = []
    failed.value = false
    loading.value = false
    void refresh()
  }, { immediate: true, flush: 'sync' })

  return { scopes, loading, failed, refresh, hasGrant }
})
