import { ref, watch } from 'vue'
import { adminAPI } from '@/api/admin'
import { useKeyedDebouncedSearch } from '@/composables/useKeyedDebouncedSearch'
import type { AdminUser } from '@/types'

export function useGroupUserSearch(visible: () => boolean) {
  const searchContainer = ref<HTMLElement | null>(null)
  const searchQuery = ref('')
  const searchResults = ref<AdminUser[]>([])
  const showDropdown = ref(false)
  const selectedUser = ref<AdminUser | null>(null)

  const search = useKeyedDebouncedSearch({
    search: async (keyword, { signal }) =>
      (await adminAPI.users.list(1, 10, { search: keyword }, { signal })).items,
    onSuccess: (_, users) => { searchResults.value = users }
  })

  const handleSearchUsers = () => {
    const keyword = searchQuery.value.trim()
    selectedUser.value = null
    searchResults.value = []
    showDropdown.value = !!keyword
    if (keyword) search.trigger('user', keyword)
    else search.clearAll()
  }

  const selectUser = (user: AdminUser) => {
    search.clearAll()
    selectedUser.value = user
    searchQuery.value = user.email
    showDropdown.value = false
    searchResults.value = []
  }

  watch(visible, () => {
    search.clearAll()
    searchQuery.value = ''
    searchResults.value = []
    showDropdown.value = false
    selectedUser.value = null
  })

  watch(showDropdown, (open, _, onCleanup) => {
    if (!open) return
    const closeOutside = (event: MouseEvent) => {
      if (event.target instanceof Node && searchContainer.value?.contains(event.target)) return
      showDropdown.value = false
    }
    document.addEventListener('click', closeOutside)
    onCleanup(() => document.removeEventListener('click', closeOutside))
  })

  return { searchContainer, searchQuery, searchResults, showDropdown, selectedUser, handleSearchUsers, selectUser }
}
