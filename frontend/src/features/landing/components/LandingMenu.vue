<template>
  <button
    ref="trigger"
    class="menu-button"
    type="button"
    aria-label="Открыть меню"
    aria-haspopup="dialog"
    aria-controls="landing-menu"
    :aria-expanded="open"
    @click="show"
  >
    <LandingIcon name="menu" />
  </button>
  <dialog
    ref="dialog"
    id="landing-menu"
    class="mobile-menu ld-menu"
    aria-label="Меню сайта"
    @cancel.prevent="close"
    @click="backdrop"
    @keydown.tab="trapFocus"
  >
    <div class="dialog-content">
      <div class="mobile-menu-top">
        <span class="brand">Меню</span
        ><button
          class="dialog-close"
          type="button"
          aria-label="Закрыть меню"
          @click="close"
        >
          <LandingIcon name="close" />
        </button>
      </div>
      <nav aria-label="Мобильная навигация">
        <a
          v-for="(item, index) in navigation"
          :key="item.href"
          :href="item.href"
          :style="{ '--order': index }"
          @click="navigate"
          >{{ item.label }}<LandingIcon name="arrow"
        /></a>

        <RouterLink to="/guides" @click="navigate"
          >Инструкции<LandingIcon name="arrow"
        /></RouterLink>
      </nav>
      <SiteLink
        class="button button-primary"
        site="user"
        to="/login"
        @click="navigate"
        >Личный кабинет<LandingIcon name="arrow-up"
      /></SiteLink>
    </div>
  </dialog>
</template>
<script setup>
import { onMounted, onUnmounted, ref } from 'vue'
import SiteLink from '@/components/SiteLink.vue'
import LandingIcon from './LandingIcon.vue'
import { navigation } from '../model/content'

const open = ref(false)
const dialog = ref(null)
const trigger = ref(null)
let oldOverflow = ''
let closeTimer
let openFrame
let media

function show() {
  clearTimeout(closeTimer)
  oldOverflow = document.body.style.overflow
  dialog.value.showModal()
  open.value = true
  document.body.style.overflow = 'hidden'
  openFrame = requestAnimationFrame(() =>
    dialog.value?.classList.add('is-open'),
  )
}
function finishClose(returnFocus = true) {
  clearTimeout(closeTimer)
  cancelAnimationFrame(openFrame)
  dialog.value?.classList.remove('is-open')
  dialog.value?.close()
  open.value = false
  document.body.style.overflow = oldOverflow
  if (returnFocus) trigger.value?.focus({ preventScroll: true })
}
function navigate(event) {
  const href = event.currentTarget?.getAttribute('href') || ''
  finishClose(false)
  if (!href.startsWith('#')) return
  const heading = document.getElementById(href.slice(1))?.querySelector('h2')
  if (heading) {
    heading.setAttribute('tabindex', '-1')
    heading.focus({ preventScroll: true })
  }
}
function close() {
  if (!open.value) return
  cancelAnimationFrame(openFrame)
  dialog.value?.classList.remove('is-open')
  clearTimeout(closeTimer)
  if (window.matchMedia('(prefers-reduced-motion: reduce)').matches)
    finishClose()
  else closeTimer = setTimeout(finishClose, 230)
}
function backdrop(event) {
  if (event.target !== dialog.value) return
  const box = dialog.value.getBoundingClientRect()
  if (
    event.clientX < box.left ||
    event.clientX > box.right ||
    event.clientY < box.top ||
    event.clientY > box.bottom
  )
    close()
}
function trapFocus(event) {
  const controls = [
    ...dialog.value.querySelectorAll('a[href], button:not([disabled])'),
  ]
  const first = controls[0]
  const last = controls.at(-1)
  if (
    (!event.shiftKey && document.activeElement === last) ||
    (event.shiftKey && document.activeElement === first)
  ) {
    event.preventDefault()
    ;(event.shiftKey ? last : first)?.focus()
  }
}
function resized(event) {
  if (event.matches && open.value) finishClose()
}
onMounted(() => {
  media = window.matchMedia('(min-width: 761px)')
  media.addEventListener('change', resized)
})
onUnmounted(() => {
  clearTimeout(closeTimer)
  cancelAnimationFrame(openFrame)
  media?.removeEventListener('change', resized)
  if (open.value) document.body.style.overflow = oldOverflow
})
</script>
