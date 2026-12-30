<script setup>
// Bảng issue Jira sửa ngay trên dòng như danh sách của Jira: đổi trạng thái / người nhận / độ ưu tiên không cần mở
// chi tiết. Dùng chung cho danh sách Task của dự án và danh sách subtask trong một task (compact) để hai nơi giống hệt.
import { computed, onMounted, reactive, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useContainer } from "../../../application/container.js";
import { jiraPriorityBadge, jiraStatusBadge } from "../../../domain/conflicts.js";
import { can, Permission } from "../../../domain/roles.js";
import { useErrorText, useFormat } from "../../composables/i18n.js";
import { useJiraPeople } from "../../composables/jiraPeople.js";
import { showToast } from "../../composables/ui.js";
import CustomSelect from "../common/CustomSelect.vue";
import UserAvatar from "../common/UserAvatar.vue";
import IssueTypeIcon from "./IssueTypeIcon.vue";

const props = defineProps({
  projectId: { type: String, required: true },
  role: { type: String, required: true },
  items: { type: Array, required: true }, // issue Jira (dạng dòng danh sách); được sửa tại chỗ sau mỗi thay đổi
  members: { type: Array, default: () => [] },
  compact: { type: Boolean, default: false }, // danh sách subtask: bỏ cột hạn / cập nhật, chữ nhỏ hơn
  subtaskCount: { type: Object, default: () => ({}) }, // key → số subtask (hiện dưới mã task)
});
const emit = defineEmits(["open", "changed"]);
const { t } = useI18n();
const { api } = useContainer();
const errorText = useErrorText();
const { ago } = useFormat();
const { personName, personAvatar, userAvatar } = useJiraPeople(computed(() => props.members));
const canTriage = computed(() => can(props.role, Permission.Triage));

const form = ref({ priorities: [], assignees: [] }); // độ ưu tiên + người nhận được của project Jira
const transitionsOf = reactive({}); // key → các bước chuyển (tải khi mở ô trạng thái)
const saving = reactive({}); // key → đang lưu

async function loadForm() {
  if (!canTriage.value) return;
  try {
    const f = await api.jira.projectForm(props.projectId);
    form.value = { priorities: f.priorities || [], assignees: f.assignees || [] };
  } catch {
    /* không lấy được thì chỉ hiển thị */
  }
}
async function loadTransitions(key) {
  if (transitionsOf[key]) return;
  try {
    transitionsOf[key] = (await api.jira.transitions(props.projectId, key)).items;
  } catch {
    transitionsOf[key] = [];
  }
}

const assigneeValue = (p) => (p ? p.user_id || `jira:${p.account_id}` : "");
function assigneeOptions(i) {
  const list = [
    { value: "", label: t("jiraDialog.noAssignee") },
    ...form.value.assignees.map((a) => ({ value: a.user_id, label: a.name, avatar: userAvatar(a.user_id, a.name, a.avatar_url) })),
  ];
  if (i.assignee && !list.some((o) => o.value === assigneeValue(i.assignee))) {
    list.push({ value: assigneeValue(i.assignee), label: personName(i.assignee), avatar: personAvatar(i.assignee) });
  }
  return list;
}
const priorityValue = (i) => form.value.priorities.find((p) => p.name === i.priority)?.id || (i.priority ? `name:${i.priority}` : "");
function priorityOptions(i) {
  const list = form.value.priorities.map((p) => ({ value: p.id, label: p.name, badge: jiraPriorityBadge(p.name) }));
  if (i.priority && !form.value.priorities.some((p) => p.name === i.priority)) {
    list.unshift({ value: `name:${i.priority}`, label: i.priority, badge: jiraPriorityBadge(i.priority) });
  }
  if (!i.priority) list.unshift({ value: "", label: "—" });
  return list;
}
function statusChoices(i) {
  return [
    { value: "", label: i.status, badge: jiraStatusBadge(i.status, i.status_category) },
    ...(transitionsOf[i.key] || [])
      .filter((x) => x.to !== i.status)
      .map((x) => ({ value: x.id, label: x.to, badge: jiraStatusBadge(x.to, x.status_category) })),
  ];
}

/** Cập nhật dòng theo chi tiết issue Jira vừa trả về. */
function applyDetail(i, d) {
  Object.assign(i, {
    summary: d.summary,
    status: d.status,
    status_category: d.status_category,
    priority: d.priority?.name || "",
    assignee: d.assignee,
    due_date: d.due_date || "",
    updated: d.updated,
  });
}
async function change(i, fn, message) {
  saving[i.key] = true;
  try {
    applyDetail(i, await fn());
    delete transitionsOf[i.key]; // trạng thái / người nhận đổi thì bước chuyển có thể khác
    showToast(message, "success");
    emit("changed", i);
  } catch (e) {
    showToast(errorText(e), "error", 6000);
  } finally {
    saving[i.key] = false;
  }
}
function setStatus(i, id) {
  if (id) change(i, () => api.jira.transition(props.projectId, i.key, id), t("jiraView.moved"));
}
function setAssignee(i, v) {
  if (v.startsWith("jira:")) return;
  change(i, () => api.jira.editIssue(props.projectId, i.key, { assignee_id: v }), t("jiraView.saved"));
}
function setPriority(i, v) {
  if (!v || v.startsWith("name:")) return;
  change(i, () => api.jira.editIssue(props.projectId, i.key, { priority_id: v }), t("jiraView.saved"));
}

