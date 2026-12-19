import { webApi } from '@/api'

export async function loadPublicLegalMetadata(options) {
  return (await webApi.getConfig(options)).data
}

export async function loadPublicLegalDocument(version, kind, options) {
  return (await webApi.getLegalDocument(version, kind, options)).data
}
