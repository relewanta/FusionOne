import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import vm from 'node:vm'

const read = (name) => fs.readFileSync(new URL('../../src/' + name, import.meta.url), 'utf8')
const script = (name) => read('components/admin/' + name + '.vue').split('<script setup>')[1].split('</script>')[0]
const ref = (value) => ({ value })
async function endpoints() {
  const calls = [], context = vm.createContext({})
  const api = Object.fromEntries(['get','post','put','delete'].map(method => [method, async (...args) => {
    calls.push({method,args}); return {data: []}
  }]))
  const module = new vm.SourceTextModule(read('api/endpoints/admin.js'), {context})
  await module.link(() => new vm.SyntheticModule(['default','webApi'], function () { this.setExport('default',api);this.setExport('webApi',{invalidateConfig(){}}) }, {context}))
  await module.evaluate()
  return {calls,context,module,api}
}
function functionSource(source,name) {
  const match = source.match(new RegExp('(?:async )?function ' + name + '\\('))
  assert.ok(match, name + ' missing')
  const tail = source.slice(match.index), next = tail.slice(1).search(/\n(?:async )?function /)
  return next === -1 ? tail : tail.slice(0,next+1)
}

test('opaque snapshot tokens use existing precondition transports',async()=>{
 const {module,calls}=await endpoints(), api=module.namespace
 await api.adminSupportApi.deleteTemplate(12,'v1:11:digest')
 await api.adminMarketingApi.deletePromo('SYNTHETIC_17','v1:12:digest')
 await api.adminNotificationsApi.save([{id:'expiry_72h'}],'v1:13:digest')
 assert.equal(calls[0].args[1].headers['If-Match'],'v1:11:digest')
 assert.equal(calls[1].args[1].headers['If-Match'],'v1:12:digest')
 assert.equal(calls[2].args[1].expected_revision,'v1:13:digest')
 assert.equal(calls[2].args[1].scenarios[0].id,'expiry_72h')
})

test('legacy promo confirmation retains the selected snapshot',async()=>{
 const {module,context,calls}=await endpoints()
 const composable=new vm.SourceTextModule(read('composables/usePromos.js'),{context})
 await composable.link(specifier=>{
  const exports=specifier==='vue'?{ref}:specifier==='@/api'?{adminMarketingApi:module.namespace.adminMarketingApi}:{useToast:()=>({showToast(){}})}
  return new vm.SyntheticModule(Object.keys(exports),function(){for(const [key,value]of Object.entries(exports))this.setExport(key,value)},{context})
 });await composable.evaluate()
 const state=composable.namespace.usePromos()
 state.promos.value=[{code:'SYNTHETIC_17',revision:'snapshot-A'}]
 state.deletePromoPrompt('SYNTHETIC_17');state.promos.value=[{code:'SYNTHETIC_17',revision:'snapshot-B'}]
 await state.confirmDeletePromo()
 assert.equal(calls.find(c=>c.method==='delete').args[1].headers['If-Match'],'snapshot-A')
})

test('notification history refresh preserves the editable snapshot token',async()=>{
 const {module,calls}=await endpoints()
 let snapshot={revision:'snapshot-A',scenarios:[{id:'expiry_72h',body:'original'}],history:[]}
 const ctx=vm.createContext({generation:0,loading:ref(false),error:ref(''),loaded:ref(false),status:ref(''),kind:ref(''),page:ref(1),scenarios:ref([]),original:ref(''),revision:ref(''),metrics:ref({}),history:ref([]),hasMore:ref(false),saving:ref(false),dirty:ref(true),success:ref(''),adminNotificationsApi:{get:async()=>({data:snapshot}),save:module.namespace.adminNotificationsApi.save}})
 const source=script('AdminNotifications')
 vm.runInContext(functionSource(source,'load')+'\n'+functionSource(source,'save'),ctx)
 await ctx.load();ctx.scenarios.value[0].body='local edit'
 snapshot={revision:'snapshot-B',scenarios:[{id:'expiry_72h',body:'remote edit'}],history:[{id:1}]}
 await ctx.load(true)
 assert.equal(ctx.revision.value,'snapshot-A');assert.equal(ctx.scenarios.value[0].body,'local edit')
 await ctx.save()
 const put=calls.find(c=>c.method==='put')
 assert.equal(put.args[1].expected_revision,'snapshot-A');assert.equal(put.args[1].scenarios[0].body,'local edit')
 assert.equal(ctx.revision.value,'snapshot-B')
})

test('current promo and template Vue actions send the selected row token',async()=>{
 const {module,calls}=await endpoints(),ns=module.namespace
 const ctx=vm.createContext({disabling:ref(false),target:ref({code:'SYNTHETIC_17',revision:'promo-snapshot'}),disableError:ref(''),adminMarketingApi:ns.adminMarketingApi,showToast(){},async loadPromos(){},templateBusy:ref(false),deleteTemplateTarget:ref({id:8,revision:'template-snapshot'}),templateError:ref(''),adminSupportApi:ns.adminSupportApi,async fetchTemplates(){}})
 vm.runInContext(functionSource(script('AdminPromos'),'disablePromo'),ctx)
 await ctx.disablePromo()
 // removeTemplate is the last function before onMounted; keep the actual action
 // and omit its component lifecycle registration from this transport unit test.
 const support=script('AdminSupport');vm.runInContext(support.slice(support.indexOf('async function removeTemplate('),support.indexOf('\nonMounted(',support.indexOf('async function removeTemplate('))),ctx)
 await ctx.removeTemplate()
 const deletes=calls.filter(c=>c.method==='delete')
 assert.equal(deletes[0].args[1].headers['If-Match'],'promo-snapshot')
 assert.equal(deletes[1].args[1].headers['If-Match'],'template-snapshot')
})

test('edited JavaScript and Vue setup scripts parse without dependencies',()=>{
 for (const name of ['AdminPromos','AdminSupport','AdminNotifications'])new vm.SourceTextModule(script(name))
 new vm.SourceTextModule(read('composables/usePromos.js'))
 new vm.SourceTextModule(read('api/endpoints/admin.js'))
})
