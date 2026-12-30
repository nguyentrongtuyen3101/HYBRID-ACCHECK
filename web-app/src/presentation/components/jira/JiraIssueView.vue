<script setup>
// Mở một issue Jira của dự án để xem và sửa như trên Jira, bố cục 2 cột giống Jira: bên trái tiêu đề, mô tả,
// subtask, bình luận; bên phải trạng thái và các trường chi tiết. Chọn xong là lưu ngay (như Jira), không cần nút
// Lưu; tiêu đề / ước lượng lưu khi Enter hoặc rời ô. Mọi thao tác đi thẳng sang Jira bằng tài khoản Jira của
// chính người đang dùng; issue gắn với xung đột thì xung đột được đồng bộ ngay sau đó.
import { computed, nextTick, onMounted, reactive, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useContainer } from "../../../application/container.js";
import { adfEmpty } from "../../../domain/adf.js";
import { jiraPriorityBadge, jiraStatusBadge } from "../../../domain/conflicts.js";
import { can, Permission } from "../../../domain/roles.js";
import { useErrorText, useFormat } from "../../composables/i18n.js";
import { useJiraPeople } from "../../composables/jiraPeople.js";
import { showConfirm, showToast } from "../../composables/ui.js";
import CustomSelect from "../common/CustomSelect.vue";
import UserAvatar from "../common/UserAvatar.vue";
import JiraIssueDialog from "../project/JiraIssueDialog.vue";
import AdfEditor from "./AdfEditor.vue";
import AdfView from "./AdfView.vue";
import IssueTypeIcon from "./IssueTypeIcon.vue";
import JiraIssueTable from "./JiraIssueTable.vue";
import LoadingScreen from "../common/LoadingScreen.vue";

const props = defineProps({
  projectId: { type: String, required: true },
  issueKey: { type: String, required: true },
  role: { type: String, required: true },
  members: { type: Array, default: () => [] }, // để hiện avatar người nhận / người tạo / người bình luận
});
const emit = defineEmits(["close", "changed", "open-conflict"]);
const { t } = useI18n();
const { api, session } = useContainer();
const errorText = useErrorText();
const { dateTime, ago } = useFormat();
const { personName, personAvatar, userAvatar } = useJiraPeople(computed(() => props.members));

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
const me = computed(() => session.user.value?.id || "");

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

// ---------- Trường (lưu ngay khi đổi) ----------
const f = reactive({ summary: "", priority_id: "", assignee_id: "", start_date: "", due_date: "", estimate: "" });
const base = ref({}); // giá trị đang có trên Jira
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

async function saveField(k) {
  const v = typeof f[k] === "string" ? f[k].trim() : f[k];
  if (v === base.value[k] || busy.value) return;
  if (k === "summary" && !v) {
    f.summary = base.value.summary;
    return;
  }
  if (k === "assignee_id" && String(v).startsWith("jira:")) return;
  if ((k === "start_date" || k === "due_date") && f.start_date && f.due_date && f.due_date < f.start_date) {
    showToast(t("jiraView.badDates"), "error");
    f[k] = base.value[k];
    return;
  }
  if (await run(() => api.jira.editIssue(props.projectId, key.value, { [k]: v }), t("jiraView.saved"))) {
    if (k === "assignee_id") loadTransitions();
  } else {
    f[k] = base.value[k];
  }
}
function setAndSave(k, v) {
  f[k] = v;
  saveField(k);
}
// Tiêu đề dài tự xuống dòng như Jira: ô cao theo nội dung (giá trị đổi thì đo lại)
const vAutosize = {
  mounted: (el) => fit(el),
  updated: (el) => fit(el),
};
function fit(el) {
  el.style.height = "auto";
  el.style.height = el.scrollHeight + 2 + "px";
}

function revert(k, e) {
  f[k] = base.value[k];
  e.target.blur();
}

