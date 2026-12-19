import test from 'node:test'
import assert from 'node:assert/strict'
import { safeSupportOrderID,supportMessageText,requireSupportCommit,requireSupportText } from '../../src/utils/supportOrder.js'
import { supportBatch } from '../../src/utils/supportBatch.js'
const id='10000000-0000-4000-8000-000000000001'
test('support context includes only an opaque order UUID and preserves the draft',()=>{
 for(const value of [null,{},'https://pay.example.test/?token=secret',id+'\n','<script>','00000000-0000-0000-0000-000000000000'])assert.equal(safeSupportOrderID(value),'')
 assert.equal(safeSupportOrderID(id.toUpperCase()),id)
 const draft='Платёж не завершился <>&'
 assert.equal(supportMessageText(draft,id),`Заказ ${id}\n\n${draft}`)
 assert.equal(supportMessageText(draft,'unsafe-url'),draft)
 const prefix=supportMessageText('',id)
 assert.equal(requireSupportText(supportMessageText('Я'.repeat(4096-prefix.length),id)).length,4096)
 assert.throws(()=>requireSupportText(supportMessageText('Я'.repeat(4097-prefix.length),id)),/4096/)
})
test('upload progress or attachment metadata is not a committed-message receipt',()=>{
 for(const value of [null,{success:true},{success:true,attachment:{stored_size:10}},{success:false,message:{id:1}},{success:true,message:{id:0}},{success:true,message:{id:Number.MAX_SAFE_INTEGER+1}}])assert.throws(()=>requireSupportCommit(value),/Черновик сохранён/)
 const message={id:17,text:'persisted'};assert.equal(requireSupportCommit({success:true,message}),message)
})
test('an unknown send result retries the same frozen caption and request ID',()=>{
 const requests=new Map(),items=[{id:'file1'},{id:'file2'}];let next=0
 const batch=supportBatch(items,supportMessageText('Описание',id),requests,()=>`fixture-${++next}`)
 assert.throws(()=>requireSupportCommit({success:true,attachment:{stored_size:10}}))
 const retry=supportBatch(items,'edited after error',requests,()=>`fixture-${++next}`)
 assert.equal(retry[0].request.id,batch[0].request.id);assert.equal(retry[0].request.text,batch[0].request.text)
 assert.equal(requests.size,2)
})
