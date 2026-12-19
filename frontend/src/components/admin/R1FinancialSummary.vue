<template>
 <section class="ad-stack" :class="{ 'ad-card': showReport }" aria-labelledby="finance-title">
  <h2 id="finance-title" class="finance-title">
   <AdminIcon class="finance-title-icon" :name="showReport ? 'chart' : 'receipt'" :size="21" />
   <span>{{ showReport ? 'Финансы' : 'Комиссия и расходы' }}</span>
   <AdminTooltip v-if="showSettings" label="Как учитываются комиссия и расходы?">
    Новые значения действуют с момента сохранения. Исторические операции не пересчитываются.
    Разовый расход фиксируется при первом сохранении включённой статьи. Ежемесячные расходы рассчитываются с момента сохранения.
   </AdminTooltip>
  </h2>
  <form v-if="showReport" class="finance-window finance-report-form" @submit.prevent="load">
   <div class="finance-dates">
    <label class="finance-field">
     <span>Начало периода <small>UTC</small></span>
     <input v-model="from" type="date" class="ad-input" required />
    </label>
    <label class="finance-field">
     <span>Конец периода <small>не включая дату · UTC</small></span>
     <input v-model="to" type="date" class="ad-input" required />
    </label>
   </div>
   <label class="finance-test-toggle">
    <span class="finance-toggle-copy"><strong>Тестовые операции</strong><small>Включить их в финансовую сводку</small></span>
    <input v-model="includeTest" type="checkbox" aria-label="Включить тестовые операции" />
   </label>
   <button class="ad-button ad-primary finance-submit" :disabled="loading">
    <AdminIcon :name="loading ? 'spinner' : 'chart'" :class="{ 'ad-spin': loading }" :size="17" />
    {{ loading ? 'Загружаем сводку…' : 'Загрузить сводку' }}
   </button>
  </form>
  <p v-if="showReport && error" class="finance-error" role="alert">{{ error }}</p>
  <template v-if="showReport && report">
   <p v-if="report.data_scope==='including_test'" role="status">Включены тестовые операции. Эти суммы не являются реальной выручкой.</p>
   <p>Денежные факты за {{ report.from }} — {{ report.to }}, RUB. Состояние обязательств на {{ report.as_of }}.</p>
   <p role="status">Сверка с выпиской провайдера не выполнена. Фактические комиссии пока неизвестны; расчёт ниже — оценка.</p>
   <dl class="finance-values">
    <template v-for="(label,key) in labels" :key="key"><dt>{{ label }}</dt><dd>{{ money(report[key]) }} ₽</dd></template>
    <dt>Получено за вычетом подтверждённых возвратов, до комиссий</dt><dd>{{ report.net_collected_minor===null?'Не рассчитано: есть неразобранные денежные события':money(report.net_collected_minor)+' ₽' }}</dd>
    <dt>Фактические комиссии платёжных систем</dt><dd>{{ report.fees_minor===null?'Неизвестно':money(report.fees_minor)+' ₽' }}</dd>
    <dt>Расчётные комиссии</dt><dd>{{ estimate(report.estimated_fees_minor) }}</dd>
    <dt>Расчётные расходы за период</dt><dd>{{ estimate(report.estimated_expenses_minor) }}</dd>
    <dt>Расчётный остаток после возвратов, комиссий и расходов</dt><dd>{{ estimate(report.estimated_balance_minor) }}</dd>
    <dt>Запрошенные и неопределённые возвраты</dt><dd>{{ money(report.pending_refund_minor) }} ₽</dd>
    <dt>Реальные платящие подписчики (без тестовых операций)</dt><dd>{{ report.real_paying_accounts }}</dd>
    <dt>Аккаунты с текущим оплаченным сроком</dt><dd>{{ report.active_paid_accounts }}</dd>
    <dt>Аккаунты с текущим trial</dt><dd>{{ report.active_trial_accounts }}</dd>
    <dt>Будущие оплаченные интервалы</dt><dd>{{ report.future_paid_periods }} · {{ report.future_paid_seconds.replace('.',',') }} с</dd>
    <dt>Остаток оплаченных ГБ</dt><dd>{{ gb(report.outstanding_paid_bytes) }} ГБ</dd>
   </dl>
   <p>Расходы рассчитаны пропорционально времени в календарном месяце UTC. Неизвестные расходы или ставки прошлых периодов не заменяются нулями. Это оценка, а не подтверждённая прибыль.</p>
   <p>Сроки и байты показаны отдельно от денег. Наличие оплаченного срока не подтверждает работу VPN.</p>
   <button class="ad-button" @click="download">Скачать JSON сводки</button>
  </template>
  <section v-if="showSettings" class="finance-settings" aria-label="Комиссия и ежемесячные расходы">
   <p v-if="settings?.revision==='0'">Подтверждённые значения по умолчанию: 7%, серверы 360 + 360 ₽/мес., Panel 150 ₽/мес. Они начнут учитываться после первого сохранения; прошлые расходы не реконструируются.</p>
   <p v-if="!showReport && error" class="finance-error" role="alert">{{ error }}</p>
   <p v-else-if="settingsLoading" class="ad-caption" role="status">Загружаем настройки расходов…</p>
   <form v-if="settings" class="finance-window" @submit.prevent="saveSettings">
    <label>Комиссия Platega, % <input v-model="fee" class="ad-input" inputmode="decimal" required /></label>
    <fieldset v-for="(expense,index) in expenses" :key="expense.id" class="finance-expense">
     <legend>Статья {{ index+1 }}</legend>
     <label>Название <input v-model="expense.label" class="ad-input" maxlength="80" required /></label>
     <label>Сумма, ₽ <input v-model="expense.amount" class="ad-input" inputmode="decimal" :readonly="!!expense.recorded_at" required /></label>
     <label>Периодичность <select v-model="expense.cadence" class="ad-input" :disabled="!!expense.recorded_at"><option value="monthly">Ежемесячно</option><option value="once">Разово</option></select></label>
     <label><input v-model="expense.enabled" type="checkbox" /> Включена</label>
     <p v-if="expense.recorded_at">Разовый расход зафиксирован {{ expense.recorded_at }}. Отключение не отменяет учтённую сумму.</p>
    </fieldset>
    <button type="button" class="ad-button" :disabled="expenses.length>=100||saving" @click="addExpense">Добавить статью расходов</button>
    <button class="ad-button" :disabled="saving">{{ saving?'Сохраняем…':'Сохранить' }}</button>
   </form>
   <p v-if="settingsStatus" role="status">{{ settingsStatus }}</p>
  </section>
 </section>