const priorityOptions = computed(() => {
  const list = (detail.value?.priorities || []).map((p) => ({ value: p.id, label: p.name, badge: jiraPriorityBadge(p.name) }));
  if (detail.value?.priority && !list.some((o) => o.value === detail.value.priority.id)) {
    const cur = detail.value.priority;
    list.unshift({ value: cur.id, label: cur.name, badge: jiraPriorityBadge(cur.name) });
  }
  return [{ value: "", label: t("jiraDialog.defaultPriority") }, ...list];
});
const assigneeOptions = computed(() => {
  const list = [
    { value: "", label: t("jiraDialog.noAssignee") },
    ...assignees.value.map((a) => ({ value: a.user_id, label: a.name, avatar: userAvatar(a.user_id, a.name, a.avatar_url) })),
  ];
  const cur = detail.value?.assignee;
  if (cur && !list.some((o) => o.value === assigneeValue(cur))) {
    list.push({ value: assigneeValue(cur), label: personName(cur), avatar: personAvatar(cur) });
  }
  return list;
});
const canAssignMe = computed(
  () => ed.value.assignee && me.value && f.assignee_id !== me.value && assignees.value.some((a) => a.user_id === me.value)
);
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

async function transition(id) {
  if (!id) return;
  if (await run(() => api.jira.transition(props.projectId, key.value, id), t("jiraView.moved"))) loadTransitions();
}

// ---------- Mô tả ----------
const editingDesc = ref(false);
const descDraft = ref(null);
function editDesc() {
  if (!ed.value.description || busy.value) return;
  descDraft.value = detail.value.description;
  editingDesc.value = true;
}
async function saveDesc() {
  const doc = descDraft.value && !adfEmpty(descDraft.value) ? descDraft.value : { type: "doc", version: 1, content: [] };
  if (await run(() => api.jira.editIssue(props.projectId, key.value, { description: doc }), t("jiraView.saved"))) {
    editingDesc.value = false;
  }
}

// ---------- Bình luận (như Jira: @nhắc, trả lời, sửa, xóa, thả cảm xúc) ----------
const REACTIONS = ["👍", "👏", "🔥", "❤️", "😂", "😮", "😢", "🎉"];
const mentionable = ref([]); // thành viên đã kết nối Jira: [{ user_id, account_id, name, avatar_url }]
async function loadMentionable() {
  try {
    mentionable.value = (await api.jira.mentionable(props.projectId)).items;
  } catch {
    mentionable.value = [];
  }
}
const newEditor = ref(null);
const isMine = (c) => !!c.author?.user_id && c.author.user_id === me.value;
const canEditComment = (c) => canComment.value && isMine(c);
const canDeleteComment = (c) => canComment.value && (isMine(c) || props.role === "owner");
const wasEdited = (c) => c.updated && c.created && new Date(c.updated) - new Date(c.created) > 2000;

// Bình luận dạng cây một cấp như Jira: gốc theo thứ tự cũ trước, trả lời nằm dưới gốc của nó.
const threads = computed(() => {
  const list = comments.value || [];
  const roots = list.filter((c) => !c.parent_id || !list.some((p) => p.id === c.parent_id));
  return roots.map((root) => ({ root, replies: list.filter((c) => c.parent_id === root.id) }));
});

