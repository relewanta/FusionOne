import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { MAX_DEVICES, subscriptionQuote, renewalDevices, promoDiscountForTariff, promoDiscountSummary } from '../../src/features/billing/model/pricing.js'

const fixtures = JSON.parse(await readFile(new URL('../../../testdata/subscription-quotes.json', import.meta.url), 'utf8'))
for (const fixture of fixtures) {
 test(`subscription quote: ${fixture.name}`, () => {
  assert.deepEqual(subscriptionQuote(fixture.plan, fixture.devices, fixture.discount), { amount:fixture.amount, devices:fixture.effective_devices })
 })
}
test('renewal uses scheduled count; quote enforces the purchased plan minimum',()=>{
 const devices=renewalDevices({devices_count:8,scheduled_device_limit:2})
 assert.equal(devices,2)
 assert.equal(subscriptionQuote({price:250,included_devices:5,extra_device_price:20},devices).devices,5)
 assert.equal(MAX_DEVICES,10)
})
test('99% monthly promo cannot discount quarterly or annual plans', () => {
 const user={active_discount:99,discount_tariff_ids:['month']}
 const month={id:'month',name:'Месяц',price:199,included_devices:3,extra_device_price:50}
 const year={...month,id:'year',name:'Год',price:1990}
 assert.equal(subscriptionQuote(month,3,promoDiscountForTariff(user,month)).amount,1.99)
 assert.equal(subscriptionQuote(year,3,promoDiscountForTariff(user,year)).amount,1990)
 assert.equal(promoDiscountForTariff({...user,active_discount:0},month),0)
 assert.equal(promoDiscountForTariff({...user,discount_tariff_ids:[]},year),99)
 assert.match(promoDiscountSummary(user,[month,year]),/Месяц/)
 assert.doesNotMatch(promoDiscountSummary(user,[month,year]),/Год/)
 assert.match(promoDiscountSummary({...user,discount_reserved:true},[month]),/выставленному счёту/)
})
