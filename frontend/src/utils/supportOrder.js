// A support reference is an opaque order UUID, never a payment URL/token or
// proof of ownership/payment. Support must use its normal owned lookup.
export function safeSupportOrderID(value) {
  if (typeof value !== 'string' || value.length !== 36 || !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value) || /^0{8}-0{4}-0{4}-0{4}-0{12}$/.test(value)) return ''
  return value.toLowerCase()
}
export function supportMessageText(text, orderID) {
  const id = safeSupportOrderID(orderID)
  return id ? `Заказ ${id}\n\n${text}` : text
}
export function requireSupportText(text) {
  if (Array.from(text).length > 4096)
    throw new Error('Сообщение с номером заказа превышает 4096 символов. Сократите текст или уберите привязку; черновик сохранён.')
  return text
}
export function requireSupportCommit(data) {
  if (data?.success !== true || !Number.isSafeInteger(data?.message?.id) || data.message.id < 1)
    throw new Error('Сервер не подтвердил сохранение сообщения. Черновик сохранён; повторите отправку.')
  return data.message
}
