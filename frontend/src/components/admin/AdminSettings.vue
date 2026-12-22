<template>
  <AdminPage
    :title="
      isMobile && mobileSectionOpen
        ? selectedCategory.title
        : 'Настройки сервиса'
    "
    eyebrow="УПРАВЛЕНИЕ"
  >
    <AdminState
      v-if="loading"
      loading
      title="Загружаем настройки…"
    /><AdminState
      v-else-if="loadError"
      error
      title="Настройки недоступны"
      :description="loadError"
      retry
      @retry="fetchSettings"
    />
    <template v-if="settings && !loading && !loadError"
      ><div
        class="ad-settings-layout"
        :class="{ 'ad-settings-has-save': usesConfigurationSave && dirty }"
        :data-mobile-detail="mobileSectionOpen"
      >
        <nav
          v-if="!isMobile || !mobileSectionOpen"
          aria-label="Разделы настроек"
          class="ad-settings-nav"
        >
          <section
            v-for="group in categoryGroups"
            :key="group.id"
            class="ad-settings-nav-group"
          >
            <p class="ad-settings-nav-title">{{ group.title }}</p>
            <button
              v-for="category in group.items"
              :key="category.id"
              type="button"
              :aria-current="
                category.id === activeCategory ? 'page' : undefined
              "
              :disabled="logoBusy || guideUploadsBusy"
              @click="selectCategory(category.id)"
            >
              <AdminIcon :name="category.icon" :size="19" /><span
                ><strong>{{ category.title }}</strong
                ><small>{{ category.description }}</small></span
              >
            </button>
          </section>
        </nav>
        <section
          v-if="!isMobile || mobileSectionOpen"
          class="ad-stack ad-settings-content"
        >
          <button
            v-if="isMobile"
            type="button"
            class="ad-settings-back"
            @click="backToCategoryList"
          >
            <AdminIcon name="arrow-left" :size="17" />Все настройки
          </button>
          <fieldset
            ref="settingsContent"
            :disabled="isSaving"
            aria-label="Параметры выбранного раздела"
            class="ad-stack"
          >
            <section
              v-if="activeCategory === 'sales'"
              class="ad-stack settings-category"
            >
              <h2>Продажи</h2>
              <p class="ad-caption">
                Переключатель показывает фактическое состояние продаж из
                backend. Изменение применяется через подтверждённую операцию
                администратора.
              </p>
              <AdminOperations embedded section-only="sales" />
            </section>
            <RegistrationSettings v-if="activeCategory === 'registration'" />
            <IntegrationSetup
              v-else-if="activeCategory === 'integrations'"
              :links="integrationLinks"
            />
            <section
              v-else-if="activeCategory === 'payment-settings'"
              class="ad-stack"
            >
              <R1FinancialSummary :show-report="false" />
            </section>
            <section
              v-else-if="activeCategory === 'security'"
              class="ad-stack settings-category"
            >
              <h2>Безопасность и история действий</h2>
              <nav class="ad-settings-subnav" aria-label="Безопасность">
                <button
                  type="button"
                  :aria-pressed="securityView === 'account'"
                  @click="securityView = 'account'"
                >
                  Защита аккаунта
                </button>
                <button
                  type="button"
                  :aria-pressed="securityView === 'history'"
                  @click="securityView = 'history'"
                >
                  История действий
                </button>
              </nav>
              <AdminSecurity v-if="securityView === 'account'" />
              <AdminAudit v-else />
            </section>
            <section
              v-else-if="activeCategory === 'maintenance'"
              class="ad-stack settings-category"
            >
              <h2>Обслуживание</h2>
              <AdminOperations embedded section-only="maintenance" />
            </section>
            <div
              v-else-if="activeCategory === 'brand'"
              class="ad-stack settings-category"
            >
              <div>
                <h2>Публичный бренд</h2>
                <p class="ad-caption">
                  Название видно клиентам в боте, личном кабинете и на странице
                  оплаты.
                </p>
              </div>
              <BrandEditor v-model="settings.app_name" />
              <div class="ad-settings-divider" />
              <LogoUploader
                :revision="revision"
                @uploaded="acceptLogoRevision"
                @dirty-change="logoDirty = $event"
                @busy-change="logoBusy = $event"
              />
              <p class="ad-caption">
                Логотип сохраняется отдельной кнопкой. Остальные настройки —
                кнопкой «Сохранить конфигурацию».
              </p>
            </div>
            <div
              v-else-if="activeCategory === 'support'"
              class="ad-stack settings-category"
            >
              <div>
                <h2>Поддержка и вложения</h2>
                <p class="ad-caption">
                  Канал общения с клиентами и правила хранения файлов.
                </p>
              </div>
              <SupportSettingsEditor
                v-model:channel="settings.support_channel"
                v-model:storage="settings.storage_backend"
                v-model:max-days="settings.support_media_max_days"
                v-model:max-size="settings.support_media_max_size_mb"
              />
            </div>
            <div
              v-else-if="activeCategory === 'apps'"
              class="ad-stack settings-category"
            >
              <div>
                <h2>VPN-приложения</h2>
                <p class="ad-caption">
                  Ссылки скачивания и шаги настройки в кабинете. Статьи для
                  браузера публикуются отдельно в разделе «Инструкции».
                </p>
              </div>
              <VpnAppsEditor v-model="settings.vpn_apps" />
            </div>
            <div
              v-else-if="activeCategory === 'guides'"
              class="ad-stack settings-category"
            >
              <h2>Инструкции на сайте</h2>
              <a
                href="/guides"
                target="_blank"
                rel="noopener noreferrer"
                class="ad-button ad-secondary"
                >Открыть каталог инструкций ↗</a
              >
              <GuideArticlesEditor
                @busy-change="guideUploadsBusy = $event"
                v-model="settings.guide_articles"
                :saved-articles="original.guide_articles"
                :saved-slugs="original.guide_articles.map((a) => a.slug)"
                :published-slugs="
                  original.guide_articles
                    .filter((a) => a.published)
                    .map((a) => a.slug)
                "
              />
            </div>
            <div
              v-else-if="activeCategory === 'faq'"
              class="ad-stack settings-category"
            >
              <div>
                <h2>Вопросы и ответы</h2>
                <p class="ad-caption">
                  Отдельные ответы для посетителей лендинга и пользователей
                  сервиса. Инструкции редактируются отдельно.
                </p>
              </div>
              <div
                class="faq-destinations"
                role="tablist"
                aria-label="Где показывать вопросы"
              >
                <button
                  id="faq-tab-landing"
                  type="button"
                  role="tab"
                  :aria-selected="faqSurface === 'landing'"
                  :tabindex="faqSurface === 'landing' ? 0 : -1"
                  aria-controls="faq-panel-landing"
                  @click="faqSurface = 'landing'"
                  @keydown.right.prevent="selectFaqSurface('account')"
                  @keydown.left.prevent="selectFaqSurface('account')"
                  @keydown.home.prevent="selectFaqSurface('landing')"
                  @keydown.end.prevent="selectFaqSurface('account')"
                >
                  Лендинг<small>Для будущих клиентов</small>
                </button>
                <button
                  id="faq-tab-account"
                  type="button"
                  role="tab"
                  :aria-selected="faqSurface === 'account'"
                  :tabindex="faqSurface === 'account' ? 0 : -1"
                  aria-controls="faq-panel-account"
                  @click="faqSurface = 'account'"
                  @keydown.right.prevent="selectFaqSurface('landing')"
                  @keydown.left.prevent="selectFaqSurface('landing')"
                  @keydown.home.prevent="selectFaqSurface('landing')"
                  @keydown.end.prevent="selectFaqSurface('account')"
                >
                  Личный кабинет<small>Браузер и Mini App</small>
                </button>
              </div>
              <section
                id="faq-panel-landing"
                v-show="faqSurface === 'landing'"
                role="tabpanel"
                aria-labelledby="faq-tab-landing"
                class="ad-stack"
              >
                <p class="ad-caption">
                  Эти вопросы показываются только на лендинге.
                </p>
                <FaqEditor v-model="settings.landing_faq_text" />
              </section>
              <section
                id="faq-panel-account"
                v-show="faqSurface === 'account'"
                role="tabpanel"
                aria-labelledby="faq-tab-account"
                class="ad-stack"
              >
                <label class="faq-visibility"
                  ><span
                    ><strong>Показывать вопросы в личном кабинете</strong
                    ><small>Один список для браузера и Mini App</small></span
                  ><input
                    v-model="settings.account_faq_enabled"
                    type="checkbox"
                    role="switch"
                /></label>
                <p
                  v-if="!settings.account_faq_enabled"
                  class="ad-caption"
                  role="status"
                >
                  Блок будет скрыт после сохранения. Вопросы останутся в
                  редакторе — их можно подготовить заранее.
                </p>
                <FaqEditor v-model="settings.account_faq_text" />
              </section>
            </div>
            <div
              v-else-if="activeCategory === 'legal'"
              class="ad-stack settings-category"
            >
              <div>
                <h2>Документы</h2>
              </div>
              <LegalDocumentsEditor />
            </div>
          </fieldset>
        </section>
      </div>
      <p v-if="saveError" class="ad-inline-error" role="alert">
        {{ saveError }}
      </p>
      <footer v-if="usesConfigurationSave && dirty" class="ad-settings-savebar">
        <div class="ad-savebar-status" role="status" aria-live="polite">
          <span aria-hidden="true" />
          <strong>Не сохранено</strong>
        </div>
        <div class="ad-actions">
          <button
            type="button"
            class="ad-savebar-cancel"
            :disabled="isSaving || logoBusy || guideUploadsBusy"
            @click="reloadOpen = true"
          >
            Отменить
          </button>
          <button
            type="button"
            class="ad-button ad-primary"
            :disabled="!canSave || logoBusy || guideUploadsBusy"
            :aria-busy="isSaving"
            @click="requestSave"
          >
            {{ isSaving ? 'Сохраняем…' : 'Сохранить' }}
          </button>
        </div>
      </footer></template
    >
    <AdminConfirm
      v-model="reviewOpen"
      title="Изменить работу поддержки?"
      description="Меняются канал поддержки, хранилище или ограничения файлов. Автоочистка может удалить старые вложения без восстановления. Проверьте параметры перед применением."
      confirm-label="Применить настройки"
      :busy="isSaving"
      :danger="false"
      @confirm="saveReviewed"
    />
    <AdminConfirm
      v-model="reloadOpen"
      title="Загрузить сохранённые настройки?"
      description="Текущие несохранённые изменения конфигурации будут заменены версией с сервера."
      confirm-label="Загрузить без черновика"
      :busy="isSaving"
      @confirm="reloadSavedSettings"
    />
    <AdminConfirm
      v-model="leaveOpen"
      title="Несохранённые изменения"
      description="Конфигурация или выбранный логотип ещё не сохранены."
      confirm-label="Уйти без сохранения"
      :busy="isSaving || logoBusy || guideUploadsBusy"
      @confirm="leave"
    />
  </AdminPage>
