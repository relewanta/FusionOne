import { inspectPhoto } from './supportPhoto.js'
export const GUIDE_IMAGE_LIMIT = 20 * 1024 * 1024
export function guideImagePreview(url) {
  return /^\/api\/web\/guide-images\/[a-f0-9-]{36}$/.test(url)
    ? url.replace('/api/web/', '/api/admin/')
    : url
}
export function insertGuideImage(body, position, asset, name) {
  const alt =
    String(name || 'Изображение')
      .replace(/\.[^.]+$/, '')
      .replace(/[\[\]\r\n]/g, ' ')
      .trim() || 'Изображение'
  const at = Math.max(0, Math.min(Number(position) || 0, body.length))
  const before = body.slice(0, at),
    after = body.slice(at)
  const dimensions =
    asset.width && asset.height ? ` =${asset.width}x${asset.height}` : ''
  const fragment = `${before && !before.endsWith('\n\n') ? '\n\n' : ''}![${alt}](${asset.url}${dimensions})\n\n`
  return { body: before + fragment + after, cursor: at + fragment.length }
}
export async function prepareGuideImage(file, signal) {
  if (!file.size || file.size > GUIDE_IMAGE_LIMIT)
    throw Error('Изображение — до 20 МБ.')
  const header = await file.slice(0, 256 * 1024).arrayBuffer()
  if (signal.aborted) throw new DOMException('Отменено', 'AbortError')
  const info = inspectPhoto(header)
  if (!info || !['image/jpeg', 'image/png', 'image/webp'].includes(info.type))
    throw Error('Выберите JPG, PNG или WebP.')
  if (
    info.width * info.height > 24_000_000 ||
    Math.max(info.width, info.height) > 20000
  )
    throw Error(
      'Слишком большое разрешение: до 24 мегапикселей и 20 000 пикселей по стороне.',
    )
  if (info.type !== 'image/webp') return file
  if (
    info.width * info.height > 8_000_000 ||
    Math.max(info.width, info.height) > 16383
  )
    throw Error(
      'Большой WebP лучше сохранить как JPG или PNG: подготовка такого изображения может перегрузить телефон.',
    )
  // The browser converts WebP to lossless PNG; the server validates and re-encodes every upload.
  let bitmap, canvas
  const url = URL.createObjectURL(file)
  const img = new Image()
  let rejectLoad
  const loaded = new Promise((resolve, reject) => {
    rejectLoad = reject
    img.onload = resolve
    img.onerror = () =>
      reject(Error('Не удалось открыть WebP. Попробуйте JPG или PNG.'))
  })
  const abort = () => {
    img.src = ''
    rejectLoad(new DOMException('Отменено', 'AbortError'))
  }
  signal.addEventListener('abort', abort, { once: true })
  try {
    img.src = url
    await loaded
    if (signal.aborted) throw new DOMException('Отменено', 'AbortError')
    bitmap = img
    canvas = document.createElement('canvas')
    canvas.width = info.width
    canvas.height = info.height
    const context = canvas.getContext('2d')
    if (!context) throw Error('Не удалось подготовить изображение.')
    context.drawImage(bitmap, 0, 0)
    const blob = await new Promise((resolve) =>
      canvas.toBlob(resolve, 'image/png'),
    )
    if (signal.aborted) throw new DOMException('Отменено', 'AbortError')
    if (!blob || blob.size > GUIDE_IMAGE_LIMIT)
      throw Error(
        'WebP слишком большой после подготовки. Сохраните его как JPG или уменьшите размер.',
      )
    return new File([blob], file.name.replace(/\.[^.]+$/, '') + '.png', {
      type: 'image/png',
      lastModified: file.lastModified,
    })
  } finally {
    signal.removeEventListener('abort', abort)
    img.src = ''
    URL.revokeObjectURL(url)
    if (canvas) {
      canvas.width = 1
      canvas.height = 1
    }
  }
}
