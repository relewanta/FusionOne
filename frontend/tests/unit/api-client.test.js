import test from 'node:test'
import assert from 'node:assert/strict'
import axios from 'axios'
import { createApiClient } from '../../src/api/client.js'
import { ApiError,normalizeApiError } from '../../src/api/errors.js'

test('machine error detail stays available as code and is translated for the UI',()=>{
 for (const code of ['canonical_consumer_unavailable','synthetic_api_outage']) {
  const failure=normalizeApiError({response:{status:503,data:{error:code}}})
  assert.equal(failure.code,code);assert.equal(failure.status,503)
  assert.match(failure.message,/Сервис временно недоступен/)
  assert.equal(failure.message.includes(code),false)
 }
})

test('closed R1 sales profile explains missing commercial operations',()=>{
 const failure=normalizeApiError({response:{status:503,data:{error:'canonical_operations_unavailable'}}})
 assert.equal(failure.code,'canonical_operations_unavailable')
 assert.equal(failure.status,503)
 assert.match(failure.message,/коммерческий профиль не подключён/i)
 assert.match(failure.message,/продажи остаются закрытыми/i)
 assert.equal(failure.message.includes('canonical_operations_unavailable'),false)
})

test('forbidden action is not presented as a temporary service outage',()=>{
 const failure=normalizeApiError({response:{status:403,data:{error:'actor_forbidden'}}})
 assert.equal(failure.code,'actor_forbidden');assert.equal(failure.status,403)
 assert.match(failure.message,/Проверьте права/);assert.equal(failure.message.includes('временно'),false)
})

test('owner-only operations explain that an owner session is required',()=>{
 const failure=normalizeApiError({response:{status:403,data:{error:'owner_required'}}})
 assert.equal(failure.code,'owner_required');assert.equal(failure.status,403)
 assert.match(failure.message,/только владельцу/)
})

test('active tariff writes explain that publication is a separate action',()=>{
 const failure=normalizeApiError({response:{status:409,data:{error:'paid_tariff_requires_guarded_publication'}}})
 assert.equal(failure.code,'paid_tariff_requires_guarded_publication')
 assert.equal(failure.status,409)
 assert.match(failure.message,/сохраните его скрытым/i)
 assert.match(failure.message,/отдельную публикацию/i)
 assert.equal(failure.message.includes('временно недоступен'),false)
})

test('plain text publication conflicts retain the backend code and explain tariff validation',()=>{
 const failure=normalizeApiError({response:{status:409,data:'paid_offer_not_executable\n'}})
 assert.equal(failure.code,'paid_offer_not_executable')
 assert.equal(failure.status,409)
 assert.match(failure.message,/число устройств/)
 assert.equal(failure.message.includes('Request failed with status code'),false)
})

test('HTTP errors preserve public message/status/cause without browser globals',async()=>{
 let unauthorized=0
 const original={message:'request failed',code:'ERR_BAD_REQUEST',response:{status:401,data:{error:'Сеанс истёк'}}}
 const client=createApiClient({onUnauthorized:()=>{unauthorized++},adapter:()=>Promise.reject(original)})
 await assert.rejects(client.get('/private'),error=>error instanceof ApiError && error.status===401 && error.message==='Сеанс истёк' && error.cause===original)
 assert.equal(unauthorized,1)
})
test('network failures and cancellation do not invalidate authentication',async()=>{
 let unauthorized=0
 const failure=new axios.CanceledError('superseded')
 const client=createApiClient({onUnauthorized:()=>{unauthorized++},adapter:()=>Promise.reject(failure)})
 await assert.rejects(client.get('/profile'),error=>axios.isCancel(error))
 assert.equal(unauthorized,0)
 assert.equal(normalizeApiError({message:'offline'}).message,'offline')
 assert.equal(normalizeApiError({response:{status:503,data:{error:{internal:'private'}}}}).message,'Произошла непредвиденная ошибка')
})

test('canonical order errors use the shared decoder and retain legacy compatibility', () => {
  const failure = normalizeApiError({ response: { status: 403, data: {
    error_code: 'owner_mismatch', code: 'owner_mismatch', revision: 0, error: 'Нет доступа',
  } } })
  assert.equal(failure.code, 'owner_mismatch')
  assert.equal(failure.status, 403)
  assert.equal(failure.message, 'Нет доступа')
  const conflict = normalizeApiError({ response: { status: 400, data: {
    error_code: 'currency_unsupported', code: 'other', revision: 0,
  } } })
  assert.equal(conflict.code, 'invalid_error')
})

test('failed T-092 Panel observation explains that no Panel change was sent',()=>{
 const failure=normalizeApiError({response:{status:503,data:{error:'panel_observation_unavailable'}}})
 assert.equal(failure.code,'panel_observation_unavailable')
 assert.equal(failure.status,503)
 assert.match(failure.message,/не смогла подтвердить актуальное состояние Panel/i)
 assert.match(failure.message,/настройки Panel не менялись/i)
 assert.match(failure.message,/автоматическая проверка продолжится/i)
})

test('T-092 distinguishes a stable Panel conflict from a failed read',()=>{
 const failure=normalizeApiError({response:{status:409,data:{error:'panel_state_conflict'}}})
 assert.equal(failure.code,'panel_state_conflict')
 assert.equal(failure.status,409)
 assert.match(failure.message,/Panel отвечает/i)
 assert.match(failure.message,/отличаются от ожидаемых/i)
 assert.match(failure.message,/ничего не меняла/i)
 assert.equal(failure.message.includes('временно недоступен'),false)
})
