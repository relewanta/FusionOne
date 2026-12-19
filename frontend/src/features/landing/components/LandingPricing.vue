<template>
  <section
    class="section access-section"
    id="pricing"
    aria-labelledby="access-title"
  >
    <div class="wrap">
      <header class="pricing-intro">
        <div>
          <h2 class="section-title" id="access-title">Тарифы</h2>
          <p class="section-lead">
            Выберите срок. Полная стоимость будет видна до оплаты.
          </p>
        </div>
        <a class="text-link pricing-help" href="#service-documents">
          Условия сервиса<LandingIcon name="down" />
        </a>
      </header>

      <div
        class="plans-grid"
        :class="{ 'plans-grid-single': !bypassOffers.length }"
      >
        <article class="plan plan-main" :aria-busy="status === 'loading'">
          <div class="plan-heading">
            <div>
              <p class="small-label">VPN-подписка</p>
              <h3>Доступ на выбранный срок</h3>
            </div>
            <span v-if="offer" class="plan-device-fact">
              <LandingIcon name="devices" />{{ offer.included_devices }}
              {{ deviceWord(offer.included_devices) }}
            </span>
          </div>

          <template v-if="offer">
            <label v-if="offers.length > 1" class="plan-select-label">
              Срок подписки
              <select
                :value="offer.id"
                @change="$emit('select', $event.target.value)"
              >
                <option v-for="plan in offers" :key="plan.id" :value="plan.id">
                  {{ plan.name }} — {{ displayPrice(plan) }} ₽ за
                  {{ plan.duration_days }} {{ dayWord(plan.duration_days) }}
                </option>
              </select>
            </label>

            <div class="plan-quote" aria-live="polite" aria-atomic="true">
              <Transition name="quote-change" mode="out-in">
                <div :key="offer.id" class="plan-quote-value">
                  <p class="package-price">
                    <strong>{{ displayPrice(offer) }}</strong><span>₽</span>
                  </p>
                  <p class="per-package">
                    за {{ offer.duration_days }}
                    {{ dayWord(offer.duration_days) }}
                  </p>
                </div>
              </Transition>
            </div>

            <p v-if="offer.description" class="plan-description">
              {{ offer.description }}
            </p>
            <SiteLink
              class="button button-primary"
              site="user"
              :to="`/register?section=billing&tariff=${encodeURIComponent(offer.id)}`"
              >Выбрать тариф<LandingIcon name="arrow"
            /></SiteLink>
          </template>

          <div v-else class="plan-state" role="status">
            <h3>
              {{
                status === 'loading'
                  ? 'Загружаем тарифы'
                  : status === 'error'
                    ? 'Не удалось загрузить тарифы'
                    : 'Нет доступных тарифов'
              }}
            </h3>
            <p>Актуальные условия появятся в кабинете до оплаты.</p>
            <button
              v-if="status === 'error'"
              class="text-link retry-button"
              type="button"
              @click="$emit('retry')"
            >
              Повторить загрузку<LandingIcon name="arrow" />
            </button>
            <SiteLink class="button button-primary" site="user" to="/login">
              Открыть кабинет<LandingIcon name="arrow-up" />
            </SiteLink>
          </div>
        </article>

        <article v-if="bypassOffers.length" class="plan plan-bypass">
          <div class="plan-heading">
            <div>
              <p class="small-label">Дополнение</p>
              <h3>Трафик «Обход»</h3>
            </div>
            <LandingIcon name="route" />
          </div>
          <p class="plan-description">
            Для серверов с отметкой «Обход». Нужна активная основная подписка.
          </p>
          <ul class="bypass-facts">
            <li v-for="pack in bypassOffers" :key="pack.id">
              <span
                >{{ pack.name }} · {{ volumeLabel(pack.traffic_bytes) }}</span
              >
              <strong>{{ displayPrice(pack) }} ₽</strong>
            </li>
          </ul>
          <p class="plan-extra-note">Пакет не заменяет основную подписку.</p>
          <SiteLink
            class="button button-outline"
            site="user"
            to="/register?section=billing&target=bypass"
          >
            Посмотреть пакеты<LandingIcon name="arrow" />
          </SiteLink>
        </article>
      </div>

      <MonthlyPricingNote />
      <div class="pricing-documents">
        <p>Перед оформлением ознакомьтесь с условиями сервиса.</p>
        <nav
          v-if="legalLinks.length"
          class="legal-links"
          aria-label="Документы перед оформлением"
        >
          <a
            v-for="link in legalLinks"
            :key="link.label"
            :href="link.href"
            target="_blank"
            rel="noopener noreferrer"
          >
            {{ link.label
            }}<span class="sr-only"> — откроется в новой вкладке</span>
          </a>
        </nav>
        <a v-else class="text-link" href="#service-documents">
          Документы и помощь<LandingIcon name="down" />
        </a>
      </div>
    </div>
  </section>
</template>

<script setup>
import MonthlyPricingNote from '@/features/billing/components/MonthlyPricingNote.vue'
import SiteLink from '@/components/SiteLink.vue'
import LandingIcon from './LandingIcon.vue'
import { dayWord, deviceWord } from '@/shared/lib/format'
import { displayPrice } from '../model/content'

defineProps({
  bypassOffers: { type: Array, default: () => [] },
  offers: { type: Array, default: () => [] },
  legalLinks: { type: Array, default: () => [] },
  offer: { type: Object, default: null },
  status: { type: String, default: 'loading' },
})
defineEmits(['select', 'retry'])

function volumeLabel(value) {
  const bytes = BigInt(value)
  const unit = 1000000000n
  const fraction = String(bytes % unit)
    .padStart(9, '0')
    .replace(/0+$/, '')
  return `${(bytes / unit).toLocaleString('ru-RU')}${fraction ? ',' + fraction : ''} GB`
}
</script>
