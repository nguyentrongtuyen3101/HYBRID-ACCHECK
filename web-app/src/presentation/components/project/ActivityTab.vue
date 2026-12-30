<script setup>
// Nhật ký thao tác của dự án (chỉ chủ dự án / admin): ai làm gì, lúc nào — đọc từ audit log của api-service.
import { computed, onMounted, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useContainer } from "../../../application/container.js";
import { useEnumLabel, useErrorText, useFormat } from "../../composables/i18n.js";
import CustomSelect from "../common/CustomSelect.vue";
import UserAvatar from "../common/UserAvatar.vue";
import { ISSUE_STATUS_BADGES, jiraStatusBadge } from "../../../domain/conflicts.js";
import { roleBadge } from "../../../domain/roles.js";
import LoadingScreen from "../common/LoadingScreen.vue";

const props = defineProps({
  projectId: { type: String, required: true },
  members: { type: Array, default: () => [] },
});

// Các action api-service ghi cho một dự án
const ACTIONS = [
  "project.create",
  "project.update",
  "project.import_excel",
  "project.pm_restored",
  "project.member_invited",
  "project.member_joined",
  "project.member_role_changed",
  "project.member_removed",
  "project.invitation_revoked",
  "project.jira_create",
  "project.jira_link",
  "project.jira_auto_push",
  "analysis.job_started",
  "analysis.run",
  "conflict.update",
  "conflict.jira_link",
  "conflict.jira_subtask",
  "conflict.jira_unlink",
  "jira.task_create",
  "jira.issue_edit",
  "jira.issue_transition",
  "jira.issue_comment",
  "jira.issue_comment_edit",
  "jira.issue_comment_delete",
];
const LIMIT = 50;
// Bản ghi cũ (trước khi đổi sang trạng thái kiểu Jira) còn lưu tên trạng thái cũ
const LEGACY_STATUS = { open: "todo", acknowledged: "in_progress", resolved: "done", false_positive: "cancel" };
const HIDDEN_KEYS = new Set(["project_id", "job_id", "transition", "comment_id", "parent_id"]);
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const { t, te } = useI18n();
const { api } = useContainer();
const errorText = useErrorText();
const label = useEnumLabel();
const { dateTime } = useFormat();

const action = ref("");
const offset = ref(0);
const total = ref(0);
const items = ref(null);
const error = ref("");

const actionName = (a) => (te(`auditActions.${a}`) ? t(`auditActions.${a}`) : a);
// Bình luận có parent_id là trả lời một bình luận khác: gọi đúng tên thay vì hiện id kỹ thuật
const rowAction = (e) => actionName(e.action === "jira.issue_comment" && e.detail?.parent_id ? "jira.issue_comment_reply" : e.action);
const actionOptions = computed(() => [{ value: "", label: t("adminAudit.allActions") }, ...ACTIONS.map((a) => ({ value: a, label: actionName(a) }))]);
const memberName = computed(() => Object.fromEntries(props.members.map((m) => [m.user_id, m.full_name || m.email])));

function valueText(key, v) {
  if (v === null || v === undefined || v === "") return "—";
  if (typeof v === "boolean") return v ? t("projectActivity.yes") : t("projectActivity.no");
  if (Array.isArray(v)) return v.length ? v.map((x) => label("conflictType", x)).join(", ") : "—";
  if (typeof v === "object") return JSON.stringify(v);
  if (typeof v === "string" && UUID.test(v)) return memberName.value[v] || v.slice(0, 8);
  if (key === "status") return label("issueStatus", LEGACY_STATUS[v] || v);
  if (key === "role" || key === "from" || key === "to") return te(`enums.projectRole.${v}`) ? label("projectRole", v) : v;
  return String(v);
}

// Trạng thái / vai trò hiện bằng nhãn màu như ở các màn khác
function badgeOf(key, v, action) {
  if (typeof v !== "string" || !v) return "";
  if (action === "jira.issue_transition" && (key === "to" || key === "from")) return jiraStatusBadge(v);
  if (key === "status") return ISSUE_STATUS_BADGES[LEGACY_STATUS[v] || v] || "";
  if (key === "role" || key === "from" || key === "to") return roleBadge(v) === "b-user" ? "" : roleBadge(v);
  return "";
}
function details(entry) {
  return Object.entries(entry.detail || {})
    .filter(([k]) => !HIDDEN_KEYS.has(k))
    .map(([k, v]) => ({ key: te(`projectActivity.keys.${k}`) ? t(`projectActivity.keys.${k}`) : k, value: valueText(k, v), badge: badgeOf(k, v, entry.action) }));
}
const actorOf = (e) => {
  const m = props.members.find((x) => x.user_id === e.actor_id);
  return { full_name: m?.full_name || e.actor_name || "", email: m?.email || e.actor_email || "", avatar_url: m?.avatar_url || e.actor_avatar_url || "" };
};

