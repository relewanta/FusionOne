<template>
  <section
    class="settings-category"
    aria-labelledby="registration-settings-title"
  >
    <div>
      <h2 id="registration-settings-title">Регистрация и пробный доступ</h2>
      <p class="ad-caption">
        Trial управляется отдельно от общих настроек и сохраняется сразу после
        подтверждения сервером.
      </p>
    </div>
    <TrialSwitch />
    <p class="ad-caption">
      Если настройка ещё не опубликована или сервер не может прочитать её
      состояние, переключатель останется недоступен. Не считайте такое состояние
      подтверждением включённого trial.
    </p>
  </section>
</template>

<script setup>
import TrialSwitch from '../TrialSwitch.vue'
</script>

<style scoped>
.settings-category {
  display: grid;
  gap: 20px;
}

.settings-category h2 {
  margin: 0;
  color: var(--admin-kit-text, var(--ad-text));
  font-size: 19px;
  font-weight: 650;
  letter-spacing: -0.025em;
  line-height: 1.35;
}

.ad-caption {
  max-width: 68ch;
  margin: 6px 0 0;
  color: var(--admin-kit-muted, var(--ad-muted));
  font-size: 13px;
  line-height: 1.65;
}
</style>
