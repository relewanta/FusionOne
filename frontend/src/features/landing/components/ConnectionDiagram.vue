<template>
  <figure class="connection-diagram" aria-labelledby="connection-diagram-title">
    <div class="diagram-heading">
      <span class="diagram-mark"><LandingIcon name="link" /></span>
      <div>
        <h2 id="connection-diagram-title">Одна подписка</h2>
        <p>Серверы и настройки обновляются в приложении</p>
      </div>
    </div>

    <svg
      class="diagram-lines"
      viewBox="0 0 560 180"
      fill="none"
      aria-hidden="true"
    >
      <path
        class="diagram-trunk"
        d="M280 0v46M100 46h360M100 46v58m180-58v58m180-58v58"
      />
      <path
        class="diagram-pulse"
        d="M280 0v46M100 46h360M100 46v58m180-58v58m180-58v58"
      />
      <circle cx="280" cy="46" r="4" />
      <circle cx="100" cy="104" r="4" />
      <circle cx="280" cy="104" r="4" />
      <circle cx="460" cy="104" r="4" />
    </svg>

    <div class="diagram-devices" aria-label="Подключаемые устройства">
      <div class="diagram-device">
        <span><LandingIcon name="smartphone" /></span><strong>Телефон</strong>
      </div>
      <div class="diagram-device">
        <span><LandingIcon name="laptop" /></span><strong>Ноутбук</strong>
      </div>
      <div class="diagram-device">
        <span><LandingIcon name="tablet" /></span><strong>Планшет</strong>
      </div>
    </div>

    <figcaption>
      <span class="diagram-status" aria-hidden="true"></span>
      Одна подписка для ваших устройств
    </figcaption>
  </figure>
</template>

<script setup>
import LandingIcon from './LandingIcon.vue'
</script>
