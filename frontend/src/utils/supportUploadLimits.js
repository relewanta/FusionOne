export const SUPPORT_VIDEO_LIMIT = 100 * 1024 * 1024
export const SUPPORT_ATTACHMENT_LIMIT = 20 * 1024 * 1024
export const isSupportVideo = (file) =>
  !!file &&
  (file.type?.startsWith('video/') || /\.(mp4|mov)$/i.test(file.name || ''))
export const supportFileLimit = (file) =>
  isSupportVideo(file) ? SUPPORT_VIDEO_LIMIT : SUPPORT_ATTACHMENT_LIMIT
