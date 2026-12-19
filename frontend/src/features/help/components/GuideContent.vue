<template>
  <div class="guide-prose">
    <template v-for="(block, index) in blocks" :key="index">
      <component
        :is="block.level"
        v-if="block.type === 'heading'"
        :id="block.id"
        ><GuideInline :text="block.text"
      /></component>
      <figure v-else-if="block.type === 'image'">
        <img
          :src="adminPreview ? guideImagePreview(block.src) : block.src"
          :width="block.width"
          :height="block.height"
          :alt="block.alt"
          loading="lazy"
          decoding="async"
          referrerpolicy="no-referrer"
        />
        <figcaption v-if="block.alt">{{ block.alt }}</figcaption>
      </figure>
      <pre v-else-if="block.type === 'code'"><code>{{ block.text }}</code></pre>
      <component
        :is="block.type"
        v-else-if="['ol', 'ul'].includes(block.type)"
        role="list"
        ><li v-for="(item, i) in block.items" :key="i">
          <GuideInline :text="item" /></li
      ></component>
      <p v-else><GuideInline :text="block.text" /></p>
    </template>
  </div>
</template>
<script setup>
import { computed } from 'vue'
import GuideInline from './GuideInline.vue'
import { guideImagePreview } from '@/utils/guideImage'
import { guideBlocks } from '../content'
const props = defineProps({
  body: { type: String, default: '' },
  adminPreview: Boolean,
})
const blocks = computed(() => guideBlocks(props.body))
</script>
<style scoped>
.guide-prose {
  color: var(--m-muted, #b8c2d0);
  line-height: 1.85;
  font-size: 16px;
  overflow-wrap: anywhere;
}
.guide-prose :deep(p) {
  white-space: pre-wrap;
  margin: 20px 0;
}
.guide-prose :deep(h2) {
  font-size: 25px;
  line-height: 1.4;
  letter-spacing: -0.035em;
  margin: 38px 0 16px;
  color: #f1f6ff;
  font-weight: 650;
  scroll-margin-top: 24px;
}
.guide-prose :deep(h3) {
  font-size: 19px;
  margin: 28px 0 12px;
  color: #e8f1ff;
  scroll-margin-top: 24px;
}
.guide-prose :deep(a) {
  color: #bbdeff;
  text-decoration: underline;
  text-underline-offset: 4px;
}
.guide-prose :deep(a:focus-visible) {
  outline: 2px solid #bbdeff;
  outline-offset: 4px;
}
.guide-prose :deep(strong) {
  font-weight: 650;
  color: #eef5ff;
}
.guide-prose :deep(ol) {
  list-style: decimal;
  padding-left: 26px;
}
.guide-prose :deep(ul) {
  list-style: disc;
  padding-left: 24px;
}
.guide-prose :deep(li) {
  padding-left: 7px;
  margin: 15px 0;
}
.guide-prose :deep(li::marker) {
  color: #a3cbe9;
  font-variant-numeric: tabular-nums;
}
.guide-prose :deep(pre) {
  overflow: auto;
  padding: 20px;
  border: 1px solid #b9d8f422;
  border-radius: 14px;
  background: #0d1117;
  font-size: 13px;
  line-height: 1.7;
}
.guide-prose :deep(code) {
  font-family: ui-monospace, monospace;
  font-size: 0.88em;
  background: #b9d8f40b;
  border-radius: 5px;
  padding: 2px 5px;
}
.guide-prose :deep(pre code) {
  background: none;
  padding: 0;
}
.guide-prose :deep(figure) {
  margin: 28px 0;
}
.guide-prose :deep(img) {
  display: block;
  max-width: 100%;
  height: auto;
  border-radius: 14px;
  border: 1px solid #b9d8f422;
}
.guide-prose :deep(figcaption) {
  font-size: 12px;
  margin-top: 10px;
  color: #8e9dab;
}
@media (max-width: 600px) {
  .guide-prose {
    font-size: 15px;
  }
  .guide-prose :deep(h2) {
    font-size: 22px;
  }
}
</style>
