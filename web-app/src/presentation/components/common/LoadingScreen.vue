<script setup>
// Màn hình chờ: chữ S của logo tự vẽ trong vòng sáng cam + tên sản phẩm + thanh chạy.
// Màu theo giao diện đang dùng (sáng / tối). fullscreen = phủ cả trang (lúc mở app);
// mặc định = chiếm vùng nội dung của trang / tab (đang tải dự án, danh sách...);
// compact = bản nhỏ trong hộp thoại hoặc một khối (chi tiết xung đột, bình luận...).
import { useI18n } from "vue-i18n";

defineProps({
  fullscreen: { type: Boolean, default: false },
  compact: { type: Boolean, default: false },
  text: { type: String, default: "" },
});
const { t } = useI18n();
</script>

<template>
  <div class="loading-screen" :class="{ 'is-fullscreen': fullscreen, 'is-compact': compact && !fullscreen }" role="status" aria-live="polite">
    <div class="ls-inner">
      <div class="ls-mark">
        <span class="ls-ring"></span>
        <span class="ls-ring ls-ring-2"></span>
        <svg class="ls-s" viewBox="0 0 60 100" aria-hidden="true">
          <path class="ls-s-track" d="M52 12 H21 Q10 12 10 23 V37 Q10 48 21 48 H39 Q50 48 50 59 V77 Q50 88 39 88 H6" />
          <path class="ls-s-body" d="M52 12 H21 Q10 12 10 23 V37 Q10 48 21 48 H39 Q50 48 50 59 V77 Q50 88 39 88 H6" />
          <path class="ls-s-shine" d="M35 6 H40 L34 18 H29 Z" />
        </svg>
      </div>
      <div v-if="fullscreen" class="ls-name">Req<b>S</b>entinel</div>
      <div v-if="fullscreen" class="ls-tag">Access-control checker</div>
      <div class="ls-bar"><i></i></div>
      <p class="ls-text">{{ text || t("common.loading") }}</p>
    </div>
  </div>
</template>

<style scoped>
.loading-screen {
  display: grid;
  place-items: center;
  min-height: 46vh;
  padding: 40px 16px;
  color: var(--text);
}
.loading-screen.is-fullscreen {
  position: fixed;
  inset: 0;
  z-index: 2000;
  min-height: 0;
  cursor: progress;
  background:
    radial-gradient(circle at 50% 45%, var(--accent-soft) 0, transparent 38%),
    linear-gradient(var(--line) 1px, transparent 1px) 0 0 / 40px 40px,
    linear-gradient(90deg, var(--line) 1px, transparent 1px) 0 0 / 40px 40px,
    var(--bg);
}
/* Kẻ ô mờ dần ra mép */
.loading-screen.is-fullscreen::before {
  content: "";
  position: absolute;
  inset: 0;
  background: radial-gradient(circle at 50% 45%, transparent 0, var(--bg) 70%);
  pointer-events: none;
}
.loading-screen.is-compact { min-height: 200px; padding: 24px 12px; }
.is-compact .ls-mark { width: 84px; height: 84px; margin-bottom: 2px; }
.is-compact .ls-s { width: 32px; height: 54px; }
.is-compact .ls-bar { width: 150px; margin-top: 8px; }
.is-compact .ls-text { font-size: 11px; }
.ls-inner { position: relative; display: flex; flex-direction: column; align-items: center; gap: 10px; }

.ls-mark {
  position: relative;
  display: grid;
  place-items: center;
  width: 132px;
  height: 132px;
  margin-bottom: 8px;
}
.is-fullscreen .ls-mark { width: 168px; height: 168px; }
.ls-ring {
  position: absolute;
  inset: 0;
  border: 2px solid var(--accent);
  border-radius: 50%;
  opacity: 0;
  animation: ls-pulse 2.2s ease-out infinite;
}
.ls-ring-2 { animation-delay: 1.1s; }
.ls-s { position: relative; width: 50px; height: 84px; transform: skewX(-8deg); filter: drop-shadow(0 6px 14px var(--accent-soft)); }
.is-fullscreen .ls-s { width: 66px; height: 110px; }
.ls-s path { fill: none; stroke-width: 18; stroke-linejoin: round; }
.ls-s-track { stroke: var(--accent-soft); }
.ls-s-body {
  stroke: var(--accent);
  stroke-dasharray: 190;
  stroke-dashoffset: 190;
  animation: ls-draw 1.8s cubic-bezier(.65, 0, .35, 1) infinite;
}
.ls-s-shine { fill: #ffa066 !important; stroke: none !important; animation: ls-blink 1.8s ease-in-out infinite; }

.ls-name {
  font-family: var(--font-display);
  font-size: 40px;
  line-height: 1;
  letter-spacing: 0.01em;
}
.ls-name b { color: var(--accent); font-weight: inherit; }
.ls-tag {
  margin-top: -2px;
  font-size: 11px;
  font-weight: 650;
  letter-spacing: 0.32em;
  text-transform: uppercase;
  color: var(--muted);
}
.ls-bar {
  position: relative;
  width: 220px;
  height: 4px;
  margin-top: 14px;
  overflow: hidden;
  background: var(--surface-3);
  border-radius: 4px;
}
.ls-bar i {
  position: absolute;
  inset: 0 auto 0 0;
  width: 38%;
  border-radius: 4px;
  background: linear-gradient(90deg, transparent, var(--accent) 30%, var(--accent) 70%, transparent);
  animation: ls-slide 1.2s ease-in-out infinite;
}
.ls-text { margin: 4px 0 0; font-size: 12px; font-weight: 600; letter-spacing: 0.14em; text-transform: uppercase; color: var(--muted); }

@keyframes ls-draw {
  0% { stroke-dashoffset: 190; }
  55% { stroke-dashoffset: 0; }
  100% { stroke-dashoffset: -190; }
}
@keyframes ls-pulse {
  0% { transform: scale(0.55); opacity: 0.55; }
  100% { transform: scale(1.15); opacity: 0; }
}
@keyframes ls-slide {
  0% { transform: translateX(-100%); }
  100% { transform: translateX(270%); }
}
@keyframes ls-blink {
  0%, 40% { opacity: 0; }
  60%, 100% { opacity: 1; }
}
@media (prefers-reduced-motion: reduce) {
  .ls-s-body, .ls-bar i, .ls-s-shine, .ls-ring { animation-duration: 5s; }
}
</style>