</template>
<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useSettings } from '@/composables/useSettings'
import { useAdminDraft } from '@/composables/useAdminDraft'
import AdminPage from './shared/AdminPage.vue'
import AdminState from './shared/AdminState.vue'
import { useContentMotion } from '@/composables/useContentMotion'
import AdminIcon from './shared/AdminIcon.vue'
import AdminSecurity from './AdminSecurity.vue'
import AdminAudit from './AdminAudit.vue'
import AdminOperations from './AdminOperations.vue'
import R1FinancialSummary from './R1FinancialSummary.vue'
import AdminConfirm from './shared/AdminConfirm.vue'
import BrandEditor from './settings/BrandEditor.vue'
import LegalDocumentsEditor from './LegalDocumentsEditor.vue'
import GuideArticlesEditor from './settings/GuideArticlesEditor.vue'
import FaqEditor from './settings/FaqEditor.vue'
import VpnAppsEditor from './settings/VpnAppsEditor.vue'
import LogoUploader from './settings/LogoUploader.vue'
import SupportSettingsEditor from './settings/SupportSettingsEditor.vue'
import RegistrationSettings from './settings/RegistrationSettings.vue'
import IntegrationSetup from './settings/IntegrationSetup.vue'
const guideUploadsBusy = ref(false)
const settingsContent = ref(null)
const faqSurface = ref('landing')
function selectFaqSurface(surface) {
  faqSurface.value = surface
  document.getElementById('faq-tab-' + surface)?.focus()
}
const logoDirty = ref(false),
  logoBusy = ref(false),
  reviewOpen = ref(false),
  reloadOpen = ref(false)
