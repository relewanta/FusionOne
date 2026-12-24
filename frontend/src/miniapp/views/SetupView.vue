<template>
  <div class="m-page m-stack setup-page">
    <header>
      <h1 class="m-title">Подключение</h1>
      <p class="m-sub">Ваш VPN — в три простых шага.</p>
    </header>
    <div v-if="!loaded" class="m-error" role="alert">
      <p>Не удалось загрузить данные.</p>
      <button @click="load" class="m-btn-ghost rounded-xl w-full mt-4">
        Повторить
      </button>
    </div>
    <TrialActivation
      v-else-if="profile?.trial_pending && !hasActiveVPN"
      :status="profile.trial_status"
      @refresh="load"
      @support="router.push('/support')"
    />
    <section v-else-if="accessPending" class="m-card rounded-3xl p-6">
      <h2 class="text-lg font-semibold">Доступ подготавливается</h2>
      <p class="m-sub">
        Подписка оформлена. Подключение ещё не готово. Повторно оплачивать не
        нужно.
      </p>
      <button @click="load" class="m-btn-primary w-full rounded-2xl mt-6">
        Обновить статус
      </button>
    </section>
    <section v-else-if="!hasActiveVPN" class="m-card rounded-3xl p-6">
      <h2 class="text-lg font-semibold">Нужна активная подписка</h2>
      <p class="m-sub">Выберите тариф. После оплаты поможем подключиться.</p>
      <button
        @click="router.push('/billing')"
        class="m-btn-primary w-full rounded-2xl mt-6"
      >
        Выбрать тариф
      </button>
    </section>
    <ConnectionSetup
      v-else
      :user="user"
      :apps="vpnApps"
      :initial-platform="String(route.query.platform || '')"
      @complete="router.push('/')"
    />
  </div>
</template>
<script setup>
import { onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import TrialActivation from '@/components/account/TrialActivation.vue'
import ConnectionSetup from '@/components/account/ConnectionSetup.vue'
import { useMiniappData } from '../composables/useMiniappData'
const router = useRouter(),
  route = useRoute()
const {
  profile,
  loaded,
  error,
  user,
  hasActiveVPN,
  accessPending,
  vpnApps,
  load,
} = useMiniappData()
onMounted(load)
</script>

<style scoped>
.setup-page {
  gap: 25px;
}
.setup-page > header {
  margin-top: 5px;
}
.setup-page .m-sub {
  font-size: 15px;
  margin-top: 9px;
}
</style>
