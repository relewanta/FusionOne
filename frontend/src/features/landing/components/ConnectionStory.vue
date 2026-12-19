<template>
  <section
    class="setup-section surface-section"
    id="how-it-works"
    aria-labelledby="setup-title"
  >
    <div class="wrap">
      <header class="setup-heading">
        <h2 class="section-title" id="setup-title">Подключение</h2>
        <p class="section-lead">
          Добавьте подписку в приложение и выберите сервер в списке.
        </p>
      </header>

      <ol class="setup-steps">
        <li>
          <span class="step-index">1</span>
          <div>
            <h3>Войдите в кабинет</h3>
            <p>Откройте раздел подключения и выберите устройство.</p>
          </div>
        </li>
        <li>
          <span class="step-index">2</span>
          <div>
            <h3>Установите VPN-приложение</h3>
            <p>Следуйте инструкции для своей операционной системы.</p>
          </div>
        </li>
        <li>
          <span class="step-index">3</span>
          <div>
            <h3>Добавьте ссылку подписки</h3>
            <p>Серверы и параметры появятся в приложении.</p>
          </div>
        </li>
      </ol>

      <PlatformChoices />
    </div>
  </section>
</template>

<script setup>
import PlatformChoices from './PlatformChoices.vue'
</script>
