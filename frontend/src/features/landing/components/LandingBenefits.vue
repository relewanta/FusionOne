<template>
  <section
    class="benefits-section surface-section"
    id="features"
    aria-labelledby="features-title"
  >
    <div class="wrap benefits-layout">
      <header class="benefits-intro">
        <h2 class="section-title" id="features-title">
          Подписка и управление доступом
        </h2>
        <p class="section-lead">
          Основные настройки и помощь доступны в личном кабинете.
        </p>
      </header>

      <div class="benefit-list">
        <article class="benefit-row">
          <LandingIcon name="link" />
          <div>
            <h3>Подключение по ссылке</h3>
            <p>
              Добавьте подписку в приложение — конфигурация загрузится
              автоматически.
            </p>
          </div>
        </article>
        <article class="benefit-row">
          <LandingIcon name="devices" />
          <div>
            <h3>
              {{ includedDevices }} {{ deviceWord(includedDevices) }} в подписке
            </h3>
            <p>
              Список устройств и доступные места можно проверить в кабинете.
            </p>
          </div>
        </article>
        <article class="benefit-row">
          <LandingIcon name="chat" />
          <div>
            <h3>Поддержка в кабинете</h3>
            <p>Напишите по вопросам подключения, оплаты или подписки.</p>
          </div>
        </article>
        <article class="benefit-row">
          <LandingIcon name="route" />
          <div>
            <h3>Раздельное туннелирование</h3>
            <p>
              В совместимых приложениях можно выбрать, какой трафик направлять
              через VPN.
            </p>
          </div>
        </article>
        <article v-if="bypassAvailable" class="benefit-row">
          <LandingIcon name="route" />
          <div>
            <h3>Пакет трафика для отдельных серверов</h3>
            <p>Он подключается к основной подписке и оплачивается отдельно.</p>
          </div>
        </article>
      </div>
    </div>
  </section>
</template>

<script setup>
import LandingIcon from './LandingIcon.vue'
import { deviceWord } from '@/shared/lib/format'

defineProps({
  bypassAvailable: { type: Boolean, default: false },
  includedDevices: { type: Number, default: 3 },
})
</script>
