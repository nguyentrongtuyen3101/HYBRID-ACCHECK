<script setup>
// Tab con "Task": mọi issue trong project Jira của dự án, trừ issue đã gắn với xung đột (xem ở tab con "Xung đột").
// Đọc thẳng từ Jira bằng tài khoản của người dùng nên luôn khớp với Jira, không lưu bản sao.
import { computed, onMounted, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useContainer } from "../../../application/container.js";
import { jiraStatusBadge } from "../../../domain/conflicts.js";
import { can, Permission } from "../../../domain/roles.js";
import { useErrorText, useFormat } from "../../composables/i18n.js";
import CustomSelect from "../common/CustomSelect.vue";
import JiraIssueDialog from "../project/JiraIssueDialog.vue";

const props = defineProps({
  projectId: { type: String, required: true },
  role: { type: String, required: true },
  jiraProjectKey: { type: String, default: "" },
  version: { type: Number, default: 0 }, // tăng = tải lại (vd vừa sửa issue)
});
const emit = defineEmits(["open"]);
const { t } = useI18n();
const { api, jira } = useContainer();
const errorText = useErrorText();
const { ago } = useFormat();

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
const shown = computed(() => {
  const s = q.value.trim().toLowerCase();
  return (items.value || []).filter(
    (i) =>
      !i.conflict_id &&
      (!status.value || (status.value === "done") === (i.status_category === "done")) &&
      (!s || i.key.toLowerCase().includes(s) || i.summary.toLowerCase().includes(s))
  );
});

function personName(p) {
  if (!p) return "—";
  if (p.user_name && p.name && p.user_name !== p.name) return t("jiraView.personBoth", { name: p.user_name, jira: p.name });
  return p.user_name || p.name;
}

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
    <div v-else-if="items === null" class="empty">{{ t("common.loading") }}</div>
    <div v-else-if="!shown.length" class="empty">{{ t("jiraTasks.empty") }}</div>
    <table v-else class="table">
      <thead>
        <tr>
          <th>{{ t("jiraTasks.key") }}</th>
          <th>{{ t("jiraDialog.summary") }}</th>
          <th>{{ t("conflicts.status") }}</th>
          <th>{{ t("jiraDialog.assignee") }}</th>
          <th>{{ t("jiraDialog.priority") }}</th>
          <th>{{ t("jiraDialog.dueDate") }}</th>
          <th>{{ t("conflicts.updated") }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="i in shown" :key="i.key" class="clickable" @click="emit('open', i.key)">
          <td class="nowrap">
            <strong>{{ i.key }}</strong>
            <div class="muted">{{ i.issue_type }}<span v-if="i.parent_key"> · ↑ {{ i.parent_key }}</span></div>
          </td>
          <td class="col-content">{{ i.summary }}</td>
          <td><span class="badge" :class="jiraStatusBadge(i.status, i.status_category)">{{ i.status }}</span></td>
          <td class="muted">{{ personName(i.assignee) }}</td>
          <td class="muted">{{ i.priority || "—" }}</td>
          <td class="muted">{{ i.due_date || "—" }}</td>
          <td class="muted">{{ ago(i.updated) }}</td>
        </tr>
      </tbody>
    </table>
    <JiraIssueDialog v-if="creating" :project-id="projectId" mode="task" @close="creating = false" @done="created" />
  </div>
</template>
