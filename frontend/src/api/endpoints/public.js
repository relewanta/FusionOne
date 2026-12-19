import api from '../client.js'
import { createPublicConfigResource } from '../resources/publicConfig.js'

const configResource = createPublicConfigResource((options) =>
  api.get('/web/config', options),
)

export const webApi = {
  getPricing: (options) => api.get('/public/pricing', options),
  getGuides: (options) => api.get('/web/guides', options),
  getGuide: (slug, options) =>
    api.get('/web/guides/' + encodeURIComponent(slug), options),
  getLegalDocument: (version, kind, options) =>
    api.get(
      `/public/legal/${encodeURIComponent(version)}/${encodeURIComponent(kind)}`,
      options,
    ),
  getConfig: (options) => configResource.load(options),
  invalidateConfig: () => configResource.invalidate(),
}
