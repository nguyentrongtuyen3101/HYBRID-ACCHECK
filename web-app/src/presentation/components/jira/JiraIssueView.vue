<script setup>
// Mở một issue Jira của dự án để xem và sửa như trên Jira: chuyển trạng thái, sửa tiêu đề / độ ưu tiên / người
// xử lý / ngày / ước lượng, sửa mô tả có định dạng, tạo subtask, bình luận. Mọi thao tác đi thẳng sang Jira bằng
// tài khoản Jira của chính người đang dùng; issue gắn với xung đột thì xung đột được đồng bộ ngay sau đó.
import { computed, onMounted, reactive, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useContainer } from "../../../application/container.js";
import { adfEmpty } from "../../../domain/adf.js";
import { jiraStatusBadge } from "../../../domain/conflicts.js";
import { can, Permission } from "../../../domain/roles.js";
import { useErrorText, useFormat } from "../../composables/i18n.js";
import { showToast } from "../../composables/ui.js";
import CustomSelect from "../common/CustomSelect.vue";
import JiraIssueDialog from "../project/JiraIssueDialog.vue";
import AdfEditor from "./AdfEditor.vue";
import AdfView from "./AdfView.vue";

const props = defineProps({
  projectId: { type: String, required: true },
  issueKey: { type: String, required: true },
  role: { type: String, required: true },
});
const emit = defineEmits(["close", "changed", "open-conflict"]);
const { t } = useI18n();
const { api } = useContainer();
const errorText = useErrorText();
const { dateTime, ago } = useFormat();

const key = ref(props.issueKey); // đổi khi bấm sang issue cha / subtask
const history = ref([]);
const detail = ref(null);
const error = ref("");
const busy = ref(false);
const comments = ref(null);
const transitions = ref([]);
const assignees = ref([]);
const canTriage = computed(() => can(props.role, Permission.Triage));
const canComment = computed(() => can(props.role, Permission.Comment));

// ---------- Tải ----------
async function load() {
  error.value = "";
  try {
    const d = await api.jira.issueDetail(props.projectId, key.value);
    setDetail(d);
    loadComments();
    if (canTriage.value) loadTransitions();
  } catch (e) {
    error.value = errorText(e);
  }
}
async function loadComments() {
  try {
    comments.value = (await api.jira.comments(props.projectId, key.value)).items;
  } catch {
    comments.value = [];
  }
}
async function loadTransitions() {
  try {
    transitions.value = (await api.jira.transitions(props.projectId, key.value)).items;
  } catch {
    transitions.value = [];
  }
}
async function loadAssignees() {
  if (!canTriage.value) return;
  try {
    assignees.value = (await api.jira.projectForm(props.projectId)).assignees;
  } catch {
    assignees.value = [];
  }
}

// ---------- Trường ----------
const f = reactive({ summary: "", priority_id: "", assignee_id: "", start_date: "", due_date: "", estimate: "" });
const base = ref({}); // giá trị đang có trên Jira (reactive để nút Lưu ẩn ngay sau khi lưu)
function assigneeValue(p) {
  if (!p) return "";
  return p.user_id || `jira:${p.account_id}`; // người trên Jira chưa kết nối ReqSentinel: chỉ hiển thị
}
function setDetail(d) {
  detail.value = d;
  base.value = {
    summary: d.summary,
    priority_id: d.priority?.id || "",
    assignee_id: assigneeValue(d.assignee),
    start_date: d.start_date || "",
    due_date: d.due_date || "",
    estimate: d.original_estimate || "",
  };
  Object.assign(f, base.value);
}
const ed = computed(() => detail.value?.editable || {});
const changes = computed(() => {
  const out = {};
  for (const k of Object.keys(base.value)) {
    const v = typeof f[k] === "string" ? f[k].trim() : f[k];
    if (v !== base.value[k]) out[k] = v;
  }
  return out;
});
const dirty = computed(() => Object.keys(changes.value).length > 0);
const validFields = computed(
  () => f.summary.trim() && (!f.start_date || !f.due_date || f.due_date >= f.start_date)
);