const categories = [
  {
    id: 'sales',
    title: 'Продажи',
    description: 'Глобальное состояние продаж',
    icon: 'credit-card',
    group: 'service',
  },
  {
    id: 'payment-settings',
    title: 'Настройки платежей',
    description: 'Комиссии и расходы',
    icon: 'credit-card',
    group: 'service',
  },
  {
    id: 'security',
    title: 'Безопасность',
    description: 'Аккаунт и история действий',
    icon: 'shield-check',
    group: 'service',
  },
  {
    id: 'maintenance',
    title: 'Обслуживание',
    description: 'Незавершённые операции и диагностика',
    icon: 'clock',
    group: 'service',
  },
  {
    id: 'registration',
    title: 'Регистрация',
    description: 'Условия и пробный доступ',
    icon: 'user',
    group: 'service',
  },
  {
    id: 'integrations',
    title: 'Подключение',
    description: 'Platega и Telegram Mini App',
    icon: 'link',
    group: 'service',
  },
  {
    id: 'brand',
    title: 'Бренд',
    description: 'Название и логотип',
    icon: 'settings',
    group: 'service',
  },
  {
    id: 'support',
    title: 'Поддержка',
    description: 'Каналы, файлы и очистка',
    icon: 'headset',
    group: 'service',
  },
  {
    id: 'apps',
    title: 'VPN-приложения',
    description: 'Скачивание и инструкции',
    icon: 'devices',
    group: 'service',
  },
  {
    id: 'guides',
    title: 'Инструкции',
    description: 'Статьи и ссылки для пользователей',
    icon: 'file-text',
    group: 'content',
  },
  {
    id: 'faq',
    title: 'Вопросы и ответы',
    description: 'Помощь клиентам',
    icon: 'help',
    group: 'content',
  },
  {
    id: 'legal',
    title: 'Документы',
    description: 'Оферта, правила, данные',
    icon: 'file-text',
    group: 'content',
  },
]
const categoryGroups = computed(() => [
  {
    id: 'service',
    title: 'Работа сервиса',
    items: categories.filter((item) => item.group === 'service'),
  },
  {
    id: 'content',
    title: 'Материалы для клиентов',
    items: categories.filter((item) => item.group === 'content'),
  },
])
const route = useRoute()
const router = useRouter()
const securityView = computed({
  get: () => (route.query.security_view === 'history' ? 'history' : 'account'),
  set: (value) =>
    router.replace({ query: { ...route.query, security_view: value } }),
})
const activeCategory = computed(() => {
  const requested = route.query.section
  return typeof requested === 'string' &&
    categories.some((item) => item.id === requested)
    ? requested
    : 'brand'
})
const selectedCategory = computed(
  () =>
    categories.find((item) => item.id === activeCategory.value) ||
    categories[0],
)
const isMobile = ref(false)
const mobileSectionOpen = ref(Boolean(route.query.section))
const usesConfigurationSave = computed(
  () =>
    activeCategory.value !== 'integrations' &&
    activeCategory.value !== 'payment-settings' &&
    activeCategory.value !== 'security' &&
    activeCategory.value !== 'sales' &&
    activeCategory.value !== 'maintenance' &&
    (!isMobile.value || mobileSectionOpen.value),
)
let settingsMediaQuery
function updateSettingsViewport(event) {
  isMobile.value = event.matches
}
onMounted(() => {
  settingsMediaQuery = window.matchMedia('(max-width: 899px)')
  isMobile.value = settingsMediaQuery.matches
  mobileSectionOpen.value = Boolean(route.query.section)
  settingsMediaQuery.addEventListener?.('change', updateSettingsViewport)
})
onBeforeUnmount(() =>
  settingsMediaQuery?.removeEventListener?.('change', updateSettingsViewport),
)
watch(
  () => route.query.section,
  (section) => {
    mobileSectionOpen.value = Boolean(section)
  },
)
function selectCategory(id) {
  mobileSectionOpen.value = true
  if (route.query.section === id) return
  router.push({ query: { ...route.query, section: id } })
}
function backToCategoryList() {
  mobileSectionOpen.value = false
  const query = { ...route.query }
  delete query.section
  router.replace({ query })
}
async function reloadSavedSettings() {
  reloadOpen.value = false
  await fetchSettings()
}
useContentMotion(settingsContent, () => activeCategory.value)
const {
  settings,
  revision,
  integrationLinks,
  original,
  dirty,
  loading,
  isSaving,
  loadError,
  saveError,
  canSave,
  fetchSettings,
  submitSettings,
} = useSettings()
function acceptLogoRevision(next) {
  if (typeof next === 'string' && next) revision.value = next
}
const unsaved = computed(
  () => dirty.value || logoDirty.value || guideUploadsBusy.value,
)
const { leaveOpen, leave } = useAdminDraft(
  unsaved,
  () => isSaving.value || logoBusy.value || guideUploadsBusy.value,
)
function requestSave() {
  if (!canSave.value) return
  const keys = [
    'support_channel',
    'storage_backend',
    'support_media_max_days',
    'support_media_max_size_mb',
  ]
  if (keys.some((key) => settings.value[key] !== original.value[key]))
    reviewOpen.value = true
  else submitSettings()
}
async function saveReviewed() {
  reviewOpen.value = false
  await submitSettings()
}
</script>
<style scoped>
.ad-settings-subnav {
  display: flex;
  width: fit-content;
  max-width: 100%;
  gap: 4px;
  padding: 4px;
  overflow: auto;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: 14px;
  background: rgba(255, 255, 255, 0.025);
}
.ad-settings-subnav button {
  min-height: 46px;
  padding: 8px 14px;
  border: 1px solid transparent;
  border-radius: 10px;
  background: transparent;
  color: var(--admin-kit-muted, var(--ad-muted));
  white-space: nowrap;
}
.ad-settings-subnav button[aria-pressed='true'] {
  border-color: var(--admin-kit-line, var(--ad-line));
  background: var(--admin-kit-raised, var(--ad-raised));
  color: var(--admin-kit-text, var(--ad-text));
}
.ad-settings-content > fieldset.ad-stack {
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}
.settings-category {
  gap: 20px;
}
.settings-category > :is(h2, div:first-child) > h2,
.settings-category > h2 {
  margin: 0;
  color: var(--admin-kit-text, var(--ad-text));
  font-size: 19px;
  font-weight: 650;
  letter-spacing: -0.025em;
  line-height: 1.35;
}
.settings-category > div:first-child > p,
.settings-category > .ad-caption {
  max-width: 68ch;
  margin: 6px 0 0;
  color: var(--admin-kit-muted, var(--ad-muted));
  font-size: 13px;
  line-height: 1.65;
}
.ad-settings-content :deep(.integration-setup > header > h2),
.ad-settings-content :deep(.finance-title) {
  color: var(--admin-kit-text, var(--ad-text));
  font-size: 19px;
  font-weight: 650;
  letter-spacing: -0.025em;
}
.ad-settings-content :deep(.integration-setup > header > p) {
  max-width: 68ch;
  margin: 6px 0 0;
}
.ad-settings-content :deep(.integration-card),
.ad-settings-content :deep(.security-form),
.ad-settings-content :deep(.faq-edit-item),
.ad-settings-content :deep(.article-preview),
.ad-settings-content :deep(.article-publish),
.ad-settings-content :deep(.guide-image-library),
.ad-settings-content :deep(.notification-editor) {
  border-color: var(--admin-kit-line, var(--ad-line));
  border-radius: var(--admin-kit-radius-lg, 14px);
  background: var(--admin-kit-card, var(--ad-surface));
  box-shadow: none;
}
.ad-settings-content :deep(.integration-title > span),
.ad-settings-content :deep(.security-icon) {
  border-color: var(--admin-kit-line, var(--ad-line));
  background: var(--admin-kit-accent-bg, rgba(174, 177, 214, 0.09));
  color: var(--admin-kit-accent, var(--ad-blue));
}
.ad-settings-content :deep(.faq-field :is(input, textarea)),
.ad-settings-content :deep(.article-field :is(input, textarea)),
.ad-settings-content :deep(.integration-address input),
.ad-settings-content :deep(.library-toolbar select),
.ad-settings-content :deep(.security-form input),
.ad-settings-content :deep(.notification-field :is(input, textarea, select)),
.ad-settings-content :deep(.ad-field :is(input, select)) {
  border-color: var(--admin-kit-line, var(--ad-line));
  border-radius: var(--admin-kit-radius-md, 12px);
  background-color: rgba(12, 13, 16, 0.72);
  color: var(--admin-kit-text, var(--ad-text));
}
.ad-settings-content :deep(.faq-field :is(input, textarea):focus-visible),
.ad-settings-content :deep(.article-field :is(input, textarea):focus-visible),
.ad-settings-content :deep(.security-form input:focus-visible) {
  border-color: var(--admin-kit-accent, var(--ad-blue));
  outline-color: var(--admin-kit-accent, var(--ad-blue));
  box-shadow: 0 0 0 3px var(--admin-kit-accent-bg, rgba(174, 177, 214, 0.12));
}
.ad-settings-content :deep(.faq-preview) {
  --m-line: var(--admin-kit-line, var(--ad-line));
  --m-muted: var(--admin-kit-muted, var(--ad-muted));
  --m-faint: var(--admin-kit-dim, var(--ad-muted));
  --m-link: var(--admin-kit-accent, var(--ad-blue));
}
.ad-settings-content :deep(.faq-visibility),
.ad-settings-content :deep(.article-publish) {
  border-color: var(--admin-kit-line, var(--ad-line));
  background: rgba(255, 255, 255, 0.025);
}
.ad-settings-content :deep(.faq-visibility input),
.ad-settings-content :deep(.article-publish input),
.ad-settings-content :deep(.trial-toggle input) {
  accent-color: var(--admin-kit-accent, var(--ad-blue));
}
.ad-settings-content :deep(.faq-visibility input:checked),
.ad-settings-content :deep(.import-encryption-toggle:checked) {
  border-color: var(--admin-kit-accent, var(--ad-blue));
  background: var(--admin-kit-accent, var(--ad-blue));
}
.ad-settings-content :deep(.import-encryption-toggle:focus-visible),
.ad-settings-content :deep(.faq-visibility input:focus-visible) {
  outline-color: var(--admin-kit-accent, var(--ad-blue));
}
.ad-settings-content :deep(.article-editor-actions > span),
.ad-settings-content :deep(.articles-list small),
.ad-settings-content :deep(.library-info :is(small, p)) {
  color: var(--admin-kit-muted, var(--ad-muted));
}
.ad-settings-content :deep(.articles-list button) {
  border-color: var(--admin-kit-line-soft, var(--ad-line));
  background: rgba(255, 255, 255, 0.025);
}
.ad-settings-content :deep(.articles-list button[aria-pressed='true']) {
  border-color: var(--admin-kit-line, var(--ad-line));
  background: var(--admin-kit-accent-bg, rgba(174, 177, 214, 0.09));
}
.ad-settings-content :deep(.article-publish input) {
  flex: none;
}
.ad-settings-content :deep(.ad-settings-divider) {
  border-color: var(--admin-kit-line-soft, var(--ad-line));
}
.ad-settings-content :deep(.ad-page-heading) {
  display: none;
}
@media (max-width: 520px) {
  .ad-settings-subnav {
    display: grid;
    width: 100%;
    grid-template-columns: 1fr 1fr;
  }
  .ad-settings-subnav button {
    min-height: 46px;
  }
}
.faq-destinations {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 4px;
  padding: 5px;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: 14px;
  background: rgba(255, 255, 255, 0.025);
}
.faq-destinations button {
  min-height: 68px;
  padding: 12px;
  text-align: left;
  border: 1px solid transparent;
  border-radius: 10px;
  font-size: 14px;
  font-weight: 600;
}
.faq-destinations button[aria-selected='true'] {
  border-color: var(--admin-kit-line, var(--ad-line));
  background: var(--admin-kit-raised, var(--ad-raised));
  color: var(--admin-kit-text, var(--ad-text));
}
.faq-destinations small {
  display: block;
  font-size: 12px;
  font-weight: 400;
  line-height: 1.5;
  color: var(--ad-muted);
  margin-top: 4px;
}
.faq-destinations button:focus-visible {
  outline: 2px solid var(--admin-kit-accent, var(--ad-blue));
  outline-offset: 2px;
}
.faq-visibility {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 17px;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: var(--admin-kit-radius-lg, 14px);
  background: rgba(255, 255, 255, 0.025);
  cursor: pointer;
}
.faq-visibility strong {
  display: block;
  font-size: 13px;
  line-height: 1.6;
}
.faq-visibility small {
  display: block;
  color: var(--ad-muted);
  font-size: 12px;
  line-height: 1.6;
  margin-top: 4px;
}
.faq-visibility input {
  flex: none;
  appearance: none;
  width: 42px;
  height: 25px;
  padding: 3px;
  border-radius: 20px;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  background: var(--admin-kit-raised, var(--ad-raised));
  cursor: pointer;
  transition: background 0.18s;
}
.faq-visibility input::before {
  content: '';
  display: block;
  width: 17px;
  height: 17px;
  background: var(--admin-kit-dim, var(--ad-muted));
  border-radius: 50%;
  transition:
    transform 0.18s,
    background 0.18s;
}
.faq-visibility input:checked {
  background: var(--admin-kit-accent, var(--ad-blue));
  border-color: var(--admin-kit-accent, var(--ad-blue));
}
.faq-visibility input:checked::before {
  background: var(--admin-kit-bg, var(--ad-bg));
  transform: translateX(16px);
}
.faq-visibility input:focus-visible {
  outline: 2px solid var(--admin-kit-accent, var(--ad-blue));
  outline-offset: 3px;
}
@media (prefers-reduced-motion: reduce) {
  .faq-visibility input,
  .faq-visibility input::before {
    transition: none;
  }
}

