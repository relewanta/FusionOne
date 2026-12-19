import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import vm from 'node:vm'
const read=name=>fs.readFileSync(new URL('../../src/'+name,import.meta.url),'utf8')
async function fixture(){
 const calls=[],api={delete:async(...args)=>{calls.push(args);return {data:{success:true}}}},ctx=vm.createContext({})
 const m=new vm.SourceTextModule(read('api/endpoints/admin.js'),{context:ctx})
 await m.link(()=>new vm.SyntheticModule(['default','webApi'],function(){this.setExport('default',api);this.setExport('webApi',{invalidateConfig(){}})},{context:ctx}));await m.evaluate()
 return {calls,api,endpoints:m.namespace.adminSettingsApi}
}
test('guide deletion API sends the selected immutable asset revision',async()=>{
 const {calls,endpoints}=await fixture();await endpoints.deleteGuideImage('asset-id','selected-A');assert.equal(calls[0][1].headers['If-Match'],'selected-A')
})
test('library delete uses selected snapshot and refreshes after conflict',async()=>{
 const {calls,api,endpoints}=await fixture();const ref=value=>({value});let reloads=0
 const item={id:'asset-id',revision:'selected-A',size:100}
 const ctx=vm.createContext({target:ref(item),busy:ref(false),props:{disabled:false},canRemove:()=>true,emit(){},message:ref(''),deleteError:ref(''),controller:null,loading:ref(false),alive:true,adminSettingsApi:endpoints,images:ref([item]),bytes:ref(100),confirmOpen:ref(true),load:async()=>{reloads++}})
 const body=read('components/admin/settings/GuideImageLibrary.vue').split('<script setup>')[1].split('</script>')[0]
 vm.runInContext(body.slice(body.indexOf('async function remove('),body.indexOf('\nfunction size(')),ctx)
 api.delete=async()=>{throw Error('conflict')};await ctx.remove();assert.equal(ctx.deleteError.value,'conflict');assert.equal(ctx.target.value.revision,'selected-A');assert.equal(reloads,1);assert.equal(ctx.confirmOpen.value,true)
 api.delete=async(...args)=>{calls.push(args);return {data:{success:true}}};await ctx.remove();assert.equal(calls[0][1].headers['If-Match'],'selected-A');assert.equal(ctx.images.value.length,0);assert.equal(ctx.confirmOpen.value,false)
 new vm.SourceTextModule(body)
})
