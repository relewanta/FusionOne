const unsigned=/^(0|[1-9]\d*)$/
const signed=/^(0|-?[1-9]\d*)$/
const moneyFields=['gross_collected_minor','confirmed_refunds_minor','paid_less_refunds_minor','unclassified_adjustments_minor','pending_refund_minor']
const nullableMoney=['net_collected_minor','fees_minor','net_settlement_minor']
const counts=['active_paid_accounts','active_trial_accounts','future_paid_periods']
export function financialMoney(value){
 if(typeof value!=='string'||!signed.test(value))return '—'
 const n=BigInt(value),absolute=n<0n?-n:n
 return `${n<0n?'-':''}${absolute/100n},${String(absolute%100n).padStart(2,'0')}`
}
export function financialGB(value){
 if(typeof value!=='string'||!unsigned.test(value))return '—'
 const n=BigInt(value),fraction=String(n%1000000000n).padStart(9,'0').replace(/0+$/,'')
 return `${n/1000000000n}${fraction?','+fraction:''}`
}
export function financeWindow(from,to){
 const valid=value=>/^\d{4}-\d{2}-\d{2}$/.test(value)&&Number.isFinite(Date.parse(value))&&new Date(value).toISOString().slice(0,10)===value
 if(!valid(from)||!valid(to)||from>=to)throw Error('Укажите непустой интервал дат UTC: начало включено, конец исключён.')
 return {view:'finance',from:from+'T00:00:00Z',to:to+'T00:00:00Z'}
}
export function financialSnapshot(data){
 if(data?.schema_version!==1||data.currency!=='RUB'||data.timezone!=='UTC'||data.statement_reconciliation!=='UNRECONCILED')throw Error('Финансовая сводка временно недоступна.')
 for(const key of moneyFields)if(typeof data[key]!=='string'||!(key==='paid_less_refunds_minor'?signed:unsigned).test(data[key]))throw Error('Некорректная денежная сводка.')
 for(const key of nullableMoney)if(data[key]!==null&&(typeof data[key]!=='string'||!signed.test(data[key])))throw Error('Некорректная денежная сводка.')
 for(const key of counts)if(!Number.isSafeInteger(data[key])||data[key]<0)throw Error('Некорректная сводка обязательств.')
 if(!unsigned.test(data.outstanding_paid_bytes)||typeof data.outstanding_paid_bytes!=='string'||typeof data.future_paid_seconds!=='string'||!/^\d+(?:\.\d{1,6})?$/.test(data.future_paid_seconds))throw Error('Некорректная сводка обязательств.')
 for(const key of ['from','to','as_of'])if(typeof data[key]!=='string'||!data[key].endsWith('Z')||!Number.isFinite(Date.parse(data[key])))throw Error('Не указано время сводки UTC.')
 if(Date.parse(data.from)>=Date.parse(data.to))throw Error('Некорректный интервал сводки.')
 for(const key of ['estimated_fees_minor','estimated_expenses_minor','estimated_balance_minor'])if(data[key]!==undefined&&data[key]!==null&&(typeof data[key]!=='string'||! /^-?\d+(?:\.\d+)?$/.test(data[key])))throw Error('Некорректная оценка.')
 if(data.settings!==undefined&&(!['real','including_test'].includes(data.data_scope)||!Number.isSafeInteger(data.real_paying_accounts)||data.real_paying_accounts<0))throw Error('Не указан состав финансовой сводки.')
 const extra=data.settings===undefined?{}:{settings:financeSettings(data.settings),data_scope:data.data_scope,real_paying_accounts:data.real_paying_accounts,estimated_fees_minor:data.estimated_fees_minor,estimated_expenses_minor:data.estimated_expenses_minor,estimated_balance_minor:data.estimated_balance_minor}
 const keys=['schema_version','currency','timezone','from','to','as_of','statement_reconciliation',...moneyFields,...nullableMoney,...counts,'future_paid_seconds','outstanding_paid_bytes']
 return Object.freeze({...Object.fromEntries(keys.map(key=>[key,data[key]])),...extra})
}

export function financeSettings(data){
 if(!data||typeof data.revision!=='string'||!unsigned.test(data.revision)||BigInt(data.revision)>9223372036854775806n||!Number.isInteger(data.platega_fee_bps)||data.platega_fee_bps<0||data.platega_fee_bps>10000||!Array.isArray(data.expenses)||data.expenses.length>100)throw Error('Некорректные настройки финансов.')
 const ids=new Set(),expenses=data.expenses.map(e=>{
  if(typeof e.id!=='string'||! /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(e.id)||ids.has(e.id)||typeof e.label!=='string'||!e.label.trim()||[...e.label].length>80||typeof e.amount_minor!=='string'||!unsigned.test(e.amount_minor)||BigInt(e.amount_minor)>100000000000n||!['monthly','once'].includes(e.cadence)||typeof e.enabled!=='boolean')throw Error('Некорректная статья расходов.')
  if(e.recorded_at!==undefined&&(typeof e.recorded_at!=='string'||!e.recorded_at.endsWith('Z')||!Number.isFinite(Date.parse(e.recorded_at))))throw Error('Некорректная дата разового расхода.')
  ids.add(e.id);return Object.fromEntries(['id','label','amount_minor','cadence','enabled','recorded_at'].filter(key=>e[key]!==undefined).map(key=>[key,e[key]]))
 })
 if(data.effective_at!==null&&(typeof data.effective_at!=='string'||!data.effective_at.endsWith('Z')||!Number.isFinite(Date.parse(data.effective_at))))throw Error('Не указана дата настроек.')
 return {revision:data.revision,effective_at:data.effective_at,platega_fee_bps:data.platega_fee_bps,expenses}
}
export function financeMinor(value){
 if(typeof value!=='string'||! /^(0|[1-9]\d*)(?:[.,]\d{1,2})?$/.test(value))throw Error('Укажите неотрицательную сумму с точностью до копейки.')
 const [whole,part='']=value.replace(',','.').split('.'),minor=BigInt(whole)*100n+BigInt(part.padEnd(2,'0'))
 if(minor>100000000000n)throw Error('Сумма слишком велика.')
 return String(minor)
}
// Estimates may have fractional kopecks. Round only the presentation to kopecks,
// using integer arithmetic, never IEEE-754 or the provider's actual fee policy.
export function financialEstimate(value){
 if(typeof value!=='string'||! /^(?:0|-?[1-9]\d*)(?:\.\d+)?$/.test(value)&&! /^-0\.\d+$/.test(value))return 'Неизвестно'
 const negative=value.startsWith('-'),[whole,part='']=value.replace('-','').split('.')
 let n=BigInt(whole)+(part[0]>='5'?1n:0n)
 if(negative)n=-n
 return '≈ '+financialMoney(String(n))+' ₽'
}