// Trả lời: mở ô soạn ngay dưới chuỗi bình luận, sẵn @tên người được trả lời (trừ khi là chính mình).
const replyingTo = ref(""); // id bình luận gốc của chuỗi đang trả lời
const replyInit = ref(null);
const replyDoc = ref(null);
const replyKey = ref(0);
function reply(c, root) {
  const acc = c.author?.account_id;
  const known = acc && mentionable.value.find((m) => m.account_id === acc);
  const content = [];
  if (acc && !isMine(c)) {
    content.push({ type: "mention", attrs: { id: acc, text: "@" + (known?.name || personName(c.author)), accessLevel: "" } }, { type: "text", text: " " });
  }
  replyInit.value = { type: "doc", version: 1, content: [{ type: "paragraph", content }] };
  replyDoc.value = content.length ? replyInit.value : null;
  replyingTo.value = root.id;
  replyKey.value++;
  nextTick(() => {
    const ed = replyEditor.value; // ref trong v-for là mảng
    (Array.isArray(ed) ? ed[0] : ed)?.focus?.();
  });
}
const replyEditor = ref(null);
function cancelReply() {
  replyingTo.value = "";
  replyDoc.value = null;
}
async function sendReply() {
  if (!replyDoc.value || adfEmpty(replyDoc.value) || busy.value) return;
  const parent = replyingTo.value;
  if (await run(() => api.jira.addComment(props.projectId, key.value, replyDoc.value, parent), t("jiraView.commented"))) {
    cancelReply();
    await loadComments();
    emit("changed");
  }
}

const editingId = ref("");
const editDoc = ref(null);
function startEdit(c) {
  editingId.value = c.id;
  editDoc.value = c.body;
}
async function saveEdit(c) {
  if (!editDoc.value || adfEmpty(editDoc.value) || busy.value) return;
  if (await run(() => api.jira.editComment(props.projectId, key.value, c.id, editDoc.value), t("jiraView.commentEdited"))) {
    editingId.value = "";
    await loadComments();
  }
}
async function removeComment(c) {
  if (busy.value || !(await showConfirm(t("jiraView.deleteCommentConfirm"), t("jiraView.deleteComment")))) return;
  if (await run(() => api.jira.deleteComment(props.projectId, key.value, c.id), t("jiraView.commentDeleted"))) {
    await loadComments();
    emit("changed");
  }
}

const pickerFor = ref("");
const mineReacted = (r) => r.users.some((u) => u.user_id === me.value);
const reactorNames = (r) => r.users.map((u) => (u.user_id === me.value ? t("jiraView.you") : u.name)).join(", ");
async function react(c, emoji) {
  pickerFor.value = "";
  try {
    c.reactions = (await api.jira.react(props.projectId, key.value, c.id, emoji)).reactions;
  } catch (e) {
    showToast(errorText(e), "error", 6000);
  }
}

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
  editingId.value = "";
  pickerFor.value = "";
  replyingTo.value = "";
  transitions.value = [];
  editingDesc.value = false;
  commentDoc.value = null;
  commentKey.value++;
  load();
}

// Subtask dạng dòng danh sách (có người nhận / độ ưu tiên); bảng sửa tại chỗ các dòng này.
const subtaskRows = computed(() => detail.value?.subtask_items || []);
const subtaskDone_ = computed(() => subtaskRows.value.filter((i) => i.status_category === "done").length);

const subtaskDialog = ref(false);
async function subtaskDone() {
  subtaskDialog.value = false;
  await load();
  emit("changed");
}

onMounted(() => {
  load();
  loadAssignees();
  loadMentionable();
});
</script>

