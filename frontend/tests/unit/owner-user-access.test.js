import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import vm from 'node:vm'
const read=name=>fs.readFileSync(new URL('../../src/'+name,import.meta.url),'utf8')
async function fixture(){
 const calls=[],ctx=vm.createContext({setTimeout,clearTimeout})
 const row={id:'synthetic-user',revision:'fresh-C',devices:4,expire_at:'2028-03-01T00:00:00Z'}
 const api={getUsers:async()=>({data:{data:[row],total:1}}),getUserHistory:async()=>({data:[]})}
 for(const name of ['addDays','setDevices'])api[name]=async body=>{calls.push({name,body});return {data:{revision:'receipt-B',devices:4,expire_at:row.expire_at}}}
 const vue={ref:value=>({value}),computed:fn=>({get value(){return fn()}}),watch(){},onBeforeUnmount(){}}
 const m=new vm.SourceTextModule(read('composables/useUsers.js'),{context:ctx})
 await m.link(spec=>{
  const exports=spec==='vue'?vue:spec==='@/api'?{adminUsersApi:api}:spec.includes('useToast')?{useToast:()=>({showToast(){}})}:{useAuth:()=>({isAdmin:{value:true}})}
  return new vm.SyntheticModule(Object.keys(exports),function(){for(const [k,v]of Object.entries(exports))this.setExport(k,v)},{context:ctx})
 });await m.evaluate();return {api,calls,state:m.namespace.useUsers()}
}
test('user adjustments send the selected snapshot and refresh the confirmed revision',async()=>{
 for(const type of ['days','devices']){
  const {state,calls}=await fixture();state.selectedUser.value={id:'synthetic-user',revision:'selected-A',devices:3,expire_at:'2028-02-29T00:00:00Z'}
  await state.executeAction({type,value:'4',reason:'valid reason'})
  assert.equal(calls.length,1);assert.equal(calls[0].body.expected_revision,'selected-A');assert.equal(state.selectedUser.value.revision,'fresh-C');assert.equal(state.actionModal.value.loading,false)
 }
})
test('a rejected user adjustment retains the selected revision and draft',async()=>{
 const {state,api}=await fixture();state.selectedUser.value={id:'synthetic-user',revision:'selected-A',devices:3};state.actionModal.value.open=true
 api.addDays=async()=>{throw Error('conflict')}
 await state.executeAction({type:'days',value:'1',reason:'valid reason'})
 assert.equal(state.selectedUser.value.revision,'selected-A');assert.equal(state.actionModal.value.error,'conflict');assert.equal(state.actionModal.value.open,true)
})
