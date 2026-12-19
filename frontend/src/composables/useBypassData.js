import { inject, provide, watch, onScopeDispose } from 'vue'
import { userApi } from '@/api'
import { createBypassResource } from './createBypassResource'
const key = Symbol('account-bypass-data')
export function provideBypassData(owner) {
  const resource = createBypassResource(userApi.getBypass)
  provide(key, resource)
  watch(
    owner,
    (id) => {
      if (id) resource.load(id)
      else resource.reset()
    },
    { immediate: true, flush: 'sync' },
  )
  onScopeDispose(resource.dispose)
  return resource
}
export function useBypassData() {
  const shared = inject(key, null)
  if (shared) return shared
  const resource = createBypassResource(userApi.getBypass)
  onScopeDispose(resource.dispose)
  return { ...resource, load: () => resource.load('account', { force: true }) }
}