<template>
  <Teleport to="body">
    <div class="modal-backdrop" role="dialog" aria-modal="true" @click.self="emit('close')">
      <div class="modal jira-view">
        <!-- Thanh trên: issue cha / loại issue + mã (mở trên Jira), quay lại issue trước, đóng -->
        <div class="jv-top">
          <div class="row">
            <button v-if="history.length" type="button" class="btn btn-secondary btn-sm" @click="back">← {{ history[history.length - 1] }}</button>
            <template v-if="detail?.parent">
              <button type="button" class="link-btn" :title="detail.parent.summary" @click="go(detail.parent.key)">{{ detail.parent.key }}</button>
              <span class="muted">/</span>
            </template>
            <span v-if="detail" class="jv-type"><IssueTypeIcon :type="detail.issue_type" :subtask="!!detail.subtask" />{{ detail.issue_type }}</span>
            <a v-if="detail" :href="detail.url" target="_blank" rel="noopener" :title="t('jiraView.openInJira')" class="jv-key">{{ key }} ↗</a>
            <strong v-else>{{ key }}</strong>
          </div>
          <button type="button" class="btn btn-secondary btn-sm" @click="emit('close')">{{ t("common.close") }}</button>
        </div>

        <div v-if="error" class="alert alert-error">{{ error }}</div>
        <LoadingScreen v-else-if="!detail" compact />

        <div v-else class="jv-grid">
          <!-- Cột trái: nội dung -->
          <section class="jv-main">
            <textarea
              v-model="f.summary"
              v-autosize="f.summary"
              rows="1"
              class="jv-summary"
              maxlength="255"
              :aria-label="t('jiraDialog.summary')"
              :disabled="!ed.summary || busy"
              :title="ed.summary ? t('jiraView.summaryHint') : ''"
              @keydown.enter.prevent="$event.target.blur()"
              @keydown.esc.stop="revert('summary', $event)"
              @blur="saveField('summary')"
            ></textarea>

            <div class="jv-section">
              <div class="row-between">
                <h3>{{ t("jiraPanel.description") }}</h3>
                <button v-if="ed.description && !editingDesc" type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="editDesc">
                  {{ t("common.edit") }}
                </button>
              </div>
              <template v-if="editingDesc">
                <AdfEditor :initial="detail.description" :label="t('jiraPanel.description')" min-height="180px" @update="descDraft = $event" />
                <div class="row mt-2">
                  <button type="button" class="btn btn-primary btn-sm" :disabled="busy" @click="saveDesc">{{ t("jiraView.save") }}</button>
                  <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="editingDesc = false">{{ t("common.cancel") }}</button>
                </div>
              </template>
              <div v-else class="jv-desc" :class="{ editable: ed.description }" @dblclick="editDesc">
                <AdfView :key="detail.updated" :doc="detail.description" :empty="t('jiraView.noDescription')" />
              </div>
            </div>

            <div v-if="!detail.subtask" class="jv-section">
              <div class="row-between">
                <h3>{{ t("jiraPanel.subtasks", { n: detail.subtasks.length }) }}</h3>
                <button v-if="canTriage" type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="subtaskDialog = true">
                  {{ t("jiraPanel.addSubtask") }}
                </button>
              </div>
              <!-- Như Jira: thanh tiến độ + bảng subtask sửa nhanh trạng thái / người nhận / độ ưu tiên ngay trên dòng -->
              <template v-if="subtaskRows.length">
                <div class="jv-progress" :title="t('jiraView.subtaskProgress', { done: subtaskDone_, n: subtaskRows.length })">
                  <div class="jv-progress-bar"><span :style="{ width: `${Math.round((subtaskDone_ / subtaskRows.length) * 100)}%` }" /></div>
                  <span class="muted">{{ Math.round((subtaskDone_ / subtaskRows.length) * 100) }}%</span>
                </div>
                <div class="jv-subtable">
                <JiraIssueTable
                  compact
                  :project-id="projectId"
                  :role="role"
                  :items="subtaskRows"
                  :members="members"
                  @open="go"
                  @changed="emit('changed')"
                />
                </div>
              </template>
              <ul v-else-if="detail.subtasks.length" class="jv-subtasks">
                <li v-for="st in detail.subtasks" :key="st.key" @click="go(st.key)">
                  <IssueTypeIcon subtask />
                  <span class="jv-sub-key">{{ st.key }}</span>
                  <span class="jv-sub-sum">{{ st.summary }}</span>
                  <span class="badge" :class="jiraStatusBadge(st.status, st.status_category)">{{ st.status }}</span>
                </li>
              </ul>
            </div>

            <div class="jv-section">
              <h3>{{ t("jiraPanel.comments", { n: comments ? comments.length : 0 }) }}</h3>
              <div v-if="canComment" class="jv-comment-new">
                <UserAvatar :user="session.user.value" :size="30" round />
                <div class="stack jv-grow">
                  <AdfEditor
                    ref="newEditor"
                    :key="commentKey"
                    :label="t('jiraView.commentPlaceholder')"
                    min-height="70px"
                    :disabled="busy"
                    :mentions="mentionable"
                    @update="commentDoc = $event"
                  />
                  <span class="muted jv-hint">{{ t("jiraView.mentionHint") }}</span>
                  <div>
                    <button type="button" class="btn btn-primary btn-sm" :disabled="busy || !commentDoc || adfEmpty(commentDoc)" @click="sendComment">
                      {{ t("conflictDetail.comment") }}
                    </button>
                  </div>
                </div>
              </div>
              <LoadingScreen v-if="comments === null" compact />
              <ul v-else class="jv-comments">
                <li v-for="th in threads" :key="th.root.id" class="jv-thread">
                  <div v-for="c in [th.root, ...th.replies]" :key="c.id" class="jv-comment" :class="{ 'jv-reply': c !== th.root }">
                      <UserAvatar :user="personAvatar(c.author)" :size="c === th.root ? 30 : 26" round />
                      <div class="jv-grow">
                        <div>
                          <strong>{{ personName(c.author) || t("conflictDetail.system") }}</strong>
                          <span class="muted" :title="dateTime(c.created)"> · {{ ago(c.created) }}</span>
                          <span v-if="wasEdited(c)" class="muted" :title="dateTime(c.updated)"> · {{ t("jiraView.edited") }}</span>
                        </div>
                        <div v-if="editingId === c.id" class="stack jv-comment-edit">
                          <AdfEditor :initial="c.body" :label="t('jiraView.editComment')" min-height="70px" :disabled="busy" :mentions="mentionable" @update="editDoc = $event" />
                          <div class="row">
                            <button type="button" class="btn btn-primary btn-sm" :disabled="busy || !editDoc || adfEmpty(editDoc)" @click="saveEdit(c)">{{ t("common.save") }}</button>
                            <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="editingId = ''">{{ t("common.cancel") }}</button>
                          </div>
                        </div>
                        <AdfView v-else :doc="c.body" />
                        <div v-if="editingId !== c.id" class="jv-comment-foot">
                          <button
                            v-for="r in c.reactions || []"
                            :key="r.emoji"
                            type="button"
                            class="jv-reaction"
                            :class="{ mine: mineReacted(r) }"
                            :title="reactorNames(r)"
                            :aria-pressed="mineReacted(r)"
                            @click="react(c, r.emoji)"
                          >
                            <span>{{ r.emoji }}</span><span class="jv-reaction-n">{{ r.users.length }}</span>
                          </button>
                          <span class="jv-react-wrap">
                            <button
                              type="button"
                              class="jv-reaction jv-react-add"
                              :title="t('jiraView.addReaction')"
                              :aria-label="t('jiraView.addReaction')"
                              :aria-expanded="pickerFor === c.id"
                              @click="pickerFor = pickerFor === c.id ? '' : c.id"
                            >
                              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
                                <circle cx="12" cy="12" r="9" /><path d="M8.5 14.5c.9 1.2 2.1 1.8 3.5 1.8s2.6-.6 3.5-1.8" /><path d="M9 9.5h.01M15 9.5h.01" />
                              </svg>
                              <span aria-hidden="true">+</span>
                            </button>
                            <span v-if="pickerFor === c.id" class="jv-react-picker" role="menu" @keydown.esc="pickerFor = ''">
                              <button v-for="e in REACTIONS" :key="e" type="button" role="menuitem" :aria-label="e" @click="react(c, e)">{{ e }}</button>
                            </span>
                          </span>
                          <button v-if="canComment && c.author?.account_id" type="button" class="link-btn" @click="reply(c, th.root)">{{ t("jiraView.reply") }}</button>
                          <button v-if="canEditComment(c)" type="button" class="link-btn" :disabled="busy" @click="startEdit(c)">{{ t("jiraView.editComment") }}</button>
                          <button v-if="canDeleteComment(c)" type="button" class="link-btn" :disabled="busy" @click="removeComment(c)">{{ t("jiraView.deleteComment") }}</button>
                        </div>
                      </div>
                  </div>
                  <div v-if="replyingTo === th.root.id" class="jv-comment jv-reply jv-reply-new">
                    <UserAvatar :user="session.user.value" :size="26" round />
                    <div class="stack jv-grow">
                      <AdfEditor
                        ref="replyEditor"
                        :key="replyKey"
                        :initial="replyInit"
                        :label="t('jiraView.replyPlaceholder')"
                        min-height="60px"
                        :disabled="busy"
                        :mentions="mentionable"
                        @update="replyDoc = $event"
                      />
                      <div class="row">
                        <button type="button" class="btn btn-primary btn-sm" :disabled="busy || !replyDoc || adfEmpty(replyDoc)" @click="sendReply">{{ t("jiraView.reply") }}</button>
                        <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="cancelReply">{{ t("common.cancel") }}</button>
                      </div>
                    </div>
                  </div>
                </li>
              </ul>
            </div>
          </section>

          <!-- Cột phải: trạng thái + chi tiết -->
          <aside class="jv-side">
            <div class="row">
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
            </div>
            <div v-if="detail.conflict_id" class="jv-linked">
              <span class="badge b-condition">{{ t("jiraView.linkedConflict") }}</span>
              <button type="button" class="link-btn" @click="emit('open-conflict', detail.conflict_id)">{{ t("jiraView.openConflict") }}</button>
            </div>

            <div class="jv-details">
              <div class="jv-details-head">{{ t("jiraView.details") }}</div>
              <dl>
                <dt>{{ t("jiraDialog.assignee") }}</dt>
                <dd>
                  <CustomSelect
                    v-if="ed.assignee"
                    :model-value="f.assignee_id"
                    :options="assigneeOptions"
                    :disabled="busy"
                    :aria-label="t('jiraDialog.assignee')"
                    @update:model-value="(v) => setAndSave('assignee_id', v)"
                  />
                  <span v-else-if="detail.assignee" class="cs-person">
                    <UserAvatar :user="personAvatar(detail.assignee)" :size="24" round /><span>{{ personName(detail.assignee) }}</span>
                  </span>
                  <span v-else class="muted">{{ t("jiraDialog.noAssignee") }}</span>
                  <button v-if="canAssignMe" type="button" class="link-btn jv-assign-me" :disabled="busy" @click="setAndSave('assignee_id', me)">
                    {{ t("jiraView.assignToMe") }}
                  </button>
                </dd>

                <dt>{{ t("jiraDialog.priority") }}</dt>
                <dd>
                  <CustomSelect
                    v-if="ed.priority"
                    :model-value="f.priority_id"
                    :options="priorityOptions"
                    :disabled="busy"
                    :aria-label="t('jiraDialog.priority')"
                    @update:model-value="(v) => setAndSave('priority_id', v)"
                  />
                  <span v-else-if="detail.priority" class="badge" :class="jiraPriorityBadge(detail.priority.name)">{{ detail.priority.name }}</span>
                  <span v-else class="muted">—</span>
                </dd>

                <dt><label for="jv-start">{{ t("jiraDialog.startDate") }}</label></dt>
                <dd>
                  <input id="jv-start" v-model="f.start_date" type="date" class="field" :disabled="!ed.start_date || busy" @change="saveField('start_date')" />
                </dd>

                <dt><label for="jv-due">{{ t("jiraDialog.dueDate") }}</label></dt>
                <dd>
                  <input
                    id="jv-due"
                    v-model="f.due_date"
                    type="date"
                    class="field"
                    :min="f.start_date || undefined"
                    :disabled="!ed.due_date || busy"
                    @change="saveField('due_date')"
                  />
                </dd>

                <dt><label for="jv-est">{{ t("jiraDialog.estimate") }}</label></dt>
                <dd>
                  <input
                    id="jv-est"
                    v-model="f.estimate"
                    class="field"
                    :placeholder="t('jiraDialog.estimatePlaceholder')"
                    :disabled="!ed.estimate || busy"
                    @keydown.enter.prevent="$event.target.blur()"
                    @keydown.esc.stop="revert('estimate', $event)"
                    @blur="saveField('estimate')"
                  />
                </dd>

                <dt>{{ t("jiraView.reporterLabel") }}</dt>
                <dd>
                  <span v-if="detail.reporter" class="cs-person">
                    <UserAvatar :user="personAvatar(detail.reporter)" :size="24" round /><span>{{ personName(detail.reporter) }}</span>
                  </span>
                  <span v-else class="muted">—</span>
                </dd>
              </dl>
            </div>
            <p class="jv-meta muted">
              {{ t("jiraView.created", { date: dateTime(detail.created) }) }}<br />
              {{ t("jiraView.updated", { ago: ago(detail.updated) }) }}
            </p>
            <p v-if="canTriage" class="jv-meta muted">{{ t("jiraView.autoSaveHint") }}</p>
          </aside>
        </div>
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

