import test from 'node:test'
import assert from 'node:assert/strict'
import { createAccountResource } from '../../src/features/account/composables/createAccountResource.js'
const response=data=>({data})
function deferred(){let resolve;const promise=new Promise(r=>{resolve=r});return {promise,resolve}}

test('newer reload wins even when an old transport ignores cancellation',async()=>{
 const old=deferred(),fresh=deferred();let n=0
 const resource=createAccountResource({getProfile:()=>++n===1?old.promise:fresh.promise,getDevices:async()=>response({devices:[]}),getConfig:async()=>response({})})
 const first=resource.load(),second=resource.load()
 fresh.resolve(response({user:{id:'fresh'}}));assert.equal(await second,true)
 old.resolve(response({user:{id:'old'}}));assert.equal(await first,false)
 assert.equal(resource.profile.value.user.id,'fresh');assert.equal(resource.loading.value,false)
 resource.dispose()
})
test('partial failures preserve known data, while an identity change clears it',async()=>{
 let fail=false,owner='one'
 const resource=createAccountResource({getProfile:async()=>response({user:{id:owner}}),getDevices:async()=>{if(fail)throw new Error('devices offline');return response({devices:[{Name:'Phone'}]})},getConfig:async()=>{if(fail)throw new Error('config offline');return response({tariffs:[{id:'month'}]})}})
 await resource.load();fail=true;await resource.load()
 assert.equal(resource.devices.value.length,1);assert.equal(resource.config.value.tariffs.length,1);assert.equal(resource.partialErrors.value.length,2)
 owner='two';await resource.load();assert.deepEqual(resource.devices.value,[]);assert.deepEqual(resource.config.value,{})
 resource.dispose()
})
test('disposing an account cancels in-flight work and prevents stale commits',async()=>{
 const pending=deferred();let signal
 const resource=createAccountResource({getProfile:options=>{signal=options.signal;return pending.promise},getDevices:async()=>response({devices:[]}),getConfig:async()=>response({})})
 const operation=resource.load();resource.dispose();assert(signal.aborted)
 pending.resolve(response({user:{id:'stale'}}));assert.equal(await operation,false);assert.equal(resource.profile.value,null)
 assert.equal(await resource.load(),false)
})
