<template>
  <div class="rw-page" id="top">
    <a class="rw-skip" href="#main-content">К основному содержимому</a>

    <header class="rw-header">
      <div class="rw-shell rw-header-inner">
        <a class="rw-brand" href="#top" :aria-label="`${brandName} — главная`">
          <BrandIdentity :name="brandName" />
        </a>

        <nav class="rw-nav" aria-label="Основная навигация">
          <a href="#features">Кабинет</a>
          <a href="#how-it-works">Подключение</a>
          <a href="#pricing">Тарифы</a>
          <a href="#help">Помощь</a>
        </nav>

        <div class="rw-header-actions">
          <SiteLink class="rw-sign-in" site="user" to="/login">Войти</SiteLink>
          <details
            class="rw-mobile-nav"
            @toggle="mobileMenuOpen = $event.currentTarget.open"
          >
            <summary
              :aria-label="mobileMenuOpen ? 'Закрыть меню' : 'Открыть меню'"
              :aria-expanded="mobileMenuOpen"
            >
              <span></span><span></span>
            </summary>
            <nav aria-label="Мобильная навигация" @click="closeMobileNav">
              <p class="rw-menu-kicker">Навигация <span>01 — 04</span></p>
              <a href="#features"><span>01</span>Кабинет<i>↗</i></a>
              <a href="#how-it-works"><span>02</span>Подключение<i>↗</i></a>
              <a href="#pricing"><span>03</span>Тарифы<i>↗</i></a>
              <a href="#help"><span>04</span>Помощь<i>↗</i></a>
              <SiteLink site="user" to="/login">Войти в кабинет</SiteLink>
            </nav>
          </details>
        </div>
      </div>
    </header>

    <main id="main-content" tabindex="-1">
      <section class="rw-hero" aria-labelledby="hero-title">
        <div class="rw-shell">
          <div class="rw-hero-copy">
            <h1 id="hero-title">
              <span>ПОДКЛЮЧЕНИЕ</span>
              <span class="rw-hero-highlight">В НЕСКОЛЬКО ШАГОВ</span>
            </h1>
            <div class="rw-hero-aside">
              <p>VPN-подписка и инструкции по настройке — в личном кабинете.</p>
              <div class="rw-hero-actions">
                <div class="rw-hero-action-buttons">
                  <a class="rw-button rw-button-blue" href="#pricing">
                    Выбрать тариф
                  </a>
                  <a class="rw-text-link" href="#how-it-works"
                    >Как подключиться</a
                  >
                </div>
              </div>
            </div>
          </div>
          <div class="rw-hero-platform-band">
            <span class="rw-hero-platform-label">Нужна помощь?</span>
            <a
              v-if="botUrl"
              class="rw-hero-platform-note rw-telegram-link"
              :href="botUrl"
              target="_blank"
              rel="noopener noreferrer"
            >
              Бот поддержки в Telegram
              <span class="rw-external-hint" aria-hidden="true">↗</span>
              <span class="rw-visually-hidden">
                — откроется в новой вкладке</span
              >
            </a>
            <RouterLink v-else class="rw-hero-platform-note" to="/guides">
              Открыть инструкции
            </RouterLink>
          </div>
        </div>
      </section>

      <section
        id="features"
        class="rw-account-section"
        aria-labelledby="account-title"
      >
        <TornPaperEdge variant="account" />
        <div class="rw-shell rw-account-layout">
          <div class="rw-account-copy">
            <h2 id="account-title">Всё в одном<br />кабинете.</h2>
            <p>
              Управляйте подпиской и устройствами, проверяйте платежи и
              обращайтесь в поддержку — всё в одном личном кабинете.
            </p>
            <SiteLink class="rw-button rw-button-ink" site="user" to="/login">
              Открыть кабинет
            </SiteLink>
          </div>

          <ol class="rw-account-points">
            <li>
              <span>01</span>
              <div>
                <h3>Статус подписки</h3>
                <p>Статус доступа и срок действия подписки на одном экране.</p>
              </div>
            </li>
            <li>
              <span>02</span>
              <div>
                <h3>Устройства</h3>
                <p>Управляйте подключёнными телефонами и компьютерами.</p>
              </div>
            </li>
            <li>
              <span>03</span>
              <div>
                <h3>Оплата и помощь</h3>
                <p>История оплаты и поддержка доступны в кабинете.</p>
              </div>
            </li>
          </ol>
        </div>
      </section>

      <section
        id="how-it-works"
        class="rw-setup-section"
        aria-labelledby="setup-title"
      >
        <TornPaperEdge variant="setup" />
        <div class="rw-shell">
          <div class="rw-setup-heading">
            <h2 id="setup-title">Подключение<br />в три шага.</h2>
            <p>Последовательность настройки описана в инструкциях.</p>
          </div>

          <ol class="rw-steps">
            <li>
              <span>1</span>
              <div>
                <h3>Войдите в кабинет</h3>
                <p>Откройте раздел подключения.</p>
              </div>
            </li>
            <li>
              <span>2</span>
              <div>
                <h3>Выберите устройство</h3>
                <p>Установите подходящее VPN-приложение.</p>
              </div>
            </li>
            <li>
              <span>3</span>
              <div>
                <h3>Добавьте подписку</h3>
                <p>Добавьте ссылку на подписку в выбранное приложение.</p>
              </div>
            </li>
          </ol>
        </div>
      </section>

      <section
        id="pricing"
        class="rw-pricing-section rw-pricing-fullscreen"
        aria-labelledby="pricing-title"
      >
        <div class="rw-shell">
          <header class="rw-pricing-heading">
            <h2 id="pricing-title">Тарифы</h2>
            <p>
              Перед оформлением вы увидите полную стоимость выбранного срока.
            </p>
          </header>
          <div class="rw-plan-wrap">
            <article
              class="rw-plan rw-price-offer"
              :aria-busy="status === 'loading'"
            >
              <template v-if="selected">
                <p class="rw-price-kicker">
                  Подписка на {{ selected.duration_days }}
                  {{ dayWord(selected.duration_days) }}
                </p>
                <div class="rw-price-lockup">
                  <div
                    class="rw-price-amount"
                    aria-live="polite"
                    aria-atomic="true"
                  >
                    <strong>{{ displayPrice(selected) }}</strong>
                    <b>₽</b>
                  </div>
                  <p class="rw-price-period">полная стоимость</p>
                </div>
                <p class="rw-price-includes">
                  <span
                    >{{ selected.included_devices }}
                    {{ deviceWord(selected.included_devices) }} включены</span
                  >
                </p>
                <p v-if="selected.description" class="rw-price-description">
                  {{ selected.description }}
                </p>
                <SiteLink
                  class="rw-button rw-button-lime rw-plan-cta"
                  site="user"
                  :to="checkoutPath"
                >
                  Выбрать тариф
                </SiteLink>
              </template>
              <div
                v-else
                class="rw-plan-state"
                role="status"
                aria-live="polite"
              >
                <p class="rw-price-kicker">Стоимость подписки</p>
                <h3>{{ pricingStateTitle }}</h3>
                <p>{{ pricingStateMessage }}</p>
                <button
                  v-if="status === 'error'"
                  class="rw-text-link"
                  type="button"
                  @click="reloadOffers"
                >
                  Повторить загрузку
                </button>
                <SiteLink
                  class="rw-button rw-button-lime rw-plan-cta"
                  site="user"
                  :to="selected ? checkoutPath : '/login'"
                >
                  Открыть личный кабинет
                </SiteLink>
              </div>
            </article>
          </div>
          <MonthlyPricingNote v-if="selected" />
        </div>
      </section>

      <section id="help" class="rw-help-section" aria-labelledby="help-title">
        <TornPaperEdge variant="help" />
        <div class="rw-shell rw-help-layout">
          <div class="rw-help-intro">
            <h2 id="help-title">Вопросы?<br />Мы на связи.</h2>
            <p>Ответы и помощь доступны в личном кабинете.</p>
            <RouterLink class="rw-text-link" to="/guides"
              >Все инструкции<svg viewBox="0 0 20 20" aria-hidden="true">
                <path d="M4 10h11M10 5l5 5-5 5" /></svg
            ></RouterLink>
          </div>
          <div class="rw-faq-area">
            <p
              v-if="faqLoading && !faqItems.length"
              class="rw-faq-state"
              role="status"
            >
              Загружаем ответы…
            </p>
            <div v-else-if="faqError" class="rw-faq-state" role="status">
              <p>{{ faqError }}</p>
              <button class="rw-text-link" type="button" @click="refreshFaq">
                Загрузить ещё раз
              </button>
            </div>
            <div v-else-if="faqItems.length" class="rw-faq-list">
              <details v-for="item in faqItems" :key="item.q">
                <summary>{{ item.q }}<span aria-hidden="true"></span></summary>
                <p>{{ item.a }}</p>
              </details>
            </div>
            <div v-else class="rw-help-actions">
              <RouterLink to="/guides"
                ><span>01</span><strong>Инструкции для устройств</strong
                ><svg viewBox="0 0 20 20" aria-hidden="true">
                  <path d="M4 10h11M10 5l5 5-5 5" /></svg
              ></RouterLink>
              <SiteLink site="user" to="/dashboard?section=help&chat=1"
                ><span>02</span><strong>Написать в поддержку</strong
                ><svg viewBox="0 0 20 20" aria-hidden="true">
                  <path d="M4 10h11M10 5l5 5-5 5" /></svg
              ></SiteLink>
            </div>
          </div>
        </div>
      </section>

      <section class="rw-final" aria-labelledby="final-title">
        <TornPaperEdge variant="final" />
        <div class="rw-shell rw-final-inner">
          <h2 id="final-title">
            Всё готово.<br /><span>Осталось подключиться.</span>
          </h2>
          <SiteLink
            class="rw-button rw-button-lime"
            site="user"
            :to="selected ? checkoutPath : '/login'"
          >
            {{ selected ? 'Выбрать тариф' : 'Открыть кабинет' }}
          </SiteLink>
        </div>
      </section>
    </main>

    <footer class="rw-footer" id="service-documents">
      <TornPaperEdge variant="footer" />
      <div class="rw-shell">
        <div class="rw-footer-top">
          <div class="rw-footer-brand">
            <a class="rw-brand rw-brand-footer" href="#top">
              <BrandIdentity :name="brandName" />
            </a>
            <p>Подписка, устройства и поддержка — в одном кабинете.</p>
          </div>
          <div class="rw-footer-link-groups">
            <nav aria-label="Сервис">
              <h2>Сервис</h2>
              <a href="#features">Кабинет</a>
              <a href="#how-it-works">Подключение</a>
              <a href="#pricing">Тарифы</a>
              <SiteLink site="user" to="/login">Личный кабинет</SiteLink>
            </nav>
            <nav aria-label="Помощь">
              <h2>Помощь</h2>
              <RouterLink to="/guides">Инструкции</RouterLink>
              <SiteLink site="user" to="/dashboard?section=help&chat=1"
                >Поддержка</SiteLink
              >
              <a
                v-if="botUrl"
                :href="botUrl"
                target="_blank"
                rel="noopener noreferrer"
                >Telegram-бот</a
              >
            </nav>
          </div>
        </div>
        <div class="rw-footer-terms">
          <div>
            <strong>Условия использования</strong>
            <p>
              При использовании сервиса соблюдайте законодательство РФ и условия
              обслуживания.
            </p>
          </div>
          <nav v-if="legalLinks.length" aria-label="Правовые документы">
            <a
              v-for="link in legalLinks"
              :key="link.label"
              :href="link.href"
              target="_blank"
              rel="noopener noreferrer"
              >{{ link.label }}</a
            >
          </nav>
          <p v-else>
            Уточните условия обслуживания и обработки персональных данных до
            оформления подписки.
          </p>
        </div>
        <div class="rw-footer-bottom">
          <span>© {{ new Date().getFullYear() }} {{ brandName }}</span
          ><a href="#top"
            >Наверх<svg viewBox="0 0 20 20" aria-hidden="true">
              <path d="M10 16V5M5 10l5-5 5 5" /></svg
          ></a>
        </div>
      </div>
    </footer>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue'
