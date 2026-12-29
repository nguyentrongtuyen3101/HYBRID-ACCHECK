<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useContainer } from "../../../application/container.js";
import { CONFLICT_BADGES, ISSUE_STATUS_BADGES, nextStatuses } from "../../../domain/conflicts.js";
import { can, Permission } from "../../../domain/roles.js";
import { useEnumLabel, useErrorText, useFormat } from "../../composables/i18n.js";
import { showToast } from "../../composables/ui.js";
import CustomSelect from "../common/CustomSelect.vue";

const props = defineProps({
  projectId: { type: String, required: true },
  issueId: { type: String, required: true },
  role: { type: String, required: true },
  members: { type: Array, required: true },
  jiraProjectKey: { type: String, default: "" },
});
const emit = defineEmits(["close", "changed"]);
const { t } = useI18n();
const { api, jira } = useContainer();
const errorText = useErrorText();
const label = useEnumLabel();
const { dateTime, ago } = useFormat();

const issue = ref(null);
const activities = ref([]);
const error = ref("");
const comment = ref("");
const busy = ref(false);

const canTriage = computed(() => can(props.role, Permission.Triage));
const canComment = computed(() => can(props.role, Permission.Comment));
// Chỉ owner/editor được giao xử lý
const assigneeOptions = computed(() => [
  { value: "", label: t("conflictDetail.unassigned") },
  ...props.members
    .filter((m) => can(m.role, Permission.Triage))
    .map((m) => ({ value: m.user_id, label: `${m.full_name || m.email} (${label("projectRole", m.role)})` })),
]);
const memberName = (id) => {
  const m = props.members.find((x) => x.user_id === id);
  return m ? m.full_name || m.email : t("conflictDetail.formerMember");
};

async function load() {
  try {
    const data = await api.conflicts.get(props.projectId, props.issueId);
    issue.value = data.issue;
    activities.value = data.activities;
    loadJira();
  } catch (e) {
    error.value = errorText(e);
  }
}

// ---------- Jira ----------
// Mọi thao tác Jira đi bằng tài khoản Jira của chính người đang dùng (nút "Kết nối Jira" ở đầu trang).
const jiraInfo = ref(null);
const jiraExistingKey = ref("");
const jiraOn = computed(() => jira.state.configured);
watch(() => jira.state.connected, () => issue.value && loadJira());

async function loadJira() {
  jiraInfo.value = null;
  if (!issue.value?.jira_issue_key || !jira.state.connected) return;
  try {
    jiraInfo.value = await api.jira.issue(props.projectId, props.issueId);
  } catch {
    /* issue Jira bị xoá / không có quyền xem: vẫn hiện key */
  }
}

// Kết quả làm lại thao tác trên Jira: bỏ qua (chưa kết nối) hay lỗi thì báo, thao tác ở ReqSentinel vẫn đã lưu.
function reportJiraSync(sync) {
  if (!sync || sync.status === "synced") return;
  const why = errorText({ code: sync.reason, params: { message: sync.message || "" } });
  showToast(t(sync.status === "skipped" ? "jira.syncSkipped" : "jira.syncFailed", { reason: why }), "error", 6000);
}

async function jiraAction(fn, message) {
  busy.value = true;
  try {
    issue.value = await fn();
    showToast(message(issue.value), "success");
    await load();
    emit("changed");
  } catch (e) {
    showToast(errorText(e), "error");
  } finally {
    busy.value = false;
  }
}

const pushToJira = () =>
  jiraAction(
    () => api.jira.push(props.projectId, props.issueId),
    (i) => t("jira.pushed", { key: i.jira_issue_key })
  );
const linkExisting = () =>
  jiraAction(
    () => api.jira.push(props.projectId, props.issueId, jiraExistingKey.value.trim().toUpperCase()),
    (i) => t("jira.pushed", { key: i.jira_issue_key })
  );
const unlinkJira = () => jiraAction(() => api.jira.unlink(props.projectId, props.issueId), () => t("jira.unlinked"));

async function update(body, message) {
  busy.value = true;
  try {
    const res = await api.conflicts.update(props.projectId, props.issueId, body);
    issue.value = res;
    showToast(message, "success");
    reportJiraSync(res.jira_sync);
    await load();
    emit("changed");
  } catch (e) {
    showToast(errorText(e), "error");
  } finally {
    busy.value = false;
  }
}

const setStatus = (status) => update({ status }, t("conflictDetail.statusChanged", { status: label("issueStatus", status) }));
const setAssignee = (id) => update({ assignee_id: id || null }, t("conflictDetail.assigneeChanged"));

async function addComment() {
  if (!comment.value.trim()) return;
  busy.value = true;
  try {
    const res = await api.conflicts.comment(props.projectId, props.issueId, comment.value);
    comment.value = "";
    reportJiraSync(res.jira_sync);
    await load();
    emit("changed");
  } catch (e) {
    showToast(errorText(e), "error");
  } finally {
    busy.value = false;
  }
}

function describe(a) {
  if (a.kind === "status_changed") {
    return t("activity.status_changed", { from: label("issueStatus", a.from), to: label("issueStatus", a.to) });
  }
  if (a.kind === "assigned") return a.to ? t("activity.assigned", { name: memberName(a.to) }) : t("activity.unassigned");
  if (a.kind === "jira_linked") return t("activity.jira_linked", { key: a.to });
  if (a.kind === "jira_unlinked") return t("activity.jira_unlinked", { key: a.from });
  return t(`activity.${a.kind}`);
}

