<script setup>
// Nút "Kết nối Jira" trong trang project: mỗi thành viên tự kết nối tài khoản Jira của mình, để thao tác của họ
// (đổi trạng thái, giao việc, bình luận) hiện trên Jira đúng tên họ.
import { onMounted, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useRoute } from "vue-router";
import { useContainer } from "../../../application/container.js";
import { useErrorText } from "../../composables/i18n.js";
import { showConfirm, showToast } from "../../composables/ui.js";

const { t } = useI18n();
const route = useRoute();
const { jira, session } = useContainer();
const errorText = useErrorText();
const busy = ref(false);
const s = jira.state;

onMounted(async () => {
  if (s.loaded) return;
  try {
    await jira.refresh();
  } catch {
    /* lỗi mạng: không hiện nút */
  }
});

async function connect() {
  busy.value = true;
  try {
    await jira.start(route.fullPath);
  } catch (e) {
    showToast(errorText(e), "error");
    busy.value = false;
  }
}

async function disconnect() {
  if (!(await showConfirm(t("jira.disconnectConfirm"), t("jira.disconnectTitle")))) return;
  busy.value = true;
  try {
    await jira.disconnect();
    showToast(t("jira.disconnected"), "success");
  } catch (e) {
    showToast(errorText(e), "error");
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <template v-if="s.configured">
    <span v-if="s.connected" class="row" style="gap: 6px">
      <span class="badge b-ok" :title="s.site_url">{{ t("jira.connectedAs", { name: s.display_name || "Jira" }) }}</span>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="disconnect">{{ t("jira.disconnect") }}</button>
    </span>
    <button
      v-else
      type="button"
      class="btn btn-primary btn-sm"
      :disabled="busy"
      :title="t('jira.connectHint', { email: session.user.value?.email || '' })"
      @click="connect"
    >
      {{ t("jira.connect") }}
    </button>
  </template>
</template>
