<script setup>
// Tab con "Task": mọi issue trong project Jira của dự án, trừ issue đã gắn với xung đột (xem ở tab con "Xung đột").
// Đọc thẳng từ Jira bằng tài khoản của người dùng nên luôn khớp với Jira, không lưu bản sao.
// Như Jira: danh sách chỉ có task cấp trên, subtask nằm trong task cha (mở task để xem / sửa subtask).
import { computed, onMounted, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useContainer } from "../../../application/container.js";
import { can, Permission } from "../../../domain/roles.js";
import { useErrorText } from "../../composables/i18n.js";
import CustomSelect from "../common/CustomSelect.vue";
import JiraIssueDialog from "../project/JiraIssueDialog.vue";
import JiraIssueTable from "./JiraIssueTable.vue";
import LoadingScreen from "../common/LoadingScreen.vue";

const props = defineProps({
  projectId: { type: String, required: true },
  role: { type: String, required: true },
  jiraProjectKey: { type: String, default: "" },
  version: { type: Number, default: 0 }, // tăng = tải lại (vd vừa sửa issue)
  members: { type: Array, default: () => [] }, // để hiện avatar người nhận
});
const emit = defineEmits(["open"]);
const { t } = useI18n();
const { api, jira } = useContainer();
const errorText = useErrorText();

const items = ref(null);
const error = ref("");
const q = ref("");
const status = ref("active");
const creating = ref(false);
const canTriage = computed(() => can(props.role, Permission.Triage));
const ready = computed(() => jira.state.connected && !!props.jiraProjectKey);

const statusOptions = computed(() => [
  { value: "active", label: t("jiraTasks.filterActive") },
  { value: "done", label: t("jiraTasks.filterDone") },
  { value: "", label: t("jiraTasks.filterAll") },
]);
// Subtask theo task cha: để đếm và để tìm theo subtask (gõ mã / tên subtask thì hiện task cha của nó).
// Chỉ subtask thật mới gom vào cha; task thuộc epic cũng có parent_key nhưng vẫn là một dòng như trên Jira.
const isSub = (i) => (i.subtask ?? true) && !!i.parent_key;
const childrenOf = computed(() => {
  const m = {};
  for (const i of items.value || []) if (isSub(i)) (m[i.parent_key] ||= []).push(i);
  return m;
});
const subtaskCount = computed(() => Object.fromEntries(Object.entries(childrenOf.value).map(([k, v]) => [k, v.length])));
const matches = (i, s) => i.key.toLowerCase().includes(s) || i.summary.toLowerCase().includes(s);
const shown = computed(() => {
  const s = q.value.trim().toLowerCase();
  return (items.value || []).filter(
    (i) =>
      !isSub(i) &&
      (!status.value || (status.value === "done") === (i.status_category === "done")) &&
      (!s || matches(i, s) || (childrenOf.value[i.key] || []).some((c) => matches(c, s)))
  );
});

async function load() {
  if (!ready.value) return;
  error.value = "";
  try {
    items.value = (await api.jira.issues(props.projectId)).items;
  } catch (e) {
    error.value = errorText(e);
  }
}
function created(ref) {
  creating.value = false;
  load();
  emit("open", ref.key);
}

watch(() => [props.version, ready.value], load);
onMounted(load);
</script>

<template>
  <div>
    <div class="row-between mb-3">
      <p class="muted">{{ t("jiraTasks.hint") }}</p>
      <div v-if="ready" class="toolbar">
        <input v-model="q" class="field" :placeholder="t('jiraTasks.search')" :aria-label="t('jiraTasks.search')" style="max-width: 220px" />
        <CustomSelect v-model="status" :options="statusOptions" :aria-label="t('conflicts.status')" />
        <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t("jiraTasks.refresh") }}</button>
        <button v-if="canTriage" type="button" class="btn btn-primary btn-sm" @click="creating = true">{{ t("jiraTasks.create") }}</button>
      </div>
    </div>
    <div v-if="!jira.state.connected" class="empty">{{ t("jira.connectFirst") }}</div>
    <div v-else-if="!jiraProjectKey" class="empty">{{ t("jira.needProject") }}</div>
    <div v-else-if="error" class="alert alert-error">{{ error }}</div>
    <LoadingScreen v-else-if="items === null" />
    <div v-else-if="!shown.length" class="empty">{{ t("jiraTasks.empty") }}</div>
    <JiraIssueTable
      v-else
      :key="projectId"
      :project-id="projectId"
      :role="role"
      :items="shown"
      :members="members"
      :subtask-count="subtaskCount"
      @open="(k) => emit('open', k)"
    />
    <JiraIssueDialog v-if="creating" :project-id="projectId" mode="task" @close="creating = false" @done="created" />
  </div>
</template>