/** Tên hiển thị: tên trên ReqSentinel, kèm tên trên Jira khi khác (vd tài khoản Jira tên "Req Sentinel"). */
function personName(p) {
  if (!p) return "";
  if (p.user_name && p.name && p.user_name !== p.name) return t("jiraView.personBoth", { name: p.user_name, jira: p.name });
  return p.user_name || p.name;
}
const priorityOptions = computed(() => {
  const list = (detail.value?.priorities || []).map((p) => ({ value: p.id, label: p.name }));
  if (detail.value?.priority && !list.some((o) => o.value === detail.value.priority.id)) {
    list.unshift({ value: detail.value.priority.id, label: detail.value.priority.name });
  }
  return [{ value: "", label: t("jiraDialog.defaultPriority") }, ...list];
});
const assigneeOptions = computed(() => {
  const list = [{ value: "", label: t("jiraDialog.noAssignee") }, ...assignees.value.map((a) => ({ value: a.user_id, label: a.name }))];
  const cur = detail.value?.assignee;
  if (cur && !list.some((o) => o.value === assigneeValue(cur))) list.push({ value: assigneeValue(cur), label: personName(cur) });
  return list;
});
const transitionOptions = computed(() => [
  { value: "", label: detail.value?.status || "", badge: jiraStatusBadge(detail.value?.status, detail.value?.status_category) },
  ...transitions.value
    .filter((x) => x.to !== detail.value?.status)
    .map((x) => ({ value: x.id, label: x.name === x.to ? x.to : `${x.name} → ${x.to}`, badge: jiraStatusBadge(x.to, x.status_category) })),
]);

async function run(fn, message) {
  busy.value = true;
  try {
    const d = await fn();
    if (d) setDetail(d);
    if (message) showToast(message, "success");
    emit("changed");
    return true;
  } catch (e) {
    showToast(errorText(e), "error", 6000);
    return false;
  } finally {
    busy.value = false;
  }
}

async function saveFields() {
  if (!dirty.value || !validFields.value) return;
  const body = { ...changes.value };
  if (typeof body.assignee_id === "string" && body.assignee_id.startsWith("jira:")) delete body.assignee_id;
  if (!Object.keys(body).length) return;
  if (await run(() => api.jira.editIssue(props.projectId, key.value, body), t("jiraView.saved"))) loadTransitions();
}
const resetFields = () => Object.assign(f, base.value);

async function transition(id) {
  if (!id) return;
  if (await run(() => api.jira.transition(props.projectId, key.value, id), t("jiraView.moved"))) loadTransitions();
}

// ---------- Mô tả ----------
const editingDesc = ref(false);
const descDraft = ref(null);
function editDesc() {
  descDraft.value = detail.value.description;
  editingDesc.value = true;
}
async function saveDesc() {
  const doc = descDraft.value && !adfEmpty(descDraft.value) ? descDraft.value : { type: "doc", version: 1, content: [] };
  if (await run(() => api.jira.editIssue(props.projectId, key.value, { description: doc }), t("jiraView.saved"))) {
    editingDesc.value = false;
  }
}

// ---------- Bình luận ----------
const commentDoc = ref(null);
const commentKey = ref(0);
async function sendComment() {
  if (!commentDoc.value || adfEmpty(commentDoc.value) || busy.value) return;
  busy.value = true;
  try {
    await api.jira.addComment(props.projectId, key.value, commentDoc.value);
    commentDoc.value = null;
    commentKey.value++;
    showToast(t("jiraView.commented"), "success");
    await loadComments();
    emit("changed");
  } catch (e) {
    showToast(errorText(e), "error", 6000);
  } finally {
    busy.value = false;
  }
}