.ad-settings-layout {
  display: grid;
  grid-template-columns: minmax(220px, 250px) minmax(0, 1fr);
  gap: clamp(20px, 2.4vw, 32px);
  align-items: start;
}
.ad-settings-nav {
  display: flex;
  flex-direction: column;
  gap: 16px;
}
.ad-settings-nav-group {
  display: grid;
  gap: 2px;
}
.ad-settings-nav-title {
  margin: 0 0 6px;
  padding: 4px 10px;
  color: var(--ad-muted);
  font-size: 11px;
  font-weight: 650;
  letter-spacing: 0.08em;
  text-transform: uppercase;
}
.ad-settings-nav button {
  position: relative;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 10px;
  border: 1px solid transparent;
  border-bottom-color: var(--admin-kit-line-soft, var(--ad-line));
  border-radius: 10px;
  text-align: left;
  color: var(--ad-text);
  min-height: 58px;
  transition:
    background-color var(--admin-kit-motion, 160ms) var(--admin-kit-ease, ease),
    border-color var(--admin-kit-motion, 160ms) var(--admin-kit-ease, ease),
    color var(--admin-kit-motion, 160ms) var(--admin-kit-ease, ease);
}
.ad-settings-nav button:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.035);
}
.ad-settings-nav button:focus-visible {
  outline: 2px solid var(--admin-kit-accent, var(--ad-blue));
  outline-offset: 2px;
}
.ad-settings-nav button:disabled {
  cursor: not-allowed;
  opacity: 0.55;
}
.ad-settings-nav button > svg {
  flex: none;
  color: var(--ad-muted);
}
.ad-settings-nav button[aria-current='page'] {
  background: rgba(174, 177, 214, 0.1);
  border-color: transparent;
  color: var(--admin-kit-text, var(--ad-text));
}
.ad-settings-nav button[aria-current='page']::before {
  position: absolute;
  top: 14px;
  bottom: 14px;
  left: 0;
  width: 3px;
  border-radius: 3px;
  background: var(--admin-kit-accent, var(--ad-blue));
  content: '';
}
.ad-settings-nav button[aria-current='page'] > svg {
  color: var(--admin-kit-accent, var(--ad-blue));
}
.ad-settings-nav button > span {
  flex: 1;
}
.ad-settings-nav strong {
  font-size: 14px;
  font-weight: 550;
  display: block;
  color: var(--ad-text);
}
.ad-settings-nav small {
  display: block;
  color: var(--admin-kit-muted, var(--ad-muted));
  font-size: 12px;
  margin-top: 3px;
  line-height: 1.4;
}
.ad-settings-content {
  min-width: 0;
  padding: 4px 0;
}
.ad-settings-layout.ad-settings-has-save .ad-settings-content {
  padding-bottom: 78px;
}
.ad-settings-back {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  align-self: flex-start;
  min-height: 44px;
  padding: 0 8px 0 0;
  border: 0;
  background: transparent;
  color: var(--admin-kit-muted, var(--ad-muted));
  font-size: 14px;
  font-weight: 550;
  text-align: left;
  margin-bottom: 8px;
  border-radius: 10px;
  transition:
    color 150ms ease,
    background-color 150ms ease;
}
.ad-settings-back:hover {
  color: var(--admin-kit-text, var(--ad-text));
  background: rgba(255, 255, 255, 0.035);
}
.ad-settings-divider {
  border-top: 1px solid var(--ad-line);
  margin: 7px 0;
}
.ad-settings-savebar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  position: sticky;
  bottom: 0;
  z-index: 3;
  padding: 8px 10px;
  border: 1px solid var(--ad-line);
  border-radius: 14px;
  background: var(--ad-surface, #17202a);
  box-shadow: 0 -10px 28px #080b0f70;
}
.ad-savebar-status {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  color: var(--admin-kit-text, var(--ad-text));
  font-size: 12px;
  white-space: nowrap;
}
.ad-savebar-status > span {
  width: 8px;
  height: 8px;
  flex: none;
  border-radius: 50%;
  background: var(--admin-kit-accent, var(--ad-blue));
  box-shadow: 0 0 0 3px var(--admin-kit-accent-bg, rgba(174, 177, 214, 0.12));
}
.ad-savebar-status strong {
  font-weight: 600;
}
.ad-settings-savebar .ad-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
  width: auto;
}
.ad-savebar-cancel {
  min-height: 44px;
  padding: 8px 10px;
  border: 0;
  border-radius: 10px;
  background: transparent;
  color: var(--admin-kit-muted, var(--ad-muted));
  font: inherit;
  font-size: 13px;
  font-weight: 550;
  white-space: nowrap;
  cursor: pointer;
}
.ad-savebar-cancel:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.05);
  color: var(--admin-kit-text, var(--ad-text));
}
.ad-savebar-cancel:disabled {
  cursor: not-allowed;
  opacity: 0.55;
}
.ad-settings-savebar .ad-button {
  min-height: 46px;
  padding: 10px 16px;
  white-space: nowrap;
}
@media (max-width: 899px) {
  .ad-settings-layout {
    display: block;
  }
  .ad-settings-nav {
    gap: 18px;
  }
  .ad-settings-layout.ad-settings-has-save .ad-settings-content {
    padding-bottom: calc(82px + env(safe-area-inset-bottom));
  }
  .ad-settings-nav button {
    width: 100%;
    min-height: 58px;
    padding: 10px;
  }
  .ad-settings-nav button > span {
    min-width: 0;
  }
  .ad-settings-nav small {
    margin-top: 3px;
  }
  .ad-settings-savebar {
    bottom: max(0px, env(safe-area-inset-bottom));
  }
  .ad-settings-savebar {
    gap: 12px;
  }
}
@media (max-width: 767px) {
  .ad-settings-savebar {
    gap: 6px;
    padding: 7px 8px;
  }
  .ad-settings-savebar .ad-button {
    min-height: 46px;
    padding-inline: 12px;
    font-size: 13px;
  }
  .ad-settings-savebar .ad-actions {
    gap: 4px;
  }
  .ad-savebar-cancel {
    min-height: 44px;
    padding-inline: 8px;
    font-size: 12px;
  }
  .ad-savebar-status {
    gap: 7px;
    font-size: 11px;
  }
}
</style>
