import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {paymentCaseNotices,paymentCasePage} from '../../src/components/admin/paymentCaseNoticeModel.mjs'
const event=(extra={})=>({id:'one',transaction_id:'transaction',user_id:'owner',order_id:'order',status:'DISPUTED',amount_minor:204,currency:'RUB',...extra})
test('repeated callbacks and poll remain one notice per transaction',()=>{
 const a=event(),b=event({id:'two',origin:'poll',status:'PARTIALLY_REFUNDED'})
 const notices=paymentCaseNotices({items:[a,b,a]})
 assert.equal(notices.length,1);assert.equal(notices[0].events.length,2);assert.equal(a.status,'DISPUTED')
})
test('late events preserve individual facts without summing refund or paid amounts',()=>{
 const notices=paymentCaseNotices({items:[event({id:'new',status:'CHARGEBACKED'}),event(),event({id:'other',transaction_id:'another'})]})
 assert.equal(notices.length,2);assert.equal(notices[0].events[0].amount_minor,204);assert.equal(notices[0].amount_minor,undefined)
})
test('invalid amounts and malformed response are rejected',()=>{
 for(const payload of [null,{}, {items:[event({amount_minor:1.01})]},{items:[event({amount_minor:Number.MAX_SAFE_INTEGER+1})]},{items:[event({currency:'USD'})]}]) assert.throws(()=>paymentCaseNotices(payload))
 assert.deepEqual(paymentCaseNotices({items:[]}),[])
})

test('Axios payment-case response uses its data envelope and never treats failures as empty success',()=>{
 const page={items:[event()],next_cursor:'next'}
 assert.equal(paymentCasePage({data:page}),page)
 assert.throws(()=>paymentCasePage(page),/invalid_payment_cases_response/)
 const component=readFileSync(new URL('../../src/components/admin/R1PaymentCaseNotice.vue',import.meta.url),'utf8')
	assert.match(component,/paymentCasePage\(\s*await api\.get\(/)
	assert.match(component,/catch\s*\{[\s\S]*?error\.value\s*=\s*'Не удалось загрузить/)
	assert.match(component,/v-if="!cases\.length && !error"/)
})

test('the same dispute from webhook and poll produces one visible event',()=>{
 const notices=paymentCaseNotices({items:[event({origin:'webhook'}),event({id:'two',origin:'poll'})]})
 assert.equal(notices[0].events.length,1);assert.deepEqual(notices[0].events[0].evidence_ids,['one','two'])
})
