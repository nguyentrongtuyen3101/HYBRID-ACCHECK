<script setup>
// Ảnh đại diện: ảnh tự tải lên hoặc ảnh Google (avatar_url); không có ảnh / ảnh lỗi thì hiện chữ cái đầu tên.
import { computed, ref, watch } from "vue";
import { initialsOf } from "../../../domain/format.js";

const props = defineProps({
  user: { type: Object, default: null }, // { avatar_url, full_name, email }
  size: { type: Number, default: 34 },
  round: { type: Boolean, default: false }, // tròn như avatar Jira
});
const failed = ref(false);
const src = computed(() => props.user?.avatar_url || "");
watch(src, () => (failed.value = false));
const style = computed(() => ({
  width: `${props.size}px`,
  height: `${props.size}px`,
  fontSize: `${Math.max(10, Math.round(props.size * 0.4))}px`,
}));
</script>

<template>
  <span class="user-avatar" :class="{ round }" :style="style" :title="user?.full_name || user?.email || ''">
    <img v-if="src && !failed" :src="src" alt="" referrerpolicy="no-referrer" loading="lazy" @error="failed = true" />
    <template v-else>{{ initialsOf(user) }}</template>
  </span>
</template>

<style scoped>
.user-avatar {
  flex: none;
  display: inline-grid;
  place-items: center;
  overflow: hidden;
  background: var(--accent);
  color: var(--accent-ink);
  font-family: var(--font-display);
  line-height: 1;
  border-radius: var(--radius-sm);
}
.user-avatar.round { border-radius: 50%; }
.user-avatar img { width: 100%; height: 100%; object-fit: cover; display: block; }
</style>
