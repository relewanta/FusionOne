import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import vm from 'node:vm'
const source=fs.readFileSync(new URL('../../src/components/admin/AdminSecurity.vue',import.meta.url),'utf8').split('<script setup>')[1].split('</script>')[0]
const ref=value=>({value})
function fixture(){
 const calls=[]
 const assigned=[]
 const ctx=vm.createContext({revision:ref(''),loading:ref(false),loadError:ref(''),enabled:ref(false),disposed:false,busy:ref(false),error:ref(''),message:ref(''),active:ref('mfa'),secret:ref(''),password:ref('private-password'),newPassword:ref(''),code:ref(''),nextTick:async()=>{},document:{getElementById:()=>null},resetSecrets(){},clearAdminSession(){ctx.sessionCleared=true},sessionCleared:false,window:{location:{assign(path){assigned.push(path)}}},api:{get:async()=>({data:{mfa_enabled:false,revision:'selected-A'}}),post:async(...args)=>{calls.push(args);return {data:{secret:'synthetic-enrollment',revision:'receipt-B'}}}}})
 vm.runInContext(source.slice(source.indexOf('async function load('),source.indexOf('\nfunction select(')),ctx)
 vm.runInContext(source.slice(source.indexOf('async function submit('),source.indexOf('\nonMounted(')),ctx)
 return {ctx,calls,assigned}
}
test('security commands retain selected revision and adopt enrollment receipt',async()=>{
 const {ctx,calls}=fixture();await ctx.load();assert.equal(ctx.revision.value,'selected-A')
 await ctx.submit();assert.equal(calls[0][1].expected_revision,'selected-A');assert.equal(ctx.revision.value,'receipt-B');assert.equal(ctx.secret.value,'synthetic-enrollment')
 ctx.api.post=async(...args)=>{calls.push(args);throw Error('conflict')}
 await ctx.submit();assert.equal(calls[1][1].action,'enable_mfa');assert.equal(calls[1][1].expected_revision,'receipt-B');assert.equal(ctx.revision.value,'receipt-B');assert.equal(ctx.secret.value,'synthetic-enrollment');assert.equal(ctx.error.value,'conflict')
})
test('ambiguous security receipts never advance revision or expose enrollment',async()=>{
 const {ctx}=fixture();await ctx.load();ctx.api.post=async()=>({data:{secret:'unconfirmed'}})
 await ctx.submit();assert.equal(ctx.secret.value,'');assert.equal(ctx.revision.value,'selected-A');assert.ok(ctx.error.value)
 new vm.SourceTextModule(source)
})
test('scoped first MFA enrollment clears the setup session and returns to login',async()=>{
 const {ctx,calls,assigned}=fixture();ctx.api.post=async(...args)=>{calls.push(args);return {data:{success:true,mfa_setup_complete:true}}}
 await ctx.submit();assert.equal(calls[0][1].action,'setup_mfa');assert.equal(ctx.sessionCleared,true);assert.deepEqual(assigned,['/admin'])
})