<style scoped>
.jira-view { max-width: 1240px; width: calc(100vw - 48px); padding: 20px 24px 24px; overflow-x: hidden; }
.jv-top { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 14px; }
.jv-type { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: var(--muted); text-transform: uppercase; letter-spacing: 0.06em; }
.jv-key { font-weight: 700; font-size: 13.5px; }

.jv-grid { display: grid; grid-template-columns: minmax(0, 1fr) 380px; gap: 32px; align-items: start; }
@media (max-width: 900px) {
  .jv-grid { grid-template-columns: 1fr; }
  .jv-side { order: -1; position: static; }
}

.jv-summary {
  width: calc(100% + 8px);
  padding: 6px 8px;
  margin: 0 0 10px -8px;
  border: 1px solid transparent;
  border-radius: var(--radius);
  background: transparent;
  color: var(--text);
  font: inherit;
  font-size: 22px;
  font-weight: 650;
  line-height: 1.3;
  display: block;
  resize: none;
  overflow: hidden;
}
.jv-summary:not(:disabled):hover { background: var(--surface-3); }
.jv-summary:focus { outline: none; border-color: var(--accent); background: var(--surface-2); }
.jv-summary:disabled { opacity: 1; }

.jv-section { margin-top: 22px; }
.jv-section h3 { margin: 0 0 8px; font-size: 14px; font-weight: 700; }
.jv-desc { padding: 6px 8px; margin: 0 -8px; border-radius: var(--radius); }
.jv-desc.editable { cursor: text; }
.jv-desc.editable:hover { background: var(--surface-3); }

