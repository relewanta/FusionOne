import {financeWindow} from './financialSummaryModel.mjs'
const counts=['signup_accounts','consent_accounts','checkout_orders','paid_orders','first_provisioned_periods']
const channels=['web','miniapp','telegram','operator']
const unsigned=/^(0|[1-9]\d*)$/
export function activationWindow(from,to){
 const window=financeWindow(from,to)
 return {...window,view:'activation'}
}
export function activationSnapshot(data,window){
 const fail=()=>{throw Error('Сводка этапов временно недоступна.')}
 if(data?.schema_version!==1||data.timezone!=='UTC'||data.scope!=='canonical_independent_stage_volumes'||data.source_attribution!=='UNAVAILABLE'||data.working_tunnel_accounts!==null||data.working_tunnel_evidence!=='UNVERIFIED')fail()
 for(const key of counts)if(typeof data[key]!=='string'||!unsigned.test(data[key]))fail()
 for(const key of ['from','to','as_of']){
  if(typeof data[key]!=='string'||!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/.test(data[key])||!Number.isFinite(Date.parse(data[key])))fail()
  if(new Date(data[key]).toISOString().slice(0,19)!==data[key].slice(0,19))fail()
 }
 if(Date.parse(data.from)>=Date.parse(data.to)||window?.view!=='activation'||data.from!==window.from||data.to!==window.to)fail()
 if(!Array.isArray(data.checkout_channels)||data.checkout_channels.length!==channels.length)fail()
 const rows=channels.map(channel=>{
  const matches=data.checkout_channels.filter(row=>row?.channel===channel)
  if(matches.length!==1||typeof matches[0].orders!=='string'||!unsigned.test(matches[0].orders))fail()
  return Object.freeze({channel,orders:matches[0].orders})
 })
 if(rows.reduce((sum,row)=>sum+BigInt(row.orders),0n)!==BigInt(data.checkout_orders))fail()
 let signupSources
 if(data.signup_sources!==undefined){
  const expected=['email_otp','telegram_assertion','unknown']
  if(!Array.isArray(data.signup_sources)||data.signup_sources.length!==expected.length)fail()
  signupSources=expected.map(source=>{
   const matches=data.signup_sources.filter(row=>row?.source===source)
   if(matches.length!==1||typeof matches[0].accounts!=='string'||!unsigned.test(matches[0].accounts))fail()
   return Object.freeze({source,accounts:matches[0].accounts})
  })
  if(signupSources.reduce((sum,row)=>sum+BigInt(row.accounts),0n)!==BigInt(data.signup_accounts))fail()
  signupSources=Object.freeze(signupSources)
 }
 const keys=['schema_version','timezone','scope','from','to','as_of','source_attribution',...counts,'working_tunnel_accounts','working_tunnel_evidence']
 return Object.freeze({...Object.fromEntries(keys.map(key=>[key,data[key]])),checkout_channels:Object.freeze(rows),...(signupSources?{signup_sources:signupSources}:{})})
}
