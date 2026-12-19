<template>
  <section class="connection-setup" aria-label="Настройка VPN">
    <div v-if="step > 0" class="connect-progress">
      <button @click="step--" aria-label="Предыдущий шаг">Назад</button>
      <span>{{ app.name }}<span class="progress-divider">/</span>{{ PLATFORMS[platform].label }}</span>
    </div>
    <ol v-if="step > 0" class="connect-journey" aria-label="Шаги настройки">
      <svg class="connect-journey-rail" viewBox="0 0 200 10" preserveAspectRatio="none" aria-hidden="true">
        <path class="connect-journey-rail-base" d="M0 5 C28 2.7 72 2.7 100 5" />
        <path class="connect-journey-rail-fill" :class="{ 'is-complete': step > 1 }" pathLength="100" d="M0 5 C28 2.7 72 2.7 100 5" />
        <path class="connect-journey-rail-base" d="M100 5 C128 7.3 172 7.3 200 5" />
        <path class="connect-journey-rail-fill" :class="{ 'is-complete': step > 2 }" pathLength="100" d="M100 5 C128 7.3 172 7.3 200 5" />
      </svg>
      <li v-for="(label, i) in ['Установить', 'Добавить', 'Включить']" :key="label" :class="{ current: step === i+1, done: step > i+1 }" :aria-current="step === i+1 ? 'step' : undefined">
        <span>{{ i+1 }}</span>{{ label }}
      </li>
    </ol>
    <Transition name="connect-scene" mode="out-in" @after-enter="focusPanel">
      <div :key="step" class="connect-scene">
        <div v-if="step === 0" class="connect-choices">
          <h2 ref="panelTitle" tabindex="-1" class="sr-only">Выбор устройства и приложения</h2>
          <fieldset>
            <legend>Ваше устройство</legend>
            <div class="platform-options">
              <button v-for="p in PLATFORMS" :key="p.key" :aria-pressed="platform === p.key" @click="platform = p.key">
                <AppIcon :name="p.icon" :size="23" /><span>{{ p.label }}</span>
              </button>
            </div>
          </fieldset>
          <fieldset>
            <legend>Приложение для VPN</legend>
            <div class="app-options">
              <button v-for="a in apps" :key="a.id" :aria-label="a.name" :aria-pressed="selected === a.id" @click="selected = a.id">
                <span class="client-symbol" :class="'client-'+a.id" aria-hidden="true"><AppIcon :name="a.id === 'happ' ? 'zap' : a.id === 'incy' ? 'shield-check' : 'sliders'" :size="21" /></span>
                <span class="client-name">{{ a.name }}</span>
              </button>
            </div>
          </fieldset>
          <button class="connect-primary" @click="step = 1">Продолжить с {{ app.name }}</button>
        </div>
        <div v-else class="connect-card">
          <div v-if="step === 3" class="connect-confetti" aria-hidden="true">
            <i v-for="piece in confetti" :key="piece.id" :class="piece.shape" :style="piece.style"></i>
          </div>
          <div class="step-art" aria-hidden="true">
            <span class="step-art-halo"></span><span class="step-art-tile"><AppIcon :name="step === 1 ? 'download' : step === 2 ? 'plus-square' : 'shield-check'" :size="36" :stroke="1.4" /></span>
          </div>
          <span class="step-caption"><AnimatedNumber :value="'ШАГ '+step+' ИЗ 3'" /></span>
          <h2 ref="panelTitle" tabindex="-1">{{ step === 1 ? 'Установите '+app.name : step === 2 ? 'Добавьте подписку' : 'Всё готово к подключению' }}</h2>
          <template v-if="step === 1">
            <p>Скачайте приложение для {{ PLATFORMS[platform].label }} и вернитесь сюда, чтобы добавить подписку.</p>
            <button v-if="download" class="connect-primary" @click="openExternal(download)">Скачать {{ app.name }}</button>
            <p v-else class="connect-note">Ссылка на скачивание пока не добавлена. Найдите {{ app.name }} в магазине приложений.</p>
            <button class="connect-secondary" @click="step = 2">Приложение установлено</button>
          </template>
          <template v-else-if="step === 2">
            <p>Откроется {{ app.name }}. Разрешите переход и подтвердите добавление подписки.</p>
            <button :disabled="!link?.import_url" class="connect-primary" @click="add">Добавить в {{ app.name }}<AppIcon name="plus" :size="18" /></button>
            <p v-if="!user.subscription_url" role="status">Ссылка ещё готовится. Попробуйте обновить страницу через минуту.</p>
            <button class="connect-secondary" :disabled="!user.subscription_url" @click="step = 3">Подписка добавлена</button>
            <p v-if="user.subscription_url && !link?.copy_url" class="connect-note" role="status">{{ link?.error || 'Не удалось подготовить ссылку. Обновите страницу или обратитесь в поддержку.' }}</p>
            <AnimatedDisclosure title="Приложение не открывается?"><p>Скопируйте ссылку. В {{ app.name }} выберите добавление подписки из буфера обмена.</p><button :disabled="!link?.copy_url" class="connect-secondary" @click="copy">{{ copied ? 'Ссылка скопирована' : 'Скопировать ссылку' }}</button></AnimatedDisclosure>
          </template>
          <template v-else>
            <p>В {{ app.name }} выберите сервер и включите VPN. Разрешите подключение, если устройство попросит.</p>
            <button class="connect-primary" @click="finish">Настройка завершена</button>
            <AnimatedDisclosure title="Какой сервер выбрать?"><p>Обычные серверы входят в основную подписку. На серверах «Обход» расходуется отдельно купленный трафик.</p></AnimatedDisclosure>
          </template>
        </div>
      </div>
    </Transition>
    <p v-if="feedback" role="status" class="connect-note">{{ feedback }}</p>
  </section>