onMounted(loadForm);
</script>

<template>
  <table class="table jira-table" :class="{ 'is-compact': compact }">
    <colgroup v-if="compact">
      <col style="width: 112px" />
      <col />
      <col style="width: 124px" />
      <col style="width: 184px" />
      <col style="width: 136px" />
    </colgroup>
    <thead>
      <tr>
        <th>{{ t("jiraTasks.key") }}</th>
        <th>{{ t("jiraDialog.summary") }}</th>
        <th>{{ t("conflicts.status") }}</th>
        <th>{{ t("jiraDialog.assignee") }}</th>
        <th>{{ t("jiraDialog.priority") }}</th>
        <th v-if="!compact">{{ t("jiraDialog.dueDate") }}</th>
        <th v-if="!compact">{{ t("conflicts.updated") }}</th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="i in items" :key="i.key" class="clickable" @click="emit('open', i.key)">
        <td class="nowrap">
          <span class="jt-key"><IssueTypeIcon :type="i.issue_type" :subtask="i.subtask ?? !!i.parent_key" /><strong>{{ i.key }}</strong></span>
          <div v-if="!compact && subtaskCount[i.key]" class="muted jt-sub">{{ t("jiraTasks.subtaskCount", { n: subtaskCount[i.key] }) }}</div>
          <div v-if="!compact && i.conflict_id" class="jt-sub"><span class="badge b-condition jt-tag" :title="t('jiraView.linkedConflict')">{{ t("jiraTasks.conflictTag") }}</span></div>
        </td>
        <td class="col-content" :title="compact ? i.summary : undefined">{{ i.summary }}</td>
        <td class="col-inline" @click.stop>
          <CustomSelect
            v-if="canTriage"
            model-value=""
            :options="statusChoices(i)"
            :disabled="saving[i.key]"
            :aria-label="t('jiraView.status')"
            @open="loadTransitions(i.key)"
            @update:model-value="(v) => setStatus(i, v)"
          />
          <span v-else class="badge" :class="jiraStatusBadge(i.status, i.status_category)">{{ i.status }}</span>
        </td>
        <td class="col-inline col-person" @click.stop>
          <CustomSelect
            v-if="canTriage && form.assignees.length"
            :model-value="assigneeValue(i.assignee)"
            :options="assigneeOptions(i)"
            :disabled="saving[i.key]"
            :aria-label="t('jiraDialog.assignee')"
            @update:model-value="(v) => setAssignee(i, v)"
          />
          <span v-else-if="i.assignee" class="cs-person">
            <UserAvatar :user="personAvatar(i.assignee)" :size="22" round /><span>{{ personName(i.assignee) }}</span>
          </span>
          <span v-else class="muted">{{ t("jiraDialog.noAssignee") }}</span>
        </td>
        <td class="col-inline" @click.stop>
          <CustomSelect
            v-if="canTriage && form.priorities.length"
            :model-value="priorityValue(i)"
            :options="priorityOptions(i)"
            :disabled="saving[i.key]"
            :aria-label="t('jiraDialog.priority')"
            @update:model-value="(v) => setPriority(i, v)"
          />
          <span v-else-if="i.priority" class="badge" :class="jiraPriorityBadge(i.priority)">{{ i.priority }}</span>
          <span v-else class="muted">—</span>
        </td>
        <td v-if="!compact" class="muted">{{ i.due_date || "—" }}</td>
        <td v-if="!compact" class="muted">{{ ago(i.updated) }}</td>
      </tr>
    </tbody>
  </table>
</template>

<style scoped>
.jt-key { display: inline-flex; align-items: center; gap: 7px; }
.jt-sub { margin-top: 2px; padding-left: 23px; font-size: 12px; }
.jt-tag { font-size: 10px; padding: 1px 6px; }
/* Ô sửa ngay trên dòng: trông như nhãn, rê chuột mới hiện khung (giống danh sách Jira) */
.col-inline { min-width: 150px; }
.col-person { min-width: 180px; }
.col-inline :deep(.custom-select) { min-width: 0; }
.col-inline :deep(.custom-select-trigger) { border-color: transparent; background: transparent; padding: 5px 26px 5px 6px; }
.col-inline :deep(.custom-select-trigger:hover),
.col-inline :deep(.custom-select.open .custom-select-trigger) { border-color: var(--line); background: var(--surface-2); }
/* Danh sách subtask trong task: gọn, vừa khung (cột cố định, tiêu đề co giãn, chữ dài cắt "…") */
.is-compact { table-layout: fixed; width: 100%; }
.is-compact th, .is-compact td { padding: 7px 8px; }
.is-compact .col-inline, .is-compact .col-person { min-width: 0; }
.is-compact .col-content { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.is-compact th { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
