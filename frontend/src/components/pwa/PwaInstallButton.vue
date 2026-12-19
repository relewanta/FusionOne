<template>
    <button
      v-if="!installed"
      type="button"
      class="pwa-install-button"
      :class="variant === 'admin' ? 'pwa-install-admin' : 'pwa-install-account'"
      @click="installOrExplain($event)"
    >
      <AdminIcon v-if="variant === 'admin'" name="download-simple" :size="17" />
      <AppIcon v-else name="download" :size="17" />
      <span>{{ installAvailable ? 'Установить приложение' : 'Как установить' }}</span>
    </button>
    <div v-if="open" class="pwa-dialog-backdrop" @click.self="open = false">
      <section
        ref="dialogElement"
        class="pwa-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="pwa-dialog-title"
        tabindex="-1"
        @keydown.esc.stop.prevent="open = false"
        @keydown.tab="trapFocus"
      >
        <button class="pwa-dialog-close" type="button" aria-label="Закрыть" @click="open = false">×</button>
        <h2 id="pwa-dialog-title">Установить приложение</h2>
        <p v-if="isIOS">В Safari нажмите «Поделиться», выберите «На экран Домой», затем подтвердите добавление.</p>
        <p v-else-if="isMacSafari">В Safari откройте меню «Файл» и выберите «Добавить в Dock».</p>
        <p v-else-if="isAndroid">Для полноценной установки WebAPK браузер должен показать пункт «Установить приложение». Если доступно только «Добавить на главный экран», это будет обычный ярлык с отметкой браузера — не выбирайте его. Попробуйте открыть страницу в актуальном Chrome и дождитесь пункта «Установить приложение».</p>
        <p v-else>В меню браузера выберите «Установить приложение». В Chrome и Edge этот пункт также может появиться в адресной строке.</p>
        <p class="pwa-dialog-note">Приложение откроется отдельно от вкладок браузера. Вход и защита аккаунта останутся прежними.</p>
        <button class="pwa-dialog-done" type="button" @click="open = false">Понятно</button>
      </section>
    </div>
</template>

<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import AdminIcon from '@/components/admin/shared/AdminIcon.vue'
import { promptInstall, usePwa } from '@/composables/usePwa'

const props = defineProps({ variant: { type: String, default: 'account' } })
const { installed, installAvailable } = usePwa()
const open = ref(false)
const dialogElement = ref(null)
const triggerElement = ref(null)
const isIOS = computed(() => /iPhone|iPad|iPod/i.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1))
const isAndroid = computed(() => /Android/i.test(navigator.userAgent))
const isMacSafari = computed(() => /Macintosh/i.test(navigator.userAgent) && /Safari/i.test(navigator.userAgent) && !/Chrome|Chromium|Edg/i.test(navigator.userAgent))

watch(open, async (visible) => {
  await nextTick()
  if (visible) dialogElement.value?.focus()
  else triggerElement.value?.focus?.()
})

function trapFocus(event) {
  const buttons = [...(dialogElement.value?.querySelectorAll('button:not([disabled])') || [])]
  if (!buttons.length) return
  const first = buttons[0]
  const last = buttons[buttons.length - 1]
  if (event.shiftKey && (document.activeElement === first || document.activeElement === dialogElement.value)) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && document.activeElement === last) {
    event.preventDefault()
    first.focus()
  }
}

async function installOrExplain(event) {
  triggerElement.value = event.currentTarget
  if (installAvailable.value) {
    const accepted = await promptInstall(props.variant === 'admin' ? 'admin' : 'account').catch(() => false)
    if (accepted) return
  }
  open.value = true
}
</script>
