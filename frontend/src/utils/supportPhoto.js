// Client-side only: the uploaded/stored attachment is the optimized copy.
const MIN_PHOTO_SIZE = 256 * 1024
const MAX_SOURCE_PIXELS = 50_000_000

export function photoSize(width, height, type) {
  // Keep screenshot pixels intact. Very large documents stay original.
  if (type === 'image/png' || height / width > 2.4) return { width, height }
  const scale = Math.min(1, 2560 / Math.max(width, height))
  return {
    width: Math.max(1, Math.round(width * scale)),
    height: Math.max(1, Math.round(height * scale)),
  }
}

function orientation(view, start, end) {
  try {
    if (view.getUint32(start) !== 0x45786966) return 1 // Exif
    const tiff = start + 6,
      little = view.getUint16(tiff) === 0x4949
    if (view.getUint16(tiff + 2, little) !== 42) return 1
    const directory = tiff + view.getUint32(tiff + 4, little)
    const count = view.getUint16(directory, little)
    for (let i = 0; i < count; i++) {
      const at = directory + 2 + i * 12
      if (at + 12 > end) break
      if (
        view.getUint16(at, little) === 0x0112 &&
        view.getUint16(at + 2, little) === 3 &&
        view.getUint32(at + 4, little) === 1
      )
        return view.getUint16(at + 8, little)
    }
  } catch {
    /* Truncated metadata: leave the original untouched on decode failure. */
  }
  return 1
}

export function inspectPhoto(buffer) {
  const v = new DataView(buffer),
    length = v.byteLength
  if (
    length >= 24 &&
    v.getUint32(0) === 0x89504e47 &&
    v.getUint32(4) === 0x0d0a1a0a
  ) {
    const width = v.getUint32(16),
      height = v.getUint32(20)
    // APNG must not be flattened into a still image. acTL precedes IDAT.
    for (let at = 8; at + 8 <= length; ) {
      const size = v.getUint32(at),
        chunk = v.getUint32(at + 4)
      if (chunk === 0x6163544c) return null
      if (chunk === 0x49444154) return { width, height, type: 'image/png' }
      at += size + 12
    }
    return null
  }
  if (
    length >= 30 &&
    v.getUint32(0) === 0x52494646 &&
    v.getUint32(8) === 0x57454250
  ) {
    // WebP's animation flag must be checked before decoding to a still image.
    const chunk = v.getUint32(12),
      at = 20
    if (chunk === 0x56503858) {
      if (v.getUint8(at) & 2) return null
      const uint24 = (p) =>
        v.getUint8(p) | (v.getUint8(p + 1) << 8) | (v.getUint8(p + 2) << 16)
      return {
        width: uint24(at + 4) + 1,
        height: uint24(at + 7) + 1,
        type: 'image/webp',
      }
    }
    if (chunk === 0x5650384c && v.getUint8(at) === 0x2f) {
      const bits = v.getUint32(at + 1, true)
      return {
        width: (bits & 0x3fff) + 1,
        height: ((bits >>> 14) & 0x3fff) + 1,
        type: 'image/webp',
      }
    }
    if (
      chunk === 0x56503820 &&
      v.getUint8(at + 3) === 0x9d &&
      v.getUint16(at + 4) === 0x012a
    )
      return {
        width: v.getUint16(at + 6, true) & 0x3fff,
        height: v.getUint16(at + 8, true) & 0x3fff,
        type: 'image/webp',
      }
    return null
  }
  if (length < 4 || v.getUint16(0) !== 0xffd8) return null
  let dimensions,
    rotation = 1
  for (let at = 2; at + 4 <= length; ) {
    if (v.getUint8(at++) !== 0xff) break
    while (at < length && v.getUint8(at) === 0xff) at++
    if (at + 3 > length) break
    const marker = v.getUint8(at++)
    if (marker === 0xda || marker === 0xd9) break
    if (marker === 1 || (marker >= 0xd0 && marker <= 0xd7)) continue
    const size = v.getUint16(at),
      end = at + size
    if (size < 2 || end > length) break
    if (marker === 0xe1 && size >= 8 && v.getUint32(at + 2) === 0x45786966)
      rotation = orientation(v, at + 2, end)
    if ([0xc0, 0xc1, 0xc2].includes(marker) && size >= 8)
      dimensions = {
        width: v.getUint16(at + 5),
        height: v.getUint16(at + 3),
        type: 'image/jpeg',
      }
    at = end
  }
  if (dimensions && rotation >= 5 && rotation <= 8)
    [dimensions.width, dimensions.height] = [
      dimensions.height,
      dimensions.width,
    ]
  return dimensions || null
}

function abortError() {
  return new DOMException('Подготовка отменена', 'AbortError')
}
function check(signal) {
  if (signal?.aborted) throw abortError()
}

function cancellable(promise, signal, dispose = () => {}) {
  return new Promise((resolve, reject) => {
    const abort = () => reject(abortError())
    signal?.addEventListener('abort', abort, { once: true })
    Promise.resolve(promise)
      .then((value) => {
        if (signal?.aborted) {
          dispose(value)
          reject(abortError())
        } else resolve(value)
      }, reject)
      .finally(() => signal?.removeEventListener('abort', abort))
    if (signal?.aborted) abort()
  })
}

