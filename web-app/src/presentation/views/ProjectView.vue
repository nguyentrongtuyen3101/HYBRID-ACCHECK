<script setup>
import { computed, onMounted, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";
import { useContainer } from "../../application/container.js";
import { can, canDeleteProject, canWork, Permission, READ_ONLY } from "../../domain/roles.js";
import { useEnumLabel, useErrorText } from "../composables/i18n.js";
import { showConfirm, showToast } from "../composables/ui.js";
import StoriesTab from "../components/project/StoriesTab.vue";
import MatrixTab from "../components/project/MatrixTab.vue";
import DictionaryTab from "../components/project/DictionaryTab.vue";
import CheckTab from "../components/project/CheckTab.vue";
import ConflictsTab from "../components/project/ConflictsTab.vue";
import RunsTab from "../components/project/RunsTab.vue";
import ReportTab from "../components/project/ReportTab.vue";
import MembersTab from "../components/project/MembersTab.vue";
import ActivityTab from "../components/project/ActivityTab.vue";
import LoadingScreen from "../components/common/LoadingScreen.vue";
import SettingsTab from "../components/project/SettingsTab.vue";
import PageHeader from "../components/common/PageHeader.vue";
import JiraConnectButton from "../components/project/JiraConnectButton.vue";

const props = defineProps({ id: { type: String, required: true } });
const { t } = useI18n();
const route = useRoute();
const router = useRouter();
const { api, session, jira } = useContainer();
const errorText = useErrorText();
const label = useEnumLabel();

const detail = ref(null);
const members = ref([]);
const error = ref("");
const runsVersion = ref(0);

const role = computed(() => detail.value?.project.my_role || "viewer");
// Máy chủ bật Jira: chưa kết nối Jira thì chỉ xem; dự án chưa gắn project Jira thì chỉ quản lý thành viên / cài đặt.
const jiraCtx = computed(() => ({
  jiraOn: jira.state.configured,
  connected: jira.state.connected,
  linked: !!detail.value?.project.jira_project_key,
}));
const needConnect = computed(() => jira.state.loaded && jira.state.configured && !jira.state.connected);
const needLink = computed(() => jira.state.configured && !!detail.value && !detail.value.project.jira_project_key);
// workRole: role đưa cho các tab nội dung; memberRole: cho tab thành viên.
const workRole = computed(() => (canWork(role.value, jiraCtx.value, Permission.Comment) ? role.value : READ_ONLY));
const memberRole = computed(() => (needConnect.value ? READ_ONLY : role.value));
const connecting = ref(false);

async function connectJira() {
  connecting.value = true;
  try {
    await jira.start(route.fullPath);
  } catch (e) {
    showToast(errorText(e), "error");
    connecting.value = false;
  }
}
const tabs = computed(() =>
  [
    ["stories"],
    ["matrix"],
    ["dictionary"],
    ["check"],
    ["conflicts", detail.value?.project.open_issue_count],
    ["runs"],
    ["report"],
    ["members"],
    can(role.value, Permission.ManageProject) && ["activity"],
    can(role.value, Permission.ManageProject) && ["settings"],
  ].filter(Boolean)
);
const tab = computed(() => {
  const value = String(route.query.tab || "stories");
  return tabs.value.some(([k]) => k === value) ? value : "stories";
});

function setTab(key) {
  router.replace({ query: { tab: key } });
}

async function refresh() {
  try {
    const [d, m] = await Promise.all([api.projects.get(props.id), api.members.list(props.id)]);
    detail.value = d;
    members.value = m;
    error.value = "";
  } catch (e) {
    error.value = errorText(e);
  }
}

async function deleteProject() {
  if (!(await showConfirm(t("project.deleteConfirm"), t("projects.deleteTitle")))) return;
  try {
    await api.projects.remove(props.id);
    showToast(t("projects.deleted"), "success");
    router.push("/");
  } catch (e) {
    showToast(errorText(e), "error");
  }
}

function onAnalyzed() {
  runsVersion.value++;
  refresh();
}

onMounted(() => {
  refresh();
  if (!jira.state.loaded) jira.refresh().catch(() => {});
});
</script>

<template>
  <section>
    <PageHeader :title="detail?.project.name || t('project.fallbackTitle')" :subtitle="detail?.project.description || ''">
      <template #meta>
        <button type="button" class="eyebrow" @click="router.push('/')">{{ t("project.backToProjects") }}</button>
        <span v-if="detail" class="badge" :class="role === 'owner' ? 'b-missing' : 'b-user'">{{ label("projectRole", role) }}</span>
      </template>
      <JiraConnectButton v-if="detail" />
      <button v-if="detail && canDeleteProject(detail.project, session.user.value)" type="button" class="btn btn-danger btn-sm" @click="deleteProject">
        {{ t("project.deleteButton") }}
      </button>
    </PageHeader>

    <div v-if="error" class="alert alert-error">{{ error }}</div>
    <LoadingScreen v-else-if="!detail" />

    <div v-else>
      <div v-if="needConnect" class="alert jira-gate">
        <span>{{ t("project.jiraGate.connect") }}</span>
        <button type="button" class="btn btn-primary btn-sm" :disabled="connecting" @click="connectJira">{{ t("jira.connect") }}</button>
      </div>
      <div v-else-if="needLink" class="alert jira-gate">
        <span>{{ can(role, Permission.ManageProject) ? t("project.jiraGate.linkOwner") : t("project.jiraGate.linkMember") }}</span>
        <button v-if="can(role, Permission.ManageProject) && tab !== 'settings'" type="button" class="btn btn-primary btn-sm" @click="setTab('settings')">
          {{ t("project.jiraGate.openSettings") }}
        </button>
      </div>

      <div class="tabs tabs-scroll">
        <button v-for="[key, count] in tabs" :key="key" type="button" :class="{ active: tab === key }" @click="setTab(key)">
          {{ t(`project.tabs.${key}`) }}<span v-if="count" class="tab-count">{{ count }}</span>
        </button>
      </div>

      <StoriesTab v-if="tab === 'stories'" :project-id="id" :role="workRole" :stories="detail.user_stories" @changed="refresh" />
      <MatrixTab v-else-if="tab === 'matrix'" :project-id="id" :role="workRole" :rows="detail.permission_matrix" @changed="refresh" />
      <DictionaryTab v-else-if="tab === 'dictionary'" :project-id="id" :role="workRole" />
      <CheckTab v-else-if="tab === 'check'" :project-id="id" :role="workRole" :stories="detail.user_stories" @analyzed="onAnalyzed" />
      <ConflictsTab
        v-else-if="tab === 'conflicts'"
        :project-id="id"
        :role="workRole"
        :members="members"
        :stories="detail.user_stories"
        :jira-project-key="detail.project.jira_project_key || ''"
        @changed="refresh"
      />
      <RunsTab v-else-if="tab === 'runs'" :key="runsVersion" :project-id="id" />
      <ReportTab v-else-if="tab === 'report'" :project-id="id" />
      <MembersTab v-else-if="tab === 'members'" :project-id="id" :role="memberRole" :members="members" :creator-id="detail.project.owner_id || ''" @changed="refresh" />
      <ActivityTab v-else-if="tab === 'activity'" :project-id="id" :members="members" />
      <SettingsTab v-else-if="tab === 'settings'" :project="detail.project" @changed="refresh" />
    </div>
  </section>
</template>

<style scoped>
.jira-gate {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
</style>
