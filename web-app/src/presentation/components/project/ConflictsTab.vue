<script setup>
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";
import { useContainer } from "../../../application/container.js";
import { CONFLICT_BADGES, CONFLICT_TYPES, ISSUE_STATUS_BADGES, ISSUE_STATUSES } from "../../../domain/conflicts.js";
import { useEnumLabel, useErrorText, useFormat } from "../../composables/i18n.js";
import { showToast } from "../../composables/ui.js";
import CustomSelect from "../common/CustomSelect.vue";
import UserAvatar from "../common/UserAvatar.vue";
import ConflictDetail from "./ConflictDetail.vue";
import JiraIssueView from "../jira/JiraIssueView.vue";
import JiraTasksTab from "../jira/JiraTasksTab.vue";
import LoadingScreen from "../common/LoadingScreen.vue";

const props = defineProps({
  projectId: { type: String, required: true },
  role: { type: String, required: true },
  members: { type: Array, required: true },
  stories: { type: Array, required: true },
  jiraProjectKey: { type: String, default: "" },
});
const emit = defineEmits(["changed"]);
const { t } = useI18n();
const route = useRoute();
const router = useRouter();
const { api } = useContainer();
const errorText = useErrorText();
const label = useEnumLabel();
const { ago } = useFormat();

const filters = reactive({ status: "active", type: "", assignee_id: "", user_story_id: "" });
const items = ref(null);
const total = ref(0);
const openIssueId = computed(() => (typeof route.query.issue === "string" ? route.query.issue : null));
// Tab con: "Xung đột" (mặc định) hoặc "Task" (issue Jira không gắn xung đột); ?task=KEY mở issue Jira.
const view = computed(() => (route.query.view === "tasks" ? "tasks" : "conflicts"));
const openTaskKey = computed(() => (typeof route.query.task === "string" ? route.query.task : null));
const tasksVersion = ref(0);

const statusOptions = computed(() => [
  { value: "active", label: t("conflicts.filterActive") },
  { value: "", label: t("conflicts.filterAllStatuses") },
  ...ISSUE_STATUSES.map((s) => ({ value: s, label: label("issueStatus", s), badge: ISSUE_STATUS_BADGES[s] })),
]);
const typeOptions = computed(() => [
  { value: "", label: t("conflicts.filterAllTypes") },
  ...CONFLICT_TYPES.map((c) => ({ value: c, label: label("conflictType", c), badge: CONFLICT_BADGES[c] })),
]);
const assigneeOptions = computed(() => [
  { value: "", label: t("conflicts.filterAnyone") },
  { value: "me", label: t("conflicts.filterMe") },
  ...props.members.map((m) => ({ value: m.user_id, label: m.full_name || m.email, avatar: m })),
]);
// Người nhận: lấy ảnh đại diện từ danh sách thành viên (bản ghi conflict chỉ có tên / email)
const memberById = computed(() => Object.fromEntries(props.members.map((m) => [m.user_id, m])));
function assigneeOf(i) {
  if (!i.assignee_id) return null;
  const m = memberById.value[i.assignee_id];
  return { full_name: m?.full_name || i.assignee_name || "", email: m?.email || i.assignee_email || "", avatar_url: m?.avatar_url || i.assignee_avatar_url || "" };
}
const storyOptions = computed(() => [
  { value: "", label: t("conflicts.filterAllStories") },
  ...props.stories.map((s) => ({ value: s.id, label: s.content.slice(0, 60) })),
]);

async function load() {
  try {
    const data = await api.conflicts.list(props.projectId, { ...filters, limit: 200 });
    items.value = data.items;
    total.value = data.total;
  } catch (e) {
    showToast(errorText(e), "error");
  }
}

function openIssue(id) {
  router.replace({ query: { ...route.query, tab: "conflicts", issue: id } });
}
function closeIssue() {
  const { issue: _, ...rest } = route.query;
  router.replace({ query: rest });
}
function onIssueChanged() {
  load();
  emit("changed");
}
function setView(v) {
  const { issue: _i, task: _t, view: _v, ...rest } = route.query;
  router.replace({ query: v === "tasks" ? { ...rest, view: "tasks" } : rest });
}
function openTask(key) {
  router.replace({ query: { ...route.query, tab: "conflicts", task: key } });
}
function closeTask() {
  const { task: _, ...rest } = route.query;
  router.replace({ query: rest });
}
// Issue Jira gắn xung đột → mở xung đột ở tab con "Xung đột"
function openConflictFromTask(id) {
  const { task: _t, view: _v, ...rest } = route.query;
  router.replace({ query: { ...rest, tab: "conflicts", issue: id } });
}
function onTaskChanged() {
  tasksVersion.value++;
  if (openIssueId.value || view.value === "conflicts") onIssueChanged();
}

