import { onScopeDispose, readonly, ref } from 'vue'

// Progress belongs to one attempt, not to the currently selected conversation.
// Late XHR events must never overwrite another attempt or a confirmed response.
export function useSupportUpload() {
  const state = ref({ phase: 'idle' })
  let sequence = 0
  let timer
  function reset() {
    sequence++
    clearTimeout(timer)
    state.value = { phase: 'idle' }
  }
  function begin(hasFile, fileID) {
    reset()
    const attempt = sequence
    if (hasFile)
      state.value = {
        phase: 'uploading',
        loaded: 0,
        total: null,
        percent: null,
        ...(fileID ? { fileID } : {}),
      }
    const active = () =>
      attempt === sequence &&
      hasFile &&
      ['uploading', 'processing'].includes(state.value.phase)
    return {
      onUploadProgress(event) {
        if (!active()) return
        const loaded = Math.max(state.value.loaded, Number(event.loaded) || 0)
        const total = Number(event.total) > 0 ? Number(event.total) : null
        const percent = total
          ? Math.min(100, Math.floor((loaded / total) * 100))
          : null
        state.value = {
          ...state.value,
          phase: total && loaded >= total ? 'processing' : 'uploading',
          loaded,
          total,
          percent,
        }
      },
      complete(summary) {
        if (!active()) return
        const valid =
          summary &&
          [summary.original_size, summary.stored_size].every(
            (n) => Number.isSafeInteger(n) && n > 0 && n <= 100 * 1024 * 1024,
          )
        state.value = {
          ...state.value,
          phase: 'sent',
          attachment: valid ? summary : null,
        }
        timer = setTimeout(
          () => {
            if (attempt === sequence) reset()
          },
          valid ? 5000 : 2400,
        )
      },
      fail() {
        if (active()) reset()
      },
    }
  }
  onScopeDispose(reset)
  return { upload: readonly(state), begin, reset }
}
