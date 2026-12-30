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
// Lần mở app đầu tiên khi đã đăng nhập: hiện màn hình chờ tới khi tải xong hồ sơ (ngôn ngữ, theme) để không nháy giao diện
const booting = ref(session.isLoggedIn());
// Xem thử màn hình chờ: thêm ?loading-preview vào URL, bấm vào màn hình để đóng
const loadingPreview = ref(new URLSearchParams(window.location.search).has("loading-preview"));

// Đăng nhập → đồng bộ profile (ngôn ngữ, theme) + mở kết nối thông báo realtime; đăng xuất → đóng
watch(
  () => session.state.token,
  async (token) => {
    if (token && session.isLoggedIn()) {
      notifications.start(token);
      try {
        await session.refresh();
        preferences.attachUser(session.user.value, (patch) => session.updateProfile(patch));
      } finally {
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