async function decode(file, size, info, signal) {
  if (typeof createImageBitmap === 'function') {
    try {
      return await cancellable(
        createImageBitmap(file, {
          imageOrientation: 'from-image',
          resizeWidth: size.width,
          resizeHeight: size.height,
          resizeQuality: 'high',
        }),
        signal,
        (bitmap) => bitmap.close(),
      )
    } catch (e) {
      if (e.name === 'AbortError') throw e
    }
  }
  // Older WebViews may lack ImageBitmap resizing. The image is never attached to DOM.
  if (info.width * info.height > 16_000_000)
    throw new Error('Full-size fallback decode exceeds memory budget')
  const url = URL.createObjectURL(file),
    img = new Image()
  try {
    const loaded = new Promise((resolve, reject) => {
      img.onload = () => resolve(img)
      img.onerror = () => reject(new Error('Image decode failed'))
      img.src = url
    })
    await cancellable(loaded, signal)
    return img
  } catch (e) {
    img.src = ''
    throw e
  } finally {
    URL.revokeObjectURL(url)
  }
}

export async function prepareSupportPhoto(file, { signal } = {}) {
  check(signal)
  const original = { file, reason: 'original' }
  // Android providers can omit the extension. Detect image bytes, not the filename.
  if (file.size < MIN_PHOTO_SIZE) return { file, reason: 'small' }
  if (
    file.type &&
    !file.type.startsWith('image/') &&
    file.type !== 'application/octet-stream'
  )
    return original
  let source, canvas
  try {
    const info = inspectPhoto(
      await cancellable(file.slice(0, 256 * 1024).arrayBuffer(), signal),
    )
    if (!info || !info.width || !info.height) return original
    const pixels = info.width * info.height
    const maxClientSide = info.type === 'image/jpeg' ? 16384 : 16383
    // A tall JPEG can exceed mobile canvas limits while still being safe for
    // the bounded server JPEG decoder. Preserve text pixels and avoid a huge canvas.
    if (
      info.type === 'image/jpeg' &&
      info.height / info.width > 2.4 &&
      (pixels > 8_000_000 ||
        Math.max(info.width, info.height) > maxClientSide) &&
      pixels <= MAX_SOURCE_PIXELS &&
      Math.max(info.width, info.height) <= 65535
    )
      return { file, reason: 'server' }
    if (
      pixels > MAX_SOURCE_PIXELS ||
      ((info.type === 'image/png' || info.height / info.width > 2.4) &&
        (pixels > 8_000_000 ||
          Math.max(info.width, info.height) > maxClientSide))
    )
      return original
    check(signal)
    const size = photoSize(info.width, info.height, info.type)
    source = await decode(file, size, info, signal)
    check(signal)
    canvas = document.createElement('canvas')
    canvas.width = size.width
    canvas.height = size.height
    const ctx = canvas.getContext('2d')
    if (!ctx) return original
    ctx.drawImage(source, 0, 0, size.width, size.height)
    const encode = (type, quality) =>
      cancellable(
        new Promise((resolve) => canvas.toBlob(resolve, type, quality)),
        signal,
      )
    // PNG -> WebP keeps resolution and alpha, and actually reduces ordinary PNGs.
    // Re-encoding PNG to PNG alone usually cannot reduce a real screenshot.
    const outputType = info.type === 'image/jpeg' ? 'image/jpeg' : 'image/webp'
    const longScreenshot = info.height / info.width > 2.4
    let blob = await encode(
      outputType,
      info.type === 'image/png' ? 0.94 : longScreenshot ? 0.86 : 0.82,
    )
    if (blob?.type !== outputType) return { file, reason: 'unavailable' }
    if (info.type === 'image/jpeg' && blob.size > 1024 * 1024)
      blob = await encode(outputType, longScreenshot ? 0.8 : 0.76)
    check(signal)
    // Avoid quality loss for negligible savings or a browser's unsupported-format fallback.
    if (!blob || blob.type !== outputType || blob.size > file.size * 0.9)
      return original
    const extension = {
      'image/webp': 'webp',
      'image/jpeg': 'jpg',
      'image/png': 'png',
    }[blob.type]
    return {
      file: new File(
        [blob],
        (file.name.replace(/\.[^.]+$/, '') || 'photo') + '.' + extension,
        {
          type: blob.type,
          lastModified: file.lastModified,
        },
      ),
      reason: 'compressed',
    }
  } catch (e) {
    if (e.name === 'AbortError') throw e
    return { file, reason: 'unavailable' }
  } finally {
    if (source?.close) source.close()
    else if (source) source.src = ''
    if (canvas) canvas.width = canvas.height = 0
  }
}

export function formatFileSize(bytes) {
  if (bytes < 1024)
    return Math.max(0, Math.round(bytes)).toLocaleString('ru-RU') + ' Б'
  const mb = bytes >= 1024 * 1024
  return (
    (bytes / (mb ? 1024 * 1024 : 1024)).toLocaleString('ru-RU', {
      maximumFractionDigits: mb ? 1 : 0,
    }) + (mb ? ' МБ' : ' КБ')
  )
}