</template>
<script setup>
import AppIcon from '@/miniapp/components/AppIcon.vue'
import AnimatedNumber from '@/miniapp/components/AnimatedNumber.vue'
import AnimatedDisclosure from '@/miniapp/components/AnimatedDisclosure.vue'
import { computed, ref, watch } from 'vue'
import { subscriptionLink } from '@/utils/subscriptionLinks'
import { PLATFORMS, LINK_KEY, detectPlatform, copyText, openExternal } from '@/miniapp/composables/useTelegram'
const props = defineProps({ user: { type: Object, required: true }, apps: { type: Array, default: () => [] }, initialPlatform: { type: String, default: '' } })
const emit = defineEmits(['complete'])
const panelTitle = ref(null)
const confetti = [
  { id: 1, dx: '-62px', dy: '-20px', turn: '-125deg', delay: '0ms', shape: 'dash' },
  { id: 2, dx: '-28px', dy: '-58px', turn: '95deg', delay: '20ms', shape: 'dot' },
  { id: 3, dx: '14px', dy: '-72px', turn: '150deg', delay: '35ms', shape: 'dash' },
  { id: 4, dx: '59px', dy: '-45px', turn: '210deg', delay: '10ms', shape: 'square' },
  { id: 5, dx: '91px', dy: '-5px', turn: '65deg', delay: '55ms', shape: 'dash' },
  { id: 6, dx: '116px', dy: '39px', turn: '-40deg', delay: '25ms', shape: 'dot' },
  { id: 7, dx: '76px', dy: '77px', turn: '135deg', delay: '45ms', shape: 'square' },
  { id: 8, dx: '30px', dy: '53px', turn: '25deg', delay: '15ms', shape: 'dash' },
  { id: 9, dx: '-18px', dy: '86px', turn: '-85deg', delay: '60ms', shape: 'dot' },
  { id: 10, dx: '-70px', dy: '62px', turn: '180deg', delay: '30ms', shape: 'square' },
  { id: 11, dx: '-104px', dy: '22px', turn: '75deg', delay: '50ms', shape: 'dash' },
  { id: 12, dx: '-112px', dy: '-32px', turn: '-35deg', delay: '5ms', shape: 'dot' },
].map((piece, index) => ({
  ...piece,
  style: {
    '--confetti-x': piece.dx,
    '--confetti-y': piece.dy,
    '--confetti-turn': piece.turn,
    '--confetti-delay': piece.delay,
    '--confetti-color': ['#c5dc63', '#f2f1ed', '#9ba5f4'][index % 3],
    '--confetti-start-x': `${53 + (index % 4) * 2}px`,
    '--confetti-start-y': `${57 + (index % 3) * 4}px`,
  },
}))
function focusPanel() { panelTitle.value?.focus({ preventScroll: true }) }
const step = ref(0), selected = ref(''), platform = ref(PLATFORMS[props.initialPlatform] ? props.initialPlatform : detectPlatform()), copied = ref(false), feedback = ref('')
const apps = computed(() => props.apps.length ? props.apps : [{id:'happ',name:'Happ'},{id:'incy',name:'Incy'},{id:'v2raytun',name:'v2rayTun'}])
watch(apps, list => { if (!list.some(a => a.id === selected.value)) selected.value = list[0]?.id }, {immediate:true})
function resetSetup() {
 step.value = 0
 selected.value = apps.value[0]?.id || ''
 copied.value = false
 feedback.value = ''
}
watch(() => props.user.id, () => {
 platform.value = PLATFORMS[props.initialPlatform] ? props.initialPlatform : detectPlatform()
 resetSetup()
}, { immediate: true, flush: 'sync' })
watch(platform, resetSetup, { flush: 'sync' })
const app = computed(() => apps.value.find(a => a.id === selected.value) || apps.value[0])
const download = computed(() => app.value.links?.[LINK_KEY[platform.value]] || '')
const link = computed(() => subscriptionLink(props.user, app.value))
watch(selected, () => { copied.value = false; feedback.value = '' })
function add() { if (link.value?.import_url) openExternal(window.location.origin + '/api/redirect?app=' + encodeURIComponent(app.value.id) + '&url=' + encodeURIComponent(props.user.subscription_url)) }

