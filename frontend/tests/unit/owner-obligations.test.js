import test from 'node:test'
import assert from 'node:assert/strict'
import { minorMoney } from '../../src/components/admin/ownerOperationsModel.mjs'
test('canonical operator money keeps kopecks at safe-integer boundary',()=>{
 assert.equal(minorMoney('1'),'0,01')
 assert.equal(minorMoney('100'),'1,00')
 assert.equal(minorMoney('9007199254740991'),'90071992547409,91')
 for(const x of ['9007199254740992','-1','1.00','1e2','001',100,null])assert.equal(minorMoney(x),'—')
})
import {operationPayload,correctionPayload,isT072RefundQuery,t072RefundActions,t072RefundPrefill,t072RefundConfirmPrefill} from '../../src/components/admin/ownerOperationsModel.mjs'
const id='10000000-0000-4000-8000-000000000001'
test('owner command payload contains references and preserves exact integer strings',()=>{
 const form={action:'refund_request',user_id:id,order_id:id,attempt_id:id,reason:'refund_request',reference:'trusted_reference',amount_minor:'9007199254740991',verified:true,counter:123}
 const p=operationPayload(form,['refund_request'],id)
 assert.equal(p.amount_minor,'9007199254740991');assert.equal(p.verified,undefined);assert.equal(p.counter,undefined);assert.ok(Object.isFrozen(p))
 form.amount_minor='1';assert.equal(p.amount_minor,'9007199254740991')
 assert.throws(()=>operationPayload(form,[],id))
 for(const v of ['0','-1','1.5','1e3','9007199254740992'])assert.throws(()=>operationPayload({...form,amount_minor:v},['refund_request'],id))
})
test('T-072 refund link identifies the exact paid TEST order and prepares the locally allowed first step',()=>{
 const user='af12f704-5a0f-40d5-94b7-18eafc6473f4',order='ef14ffd8-cb55-46c8-995d-7d6fa32a72a5',attempt='7ad64af6-7846-42c7-bd21-91447e1426e4',callback='15ebea13-1f32-4655-9c94-385484b32786'
 const transaction='eb2ccff7-e250-4c18-9c26-8736144968b0'
 const data={user_id:user,actions:['refund_request'],orders:[{id:order,user_id:user,attempt_id:attempt,paid_minor:'100',refunded_minor:'0',provider_status:'confirmed'}]}
 const query=`?t072_refund=1&t072_user=${user}&t072_order=${order}&t072_attempt=${attempt}&t072_callback=${callback}&t072_transaction=${transaction}`
 assert.equal(isT072RefundQuery(query),true)
 assert.equal(isT072RefundQuery(query.replace(order,id)),false)
 assert.deepEqual(t072RefundActions(['refund_request','refund_confirm','refund_compensate','sales_change']),['refund_request','refund_confirm'])
 const draft=t072RefundPrefill(query,data)
 assert.deepEqual(draft,{user_id:user,order_id:order,attempt_id:attempt,callback_id:callback,provider_transaction_id:transaction,amount_minor:'100',reason:'t072_paid_test_refund',request_reference:'platega_refund_t072'})
 assert.equal(t072RefundPrefill(query,{...data,user_id:id}),null)
 assert.equal(t072RefundPrefill(query,{...data,orders:[{...data.orders[0],provider_status:'pending'}]}),null)
 assert.equal(t072RefundPrefill(query,{...data,orders:[{...data.orders[0],paid_minor:'101'}]}),null)
 assert.equal(t072RefundPrefill(query.replace(callback,'bad-id'),data),null)
 const confirm=t072RefundConfirmPrefill(draft,id)
 assert.equal(confirm.action,'refund_confirm');assert.equal(confirm.request_id,id);assert.equal(confirm.reference,callback)
 assert.equal(t072RefundConfirmPrefill(draft,'bad-id'),null)
})
test('source correction preview binds one source, revision and exact negative days',()=>{
 const p=correctionPayload(id,'1',id,'-1',id,'correction');assert.equal(p.days,-1);assert.equal(p.period_id,id);assert.equal(p.account_revision,1);assert.ok(Object.isFrozen(p))
 for(const days of ['0','1','-3651','-1.5'])assert.throws(()=>correctionPayload(id,'1',id,days,id,'reason'))
 assert.throws(()=>correctionPayload(id,'9007199254740992',id,'-1',id,'reason'))
})

test('explicit refund rights decision binds one event and exact bytes, without money or client evidence',()=>{
 const form={action:'refund_compensate',user_id:id,order_id:id,refund_event_id:id,revision:'1',unused_bytes:'7000000000',reason:'owner_unused_bytes',amount_minor:'1',reference:'untrusted',verified:true}
 const p=operationPayload(form,['refund_compensate'],id)
 assert.equal(p.unused_bytes,'7000000000');assert.equal(p.refund_event_id,id);assert.equal(p.revision,'1');assert.equal(p.reference,undefined);assert.equal(p.amount_minor,undefined);assert.equal(p.verified,undefined);assert.ok(Object.isFrozen(p))
 assert.equal(operationPayload({...form,unused_bytes:'0'},['refund_compensate'],id).unused_bytes,'0')
 for(const value of ['-1','1.5','1e3','9007199254740992',''])assert.throws(()=>operationPayload({...form,unused_bytes:value},['refund_compensate'],id))
 assert.throws(()=>operationPayload(form,[],id));assert.throws(()=>operationPayload({...form,refund_event_id:''},['refund_compensate'],id));assert.throws(()=>operationPayload({...form,revision:'0'},['refund_compensate'],id))
})