</template>
<script setup>
import {onMounted,ref} from 'vue'
import api from '@/api'
import AdminIcon from './shared/AdminIcon.vue'
import AdminTooltip from './shared/AdminTooltip.vue'
import {financialMoney as money,financialGB as gb,financeWindow,financialSnapshot,financeSettings,financeMinor,financialEstimate as estimate} from './financialSummaryModel.mjs'
const now=new Date(),from=ref(new Date(Date.UTC(now.getUTCFullYear(),now.getUTCMonth(),1)).toISOString().slice(0,10)),to=ref(new Date(Date.UTC(now.getUTCFullYear(),now.getUTCMonth(),now.getUTCDate()+1)).toISOString().slice(0,10))
const props=defineProps({showReport:{type:Boolean,default:true},showSettings:{type:Boolean,default:true}})
const report=ref(null),loading=ref(false),error=ref('')
const settings=ref(null),settingsLoading=ref(false),saving=ref(false),fee=ref('7'),expenses=ref([]),includeTest=ref(false),settingsStatus=ref('')
function applyFinanceSettings(data){settings.value=financeSettings(data);fee.value=String(data.platega_fee_bps/100);expenses.value=settings.value.expenses.map(e=>({...e,amount:money(e.amount_minor)}))}
function addExpense(){expenses.value.push({id:crypto.randomUUID(),label:'',amount:'0,00',cadence:'monthly',enabled:true})}
async function openSettings(){
 if(!props.showSettings||settings.value||settingsLoading.value)return
 settingsLoading.value=true
 try{applyFinanceSettings((await api.get('/admin/operations',{params:{view:'finance_settings'}})).data)}catch{error.value='Не удалось загрузить настройки финансов.'}finally{settingsLoading.value=false}
}
async function saveSettings(){
 if(saving.value)return
 error.value='';settingsStatus.value=''
 try{
  const bps=financeMinor(fee.value);if(BigInt(bps)>10000n)throw Error('Комиссия должна быть от 0 до 100%.')
  const body={revision:settings.value.revision,platega_fee_bps:Number(bps),expenses:expenses.value.map(e=>({id:e.id,label:e.label.trim(),amount_minor:financeMinor(e.amount),cadence:e.cadence,enabled:e.enabled}))}
  saving.value=true
  applyFinanceSettings((await api.post('/admin/operations',body,{params:{view:'finance_settings'}})).data)
  settingsStatus.value='Сохранено. Новые значения применяются с '+settings.value.effective_at
  if(report.value)await load()
 }catch(e){error.value=e.response?.status===409?'Настройки уже изменились. Закройте и снова откройте раздел для обновления.':e.message||'Не удалось сохранить настройки.';if(e.response?.status===409)settings.value=null}finally{saving.value=false}
}
const labels={gross_collected_minor:'Подтверждённые поступления',confirmed_refunds_minor:'Подтверждённые возвраты',unclassified_adjustments_minor:'Неразобранные денежные корректировки'}
async function load(){
 if(loading.value)return
 report.value=null;error.value=''
 try{const params=financeWindow(from.value,to.value);if(includeTest.value)params.include_test='true';loading.value=true;report.value=financialSnapshot((await api.get('/admin/operations',{params})).data)}catch(e){error.value=e.message||'Не удалось загрузить сводку.'}finally{loading.value=false}
}
function download(){
 if(!report.value)return
 const url=URL.createObjectURL(new Blob([JSON.stringify(report.value,null,2)+'\n'],{type:'application/json'})),link=document.createElement('a')
 link.href=url;link.download='fusion-finance-'+report.value.from.slice(0,10)+'-'+report.value.to.slice(0,10)+'-UTC.json';link.click();setTimeout(()=>URL.revokeObjectURL(url),0)
}
onMounted(()=>{if(props.showSettings)openSettings()})
</script>
<style scoped>
.finance-title{display:flex;align-items:flex-start;gap:11px;margin:0;color:var(--admin-kit-text);font-size:20px;font-weight:650;letter-spacing:-.025em}
.finance-title > span{flex:1;min-width:0}
.finance-title-icon{flex:none;color:var(--admin-kit-accent)}
.finance-title > :deep(.ad-tooltip-anchor){flex:none;margin-top:1px}
.finance-window{display:grid;gap:14px;min-width:0}
.finance-dates{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px}
.finance-field{display:grid;gap:7px;min-width:0;color:var(--admin-kit-muted);font-size:13px;font-weight:550}
.finance-field > span{display:flex;flex-wrap:wrap;align-items:baseline;gap:5px}
.finance-field small{color:var(--admin-kit-dim);font-size:11px;font-weight:450}
.finance-field input{appearance:none;-webkit-appearance:none;box-sizing:border-box;width:100%;min-width:0;min-height:48px;padding:10px 42px 10px 12px;color:var(--admin-kit-text);color-scheme:dark;background-color:rgba(12,13,16,.72);background-image:url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='16' height='16' viewBox='0 0 16 16' fill='none'%3E%3Cpath d='m4 6 4 4 4-4' stroke='%23a0a1a8' stroke-width='1.6' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E");background-repeat:no-repeat;background-position:right 14px center;background-size:16px 16px;border:1px solid var(--admin-kit-line);border-radius:12px;font:inherit;font-size:15px}
.finance-field input::-webkit-calendar-picker-indicator{opacity:0;width:16px;height:100%;margin:0;cursor:pointer}
.finance-field input:focus-visible{outline:2px solid var(--admin-kit-accent);outline-offset:2px}
.finance-test-toggle{display:flex;align-items:center;justify-content:space-between;gap:14px;min-height:58px;padding:10px 13px;border:1px solid var(--admin-kit-line);border-radius:13px;background:rgba(255,255,255,.025);cursor:pointer}
.finance-toggle-copy{display:grid;gap:3px;min-width:0}
.finance-toggle-copy strong{color:var(--admin-kit-text);font-size:13px;font-weight:600}
.finance-toggle-copy small{color:var(--admin-kit-muted);font-size:12px;line-height:1.4}
.finance-test-toggle input{appearance:none;-webkit-appearance:none;position:relative;width:44px;height:26px;flex:none;margin:0;border:1px solid var(--admin-kit-line);border-radius:99px;background:rgba(255,255,255,.11);cursor:pointer;transition:background-color 160ms ease,border-color 160ms ease}
.finance-test-toggle input::before{content:"";position:absolute;top:3px;left:3px;width:18px;height:18px;border-radius:50%;background:#b8bac4;transition:transform 160ms ease,background-color 160ms ease}
.finance-test-toggle input:checked{border-color:var(--admin-kit-accent);background:var(--admin-kit-accent)}
.finance-test-toggle input:checked::before{transform:translateX(18px);background:#1b1c21}
.finance-test-toggle input:focus-visible{outline:2px solid var(--admin-kit-accent);outline-offset:3px}
.finance-submit{display:flex;align-items:center;justify-content:center;gap:9px;width:100%;min-height:48px}
.finance-error{margin:0;padding:11px 13px;border:1px solid rgba(217,130,139,.26);border-radius:12px;background:rgba(50,33,38,.3);color:#e3a3aa}
.finance-expense{display:grid;gap:10px;max-width:100%;box-sizing:border-box;margin:0;padding:0;border:0}
.finance-expense legend{display:block;width:100%;box-sizing:border-box;margin:0 0 2px;padding:14px 0 12px;border-bottom:1px solid var(--admin-kit-line-soft);color:var(--admin-kit-text);font:inherit;font-weight:600}
.finance-values{display:grid;grid-template-columns:minmax(160px,2fr) minmax(80px,1fr);gap:12px}
.finance-values dd{margin:0;overflow-wrap:anywhere}
@media(max-width:520px){.finance-title{font-size:18px}.finance-dates{grid-template-columns:minmax(0,1fr)}.finance-field input{font-size:16px}.finance-test-toggle{min-height:64px}.finance-values{grid-template-columns:1fr}.finance-values dd{margin-bottom:8px}}
</style>
