<script setup>
import { onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { useContainer } from "./application/container.js";
import { closeConfirm, confirmState } from "./presentation/composables/ui.js";
import AppHeader from "./presentation/components/common/AppHeader.vue";
import ConfirmModal from "./presentation/components/common/ConfirmModal.vue";
import LoadingScreen from "./presentation/components/common/LoadingScreen.vue";
import NetworkStatus from "./presentation/components/common/NetworkStatus.vue";
import ToastContainer from "./presentation/components/common/ToastContainer.vue";

const route = useRoute();
const { session, notifications, preferences } = useContainer();
// Màn hình chờ toàn trang: lúc mở app khi đã đăng nhập và ngay sau khi đăng nhập — tới khi tải xong hồ sơ
// (ngôn ngữ, theme) để không nháy giao diện. Hiện tối thiểu một chút để không chớp tắt.
const booting = ref(session.isLoggedIn());
const BOOT_MIN_MS = 700;
// Xem thử màn hình chờ: thêm ?loading-preview vào URL, bấm vào màn hình để đóng
const loadingPreview = ref(new URLSearchParams(window.location.search).has("loading-preview"));

// Đăng nhập → đồng bộ profile (ngôn ngữ, theme) + mở kết nối thông báo realtime; đăng xuất → đóng
watch(
  () => session.state.token,
  async (token, old) => {
    if (token && session.isLoggedIn()) {
      const fresh = !old; // mở app hoặc vừa đăng nhập (không phải làm mới token)
      if (fresh) booting.value = true;
      const started = Date.now();
      notifications.start(token);
      try {
        await session.refresh();
        preferences.attachUser(session.user.value, (patch) => session.updateProfile(patch));
      } finally {
        if (fresh) await new Promise((r) => setTimeout(r, Math.max(0, BOOT_MIN_MS - (Date.now() - started))));
        booting.value = false;
      }
    } else {
      booting.value = false;
      notifications.stop();
      preferences.detachUser();
    }
  },
  { immediate: true }
);

function onKeydown(e) {
  if (e.key === "Escape" && confirmState.open) closeConfirm(false);
}
onMounted(() => document.addEventListener("keydown", onKeydown));
onBeforeUnmount(() => {
  document.removeEventListener("keydown", onKeydown);
  notifications.stop();
});
</script>

<template>
  <RouterView v-if="route.meta.public" :key="route.fullPath" />
  <template v-else>
    <AppHeader />
    <div class="container">
      <RouterView :key="route.path" />
    </div>
  </template>
  <Transition name="boot-fade">
    <LoadingScreen v-if="booting || loadingPreview" fullscreen @click="loadingPreview = false" />
  </Transition>
  <NetworkStatus />
  <ToastContainer />
  <ConfirmModal />
</template>

<style>
.boot-fade-leave-active { transition: opacity 0.25s ease; }
.boot-fade-leave-to { opacity: 0; }
</style>