.jv-progress { display: flex; align-items: center; gap: 10px; margin-bottom: 8px; font-size: 12.5px; }
.jv-progress-bar { flex: 1; height: 6px; border-radius: 99px; background: var(--surface-3); overflow: hidden; }
.jv-progress-bar span { display: block; height: 100%; background: var(--ok, #22a06b); border-radius: inherit; transition: width 0.2s; }
.jv-subtable { overflow-x: auto; border: 1px solid var(--line); border-radius: var(--radius); }
.jv-subtable :deep(.table) { margin: 0; }
.jv-subtasks { list-style: none; margin: 0; padding: 0; border: 1px solid var(--line); border-radius: var(--radius); }
.jv-subtasks li { display: flex; align-items: center; gap: 10px; padding: 8px 10px; cursor: pointer; font-size: 13.5px; }
.jv-subtasks li + li { border-top: 1px solid var(--line); }
.jv-subtasks li:hover { background: var(--surface-3); }
.jv-sub-key { font-weight: 700; color: var(--accent); }
.jv-sub-sum { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.jv-comment-new { display: flex; gap: 10px; margin-bottom: 16px; }
.jv-comments { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 18px; }
.jv-thread { display: flex; flex-direction: column; gap: 12px; }
.jv-comment { display: flex; gap: 10px; }
/* Trả lời: thụt vào dưới bình luận gốc, có đường dọc nối như Jira */
/* Nhánh trả lời như Facebook: đường dọc đi xuống từ dưới avatar comment gốc, cong vào avatar từng trả lời.
   Trả lời thụt 40px (avatar gốc 30 + khoảng 10) → đường ở giữa avatar gốc: x = 14px trong thread, -26px trong trả lời. */
.jv-comment { position: relative; }
.jv-thread > .jv-comment:first-child:not(:last-child)::after {
  content: ""; position: absolute; left: 14px; top: 34px; bottom: -12px; border-left: 2px solid var(--line);
}
.jv-reply { margin-left: 40px; }
.jv-reply::before {
  content: ""; position: absolute; left: -26px; top: 0; width: 22px; height: 13px;
  border-left: 2px solid var(--line); border-bottom: 2px solid var(--line); border-bottom-left-radius: 12px;
}
.jv-reply:not(:last-child)::after {
  content: ""; position: absolute; left: -26px; top: 0; bottom: -12px; border-left: 2px solid var(--line);
}
.jv-grow { flex: 1; min-width: 0; }
.jv-hint { font-size: 12px; }
.jv-comment-edit { margin-top: 6px; }
.jv-comment-foot { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 12px; margin-top: 6px; font-size: 12.5px; }
.jv-comment-foot .link-btn { font-size: 12.5px; font-weight: 600; color: var(--muted); }
.jv-comment-foot .link-btn:hover:not(:disabled) { color: var(--text); }
.jv-reaction {
  display: inline-flex; align-items: center; gap: 4px; height: 26px; padding: 0 8px; border: 1px solid var(--line);
  border-radius: 999px; background: var(--surface-2); color: var(--text-2); font-size: 13px; cursor: pointer;
}
.jv-reaction:hover { background: var(--hover); }
.jv-reaction.mine { border-color: var(--accent); background: var(--accent-soft); color: var(--accent-strong); }
.jv-reaction-n { font-size: 12px; font-weight: 700; }
.jv-react-wrap { position: relative; display: inline-flex; }
.jv-react-add { color: var(--muted); }
.jv-react-picker {
  position: absolute; left: 0; bottom: calc(100% + 6px); z-index: 30; display: flex; gap: 2px; padding: 4px;
  background: var(--surface-2); border: 1px solid var(--line); border-radius: 999px; box-shadow: var(--shadow);
}
.jv-react-picker button { width: 32px; height: 32px; border: 0; border-radius: 50%; background: transparent; font-size: 18px; cursor: pointer; transition: transform 0.1s; }
.jv-react-picker button:hover { background: var(--hover); transform: scale(1.18); }

.jv-side { position: sticky; top: 0; display: flex; flex-direction: column; gap: 12px; }
.jv-linked { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.jv-details { border: 1px solid var(--line); border-radius: var(--radius); background: var(--surface-2); }
.jv-details-head { padding: 10px 14px; border-bottom: 1px solid var(--line); font-size: 12px; font-weight: 700; letter-spacing: 0.06em; text-transform: uppercase; }
.jv-details dl { display: grid; grid-template-columns: 104px minmax(0, 1fr); gap: 10px 12px; align-items: center; margin: 0; padding: 14px; }
.jv-details dt { font-size: 12.5px; color: var(--muted); font-weight: 600; }
.jv-details dd { margin: 0; min-width: 0; }
.jv-details .field { padding: 6px 9px; font-size: 13px; }
.jv-details :deep(.custom-select-trigger) { padding: 6px 30px 6px 9px; font-size: 13px; }
.jv-assign-me { display: inline-block; margin-top: 4px; font-size: 12.5px; }
.jv-meta { margin: 0; font-size: 12px; line-height: 1.6; }
</style>
