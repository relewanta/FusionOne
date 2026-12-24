// One persistent notice per transaction. Delivery order and duplicate observations
// cannot turn provider events into multiple money movements or duplicate alerts.
export function paymentCasePage(response) {
  const payload = response?.data
  if (!payload || !Array.isArray(payload.items))
    throw Error('invalid_payment_cases_response')
  return payload
}

export function paymentCaseNotices(payload) {
  if (!payload || !Array.isArray(payload.items))
    throw Error('invalid_payment_cases')
  const groups = new Map(),
    seen = new Set()
  for (const event of payload.items) {
    if (
      !event ||
      typeof event.id !== 'string' ||
      typeof event.transaction_id !== 'string' ||
      !event.transaction_id ||
      !Number.isSafeInteger(event.amount_minor) ||
      event.amount_minor <= 0 ||
      event.currency !== 'RUB'
    )
      throw Error('invalid_payment_case')
    if (seen.has(event.id)) continue
    seen.add(event.id)
    const key = event.transaction_id
    if (!groups.has(key))
      groups.set(key, { notice: { id: key, events: [] }, facts: new Map() })
    const group = groups.get(key)
    const fact = JSON.stringify([
      event.status,
      event.reason,
      event.user_id,
      event.order_id,
      event.amount_minor,
      event.currency,
      event.refund || null,
      event.assigned_to || null,
      event.due_at || null,
      event.overdue === true,
    ])
    if (group.facts.has(fact)) group.facts.get(fact).evidence_ids.push(event.id)
    else {
      const item = { ...event, evidence_ids: [event.id] }
      group.facts.set(fact, item)
      group.notice.events.push(item)
    }
  }
  return [...groups.values()].map((group) => group.notice)
}