// ---------- Điều hướng cha / subtask ----------
function go(k) {
  history.value.push(key.value);
  key.value = k;
  reset();
}
function back() {
  key.value = history.value.pop();
  reset();
}
function reset() {
  detail.value = null;
  comments.value = null;
  transitions.value = [];
  editingDesc.value = false;
  commentDoc.value = null;
  commentKey.value++;
  load();
}

const subtaskDialog = ref(false);
async function subtaskDone() {
  subtaskDialog.value = false;
  await load();
  emit("changed");
}

onMounted(() => {
  load();
  loadAssignees();
});
</script>

<template>
  <Teleport to="body">
    <div class="modal-backdrop" role="dialog" aria-modal="true" @click.self="emit('close')">
      <div class="modal modal-wide jira-view">
        <div class="row-between mb-3">
          <div class="row">
            <button v-if="history.length" type="button" class="btn btn-secondary btn-sm" @click="back">← {{ history[history.length - 1] }}</button>
            <span v-if="detail" class="muted">{{ detail.issue_type }}</span>
            <a v-if="detail" :href="detail.url" target="_blank" rel="noopener" :title="t('jiraView.openInJira')"><strong>{{ key }}</strong> ↗</a>
            <strong v-else>{{ key }}</strong>
          </div>
          <button type="button" class="btn btn-secondary btn-sm" @click="emit('close')">{{ t("common.close") }}</button>
        </div>
        <div v-if="error" class="alert alert-error">{{ error }}</div>
        <div v-else-if="!detail" class="empty">{{ t("common.loading") }}</div>
        <template v-else>
          <div class="row mb-3">
            <CustomSelect
              v-if="canTriage && transitions.length"
              model-value=""
              :options="transitionOptions"
              :disabled="busy"
              :aria-label="t('jiraView.status')"
              class="jira-status-select"
              @update:model-value="transition"
            />
            <span v-else class="badge" :class="jiraStatusBadge(detail.status, detail.status_category)">{{ detail.status }}</span>
            <span v-if="detail.conflict_id" class="badge b-condition">{{ t("jiraView.linkedConflict") }}</span>
            <button v-if="detail.conflict_id" type="button" class="link-btn" @click="emit('open-conflict', detail.conflict_id)">
              {{ t("jiraView.openConflict") }}
            </button>
          </div>
          <p v-if="detail.parent" class="muted">
            {{ t("jiraView.parent") }}
            <button type="button" class="link-btn" @click="go(detail.parent.key)">{{ detail.parent.key }}</button>
            {{ detail.parent.summary }}
          </p>

          <form class="stack" @submit.prevent="saveFields">
            <div>
              <label class="label" for="jv-summary">{{ t("jiraDialog.summary") }}</label>
              <input id="jv-summary" v-model="f.summary" class="field jira-summary" maxlength="255" :disabled="!ed.summary || busy" />
            </div>
            <div class="form-grid">
              <div>
                <span class="label">{{ t("jiraDialog.assignee") }}</span>
                <CustomSelect v-model="f.assignee_id" :options="assigneeOptions" :disabled="!ed.assignee || busy" :aria-label="t('jiraDialog.assignee')" />
              </div>
              <div>
                <span class="label">{{ t("jiraDialog.priority") }}</span>
                <CustomSelect v-model="f.priority_id" :options="priorityOptions" :disabled="!ed.priority || busy" :aria-label="t('jiraDialog.priority')" />
              </div>
            </div>
            <div class="form-grid">
              <div>
                <label class="label" for="jv-start">{{ t("jiraDialog.startDate") }}</label>
                <input id="jv-start" v-model="f.start_date" type="date" class="field" :disabled="!ed.start_date || busy" />
              </div>
              <div>
                <label class="label" for="jv-due">{{ t("jiraDialog.dueDate") }}</label>
                <input id="jv-due" v-model="f.due_date" type="date" class="field" :min="f.start_date || undefined" :disabled="!ed.due_date || busy" />
              </div>
              <div>
                <label class="label" for="jv-est">{{ t("jiraDialog.estimate") }}</label>
                <input id="jv-est" v-model="f.estimate" class="field" :placeholder="t('jiraDialog.estimatePlaceholder')" :disabled="!ed.estimate || busy" />
              </div>
            </div>
            <div v-if="dirty" class="row">
              <button type="submit" class="btn btn-primary btn-sm" :disabled="busy || !validFields">{{ t("jiraView.save") }}</button>
              <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="resetFields">{{ t("common.cancel") }}</button>
            </div>
            <p class="muted">
              <span v-if="detail.reporter">{{ t("jiraView.reporter", { name: personName(detail.reporter) }) }} · </span>
              {{ t("jiraView.created", { date: dateTime(detail.created) }) }} · {{ t("jiraView.updated", { ago: ago(detail.updated) }) }}
            </p>
          </form>

          <div class="mt-3">
            <div class="row-between">
              <h2>{{ t("jiraPanel.description") }}</h2>
              <button v-if="ed.description && !editingDesc" type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="editDesc">
                {{ t("common.edit") }}
              </button>
            </div>
            <template v-if="editingDesc">
              <AdfEditor :initial="detail.description" :label="t('jiraPanel.description')" min-height="160px" @update="descDraft = $event" />
              <div class="row mt-2">
                <button type="button" class="btn btn-primary btn-sm" :disabled="busy" @click="saveDesc">{{ t("jiraView.save") }}</button>
                <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="editingDesc = false">{{ t("common.cancel") }}</button>
              </div>
            </template>
            <AdfView v-else :key="detail.updated" :doc="detail.description" :empty="t('jiraView.noDescription')" />
          </div>

          <div v-if="!detail.subtask" class="mt-3">
            <div class="row-between">
              <h2>{{ t("jiraPanel.subtasks", { n: detail.subtasks.length }) }}</h2>
              <button v-if="canTriage" type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="subtaskDialog = true">
                {{ t("jiraPanel.addSubtask") }}
              </button>
            </div>
            <ul v-if="detail.subtasks.length" class="jira-list">
              <li v-for="st in detail.subtasks" :key="st.key">
                <button type="button" class="link-btn" @click="go(st.key)">{{ st.key }}</button> {{ st.summary }}
                <span class="badge" :class="jiraStatusBadge(st.status, st.status_category)">{{ st.status }}</span>
              </li>
            </ul>
          </div>

          <div class="mt-3">
            <h2>{{ t("jiraPanel.comments", { n: comments ? comments.length : 0 }) }}</h2>
            <div v-if="comments === null" class="muted">{{ t("common.loading") }}</div>
            <ul v-else class="timeline mt-2">
              <li v-for="c in comments" :key="c.id" class="timeline-comment">
                <div>
                  <strong>{{ personName(c.author) || t("conflictDetail.system") }}</strong>
                  <span class="muted"> · {{ ago(c.created) }}</span>
                </div>
                <AdfView :doc="c.body" />
              </li>
            </ul>
            <div v-if="canComment" class="stack mt-2">
              <AdfEditor :key="commentKey" :label="t('jiraView.commentPlaceholder')" min-height="70px" :disabled="busy" @update="commentDoc = $event" />
              <div>
                <button type="button" class="btn btn-primary btn-sm" :disabled="busy || !commentDoc || adfEmpty(commentDoc)" @click="sendComment">
                  {{ t("conflictDetail.comment") }}
                </button>
              </div>
            </div>
          </div>
        </template>
      </div>
      <JiraIssueDialog
        v-if="subtaskDialog"
        :project-id="projectId"
        mode="task"
        :parent-key="key"
        @close="subtaskDialog = false"
        @done="subtaskDone"
      />
    </div>
  </Teleport>
</template>