// Conflict gắn Jira: tự tải lại để thấy thay đổi làm trên Jira (api-service kéo về định kỳ).
let timer;
onMounted(() => {
  load();
  timer = setInterval(() => issue.value?.jira_issue_key && !busy.value && !comment.value && load(), 20000);
});
onUnmounted(() => clearInterval(timer));
</script>

<template>
  <div class="modal-backdrop" role="dialog" aria-modal="true" @click.self="emit('close')">
    <div class="modal drawer">
      <div class="row-between mb-3">
        <h3>{{ t("conflictDetail.title") }}</h3>
        <button type="button" class="btn btn-secondary btn-sm" @click="emit('close')">{{ t("common.close") }}</button>
      </div>
      <div v-if="error" class="alert alert-error">{{ error }}</div>
      <div v-else-if="!issue" class="empty">{{ t("common.loading") }}</div>
      <template v-else>
        <div class="row mb-3">
          <span class="badge" :class="CONFLICT_BADGES[issue.conflict_type]">{{ label("conflictType", issue.conflict_type) }}</span>
          <span class="badge" :class="ISSUE_STATUS_BADGES[issue.status]">{{ label("issueStatus", issue.status) }}</span>
          <span v-if="issue.auto_resolved" class="muted">{{ t("conflictDetail.autoResolved") }}</span>
        </div>
        <p>{{ issue.explanation }}</p>
        <p v-if="issue.evidence_us_ac" class="muted">{{ t("analysis.evidenceStory", { value: issue.evidence_us_ac }) }}</p>
        <p v-if="issue.evidence_pm" class="muted">{{ t("analysis.evidencePm", { value: issue.evidence_pm }) }}</p>
        <p class="mt-2"><strong>{{ t("conflictDetail.userStory") }}</strong> {{ issue.user_story }}</p>
        <p class="muted">
          {{ t("conflictDetail.lastDetected", { date: dateTime(issue.last_seen_at) }) }} ·
          <RouterLink :to="`/runs/${issue.last_seen_run_id}`">{{ t("conflictDetail.viewRun") }}</RouterLink>
        </p>

        <div class="stack mt-3">
          <div v-if="canTriage" class="row">
            <span class="label" style="margin: 0">{{ t("conflictDetail.moveTo") }}</span>
            <button
              v-for="s in nextStatuses(issue.status)"
              :key="s"
              type="button"
              class="btn btn-secondary btn-sm"
              :disabled="busy"
              @click="setStatus(s)"
            >
              {{ label("issueStatus", s) }}
            </button>
          </div>
          <div>
            <label class="label">{{ t("conflicts.assignee") }}</label>
            <CustomSelect
              :model-value="issue.assignee_id || ''"
              :options="assigneeOptions"
              :disabled="!canTriage || busy"
              @update:model-value="setAssignee"
            />
          </div>
        </div>

        <div v-if="jiraOn" class="card mt-3">
          <h2>Jira</h2>
          <template v-if="issue.jira_issue_key">
            <p>
              <a :href="jira.issueUrl(issue.jira_issue_key)" target="_blank" rel="noopener"><strong>{{ issue.jira_issue_key }}</strong></a>
              <template v-if="jiraInfo">
                · <span class="badge" :class="jiraInfo.status_category === 'done' ? 'b-ok' : 'b-user'">{{ jiraInfo.status }}</span>
                <span class="muted"> {{ jiraInfo.assignee ? t("jira.assignee", { name: jiraInfo.assignee }) : t("jira.noAssignee") }}</span>
              </template>
            </p>
            <p class="muted">{{ t("jira.mirrorHint") }}</p>
            <button v-if="canTriage" type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="unlinkJira">
              {{ t("jira.unlink") }}
            </button>
          </template>
          <template v-else-if="!jira.state.connected">
            <p class="muted">{{ t("jira.connectFirst") }}</p>
          </template>
          <div v-else-if="canTriage" class="stack">
            <button
              type="button"
              class="btn btn-primary btn-sm"
              :disabled="busy || !jiraProjectKey"
              :title="jiraProjectKey ? '' : t('jira.needProject')"
              @click="pushToJira"
            >
              {{ jiraProjectKey ? t("jira.push", { key: jiraProjectKey }) : t("jira.needProject") }}
            </button>
            <div class="row">
              <input v-model="jiraExistingKey" class="field" :placeholder="t('jira.existingPlaceholder')" style="max-width: 160px" />
              <button type="button" class="btn btn-secondary btn-sm" :disabled="busy || !jiraExistingKey.trim()" @click="linkExisting">
                {{ t("jira.linkExisting") }}
              </button>
            </div>
          </div>
        </div>

        <h2 class="mt-3">{{ t("conflictDetail.activity") }}</h2>
        <ul class="timeline">
          <li v-for="a in activities" :key="a.id" :class="{ 'timeline-comment': a.kind === 'comment' }">
            <div>
              <strong>{{ a.actor_name || t("conflictDetail.system") }}</strong> {{ describe(a) }}
              <span v-if="a.via_jira" class="badge b-user" :title="t('jira.viaJiraHint')">{{ t("jira.viaJira") }}</span>
              <span class="muted"> · {{ ago(a.created_at) }}</span>
            </div>
            <div v-if="a.body" class="timeline-body">{{ a.body }}</div>
          </li>
        </ul>
        <div v-if="canComment" class="stack mt-3">
          <textarea v-model="comment" class="field" rows="2" :placeholder="t('conflictDetail.commentPlaceholder')"></textarea>
          <button type="button" class="btn btn-primary btn-sm" :disabled="busy || !comment.trim()" @click="addComment">
            {{ t("conflictDetail.comment") }}
          </button>
        </div>
      </template>
    </div>
  </div>
</template>