/** Đối tượng của thao tác, kèm link mở nhanh nếu có. */
function target(e) {
  if (e.target_type === "jira_issue") return { text: e.target_id, to: { query: { tab: "conflicts", task: e.target_id } } };
  if (e.target_type === "conflict") {
    const key = e.detail?.jira_issue_key;
    return { text: key ? `${t("projectActivity.conflict")} · ${key}` : t("projectActivity.conflict"), to: { query: { tab: "conflicts", issue: e.target_id } } };
  }
  if (e.target_type === "run") return { text: t("projectActivity.run"), to: { query: { tab: "runs" } } };
  return { text: t("projectActivity.project") };
}

async function load() {
  try {
    const data = await api.projects.activity(props.projectId, { limit: LIMIT, offset: offset.value, action: action.value });
    total.value = data.total;
    items.value = data.items;
    error.value = "";
  } catch (e) {
    error.value = errorText(e);
  }
}

watch(action, () => {
  offset.value = 0;
  load();
});
watch(offset, load);
onMounted(load);
</script>

<template>
  <div class="card">
    <div class="row-between mb-3">
      <div>
        <h2>{{ t("projectActivity.title") }}</h2>
        <p class="muted">{{ t("projectActivity.subtitle") }}</p>
      </div>
      <div class="toolbar">
        <CustomSelect v-model="action" :options="actionOptions" :aria-label="t('adminAudit.action')" />
        <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t("projectActivity.refresh") }}</button>
      </div>
    </div>

    <div v-if="error" class="alert alert-error">{{ error }}</div>
    <LoadingScreen v-else-if="items === null" />
    <div v-else-if="!items.length" class="empty">{{ t("adminAudit.empty") }}</div>
    <table v-else class="table activity-table">
      <thead>
        <tr>
          <th>{{ t("adminAudit.when") }}</th>
          <th>{{ t("adminAudit.actor") }}</th>
          <th>{{ t("adminAudit.action") }}</th>
          <th>{{ t("adminAudit.target") }}</th>
          <th>{{ t("adminAudit.detail") }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="e in items" :key="e.id">
          <td class="muted nowrap">{{ dateTime(e.created_at) }}</td>
          <td>
            <div class="actor-cell">
              <UserAvatar v-if="e.actor_id || e.actor_email" :user="actorOf(e)" :size="28" round />
              <div>
                <strong>{{ e.actor_name || e.actor_email || t("projectActivity.system") }}</strong>
                <div v-if="e.actor_name && e.actor_email" class="muted small">{{ e.actor_email }}</div>
              </div>
            </div>
          </td>
          <td><span :title="e.action">{{ rowAction(e) }}</span></td>
          <td>
            <router-link v-if="target(e).to" :to="target(e).to">{{ target(e).text }}</router-link>
            <span v-else class="muted">{{ target(e).text }}</span>
          </td>
          <td class="muted small">
            <span v-for="(d, i) in details(e)" :key="i" class="activity-detail">{{ d.key }}: <span v-if="d.badge" class="badge" :class="d.badge">{{ d.value }}</span><b v-else>{{ d.value }}</b></span>
          </td>
        </tr>
      </tbody>
    </table>

    <div class="pager">
      <span class="muted">{{ t("adminAudit.range", { from: total ? offset + 1 : 0, to: offset + (items?.length || 0), total }) }}</span>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="offset <= 0" :aria-label="t('common.prev')" @click="offset = Math.max(0, offset - LIMIT)">←</button>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="offset + LIMIT >= total" :aria-label="t('common.next')" @click="offset += LIMIT">→</button>
    </div>
  </div>
</template>

<style scoped>
.activity-table td { vertical-align: top; }
.nowrap { white-space: nowrap; }
.small { font-size: 12.5px; }
.activity-detail { display: inline-block; margin-right: 12px; }
.activity-detail b { font-weight: 600; color: var(--ink, inherit); }
</style>
