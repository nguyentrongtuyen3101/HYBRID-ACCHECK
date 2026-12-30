<script setup>
import { computed } from "vue";

const props = defineProps({
  entries: { type: Array, required: true }, // [[label, value, { badge?, color? }?], ...]: badge = nhãn màu, color = màu thanh
  emptyText: { type: String, default: "No data." },
});
const max = computed(() => Math.max(1, ...props.entries.map(([, v]) => v)));
</script>

<template>
  <div class="stack">
    <div v-if="!entries.length" class="muted">{{ emptyText }}</div>
    <div v-for="[label, value, look] in entries" :key="label" class="bar-row">
      <span v-if="look?.badge"><span class="badge" :class="look.badge">{{ label }}</span></span>
      <span v-else>{{ label }}</span>
      <div class="bar-track"><div class="bar-fill" :style="{ width: `${(value / max) * 100}%`, background: look?.color }"></div></div>
      <span class="muted">{{ value }}</span>
    </div>
  </div>
</template>