async function copy() { copied.value = await copyText(link.value?.copy_url); feedback.value = copied.value ? '' : 'Не удалось скопировать ссылку. Попробуйте ещё раз.' }
function finish() {
  emit('complete')
}
</script>
<style scoped>
.connection-setup{--setup-lime:#c5dc63;--setup-ink:#17191c;--setup-panel:#202327;--setup-panel-raised:#292d32;--setup-line:#41464b;--setup-cream:#f2f1ed;--setup-muted:#bfc1c2;min-width:0;color:var(--setup-cream)}
fieldset{min-width:0;margin:0 0 25px;border:0;padding:0}
legend{margin-bottom:12px;font-size:15px;font-weight:650;letter-spacing:-.015em}
.platform-options{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:8px}
.platform-options button{display:flex;flex-direction:column;align-items:center;justify-content:center;gap:10px;min-width:0;min-height:80px;padding:12px 3px;border:1px solid var(--setup-line);border-radius:17px;background:var(--setup-panel);color:var(--setup-muted);font-size:12px;transition:color 160ms,border-color 160ms,background 160ms}
.platform-options button[aria-pressed=true]{border-color:var(--setup-lime);color:var(--setup-cream);background:var(--setup-panel-raised);box-shadow:inset 0 -2px 0 var(--setup-lime)}
.platform-options button[aria-pressed=true] :deep(svg){color:var(--setup-lime)}
.app-options{overflow:hidden;border:1px solid var(--setup-line);border-radius:18px;background:var(--setup-panel)}
.app-options button{display:flex;align-items:center;gap:13px;width:100%;min-height:65px;padding:12px 16px;border:0;border-left:3px solid transparent;text-align:left;color:var(--setup-cream);background:transparent;transition:background 160ms,border-color 160ms}
.app-options button+button{border-top:1px solid #3a3f44}
.app-options button[aria-pressed=true]{border-left-color:var(--setup-lime);background:var(--setup-panel-raised)}
.client-symbol{display:grid;place-items:center;width:38px;height:38px;flex:none;border:1px solid #474c51;border-radius:12px;background:#23272b;color:#c7c9c8}
.app-options button[aria-pressed=true] .client-symbol{border-color:#71803b;color:var(--setup-lime);background:#30362a}
.client-incy,.client-v2raytun{color:#c7c9c8;background:#23272b}
.client-name{min-width:0;flex:1;overflow-wrap:anywhere;font-size:16px;font-weight:650}
.client-check{display:block;width:19px;height:19px;flex:none;border:1px solid #5b6064;border-radius:50%}
.app-options button[aria-pressed=true] .client-check{border:5px solid var(--setup-lime);background:var(--setup-ink)}
.connect-primary,.connect-secondary{display:flex;align-items:center;justify-content:center;gap:10px;width:100%;min-height:53px;padding:14px 17px;border-radius:999px;font-size:15px;font-weight:750;line-height:1.5;transition:background 160ms,transform 120ms,box-shadow 160ms}
.connect-primary{border:2px solid var(--setup-ink);color:var(--setup-ink);background:var(--setup-lime);box-shadow:0 3px 0 #0d0f12}
.connect-choices>.connect-primary{margin-top:7px;justify-content:center}
.connect-secondary{margin-top:10px;border:1px solid var(--setup-line);color:var(--setup-cream);background:var(--setup-panel);font-weight:650}
button:disabled{opacity:.45;cursor:default}button:focus-visible{outline:2px solid var(--setup-lime);outline-offset:3px}.app-options button:focus-visible{outline-offset:-4px}
.connect-progress{display:flex;align-items:center;justify-content:space-between;gap:12px;margin-bottom:14px;color:var(--setup-muted);font-size:13px}
.connect-progress button{display:flex;align-items:center;gap:6px;min-height:44px;padding-right:12px}.progress-divider{margin-inline:8px;opacity:.5}
.connect-journey{display:flex;gap:8px;padding:0;margin:0 0 24px;list-style:none}
.connect-journey li{display:flex;align-items:center;justify-content:center;gap:6px;min-width:0;flex:1;padding-bottom:12px;border-bottom:1px solid var(--setup-line);color:#969a9d;font-size:11px}
.connect-journey li>span{display:grid;place-items:center;width:19px;height:19px;flex:none;border-radius:50%;background:#303438;font-size:10px}
.connect-journey .current{border-color:var(--setup-lime);color:var(--setup-cream)}.connect-journey .current>span,.connect-journey .done>span{background:var(--setup-lime);color:var(--setup-ink)}.connect-journey .done{color:var(--setup-muted)}
.connect-card{position:relative;overflow:hidden;padding:24px;border:1px solid var(--setup-line);border-radius:20px;background:var(--setup-panel)}
.connect-confetti{position:absolute;inset:0;overflow:hidden;pointer-events:none;z-index:2}
.connect-confetti i{position:absolute;left:var(--confetti-start-x);top:var(--confetti-start-y);display:block;width:5px;height:9px;background:var(--confetti-color);opacity:0;animation:connect-confetti-burst 760ms cubic-bezier(.16,.72,.3,1) var(--confetti-delay) both}
.connect-confetti .dot{width:6px;height:6px;border-radius:50%}.connect-confetti .square{width:7px;height:7px;border-radius:1px}
@keyframes connect-confetti-burst{0%{opacity:0;transform:translate3d(0,0,0) rotate(0) scale(.5)}12%{opacity:1}78%{opacity:1}100%{opacity:0;transform:translate3d(var(--confetti-x),var(--confetti-y),0) rotate(var(--confetti-turn)) scale(.8)}}
.step-art{display:flex;align-items:center;height:72px;margin-bottom:20px}
.step-art-halo{display:none}
.step-art-tile{display:grid;place-items:center;width:58px;height:58px;border:1px solid #71803b;border-radius:17px;color:var(--setup-lime);background:#292e27}
.step-art-tile svg{transform:none}
.step-caption{color:var(--setup-lime);font-size:11px;font-weight:700;letter-spacing:.1em}
h2{margin:10px 0 12px;font-size:clamp(26px,6.7vw,32px);line-height:1.15;font-weight:750;letter-spacing:-.04em}
p{margin:0 0 24px;color:var(--setup-muted);font-size:15px;line-height:1.65}
.connect-note{margin:18px 0 0;font-size:13px;line-height:1.6}
.connect-scene-enter-active{transition:opacity 200ms ease}.connect-scene-leave-active{transition:opacity 120ms ease}.connect-scene-enter-from,.connect-scene-leave-to{opacity:0}
@media(hover:hover){.connect-primary:hover:not(:disabled){background:#d1e77b;box-shadow:0 4px 0 #0d0f12}.app-options button:hover{background:#292d32}.platform-options button:hover{border-color:#70775b}}
@media(max-width:350px){.platform-options{gap:6px}.platform-options button{min-height:75px;font-size:11px}.connect-card{padding:20px}.connect-journey{gap:4px}.connect-journey li{gap:4px;font-size:10px}}
@media(prefers-reduced-motion:reduce){.connect-scene-enter-active,.connect-scene-leave-active{transition:none}.connect-confetti{display:none}}
</style>
