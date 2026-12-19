import test from 'node:test'
import assert from 'node:assert/strict'
import {financialMoney,financialGB,financeWindow,financialSnapshot} from '../../src/components/admin/financialSummaryModel.mjs'
test('aggregate cash and paid GB format exactly beyond int64, including negative cash',()=>{
 assert.equal(financialMoney('18014398509481982000'),'180143985094819820,00')
 assert.equal(financialMoney('-70'),'-0,70');assert.equal(financialMoney('0'),'0,00')
 for(const value of [null,100,'1.2','1e6','01','-0'])assert.equal(financialMoney(value),'—')
 assert.equal(financialGB('10000000001'),'10,000000001');assert.equal(financialGB('0'),'0');assert.equal(financialGB('-1'),'—')
})
test('UTC report windows reject rollover, empty or reversed dates',()=>{
 assert.deepEqual(financeWindow('2024-02-29','2024-03-01'),{view:'finance',from:'2024-02-29T00:00:00Z',to:'2024-03-01T00:00:00Z'})
 for(const [from,to] of [['2026-02-30','2026-03-01'],['2026-10-01','2026-10-01'],['2026-10-02','2026-10-01'],['invalid','2026-10-01']])assert.throws(()=>financeWindow(from,to))
})
test('snapshot/export keeps exact nullable amounts and strips unexpected private data',()=>{
 const data={schema_version:1,currency:'RUB',timezone:'UTC',from:'2026-10-01T00:00:00Z',to:'2026-11-01T00:00:00Z',as_of:'2026-10-26T00:00:00Z',statement_reconciliation:'UNRECONCILED',gross_collected_minor:'18014398509481982000',confirmed_refunds_minor:'70',paid_less_refunds_minor:'18014398509481981930',unclassified_adjustments_minor:'0',pending_refund_minor:'100',net_collected_minor:'18014398509481981930',fees_minor:null,net_settlement_minor:null,active_paid_accounts:1,active_trial_accounts:2,future_paid_periods:3,future_paid_seconds:'2592000.000000',outstanding_paid_bytes:'10000000001',evidence:'must not export'}
 const snapshot=financialSnapshot(data);assert(Object.isFrozen(snapshot));assert.equal(snapshot.fees_minor,null);assert(!('evidence' in snapshot));assert.match(JSON.stringify(snapshot),/"18014398509481982000"/)
 for(const patch of [{gross_collected_minor:10},{net_collected_minor:1},{currency:'USD'},{timezone:'local'},{future_paid_periods:NaN},{outstanding_paid_bytes:'-1'},{from:data.to}])assert.throws(()=>financialSnapshot({...data,...patch}))
})

test('dynamic finance settings retain exact amounts, arbitrary articles and recorded one-offs',async()=>{
 const {financeSettings,financeMinor,financialEstimate}=await import('../../src/components/admin/financialSummaryModel.mjs')
 const expense={id:'00000000-0000-4000-8000-000000000101',label:'Произвольная услуга',amount_minor:'36000',cadence:'monthly',enabled:true}
 const data={revision:'0',effective_at:null,platega_fee_bps:700,expenses:[expense]}
 assert.deepEqual(financeSettings({...data,private:'hidden'}),data)
 assert.equal(financeSettings({...data,expenses:[{...expense,cadence:'once',recorded_at:'2026-11-15T18:00:00Z'}]}).expenses[0].cadence,'once')
 assert.equal(financeMinor('360,00'),'36000');assert.equal(financeMinor('0.01'),'1')
 assert.equal(financialEstimate('20.400000000'),'≈ 0,20 ₽');assert.equal(financialEstimate('-87000'),'≈ -870,00 ₽')
 assert.equal(financialEstimate('900719925474099150.5'),'≈ 9007199254740991,51 ₽')
 assert.equal(financialEstimate(null),'Неизвестно');assert.equal(financialEstimate('-0.6'),'≈ -0,01 ₽')
 for(const value of ['','-1','01','1.001','1e3','1000000000.01'])assert.throws(()=>financeMinor(value))
 for(const patch of [{revision:1},{platega_fee_bps:10001},{expenses:[{...expense,amount_minor:'-1'}]},{expenses:[expense,expense]},{expenses:[{...expense,cadence:'daily'}]},{effective_at:'invalid'}])assert.throws(()=>financeSettings({...data,...patch}))
})
