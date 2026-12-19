export function imageGeometry(width, height, naturalWidth, naturalHeight) {
  if (
    ![width, height, naturalWidth, naturalHeight].every(
      (n) => Number.isFinite(n) && n > 0,
    )
  )
    return {
      width: 0,
      height: 0,
      baseWidth: 0,
      baseHeight: 0,
      fitWidth: 1,
      maxScale: 1,
    }
  const fit = Math.min(width / naturalWidth, height / naturalHeight)
  const baseWidth = naturalWidth * fit,
    baseHeight = naturalHeight * fit
  const fitWidth = width / baseWidth
  return {
    width,
    height,
    baseWidth,
    baseHeight,
    fitWidth,
    maxScale: Math.min(64, Math.max(6, fitWidth * 2)),
  }
}

export function boundImage(position, geometry) {
  const scale = Math.max(1, Math.min(geometry.maxScale, position.scale))
  const limitX = Math.max(0, (geometry.baseWidth * scale - geometry.width) / 2)
  const limitY = Math.max(
    0,
    (geometry.baseHeight * scale - geometry.height) / 2,
  )
  return {
    scale,
    x: limitX ? Math.max(-limitX, Math.min(limitX, position.x)) : 0,
    y: limitY ? Math.max(-limitY, Math.min(limitY, position.y)) : 0,
  }
}

export function zoomImage(position, scale, anchor, geometry) {
  const next = Math.max(1, Math.min(geometry.maxScale, scale))
  const ratio = next / position.scale
  return boundImage(
    {
      scale: next,
      x: anchor.x - (anchor.x - position.x) * ratio,
      y: anchor.y - (anchor.y - position.y) * ratio,
    },
    geometry,
  )
}
