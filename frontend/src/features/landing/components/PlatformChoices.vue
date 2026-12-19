<template>
  <div class="platform-choices" aria-labelledby="platforms-title">
    <div class="platform-choices-heading">
      <h3 id="platforms-title">Инструкции по устройствам</h3>
      <p>Выберите свою систему. Для Linux и роутеров уточните совместимость.</p>
    </div>
    <nav class="platform-list" aria-label="Инструкции по операционным системам">
      <SiteLink
        v-for="platform in platforms"
        :key="platform.id"
        class="platform-link"
        site="user"
        :to="
          platform.support
            ? '/dashboard?section=help&chat=1'
            : `/register?section=connect&platform=${platform.id}`
        "
        :aria-label="
          platform.support
            ? `${platform.name}: уточнить совместимость`
            : `Открыть инструкцию для ${platform.name}`
        "
      >
        <LandingIcon :name="platform.icon" />
        <span>{{ platform.name }}</span>
        <LandingIcon name="arrow-up" />
      </SiteLink>
    </nav>
  </div>
</template>

<script setup>
import SiteLink from '@/components/SiteLink.vue'
import LandingIcon from './LandingIcon.vue'

const platforms = [
  { id: 'ios', name: 'iOS', icon: 'apple-logo' },
  { id: 'android', name: 'Android', icon: 'android-logo' },
  { id: 'windows', name: 'Windows', icon: 'windows-logo' },
  { id: 'macos', name: 'macOS', icon: 'apple-logo' },
  { id: 'linux', name: 'Linux', icon: 'terminal', support: true },
  { id: 'router', name: 'Роутер', icon: 'wifi', support: true },
]
</script>
