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

    <main id="main-content">
      <section class="rw-hero" aria-labelledby="hero-title">
        <div class="rw-shell">
          <div class="rw-hero-copy">
            <h1 id="hero-title">
              <span>ПОДКЛЮЧЕНИЕ</span>
              <span class="rw-hero-highlight">В НЕСКОЛЬКО ШАГОВ</span>
            </h1>
            <div class="rw-hero-aside">
              <p>
                Стабильное и безопасное подключение к любым сервисам, где бы вы
                ни находились.
              </p>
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
            <span class="rw-hero-platform-label">Доступно на</span>
            <p
              class="rw-hero-platform-note"
              :aria-label="`Поддерживаемые платформы: ${heroPlatforms.map((platform) => platform.name).join(', ')}`"
            >
              <LandingIcon
                v-for="platform in heroPlatforms"
                :key="platform.id"
                :name="platform.icon"
                :weight="platform.weight || 'regular'"
              />
            </p>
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
                <p>Статус доступа и дата продления на одном экране.</p>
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
            <p>Никаких сложных настроек. Всё расписано по шагам.</p>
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
                <p>Серверы и настройки появятся автоматически.</p>
              </div>
            </li>
          </ol>
        </div>
      </section>

      <section
        id="pricing"
        class="rw-pricing-section rw-pricing-fullscreen"
        aria-label="Стоимость подписки"
      >
        <div class="rw-shell">
          <div class="rw-plan-wrap">
            <article
              class="rw-plan rw-price-offer"
              :aria-busy="status === 'loading'"
            >
              <p class="rw-price-kicker">Стоимость подписки</p>
              <div class="rw-price-lockup">
                <div class="rw-price-amount" aria-live="polite">
                  <span>от</span>
                  <strong>{{ monthlyPrice }}</strong>
                  <b>₽</b>
                </div>
                <p class="rw-price-period">/ месяц</p>
              </div>
              <p class="rw-price-includes">
                <span>3 устройства</span>
                <i aria-hidden="true"></i>
                <span>Все серверы*</span>
              </p>
              <SiteLink
                class="rw-button rw-button-lime rw-plan-cta"
                site="user"
                to="/register?section=billing"
              >
                Оформить подписку
              </SiteLink>
              <p class="rw-price-footnote">* кроме серверов DPI</p>
            </article>
          </div>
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
import LandingIcon from '@/features/landing/components/LandingIcon.vue'
import TornPaperEdge from '@/features/landing/components/TornPaperEdge.vue'
import { useFaq } from '@/features/help/useFaq'
import { useMonthlyPricing } from '@/features/billing/composables/useMonthlyPricing'
import { minorMoney } from '@/features/billing/model/r1Checkout'
import {
  displayPrice,
  productBrandName,
  publicHttpUrl,
} from '@/features/landing/model/content'

const branding = useBranding()
const { config, selected, legalLinks, status } = useLandingContent()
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
const monthlyPricing = useMonthlyPricing()
const monthlyPrice = computed(() => {
  if (monthlyPricing.value) {
    return minorMoney(monthlyPricing.value.base_minor).replace(/,00 ₽$| ₽$/, '')
  }
  if (selected.value?.duration_days === 30) {
    return displayPrice(selected.value).replace(/,00$/, '')
  }
  return '—'
})
const mobileMenuOpen = ref(false)
const platforms = [
  { id: 'ios', name: 'iOS', icon: 'apple-logo' },
  { id: 'android', name: 'Android', icon: 'android-logo' },
  { id: 'windows', name: 'Windows', icon: 'windows-logo' },
  { id: 'macos', name: 'macOS', icon: 'apple-logo' },
  { id: 'linux', name: 'Linux', icon: 'terminal', support: true },
  { id: 'router', name: 'Роутер', icon: 'wifi', support: true },
]
const heroPlatforms = platforms.filter((platform) => !platform.support)

function closeMobileNav(event) {
  const menu = event.target.closest('details')
  if (menu) menu.open = false
}

useLandingMetadata(brandName, config)
</script>

<style src="../features/landing/sentry.css"></style>
