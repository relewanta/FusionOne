import test from 'node:test'
import assert from 'node:assert/strict'
import api from '../../src/api/client.js'
import { userApi } from '../../src/api/endpoints/account.js'
import { webApi } from '../../src/api/endpoints/public.js'

test('Web and Mini consent conflict invalidate cached legal version before reload', async () => {
 const original=api.defaults.adapter
 try {
  for(const source of ['web','miniapp']) {
   webApi.invalidateConfig()
   let reads=0,version='v1'
   api.defaults.adapter=async config=>{
    if(config.url==='/web/config') { reads++;return {data:{legal_version:version},status:200,headers:{},config} }
    assert.equal(config.url,'/user/agreements/accept')
    assert.deepEqual(JSON.parse(config.data),{version:'v1',source})
    version='v2'
    throw Object.assign(new Error('conflict'),{response:{status:409,data:{error:'Условия обновились'}}})
   }
   assert.equal((await webApi.getConfig()).data.legal_version,'v1')
   await assert.rejects(userApi.acceptAgreements('v1',source),e=>e.status===409)
   assert.equal((await webApi.getConfig()).data.legal_version,'v2')
   assert.equal(reads,2)
  }
 } finally { api.defaults.adapter=original;webApi.invalidateConfig() }
})

test('transient consent failure preserves current config and propagates failure', async () => {
 const original=api.defaults.adapter
 try {
  webApi.invalidateConfig();let reads=0
  api.defaults.adapter=async config=>{
   if(config.url==='/web/config') { reads++;return {data:{legal_version:'v1'},status:200,headers:{},config} }
   throw Object.assign(new Error('unavailable'),{response:{status:503,data:{error:'Unavailable'}}})
  }
  await webApi.getConfig()
  await assert.rejects(userApi.acceptAgreements('v1'),e=>e.status===503)
  assert.equal((await webApi.getConfig()).data.legal_version,'v1');assert.equal(reads,1)
 } finally { api.defaults.adapter=original;webApi.invalidateConfig() }
})