import { RouterLink } from 'vue-router'
import SiteLink from '@/components/SiteLink.vue'
import BrandIdentity from '@/components/BrandIdentity.vue'
import { useBranding } from '@/composables/useBranding'
import { useLandingContent } from '@/features/landing/composables/useLandingContent'
import { useLandingMetadata } from '@/features/landing/composables/useLandingMetadata'
import TornPaperEdge from '@/features/landing/components/TornPaperEdge.vue'
import { useFaq } from '@/features/help/useFaq'
import MonthlyPricingNote from '@/features/billing/components/MonthlyPricingNote.vue'
import { dayWord, deviceWord } from '@/shared/lib/format'
import {
  displayPrice,
  productBrandName,
  publicHttpUrl,
} from '@/features/landing/model/content'

const branding = useBranding()
const {
  config,
  selected,
  legalLinks,
  status,
  reload: reloadOffers,
} = useLandingContent()
const brandName = computed(() => productBrandName(branding.name.value))
const botUrl = computed(() => publicHttpUrl(config.value.support_url))
const checkoutPath = computed(() =>
  selected.value
    ? `/register?section=billing&tariff=${encodeURIComponent(selected.value.id)}`
    : '/login',
)
const faqText = computed(() =>
  typeof config.value.landing_faq_text === 'string'
    ? config.value.landing_faq_text
    : '',
)
const {
  items: faqItems,
  error: faqError,
  loading: faqLoading,
  refresh: refreshFaq,
} = useFaq('landing', faqText)
const pricingStateTitle = computed(() => {
  if (status.value === 'loading') return 'Загружаем тарифы…'
  if (status.value === 'error') return 'Не удалось загрузить тарифы'
  return 'Сейчас нет доступных тарифов'
})
const pricingStateMessage = computed(() =>
  status.value === 'error'
    ? 'Проверьте подключение и повторите загрузку. Актуальные условия также доступны в личном кабинете.'
    : status.value === 'loading'
      ? 'Подождите немного, пока загрузятся актуальные предложения.'
      : 'Попробуйте позже или откройте личный кабинет.',
)
const mobileMenuOpen = ref(false)
function closeMobileNav(event) {
  const menu = event.target.closest('details')
  if (menu) menu.open = false
}

useLandingMetadata(brandName, config)
</script>

<style src="../features/landing/sentry.css"></style>