watch(filters, load);
onMounted(load);
</script>

<template>
  <div class="card">
    <div class="segmented mb-3" role="tablist">
      <button type="button" role="tab" :aria-selected="view === 'conflicts'" :class="{ active: view === 'conflicts' }" @click="setView('conflicts')">
        {{ t("conflicts.viewConflicts") }}
      </button>
      <button type="button" role="tab" :aria-selected="view === 'tasks'" :class="{ active: view === 'tasks' }" @click="setView('tasks')">
        {{ t("conflicts.viewTasks") }}
      </button>
    </div>
    <JiraTasksTab
      v-if="view === 'tasks'"
      :project-id="projectId"
      :role="role"
      :jira-project-key="jiraProjectKey"
      :version="tasksVersion"
      :members="members"
      @open="openTask"
    />
    <template v-else>
    <div class="row-between mb-3">
      <div>
        <h2>{{ t("conflicts.title") }}</h2>
        <p class="muted">{{ t("conflicts.hint") }}</p>
      </div>
      <div class="toolbar">
        <CustomSelect v-model="filters.status" :options="statusOptions" :aria-label="t('conflicts.status')" />
        <CustomSelect v-model="filters.type" :options="typeOptions" :aria-label="t('conflicts.type')" />
        <CustomSelect v-model="filters.assignee_id" :options="assigneeOptions" :aria-label="t('conflicts.assignee')" />
        <CustomSelect v-model="filters.user_story_id" :options="storyOptions" :aria-label="t('conflicts.userStory')" />
      </div>
    </div>

    <LoadingScreen v-if="items === null" />
    <div v-else-if="!items.length" class="empty">{{ t("conflicts.empty") }}</div>
    <table v-else class="table">
      <thead>
        <tr>
          <th>{{ t("conflicts.status") }}</th>
          <th>{{ t("conflicts.type") }}</th>
          <th>{{ t("conflicts.roleResource") }}</th>
          <th>{{ t("conflicts.userStory") }}</th>
          <th>{{ t("conflicts.assignee") }}</th>
          <th>{{ t("conflicts.updated") }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="i in items" :key="i.id" class="clickable" @click="openIssue(i.id)">
          <td class="nowrap">
            <span class="badge" :class="ISSUE_STATUS_BADGES[i.status]">{{ label("issueStatus", i.status) }}</span>
            <span v-if="i.auto_resolved" class="muted"> {{ t("conflicts.auto") }}</span>
          </td>
          <td class="nowrap"><span class="badge" :class="CONFLICT_BADGES[i.conflict_type]">{{ label("conflictType", i.conflict_type) }}</span></td>
          <td>{{ i.role || "—" }} · {{ i.resource || "—" }}</td>
          <td class="col-content">{{ i.user_story }}</td>
          <td class="nowrap">
            <span v-if="assigneeOf(i)" class="cs-person">
              <UserAvatar :user="assigneeOf(i)" :size="22" round /><span>{{ i.assignee_name || i.assignee_email }}</span>
            </span>
            <span v-else class="muted">{{ t("conflictDetail.unassigned") }}</span>
          </td>
          <td class="muted nowrap">
            {{ ago(i.updated_at) }}<span v-if="i.comment_count"> · 💬 {{ i.comment_count }}</span>
          </td>
        </tr>
      </tbody>
    </table>
    <p v-if="items && total > items.length" class="muted mt-2">{{ t("conflicts.showing", { shown: items.length, total }) }}</p>
    </template>

    <ConflictDetail
      v-if="openIssueId"
      :key="openIssueId"
      :project-id="projectId"
      :issue-id="openIssueId"
      :role="role"
      :jira-project-key="jiraProjectKey"
      :members="members"
      @close="closeIssue"
      @changed="onIssueChanged"
      :version="tasksVersion"
      @open-jira="openTask"
    />
    <JiraIssueView
      v-if="openTaskKey"
      :key="openTaskKey"
      :project-id="projectId"
      :issue-key="openTaskKey"
      :role="role"
      :members="members"
      @close="closeTask"
      @changed="onTaskChanged"
      @open-conflict="openConflictFromTask"
    />
  </div>
</template>
