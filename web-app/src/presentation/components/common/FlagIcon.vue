<script setup>
// Quốc kỳ cho ngôn ngữ giao diện (vẽ SVG, không dùng emoji vì Linux / Windows thường không hiện cờ emoji).
// vi = Việt Nam, en = Anh, ja = Nhật Bản.
defineProps({
  locale: { type: String, required: true },
  size: { type: Number, default: 20 }, // chiều rộng; cao = 2/3
});
let seq = 0;
const uid = `flag-${++seq}-${Math.random().toString(36).slice(2, 7)}`;
</script>

<template>
  <svg
    class="flag-icon"
    :width="size"
    :height="Math.round((size * 2) / 3)"
    :viewBox="locale === 'en' ? '0 0 60 40' : '0 0 30 20'"
    preserveAspectRatio="xMidYMid slice"
    aria-hidden="true"
  >
    <template v-if="locale === 'vi'">
      <rect width="30" height="20" fill="#DA251D" />
      <polygon points="15,4 16.38,8.1 20.71,8.15 17.23,10.73 18.53,14.85 15,12.35 11.47,14.85 12.77,10.73 9.29,8.15 13.62,8.1" fill="#FFCD00" />
    </template>
    <template v-else-if="locale === 'ja'">
      <rect width="30" height="20" fill="#fff" />
      <circle cx="15" cy="10" r="6" fill="#BC002D" />
    </template>
    <template v-else-if="locale === 'en'">
      <defs>
        <clipPath :id="`${uid}-t`"><path d="M30,20 h30 v20 z v20 h-30 z h-30 v-20 z v-20 h30 z" /></clipPath>
      </defs>
      <rect width="60" height="40" fill="#012169" />
      <path d="M0,0 L60,40 M60,0 L0,40" stroke="#fff" stroke-width="8" />
      <path d="M0,0 L60,40 M60,0 L0,40" :clip-path="`url(#${uid}-t)`" stroke="#C8102E" stroke-width="4" />
      <path d="M30,0 v40 M0,20 h60" stroke="#fff" stroke-width="12" />
      <path d="M30,0 v40 M0,20 h60" stroke="#C8102E" stroke-width="7" />
    </template>
  </svg>
</template>

<style scoped>
.flag-icon { flex-shrink: 0; display: inline-block; vertical-align: -2px; border-radius: 2px; box-shadow: 0 0 0 1px rgba(0, 0, 0, 0.12); }
</style>
