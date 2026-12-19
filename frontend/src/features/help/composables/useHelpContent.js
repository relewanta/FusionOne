import { ref, onScopeDispose } from 'vue'
import { webApi } from '@/api'
export function useHelpContent() {
  const catalog = ref(null),
    article = ref(null),
    loading = ref(false),
    error = ref(''),
    missing = ref(false)
  let controller,
    generation = 0
  async function load(slug = '') {
    const token = ++generation
    controller?.abort()
    controller = new AbortController()
    loading.value = true
    error.value = ''
    missing.value = false
    article.value = null
    try {
      const options = { signal: controller.signal }
      const [list, detail] = await Promise.all([
        webApi.getGuides(options),
        slug ? webApi.getGuide(slug, options) : Promise.resolve(null),
      ])
      if (token !== generation) return
      if (!Array.isArray(list.data?.articles))
        throw Error('Invalid guide catalog')
      catalog.value = list.data
      article.value = detail?.data || null
    } catch (e) {
      if (token !== generation) return
      if ((e.status || e.response?.status) === 404) missing.value = true
      else if (e.code !== 'ERR_CANCELED')
        error.value =
          'Не удалось загрузить инструкции. Проверьте соединение и попробуйте ещё раз.'
    } finally {
      if (token === generation) loading.value = false
    }
  }
  onScopeDispose(() => {
    generation++
    controller?.abort()
  })
  return { catalog, article, loading, error, missing, load }
}
