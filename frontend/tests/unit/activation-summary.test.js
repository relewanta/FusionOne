import test from 'node:test'
import assert from 'node:assert/strict'
import {activationWindow,activationSnapshot} from '../../src/components/admin/activationSummaryModel.mjs'
const window=activationWindow('2026-10-01','2026-11-01')
function data(){return {schema_version:1,timezone:'UTC',scope:'canonical_independent_stage_volumes',from:window.from,to:window.to,as_of:'2026-10-26T00:00:00.123456Z',source_attribution:'UNAVAILABLE',signup_accounts:'17',consent_accounts:'2',checkout_orders:'18014398509481982000',paid_orders:'3',first_provisioned_periods:'1',working_tunnel_accounts:null,working_tunnel_evidence:'UNVERIFIED',checkout_channels:[{channel:'web',orders:'18014398509481981997',private:'must strip'},{channel:'miniapp',orders:'1'},{channel:'telegram',orders:'1'},{channel:'operator',orders:'1'}],private:'must strip'}}
test('explicit UTC half-open windows reject invalid dates and never choose an implicit interval',()=>{
 assert.deepEqual(activationWindow('2024-02-29','2024-03-01'),{view:'activation',from:'2024-02-29T00:00:00Z',to:'2024-03-01T00:00:00Z'})
 for(const [from,to] of [['2026-02-30','2026-03-01'],['','2026-10-01'],['2026-10-01','2026-10-01'],['2026-11-01','2026-10-01']])assert.throws(()=>activationWindow(from,to))
})
test('aggregate export is allowlisted, deeply frozen, exact beyond safe integers and detached from API objects',()=>{
 const source=data(),snapshot=activationSnapshot(source,window)
 assert.equal(snapshot.checkout_orders,'18014398509481982000');assert.equal(snapshot.working_tunnel_accounts,null)
 assert(Object.isFrozen(snapshot));assert(Object.isFrozen(snapshot.checkout_channels));assert(Object.isFrozen(snapshot.checkout_channels[0]));assert.equal(Object.keys(snapshot).length,15)
 assert(!JSON.stringify(snapshot).includes('private'));assert(!JSON.stringify(snapshot).includes('must strip'))
 source.checkout_channels[0].orders='0';assert.equal(snapshot.checkout_channels[0].orders,'18014398509481981997')
})
test('missing or contradictory facts, duplicate channels, numeric rounding and mismatched report windows close export',()=>{
 for(const patch of [{signup_accounts:17},{paid_orders:'-1'},{paid_orders:'01'},{checkout_orders:'1e3'},{consent_accounts:undefined},{working_tunnel_accounts:'1'},{working_tunnel_evidence:'VERIFIED'},{source_attribution:'guessed'},{scope:'cohort_conversion'},{timezone:'local'},{from:'2026-10-02T00:00:00Z'},{as_of:'2026-02-30T00:00:00Z'},{as_of:'2026-10-26T00:00:00+00:00'},{checkout_channels:[]},{checkout_channels:[{channel:'web',orders:'1'},{channel:'web',orders:'1'},{channel:'telegram',orders:'1'},{channel:'operator',orders:'1'}]}])assert.throws(()=>activationSnapshot({...data(),...patch},window))
 const bad=data();bad.checkout_channels[0].orders='1';assert.throws(()=>activationSnapshot(bad,window))
 assert.throws(()=>activationSnapshot(data()));assert.throws(()=>activationSnapshot(data(),{...window,view:'finance'}))
})

test('verified signup methods remain aggregate-only and never infer campaigns or tunnels',()=>{
 const source=data();source.signup_sources=[{source:'email_otp',accounts:'3',private:'strip'},{source:'telegram_assertion',accounts:'4'},{source:'unknown',accounts:'10'}]
 const view=activationSnapshot(source,window);assert.equal(view.signup_sources[1].accounts,'4');assert(Object.isFrozen(view.signup_sources[0]));assert(!JSON.stringify(view).includes('strip'));assert.equal(view.source_attribution,'UNAVAILABLE');assert.equal(view.working_tunnel_accounts,null)
 for(const rows of [[],[{source:'web',accounts:'17'}],source.signup_sources.map(e=>({...e,accounts:'0'})),[source.signup_sources[0],source.signup_sources[0],source.signup_sources[2]]])assert.throws(()=>activationSnapshot({...source,signup_sources:rows},window))
})
