import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { ref, computed } from 'vue'
import { createPublicConfigResource } from '../../src/api/resources/publicConfig.js'

function deferred() {
 let resolve, reject
 const promise=new Promise((yes,no)=>{resolve=yes;reject=no})
 return {promise,resolve,reject}
}
const response=data=>({data})
async function setup() {
 const state={legal:'v1',accepted:true,reads:0,accepts:[],getMe:async()=>response({user:{id:'one',agreements_accepted:state.accepted}})}
 const resource=createPublicConfigResource(async()=>{state.reads++;return response({legal_version:state.legal})})
 const context=vm.createContext({document:{title:''}})
 const module=new vm.SourceTextModule(readFileSync(new URL('../../src/miniapp/composables/useMiniappData.js',import.meta.url),'utf8'),{context})
 await module.link(name=>{
  const values=name==='vue'?{ref,computed}:name==='@/api'?{
   userApi:{getMe:()=>state.getMe(),acceptAgreements:async(version,source)=>{state.accepts.push({version,source});await state.accept?.();state.accepted=true}},
   webApi:{getConfig:()=>resource.load(),invalidateConfig:()=>resource.invalidate()},
  }:name.includes('notificationTimezone')?{syncNotificationTimezone(){}}:{recordNotificationAttribution(){}}
  return new vm.SyntheticModule(Object.keys(values),function(){for(const [k,v] of Object.entries(values))this.setExport(k,v)},{context})
 })
 await module.evaluate()
 return {state,ui:module.namespace.useMiniappData(),reset:module.namespace.resetMiniappData}
}

test('server denial clears accepted UI and cached legal version before fetching current terms',async()=>{
 const {ui,state}=await setup();await ui.load();assert.equal(state.reads,1)
 state.legal='v2';state.accepted=false
 const pending=deferred();state.getMe=()=>pending.promise
 const refresh=ui.refreshConsent()
 assert.equal(ui.profile.value.user.agreements_accepted,false)
 assert.equal(ui.config.value,null)
 pending.resolve(response({user:{id:'one',agreements_accepted:false}}));await refresh
 assert.equal(ui.config.value.legal_version,'v2');assert.equal(state.reads,2)
 assert.equal(state.accepts.length,0,'refresh must not auto-accept or retry purchase')
})

test('old profile loads cannot restore consent after server denial',async()=>{
 const {ui,state}=await setup();await ui.load()
 const old=deferred();state.getMe=()=>old.promise
 const loading=ui.load()
 state.legal='v2';state.getMe=async()=>response({user:{id:'one',agreements_accepted:false}})
 await ui.refreshConsent()
 old.resolve(response({user:{id:'one',agreements_accepted:true}}));await loading
 assert.equal(ui.profile.value.user.agreements_accepted,false);assert.equal(ui.config.value.legal_version,'v2')
})

test('failed consent refresh keeps purchase UI gated and removes stale documents',async()=>{
 const {ui,state}=await setup();await ui.load()
 state.getMe=async()=>{throw new Error('offline')}
 await ui.refreshConsent()
 assert.equal(ui.profile.value.user.agreements_accepted,false)
 assert.equal(ui.config.value,null);assert.equal(ui.error.value,'offline')
 assert.equal(state.accepts.length,0)
})

test('late failed load and late acceptance cannot mutate reset identity or refetch its profile',async()=>{
 const {ui,state,reset}=await setup()
 const pending=deferred();state.getMe=()=>pending.promise
 const loading=ui.load();reset();pending.reject(new Error('old identity failure'));await loading
 assert.equal(ui.error.value,'');assert.equal(ui.profile.value,null)
 state.getMe=async()=>response({user:{id:'one',agreements_accepted:false}});await ui.load()
 const accepting=deferred();state.accept=()=>accepting.promise
 const operation=ui.acceptTerms();reset()
 state.getMe=()=>{throw new Error('old acceptance must not fetch new identity')}
 accepting.resolve();await operation
 assert.equal(ui.profile.value,null);assert.equal(ui.consentError.value,'');assert.equal(ui.accepting.value,false)
})

test('consent conflict reloads current documents and requires a new explicit acceptance',async()=>{
 const {ui,state}=await setup();state.accepted=false;await ui.load()
 state.accept=async()=>{state.legal='v2';throw Object.assign(new Error('version changed'),{status:409})}
 await ui.acceptTerms()
 assert.equal(ui.config.value.legal_version,'v2');assert.equal(ui.profile.value.user.agreements_accepted,false)
 assert.equal(ui.accepting.value,false);assert.equal(state.accepts.length,1)
 state.accept=async()=>{};await ui.acceptTerms()
 assert.equal(state.accepts[1].version,'v2');assert.equal(state.accepts[1].source,'miniapp')
 assert.equal(ui.profile.value.user.agreements_accepted,true)
})

test('old acceptance completion does not clear the busy state of the new session',async()=>{
 const {ui,state,reset}=await setup();await ui.load()
 const old=deferred(),fresh=deferred();let calls=0
 state.accept=()=>++calls===1?old.promise:fresh.promise
 const previous=ui.acceptTerms();reset();await ui.load()
 const current=ui.acceptTerms();old.resolve();await previous
 assert.equal(ui.accepting.value,true)
 fresh.resolve();await current;assert.equal(ui.accepting.value,false)
})
