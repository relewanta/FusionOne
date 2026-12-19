<template>
  <section class="showcase-section" aria-labelledby="showcase-title">
    <div class="wrap showcase-stage">
      <div class="showcase-copy">
        <h2 class="section-title" id="showcase-title">
          Управление в личном кабинете
        </h2>
        <p class="section-lead">
          Проверяйте срок подписки, освобождайте место для устройства и
          обращайтесь в поддержку.
        </p>
        <SiteLink class="text-link" site="user" to="/login">
          Открыть личный кабинет<LandingIcon name="arrow-up" />
        </SiteLink>
      </div>

      <div class="showcase-art">
        <div class="product-preview" :data-scene="scene">
          <header class="product-preview-header">
            <span class="product-preview-brand"
              ><span class="fusion-mark">F</span>{{ brand }}</span
            >
            <span class="product-preview-label">Личный кабинет</span>
          </header>

          <Transition name="preview-switch" mode="out-in">
            <section
              v-if="scene === 0"
              id="preview-panel-subscription"
              key="subscription"
              class="preview-content"
              role="tabpanel"
              aria-labelledby="preview-tab-subscription"
            >
              <div class="preview-section-title">
                <div>
                  <p class="preview-kicker">Подписка</p>
                  <h3 id="preview-subscription-title">Мой доступ</h3>
                </div>
              </div>
              <div v-if="offer" class="preview-subscription">
                <span>Выбранный тариф</span>
                <strong>{{ offer.name }}</strong>
                <div class="preview-meta">
                  <span
                    ><LandingIcon name="devices" />{{ includedDevices }}
                    {{ deviceWord(includedDevices) }}</span
                  >
                  <span v-if="offer"
                    >{{ offer.duration_days }}
                    {{ dayWord(offer.duration_days) }}</span
                  >
                </div>
              </div>
              <p v-else class="preview-empty-state">
                Выберите тариф, чтобы увидеть условия подписки.
              </p>
              <SiteLink
                class="preview-link-row"
                site="user"
                to="/register?section=connect"
              >
                <LandingIcon name="link" /><span>Ссылка для VPN-приложения</span
                ><LandingIcon name="arrow-up" />
              </SiteLink>
            </section>

            <section
              v-else-if="scene === 1"
              id="preview-panel-devices"
              key="devices"
              class="preview-content"
              role="tabpanel"
              aria-labelledby="preview-tab-devices"
            >
              <div class="preview-section-title">
                <div>
                  <p class="preview-kicker">Устройства</p>
                  <h3 id="preview-devices-title">Подключённые устройства</h3>
                </div>
                <span v-if="includedDevices" class="preview-device-count">
                  До {{ includedDevices }}
                  {{ deviceWord(includedDevices) }}
                </span>
              </div>
              <ul class="preview-device-list">
                <li><LandingIcon name="smartphone" /><span>Телефон</span></li>
                <li><LandingIcon name="laptop" /><span>Ноутбук</span></li>
                <li><LandingIcon name="tablet" /><span>Планшет</span></li>
              </ul>
              <p class="preview-note">
                Список устройств можно изменить в кабинете.
              </p>
            </section>

            <section
              v-else
              id="preview-panel-support"
              key="support"
              class="preview-content"
              role="tabpanel"
              aria-labelledby="preview-tab-support"
            >
              <div class="preview-section-title">
                <div>
                  <p class="preview-kicker">Помощь</p>
                  <h3 id="preview-support-title">Поддержка</h3>
                </div>
                <span class="preview-channel">Через кабинет</span>
              </div>
              <p class="preview-support-copy">
                Напишите, если нужна помощь с подключением, оплатой или
                подпиской.
              </p>
              <SiteLink
                class="preview-support-action"
                site="user"
                to="/dashboard?section=help&chat=1"
              >
                <LandingIcon name="chat" />Создать обращение<LandingIcon
                  name="arrow"
                />
              </SiteLink>
            </section>
          </Transition>

          <nav
            class="preview-tabs"
            role="tablist"
            aria-label="Разделы личного кабинета"
          >
            <button
              v-for="(screen, index) in screens"
              :key="screen.id"
              type="button"
              role="tab"
              :id="`preview-tab-${screen.id}`"
              :aria-selected="scene === index"
              :aria-controls="`preview-panel-${screen.id}`"
              :tabindex="scene === index ? 0 : -1"
              @click="select(index)"
              @keydown="navigate"
            >
              <LandingIcon :name="screen.icon" /><span>{{ screen.label }}</span>
            </button>
          </nav>
        </div>
        <p id="showcase-instructions" class="sr-only">
          Переключайте разделы кнопками или стрелками влево и вправо.
        </p>
      </div>
    </div>
  </section>
</template>

<script setup>
import { computed, nextTick } from 'vue'
import SiteLink from '@/components/SiteLink.vue'
import LandingIcon from './LandingIcon.vue'
import { dayWord } from '@/shared/lib/format'

const props = defineProps({
  offer: { type: Object, default: null },
  scene: { type: Number, default: 0 },
  brand: { type: String, default: 'КАЛИТКА VPN' },
})
const emit = defineEmits(['update:scene', 'select'])
const screens = [
  { id: 'subscription', label: 'Подписка', icon: 'shield' },
  { id: 'devices', label: 'Устройства', icon: 'devices' },
  { id: 'support', label: 'Поддержка', icon: 'chat' },
]
const includedDevices = computed(
  () => Number(props.offer?.included_devices) || 0,
)

function deviceWord(value) {
  const mod10 = value % 10
  const mod100 = value % 100
  if (mod10 === 1 && mod100 !== 11) return 'устройство'
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14))
    return 'устройства'
  return 'устройств'
}

function select(index) {
  const next = Math.max(0, Math.min(screens.length - 1, index))
  emit('update:scene', next)
  emit('select', next)
}

function navigate(event) {
  let next
  if (event.key === 'ArrowRight') next = props.scene + 1
  else if (event.key === 'ArrowLeft') next = props.scene - 1
  else if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = screens.length - 1
  else return
  event.preventDefault()
  select(next)
  nextTick(() =>
    document
      .getElementById(
        `preview-tab-${screens[Math.max(0, Math.min(screens.length - 1, next))].id}`,
      )
      ?.focus(),
  )
}
</script>
