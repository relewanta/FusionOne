// Exact decimal rendering; never round through Number for financial values.
export function minorMoney(value) {
 if (typeof value !== 'string' || !/^(0|[1-9]\d*)$/.test(value)) return '—'
 const n=BigInt(value)
 if(n>9007199254740991n) return '—'
 return `${n/100n},${String(n%100n).padStart(2,'0')}`
}
// Keep only actionable work in the system-attention count. Drafts and normal
// pending/expired invoices remain in payment history, not incident lists.
export function paymentNeedsAttention(row) {
 const state=String(row?.state||'').toLowerCase()
 const attempt=String(row?.attempt_state||'').toLowerCase()
 return ['paid','access_pending','unknown','resolution_required'].includes(state)||attempt==='unknown'
}
export function refundNeedsAttention(row) {
 return ['requested','unknown'].includes(String(row?.state||'').toLowerCase())
}
const automaticVPNErrors = new Set([
 'native_observation_failed', 'native_patch_unknown', 'remote_outcome_unknown',
 'native_target_not_observed', 'native_panel_preflight_failed',
 'native_panel_preflight_not_dispatched', 'native_panel_patch_not_dispatched',
])
export function vpnIsPending(row) {
 return Boolean(row) && (row.phase==='unknown'||row.phase==='inflight'||String(row.applied_generation)!==String(row.desired_generation))
}
export function vpnNeedsOwnerAttention(row) {
 if(!row||row.phase!=='unknown')return false
 if(row.check_status==='state_conflict'||row.last_safe_error==='native_panel_state_conflict'||row.last_safe_error==='native_panel_stock_observation_disabled')return true
 const error=String(row.last_safe_error||'')
 if(automaticVPNErrors.has(error)||error.startsWith('panel_read_')||error.startsWith('reconcile_panel_read_'))return false
 return true
}
export function refundProblemReason(row) {
 const state=String(row?.state||'').toLowerCase()
 if(state==='unknown')return 'Результат возврата требует сверки с провайдером.'
 if(state==='failed')return 'Возврат не подтверждён; требуется проверить доступное действие.'
 return 'Запрос возврата ожидает подтверждения.'
}
export function paymentProblemReason(row) {
 const state=String(row?.state||'').toLowerCase(), attempt=String(row?.attempt_state||'').toLowerCase()
 if(state==='unknown'||attempt==='unknown')return 'Результат оплаты требует сверки с провайдером.'
 if(state==='paid'||state==='access_pending')return 'Оплата подтверждена, выдача покупки ещё не завершена.'
 if(state==='resolution_required')return 'После возврата требуется проверить состояние доступа.'
 return 'Операция требует ручной проверки.'
}
export const operationLabels={retry_paid:'Повторить выдачу оплаченного заказа',retry_projection:'Повторить доставку VPN',resolve_native_unknown:'Повторно сверить состояние Panel',resolve_invoice:'Привязать найденный счёт',resolve_no_charge:'Подтвердить отсутствие списания',refund_request:'Зарегистрировать запрос возврата',refund_confirm:'Проверить подтверждение возврата',refund_compensate:'Изменить права после возврата (без выплаты)',sales_change:'Изменить остановку продаж',revoke_request:'Запросить полный отзыв конфигураций',revoke_retire:'Проверить завершение отзыва',revoke_reissue:'Продолжить перевыпуск конфигураций',revoke_case:'Проверить состояние отзыва',revoke_counter:'Сверить счётчик перевыпуска'}
const safeReference=/^[A-Za-z0-9:_-]{1,160}$/
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/
const nonzeroUUID=x=>typeof x==='string'&&uuid.test(x)&&x!=='00000000-0000-0000-0000-000000000000'
const t072Owner='af12f704-5a0f-40d5-94b7-18eafc6473f4',t072Order='ef14ffd8-cb55-46c8-995d-7d6fa32a72a5',t072Attempt='7ad64af6-7846-42c7-bd21-91447e1426e4',t072Callback='15ebea13-1f32-4655-9c94-385484b32786',t072Transaction='eb2ccff7-e250-4c18-9c26-8736144968b0'
export function isT072RefundQuery(query){
 const q=query instanceof URLSearchParams?query:new URLSearchParams(query||{})
 return q.get('t072_refund')==='1'&&q.get('t072_user')===t072Owner&&q.get('t072_order')===t072Order&&q.get('t072_attempt')===t072Attempt&&q.get('t072_callback')===t072Callback&&q.get('t072_transaction')===t072Transaction
}
export function t072RefundActions(actions){return Array.isArray(actions)?actions.filter(a=>a==='refund_request'||a==='refund_confirm'):[]}
export function t072RefundPrefill(search,data){
 const q=new URLSearchParams(search||'')
 if(q.get('t072_refund')!=='1')return null
 const user=q.get('t072_user'),order=q.get('t072_order'),attempt=q.get('t072_attempt'),callback=q.get('t072_callback')
 if(![user,order,attempt,callback].every(nonzeroUUID)||data?.user_id!==user)return null
 if(!data.actions?.includes('refund_request'))return null
 const paid=data.orders?.find(x=>x.id===order&&x.user_id===user)
 if(!paid||paid.attempt_id!==attempt||String(paid.paid_minor)!=='100'||String(paid.refunded_minor)!=='0'||String(paid.provider_status).toLowerCase()!=='confirmed')return null
 return Object.freeze({user_id:user,order_id:order,attempt_id:attempt,callback_id:callback,provider_transaction_id:t072Transaction,amount_minor:'100',reason:'t072_paid_test_refund',request_reference:'platega_refund_t072'})
}
export function t072RefundConfirmPrefill(draft,requestID){
 if(!draft||!nonzeroUUID(requestID)||!nonzeroUUID(draft.callback_id))return null
 return Object.freeze({action:'refund_confirm',user_id:draft.user_id,order_id:draft.order_id,attempt_id:draft.attempt_id,request_id:requestID,reference:draft.callback_id,reason:draft.reason})
}
export function operationPayload(form,actions,id){
 if(!actions.includes(form.action)||!operationLabels[form.action]||!nonzeroUUID(id)||!safeReference.test(form.reason||''))throw Error('Укажите действие и причину')
 const out={command_id:id,action:form.action,reason:form.reason.trim()}
 const field=k=>{if(!nonzeroUUID(form[k]))throw Error('Нужен корректный номер: '+k);out[k]=form[k]}
 const integer=k=>{const v=String(form[k]??'');if(!/^[1-9]\d*$/.test(v)||BigInt(v)>9007199254740991n)throw Error('Нужно целое положительное значение: '+k);out[k]=v}
 if(form.action==='sales_change'){
  if(!['all','ordinary_period','device_extension','bypass_pack'].includes(form.scope)||!['open','paused'].includes(form.mode))throw Error('Выберите область и состояние продаж')
  out.scope=form.scope;out.mode=form.mode;integer('revision');return Object.freeze(out)
 }
 field('user_id')
 if(['retry_paid','resolve_invoice','resolve_no_charge','refund_request','refund_confirm','refund_compensate'].includes(form.action))field('order_id')
 if(['resolve_invoice','resolve_no_charge','refund_request','refund_confirm'].includes(form.action))field('attempt_id')
 if(['resolve_invoice','resolve_no_charge','refund_request','refund_confirm','revoke_counter'].includes(form.action)){
  if(!safeReference.test(form.reference||''))throw Error('Укажите ссылку на доказательство для независимой сверки');out.reference=form.reference.trim()
 }
 if(form.action==='refund_compensate'){
  field('refund_event_id');integer('revision')
  const bytes=String(form.unused_bytes??'')
  if(!/^(0|[1-9]\d*)$/.test(bytes)||BigInt(bytes)>9007199254740991n)throw Error('Укажите точный неотрицательный объём в байтах')
  out.unused_bytes=bytes
 }
 if(form.action==='refund_request')integer('amount_minor')
 if(form.action==='refund_confirm')field('request_id')
 if(['revoke_retire','revoke_reissue','revoke_case','revoke_counter'].includes(form.action))field('revoke_id')
 if(form.action==='retry_projection')field('identity_id')
 if(form.action==='resolve_native_unknown'){
  field('identity_id');field('attempt_id');integer('revision')
  if(form.confirmation!=='ПОДТВЕРЖДАЮ СВЕРКУ PANEL')throw Error('Подтвердите повторную сверку состояния Panel')
  out.confirmation='T092_STOCK_OBSERVATION_ACCEPTED'
 }
 if(form.action==='revoke_request')integer('revision')
 return Object.freeze(out)
}
export function correctionPayload(owner,revision,period,days,id,reason){
 if(![owner,period,id].every(nonzeroUUID)||!/^\d+$/.test(String(revision))||BigInt(revision)<1n||BigInt(revision)>9007199254740991n||!safeReference.test(reason||''))throw Error('Выберите пользователя, источник и причину')
 const n=Number(days)
 if(!Number.isSafeInteger(n)||n>=0||n < -3650)throw Error('Укажите от −3650 до −1 дней')
 return Object.freeze({command_id:id,user_id:owner,period_id:period,account_revision:Number(revision),days:n,reason:reason.trim()})
}
