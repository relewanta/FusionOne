import { ref, computed } from 'vue'
import { adminSupportApi } from '@/api'
import { useToast } from '@/composables/useToast'
const tickets = ref([]),
  ticketsLoading = ref(false),
  ticketsError = ref(''),
  statusFilter = ref('open'),
  selectedTicket = ref(null),
  messages = ref([]),
  messagesLoading = ref(false),
  messagesError = ref(''),
  hasMoreMessages = ref(false),
  olderLoading = ref(false),
  templates = ref([]),
  templatesError = ref(''),
  replyLoading = ref(false),
  closeLoading = ref(false),
  currentAdminTab = ref(''),
  hasUnreadSupport = ref(false),
  latestMessageSender = ref(''),
  openCount = ref(0),
  unreadCount = ref(0),
  ticketTotal = ref(0),
  ticketPage = ref(1),
  ticketQuery = ref(''),
  waitingFilter = ref(false)
let epoch = 0,
  ticketSequence = 0,
  messageSequence = 0,
  ticketBusy = false,
  messageBusy = false,
  timer = null,
  reads = new Map()
function list(data) {
  if (!Array.isArray(data))
    throw Error('Сервер вернул неверный список. Повторите загрузку.')
  return data
}
export function useSupport() {
  const { showToast } = useToast(),
    openTicketsCount = computed(() => openCount.value)
  function markSupportAsRead() {
    /* Only the visible conversation acknowledges messages. */
  }
  function setAdminTab(value) {
    currentAdminTab.value = value
  }
  async function fetchTickets(spinner = true, background = false) {
    if (background && ticketBusy) return
    const seq = ++ticketSequence,
      generation = epoch,
      status = background ? 'open' : statusFilter.value
    ticketBusy = true
    if (spinner) ticketsLoading.value = true
    try {
      const { data, headers } = await adminSupportApi.getTickets(
          status,
          background
            ? { summary: true }
            : {
                offset: (ticketPage.value - 1) * 100,
                q: ticketQuery.value,
                waiting: waitingFilter.value,
              },
        ),
        next = list(data)
      if (generation !== epoch || seq !== ticketSequence) return
      ticketsError.value = ''
      if (!background && status === statusFilter.value) {
        tickets.value = next
        ticketTotal.value = Number(headers['x-support-total'] ?? next.length)
        const lastPage = Math.max(1, Math.ceil(ticketTotal.value / 100))
        if (ticketPage.value > lastPage) {
          ticketPage.value = lastPage
          return await fetchTickets(spinner)
        }
      }
      if (status === 'open' || headers['x-support-open'] !== undefined) {
        openCount.value = Number(
          headers['x-support-open'] ??
            (status === 'open' ? next.length : openCount.value),
        )
        unreadCount.value = Number(
          headers['x-support-unread'] ??
            next.reduce((sum, t) => sum + Number(t.unread_count || 0), 0),
        )
        hasUnreadSupport.value = unreadCount.value > 0
        latestMessageSender.value =
          next.find((t) => t.unread_count)?.tg_username || 'Клиент'
      }
      if (selectedTicket.value && status === statusFilter.value) {
        const t = next.find((t) => t.id === selectedTicket.value.id)
        if (t) selectedTicket.value = t
      }
    } catch (e) {
      if (generation === epoch && seq === ticketSequence)
        ticketsError.value = e.message || 'Не удалось загрузить обращения.'
    } finally {
      if (seq === ticketSequence) {
        ticketBusy = false
        ticketsLoading.value = false
      }
    }
  }
  async function fetchMessagesSilently(id) {
    if (messageBusy || messagesLoading.value || olderLoading.value) return
    const generation = epoch,
      seq = messageSequence
    messageBusy = true
    try {
      const { data, headers } = await adminSupportApi.getMessages(id),
        next = list(data)
      if (
        generation !== epoch ||
        olderLoading.value ||
        seq !== messageSequence ||
        selectedTicket.value?.id !== id
      )
        return
      const first = next[0]?.id
      messages.value = [
        ...messages.value.filter((m) => first && m.id < first),
        ...next,
      ]
      if (messages.value.length === next.length)
        hasMoreMessages.value = headers['x-support-has-more'] === 'true'
      messagesError.value = ''
    } catch (e) {
      if (
        generation === epoch &&
        seq === messageSequence &&
        selectedTicket.value?.id === id
      )
        messagesError.value = 'Не удалось обновить переписку. Проверьте связь.'
    } finally {
      if (generation === epoch && seq === messageSequence) messageBusy = false
    }
  }
  async function fetchTemplates() {
    const generation = epoch
    templatesError.value = ''
    try {
      const { data } = await adminSupportApi.getTemplates()
      if (generation === epoch) templates.value = list(data)
    } catch (e) {
      if (generation === epoch)
        templatesError.value = e.message || 'Не удалось загрузить шаблоны.'
    }
  }
  async function selectTicket(ticket) {
    if (replyLoading.value || closeLoading.value) return
    const seq = ++messageSequence,
      generation = epoch
    selectedTicket.value = ticket
    messages.value = []
    messagesError.value = ''
    messagesLoading.value = true
    messageBusy = false
    olderLoading.value = false
    hasMoreMessages.value = false
    try {
      const { data, headers } = await adminSupportApi.getMessages(ticket.id),
        next = list(data)
      if (seq === messageSequence && generation === epoch) {
        messages.value = next
        hasMoreMessages.value = headers['x-support-has-more'] === 'true'
      }
    } catch (e) {
      if (seq === messageSequence && generation === epoch)
        messagesError.value = e.message || 'Не удалось загрузить переписку.'
    } finally {
      if (seq === messageSequence && generation === epoch)
        messagesLoading.value = false
    }
  }
  async function loadOlderMessages() {
    const id = selectedTicket.value?.id,
      seq = messageSequence,
      generation = epoch
    if (!id || olderLoading.value || !messages.value.length) return
    olderLoading.value = true
    try {
      const { data, headers } = await adminSupportApi.getMessages(
        id,
        messages.value[0].id,
      )
      if (seq !== messageSequence || generation !== epoch) return
      messages.value = [
        ...list(data).filter(
          (m) => !messages.value.some((old) => old.id === m.id),
        ),
        ...messages.value,
      ]
      hasMoreMessages.value = headers['x-support-has-more'] === 'true'
      messagesError.value = ''
    } catch (e) {
      if (seq === messageSequence && generation === epoch)
        messagesError.value = 'Не удалось загрузить предыдущие сообщения.'
    } finally {
      if (seq === messageSequence && generation === epoch)
        olderLoading.value = false
    }
  }
  async function readMessages(id, through) {
    if (!id || document.hidden || currentAdminTab.value !== 'support') return
    let record = reads.get(id)
    if (!record) {
      record = { wanted: 0, done: 0, busy: false }
      reads.set(id, record)
    }
    record.wanted = Math.max(record.wanted, through)
    if (record.busy || record.wanted <= record.done) return
    record.busy = true
    const generation = epoch,
      snapshot = record.wanted
    try {
      await adminSupportApi.readMessages(id, snapshot)
      if (generation !== epoch) return
      record.done = snapshot
      const t = tickets.value.find((t) => t.id === id)
      if (t)
        t.unread_count = messages.value.filter(
          (m) =>
            m.ticket_id === id && m.sender_type === 'user' && m.id > snapshot,
        ).length

      await fetchTickets(false)
    } catch (e) {
      /* Retry on visibility or next poll; do not clear the badge on failure. */
    } finally {
      record.busy = false
      if (generation === epoch && record.wanted > snapshot)
        readMessages(id, record.wanted)
    }
  }
  async function sendReply({
    text,
    file,
    requestID,
    onUploadProgress,
    onUploaded,
  }) {
    if (!selectedTicket.value || replyLoading.value || closeLoading.value)
      return false
    const ticket = selectedTicket.value,
      generation = epoch
    replyLoading.value = true
    try {
      let response
      if (file) {
        const body = new FormData()
        body.append('ticket_id', ticket.id)
        body.append('text', text)
        body.append('file', file)
        response = await adminSupportApi.sendReply(
          body,
          true,
          requestID,
          onUploadProgress,
        )
      } else
        response = await adminSupportApi.sendReply(
          { ticket_id: ticket.id, text },
          false,
          requestID,
        )
      if (generation !== epoch) return false
      messageSequence++
      messageBusy = false
      const message = response.data?.message
      if (
        selectedTicket.value?.id === ticket.id &&
        message?.id &&
        !messages.value.some((entry) => entry.id === message.id)
      )
        messages.value = [...messages.value, message].sort(
          (a, b) => a.id - b.id,
        )
      onUploaded?.(response.data?.attachment, message)
      await fetchMessagesSilently(ticket.id)
      await fetchTickets(false)
      return true
    } catch (e) {
      showToast(e.message, true)
      return false
    } finally {
      if (generation === epoch) replyLoading.value = false
    }
  }
  async function closeTicket() {
    if (!selectedTicket.value || closeLoading.value || replyLoading.value)
      return false
    const ticket = selectedTicket.value,
      generation = epoch
    closeLoading.value = true
    try {
      await adminSupportApi.closeTicket(ticket.id)
      if (generation !== epoch) return false
      ticket.status = 'closed'
      showToast('Обращение закрыто')
      await fetchTickets(false)
      return true
    } catch (e) {
      showToast(e.message, true)
      return false
    } finally {
      if (generation === epoch) closeLoading.value = false
    }
  }
  let polling = false
  async function poll() {
    if (document.hidden || polling) return
    polling = true
    try {
      await fetchTickets(
        false,
        currentAdminTab.value !== 'support' || statusFilter.value !== 'open',
      )
      if (currentAdminTab.value === 'support') {
        if (statusFilter.value !== 'open') await fetchTickets(false)
        if (selectedTicket.value) {
          await fetchMessagesSilently(selectedTicket.value.id)
          const record = reads.get(selectedTicket.value.id)
          if (record?.wanted > record?.done)
            readMessages(selectedTicket.value.id, record.wanted)
        }
      }
    } finally {
      polling = false
    }
  }

  function visible() {
    if (!document.hidden) poll()
  }
  function startGlobalPolling() {
    stopGlobalPolling()
    poll()
    timer = setInterval(poll, 5000)
    document.addEventListener('visibilitychange', visible)
  }
  function stopGlobalPolling() {
    clearInterval(timer)
    timer = null
    document.removeEventListener('visibilitychange', visible)
  }
  function resetSupport() {
    stopGlobalPolling()
    epoch++
    ticketSequence++
    messageSequence++
    ticketBusy = messageBusy = false
    reads = new Map()
    tickets.value = []
    selectedTicket.value = null
    messages.value = []
    templates.value = []
    templatesError.value = ''
    openCount.value = unreadCount.value = 0
    hasUnreadSupport.value = false
    latestMessageSender.value = ''
    statusFilter.value = 'open'
    ticketsLoading.value =
      messagesLoading.value =
      replyLoading.value =
      closeLoading.value =
      olderLoading.value =
        false
    ticketsError.value = messagesError.value = ''
    hasMoreMessages.value = false
    ticketTotal.value = 0
    ticketPage.value = 1
    ticketQuery.value = ''
    waitingFilter.value = false
  }
  function filterTickets({
    q = ticketQuery.value,
    waiting = waitingFilter.value,
    page = 1,
  } = {}) {
    ticketQuery.value = q
    waitingFilter.value = waiting
    ticketPage.value = page
    fetchTickets()
  }
  return {
    ticketTotal,
    ticketPage,
    ticketQuery,
    waitingFilter,
    filterTickets,
    tickets,
    ticketsLoading,
    ticketsError,
    statusFilter,
    selectedTicket,
    messages,
    messagesLoading,
    messagesError,
    hasMoreMessages,
    olderLoading,
    templates,
    templatesError,
    replyLoading,
    closeLoading,
    openTicketsCount,
    hasUnreadSupport,
    latestMessageSender,
    currentAdminTab,
    unreadCount,
    setAdminTab,
    fetchTickets,
    fetchTemplates,
    selectTicket,
    sendReply,
    closeTicket,
    markSupportAsRead,
    startGlobalPolling,
    stopGlobalPolling,
    resetSupport,
    loadOlderMessages,
    readMessages,
    retryMessages: () =>
      selectedTicket.value && fetchMessagesSilently(selectedTicket.value.id),
  }
}
