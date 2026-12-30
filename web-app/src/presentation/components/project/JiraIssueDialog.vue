<script setup>
// Hộp thoại tạo issue Jira: mode "push" (tạo issue mới rồi gắn với conflict), "subtask" (subtask dưới issue Jira
// đã gắn với conflict) hoặc "task" (task riêng của dự án, không gắn conflict; có parentKey = tạo subtask của nó).
// Mô tả soạn có định dạng như Jira (ADF). Lựa chọn (loại issue, độ ưu tiên, người nhận) đọc từ Jira bằng tài khoản
// Jira của chính người đang dùng; trường mà project Jira không có (vd ước lượng) được máy chủ bỏ qua.
import { computed, onMounted, reactive, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useContainer } from "../../../application/container.js";
import { useErrorText } from "../../composables/i18n.js";
import { showToast } from "../../composables/ui.js";
import CustomSelect from "../common/CustomSelect.vue";
import AdfEditor from "../jira/AdfEditor.vue";
import { jiraPriorityBadge } from "../../../domain/conflicts.js";
import { adfEmpty, textToAdf } from "../../../domain/adf.js";
import LoadingScreen from "../common/LoadingScreen.vue";

const props = defineProps({
  projectId: { type: String, required: true },
  issueId: { type: String, default: "" },
  mode: { type: String, default: "push" }, // "push" | "subtask" | "task"
  parentKey: { type: String, default: "" },
});
const emit = defineEmits(["close", "done"]);
const { t } = useI18n();
const { api, session } = useContainer();
const me = computed(() => session.user.value?.id || "");
const errorText = useErrorText();

const form = ref(null);
const error = ref("");
const busy = ref(false);
const v = reactive({
  issue_type_id: "",
  parent_key: "",
  summary: "",
  priority_id: "",
  assignee_id: "",
  start_date: "",
  due_date: "",
  estimate: "",
});

// ADF mô tả; descKey đổi = dựng lại trình soạn với nội dung mới
const description = ref(null);
const descInitial = ref(null);
const descKey = ref(0);
const isSubtask = computed(() => props.mode === "subtask");
const isTask = computed(() => props.mode === "task");
// Tạo subtask của task riêng: cố định cha, chỉ cho chọn loại subtask
const fixedParent = computed(() => (isTask.value ? props.parentKey : ""));
const typeOptions = computed(() =>
  (form.value?.issue_types || []).filter((x) => !fixedParent.value || x.subtask).map((x) => ({ value: x.id, label: x.name, issueType: { name: x.name, subtask: x.subtask } }))
);
const chosenType = computed(() => form.value?.issue_types.find((x) => x.id === v.issue_type_id));
const needsParent = computed(() => !isSubtask.value && !fixedParent.value && !!chosenType.value?.subtask);
const title = computed(() => {
  if (isSubtask.value || fixedParent.value) return t("jiraDialog.subtaskTitle", { key: props.parentKey });
  if (isTask.value) return t("jiraDialog.taskTitle", { key: form.value?.project_key || "" });
  return t("jiraDialog.pushTitle", { key: form.value?.project_key || "" });
});
const priorityOptions = computed(() => [
  { value: "", label: t("jiraDialog.defaultPriority") },
  ...(form.value?.priorities || []).map((p) => ({ value: p.id, label: p.name, badge: jiraPriorityBadge(p.name) })),
]);
const assigneeOptions = computed(() => [
  { value: "", label: t("jiraDialog.noAssignee") },
  ...(form.value?.assignees || []).map((a) => ({
    value: a.user_id,
    label: a.name,
    avatar: { full_name: a.name, avatar_url: a.avatar_url || "" },
  })),
]);
const canAssignMe = computed(() => me.value && v.assignee_id !== me.value && (form.value?.assignees || []).some((a) => a.user_id === me.value));
const valid = computed(
  () =>
    v.summary.trim() &&
    (!fixedParent.value || v.issue_type_id) &&
    (!needsParent.value || /^[A-Z][A-Z0-9_]+-\d+$/.test(v.parent_key.trim().toUpperCase())) &&
    (!v.start_date || !v.due_date || v.due_date >= v.start_date)
);

onMounted(async () => {
  try {
    const f = isTask.value ? await api.jira.projectForm(props.projectId) : await api.jira.form(props.projectId, props.issueId);
    form.value = f;
    v.issue_type_id = f.issue_type_id;
    v.assignee_id = f.assignee_id;
    if (fixedParent.value) v.issue_type_id = f.issue_types.find((x) => x.subtask)?.id || "";
    // Task riêng: mặc định loại "Task" (máy chủ gợi ý loại cho xung đột, thường là Bug)
    else if (isTask.value) v.issue_type_id = f.issue_types.find((x) => !x.subtask && /^task$/i.test(x.name))?.id || f.issue_type_id;
    if (props.mode === "push") {
      v.summary = f.summary;
      descInitial.value = f.description ? textToAdf(f.description) : null;
      description.value = descInitial.value;
      descKey.value++;
    }
  } catch (e) {
    error.value = errorText(e);
  }
});

