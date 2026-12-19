<template>
  <section aria-label="Тарифы подписки" class="tf-stack">
    <div class="tf-toolbar">
      <div class="tf-filters" aria-label="Статус тарифов">
        <button
          v-for="f in filters"
          :key="f.id"
          :aria-pressed="filter === f.id"
          @click="filter = f.id"
        >
          {{ f.label }}
        </button>
      </div>
      <div class="tf-actions">
        <label class="tf-search"
          ><AppIcon name="search" :size="16" /><span class="tf-sr-only"
            >Найти тариф</span
          ><input
            v-model="search"
            type="search"
            placeholder="Найти тариф" /></label
        ><button
          class="tf-icon-button"
          aria-label="Обновить список тарифов"
          :disabled="loading"
          @click="$emit('refresh')"
        >
          <AppIcon name="refresh" :size="18" />
        </button>
      </div>
    </div>
    <p v-if="listError" role="alert" class="tf-error">
      {{ listError }}
      <button class="tf-text-button" @click="$emit('refresh')">
        Повторить загрузку тарифов
      </button>
    </p>
    <div v-if="loading && !loaded" class="tf-empty" role="status">
      Загружаем тарифы…
    </div>
    <div v-else-if="loaded && !filtered.length" class="tf-empty">
      <AppIcon name="credit-card" :size="32" />
      <h2>
        {{ tariffs.length ? 'Тарифы не найдены' : 'Создайте первую подписку' }}
      </h2>
      <p>
        {{
          tariffs.length
            ? 'Измените поиск или фильтр.'
            : 'Начните со срока, цены и числа устройств. Новый тариф сохраняется скрытым, пока вы не включите продажу.'
        }}
      </p>
    </div>
    <div v-else-if="loaded" class="tf-catalog">
      <div class="tf-table-head" aria-hidden="true">
        <span>Тариф</span><span>Цена и срок</span><span>Устройства</span
        ><span>Серверы</span><span></span>
      </div>
      <article
        v-for="t in filtered"
        :key="t.id"
        class="tf-tariff-row"
        :aria-label="t.name"
      >
        <div class="tf-plan-name">
          <h2>{{ t.name }}</h2>
          <span class="tf-badge" :class="t.is_active ? 'selling' : 'hidden'">{{
            t.is_active ? 'В продаже' : 'Скрыт'
          }}</span>
          <p v-if="t.description">{{ t.description }}</p>
          <small>Порядок {{ t.sort_order }}</small>
        </div>
        <div class="tf-row-price">
          <strong>{{ money(t.price) }} ₽</strong
          ><small>за {{ t.duration_days }} дн.</small>
        </div>
        <div class="tf-row-detail">
          <strong
            >{{ t.included_devices }}
            {{ deviceWord(t.included_devices) }}</strong
          ><small
            >+{{ money(t.extra_device_price) }} ₽ за доп.<br />на весь
            срок</small
          >
        </div>
        <div class="tf-row-detail">
          <strong :class="!t.squad_uuids?.length ? 'tf-warning' : ''">{{
            t.squad_uuids?.length
              ? groupCount(t.squad_uuids.length)
              : 'Не выбраны'
          }}</strong><small>{{ groupSummary(t) }}</small>
        </div>
        <div class="tf-row-actions">
          <button
            class="tf-button tf-secondary"
            :aria-label="'Редактировать тариф ' + t.name"
            @click="$emit('edit', t)"
          >
            <AppIcon name="sliders" :size="16" />Изменить</button
          ><button
            v-if="!t.is_active"
            class="tf-button tf-secondary"
            :disabled="publishingId === t.id || !!publishingId"
            :aria-label="
              'Опубликовать тариф ' + t.name + ' для всех покупателей'
            "
            @click="$emit('publish', t)"
          >
            {{ publishingId === t.id ? 'Публикуем…' : 'Опубликовать' }}</button
          ><button
            class="tf-icon-button"
            :aria-label="'Скопировать тариф ' + t.name"
            @click="$emit('copy', t)"
          >
            <AppIcon name="copy" :size="18" /></button
          ><button
            v-if="!t.is_active"
            class="tf-icon-button tf-danger-text"
            :aria-label="'Удалить тариф ' + t.name"
            @click="$emit('delete', t)"
          >
            <AppIcon name="trash" :size="18" />
          </button>
        </div>
        <p v-if="publicationErrors[t.id]" class="tf-error" role="alert">
          {{ publicationErrors[t.id] }}
        </p>
      </article>
    </div>
    <p class="tf-caption">
      Скрытые тарифы не продаются. Действующие подписки продолжают работать.
    </p>
  </section>
</template>
<script setup>
import AppIcon from '@/miniapp/components/AppIcon.vue'
import { money, groupCount } from '../model/catalog'
import { deviceWord } from '@/shared/lib/format'
defineProps({
  tariffs: { type: Array, default: () => [] },
  filters: { type: Array, default: () => [] },
  filtered: { type: Array, default: () => [] },
  loaded: Boolean,
  loading: Boolean,
  listError: String,
  groupSummary: Function,
  publishingId: { type: String, default: '' },
  publicationErrors: { type: Object, default: () => ({}) },
})
defineEmits(['refresh', 'create', 'edit', 'copy', 'delete', 'publish'])
const filter = defineModel('filter', { type: String, default: 'all' })
const search = defineModel('search', { type: String, default: '' })
</script>
