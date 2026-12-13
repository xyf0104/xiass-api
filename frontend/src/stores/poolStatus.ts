import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'
import { useAuthStore } from './auth'
import { poolStatusAPI, type PoolScope } from '@/api/poolStatus'

// Only the scope list is shared with the sidebar. No account snapshots are persisted.
export const usePoolStatusStore = defineStore('poolStatus', () => {
  const auth = useAuthStore()
  const viewer = computed(() => auth.isAuthenticated && auth.user?.role === 'user' ? auth.user.id : null)
  const scopes = ref<PoolScope[]>([])
  const loading = ref(false)
  const failed = ref(false)
  let pending: AbortController | undefined

  async function refresh() {
    if (!viewer.value || loading.value) return
    const ctrl = new AbortController()
    pending = ctrl
    loading.value = true
    failed.value = false
    try {
      const items = await poolStatusAPI.scopes(ctrl.signal)
      if (!ctrl.signal.aborted) scopes.value = items
    } catch {
      if (!ctrl.signal.aborted) {
        scopes.value = []
        failed.value = true
      }
    } finally {
      if (!ctrl.signal.aborted) loading.value = false
    }
  }

  watch(viewer, () => {
    pending?.abort()
    scopes.value = []
    failed.value = false
    loading.value = false
    void refresh()
  }, { immediate: true, flush: 'sync' })

  return { scopes, loading, failed, refresh }
})