async function submit() {
  if (!valid.value || busy.value) return;
  busy.value = true;
  const body = { ...v, summary: v.summary.trim(), parent_key: v.parent_key.trim().toUpperCase() };
  if (description.value && !adfEmpty(description.value)) body.description_adf = description.value;
  try {
    if (isTask.value) {
      if (fixedParent.value) body.parent_key = fixedParent.value;
      else if (!needsParent.value) body.parent_key = "";
      const ref = await api.jira.createTask(props.projectId, body);
      showToast(t(fixedParent.value ? "jiraDialog.subtaskCreated" : "jiraDialog.taskCreated", { key: ref.key }), "success");
      emit("done", ref);
    } else if (isSubtask.value) {
      delete body.issue_type_id;
      delete body.parent_key;
      const ref = await api.jira.createSubtask(props.projectId, props.issueId, body);
      showToast(t("jiraDialog.subtaskCreated", { key: ref.key }), "success");
      emit("done", ref);
    } else {
      if (!needsParent.value) body.parent_key = "";
      const iss = await api.jira.push(props.projectId, props.issueId, "", body);
      showToast(t("jira.pushed", { key: iss.jira_issue_key }), "success");
      emit("done", iss);
    }
  } catch (e) {
    showToast(errorText(e), "error", 6000);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <Teleport to="body">
    <div class="modal-backdrop" role="dialog" aria-modal="true" @click.self="emit('close')">
      <form class="modal modal-wide" @submit.prevent="submit">
        <h3>{{ title }}</h3>
        <div v-if="error" class="alert alert-error">{{ error }}</div>
        <LoadingScreen v-else-if="!form" compact />
        <div v-else class="stack">
          <p v-if="fixedParent && !typeOptions.length" class="alert alert-error">{{ t("jiraDialog.noSubtaskType") }}</p>
          <div v-if="!isSubtask && (!fixedParent || typeOptions.length > 1)" class="form-grid">
            <div>
              <label class="label">{{ t("jiraDialog.issueType") }}</label>
              <CustomSelect v-model="v.issue_type_id" :options="typeOptions" :aria-label="t('jiraDialog.issueType')" />
            </div>
            <div v-if="needsParent">
              <label class="label" for="jd-parent">{{ t("jiraDialog.parent") }}</label>
              <input id="jd-parent" v-model="v.parent_key" class="field" :placeholder="`${form.project_key}-12`" />
            </div>
          </div>
          <div>
            <label class="label" for="jd-summary">{{ t("jiraDialog.summary") }}</label>
            <input id="jd-summary" v-model="v.summary" class="field" maxlength="255" required />
          </div>
          <div>
            <span class="label">{{ t("jiraDialog.description") }}</span>
            <AdfEditor :key="descKey" :initial="descInitial" :label="t('jiraDialog.description')" min-height="140px" @update="description = $event" />
          </div>
          <div class="form-grid">
            <div>
              <label class="label">{{ t("jiraDialog.priority") }}</label>
              <CustomSelect v-model="v.priority_id" :options="priorityOptions" :aria-label="t('jiraDialog.priority')" />
            </div>
            <div>
              <div class="row-between">
                <label class="label">{{ t("jiraDialog.assignee") }}</label>
                <button v-if="canAssignMe" type="button" class="link-btn jd-me" @click="v.assignee_id = me">{{ t("jiraView.assignToMe") }}</button>
              </div>
              <CustomSelect v-model="v.assignee_id" :options="assigneeOptions" :aria-label="t('jiraDialog.assignee')" />
            </div>
          </div>
          <div class="form-grid">
            <div>
              <label class="label" for="jd-start">{{ t("jiraDialog.startDate") }}</label>
              <input id="jd-start" v-model="v.start_date" type="date" class="field" />
            </div>
            <div>
              <label class="label" for="jd-due">{{ t("jiraDialog.dueDate") }}</label>
              <input id="jd-due" v-model="v.due_date" type="date" class="field" :min="v.start_date || undefined" />
            </div>
            <div>
              <label class="label" for="jd-est">{{ t("jiraDialog.estimate") }}</label>
              <input id="jd-est" v-model="v.estimate" class="field" :placeholder="t('jiraDialog.estimatePlaceholder')" />
            </div>
          </div>
          <p class="muted">{{ t("jiraDialog.hint") }}</p>
        </div>
        <div class="modal-actions">
          <button type="button" class="btn btn-secondary" @click="emit('close')">{{ t("common.cancel") }}</button>
          <button type="submit" class="btn btn-primary" :disabled="!form || !valid || busy">
            {{ isSubtask || fixedParent ? t("jiraDialog.createSubtask") : t("jiraDialog.create") }}
          </button>
        </div>
      </form>
    </div>
  </Teleport>
</template>

<style scoped>
.jd-me { font-size: 12.5px; margin-bottom: 6px; }
</style>
