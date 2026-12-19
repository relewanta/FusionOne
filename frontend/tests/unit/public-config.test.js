import test from 'node:test'
import assert from 'node:assert/strict'
import { createPublicConfigResource } from '../../src/api/resources/publicConfig.js'
const deferred = () => { let resolve,reject; const promise=new Promise((yes,no)=>{resolve=yes;reject=no});return{promise,resolve,reject} }

test('coalesces public readers and isolates consumer mutations',async()=>{
 const d=deferred();let calls=0
 const r=createPublicConfigResource(()=>{calls++;return d.promise})
 const a=r.load(),b=r.load();await Promise.resolve();assert.equal(calls,1)
 d.resolve({data:{public_revision:'one',tariffs:[{id:1}],app_name:'Public'}})
 const [x,y]=await Promise.all([a,b]);x.data.tariffs[0].id=9
 assert.equal(y.data.tariffs[0].id,1);assert.equal((await r.load()).data.tariffs[0].id,1)
})
test('TTL, force and invalidation never let an older request replace a newer revision',async()=>{
 let at=100;let calls=0;const waits=[]
 const r=createPublicConfigResource(()=>{calls++;const d=deferred();waits.push(d);return d.promise},{now:()=>at,ttlMs:10})
 const first=r.load();await Promise.resolve();waits[0].resolve({data:{public_revision:'a'}});await first
 assert.equal((await r.load()).data.public_revision,'a');assert.equal(calls,1)
 at=110;const old=r.load();await Promise.resolve();r.invalidate();const fresh=r.load();await Promise.resolve()
 waits[2].resolve({data:{public_revision:'c'}});await fresh;waits[1].resolve({data:{public_revision:'b'}});await old
 assert.equal((await r.load()).data.public_revision,'c')
 const forced=r.load({force:true});await Promise.resolve();waits[3].resolve({data:{public_revision:'d'}});assert.equal((await forced).data.public_revision,'d')
})
test('one cancelled consumer cannot cancel other public readers',async()=>{
 const d=deferred();const controller=new AbortController();let options
 const r=createPublicConfigResource((value)=>{options=value;return d.promise})
 const cancelled=r.load({signal:controller.signal});const active=r.load();controller.abort()
 await assert.rejects(cancelled,{name:'AbortError'});assert.equal(options.signal,undefined)
 d.resolve({data:{app_name:'Public'}});assert.equal((await active).data.app_name,'Public')
})
test('failed requests are not cached and can be retried',async()=>{
 let calls=0;const r=createPublicConfigResource(()=>{calls++;if(calls===1)throw Error('offline');return{data:{public_revision:'recovered'}}})
 await assert.rejects(r.load(),/offline/);assert.equal((await r.load()).data.public_revision,'recovered');assert.equal(calls,2)
})
