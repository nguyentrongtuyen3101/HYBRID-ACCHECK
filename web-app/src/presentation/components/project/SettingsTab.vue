<script setup>
import { computed, reactive, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useContainer } from "../../../application/container.js";
import { useErrorText } from "../../composables/i18n.js";
import { showToast } from "../../composables/ui.js";
import CustomSelect from "../common/CustomSelect.vue";

const props = defineProps({ project: { type: Object, required: true } });
const emit = defineEmits(["changed"]);
const { t } = useI18n();
const { api, jira } = useContainer();
const errorText = useErrorText();

const form = reactive({ name: "", description: "" });
watch(
  () => props.project,
  (p) => Object.assign(form, { name: p.name, description: p.description || "" }),
  { immediate: true }
);

// ---------- Gắn project Jira (dùng tài khoản Jira của chính owner để liệt kê project) ----------
const jiraProjects = ref(null);
const jiraKey = ref("");
const jiraBusy = ref(false);
watch(
  () => props.project.jira_project_key,
  (k) => (jiraKey.value = k || ""),
  { immediate: true }
);
// Mọi dự án phải gắn Jira: chỉ đổi sang project Jira khác, không bỏ gắn được.
const jiraOptions = computed(() => [
  ...(props.project.jira_project_key ? [] : [{ value: "", label: t("jira.chooseProject") }]),
  ...(jiraProjects.value || []).map((p) => ({ value: p.key, label: `${p.name} (${p.key})` })),
]);
const jiraChanged = computed(() => !!jiraKey.value && jiraKey.value !== (props.project.jira_project_key || ""));

async function loadJiraProjects() {
  jiraBusy.value = true;
  try {
    jiraProjects.value = await api.jira.projects();
  } catch (e) {
    showToast(errorText(e), "error");
  } finally {
    jiraBusy.value = false;
  }
}

watch(
  () => jira.state.connected,
  (c) => c && jiraProjects.value === null && loadJiraProjects(),
  { immediate: true }
);

async function saveJira() {
  jiraBusy.value = true;
  try {
    await api.jira.linkProject(props.project.id, jiraKey.value);
    showToast(t("jira.projectLinked", { key: jiraKey.value }), "success");
    emit("changed");
  } catch (e) {
    showToast(errorText(e), "error");
  } finally {
    jiraBusy.value = false;
  }
}

// Tạo project Jira mới cùng tên (tài khoản Jira của mình làm lead) rồi gắn luôn.
async function createJira() {
  jiraBusy.value = true;
  try {
    const res = await api.jira.createProject(props.project.id);
    if (res.jira_project_key) {
      showToast(t("jira.projectCreated", { key: res.jira_project_key }), "success");
      emit("changed");
      loadJiraProjects();
    } else {
      const why = errorText({ code: res.jira_sync?.reason, params: { message: res.jira_sync?.message || "" } });
      showToast(t("projects.createdJiraFailed", { reason: why }), "error", 8000);
    }
  } catch (e) {
    showToast(errorText(e), "error");
  } finally {
    jiraBusy.value = false;
  }
}

// Tự đẩy xung đột mới phát hiện lên Jira (mặc định tắt).
const autoPush = ref(false);
watch(
  () => props.project.jira_auto_push,
  (v) => (autoPush.value = !!v),
  { immediate: true }
);

async function saveAutoPush() {
  jiraBusy.value = true;
  const on = autoPush.value;
  try {
    await api.jira.setAutoPush(props.project.id, on);
    showToast(on ? t("jira.autoPushOn") : t("jira.autoPushOff"), "success");
    emit("changed");
  } catch (e) {
    autoPush.value = !on;
    showToast(errorText(e), "error");
  } finally {
    jiraBusy.value = false;
  }
}

// Như các nút lưu khác: chỉ bật khi có thay đổi (tên không được rỗng), khoá khi đang lưu
const saving = ref(false);
const infoChanged = computed(
  () =>
    !!form.name.trim() &&
    (form.name.trim() !== props.project.name || form.description.trim() !== (props.project.description || "").trim())
);
async function save() {
  if (!infoChanged.value) return;
  saving.value = true;
  try {
    await api.projects.update(props.project.id, { name: form.name.trim(), description: form.description.trim() || null });
    showToast(t("settings.saved"), "success");
    emit("changed");
  } catch (e) {
    showToast(errorText(e), "error");
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <div class="card">
    <h2>{{ t("settings.title") }}</h2>
    <div class="stack">
      <div>
        <label class="label">{{ t("projects.name") }}</label>
        <input v-model="form.name" class="field" />
      </div>
      <div>
        <label class="label">{{ t("settings.description") }}</label>
        <input v-model="form.description" class="field" />
      </div>
      <div>
        <button type="button" class="btn btn-primary" :disabled="saving || !infoChanged" @click="save">{{ t("common.saveChanges") }}</button>
      </div>
    </div>
  </div>

  <div v-if="jira.state.configured" class="card mt-3">
    <h2>{{ t("jira.settingsTitle") }}</h2>
    <p class="muted">{{ t("jira.settingsHint") }}</p>
    <p v-if="project.jira_project_key">
      {{ t("jira.linkedProject") }}
      <a :href="jira.issueUrl(project.jira_project_key)" target="_blank" rel="noopener">{{ project.jira_project_key }}</a>
    </p>
    <div v-if="!jira.state.connected" class="alert">{{ t("jira.connectFirst") }}</div>
    <div v-else class="stack">
      <div>
        <label class="label">{{ t("jira.project") }}</label>
        <CustomSelect v-model="jiraKey" :options="jiraOptions" :disabled="jiraBusy" />
      </div>
      <div class="row-actions">
        <button type="button" class="btn btn-primary" :disabled="jiraBusy || !jiraChanged" @click="saveJira">{{ t("common.saveChanges") }}</button>
        <button v-if="!project.jira_project_key" type="button" class="btn" :disabled="jiraBusy" @click="createJira">
          {{ t("jira.createProject") }}
        </button>
      </div>
      <p v-if="!project.jira_project_key" class="muted">{{ t("jira.createProjectHint") }}</p>
      <template v-else>
        <label class="check-row">
          <input v-model="autoPush" type="checkbox" :disabled="jiraBusy" @change="saveAutoPush" />
          <span>{{ t("jira.autoPush") }}</span>
        </label>
        <p class="muted">{{ t("jira.autoPushHint") }}</p>
      </template>
    </div>
  </div>
</template>

<style scoped>
.row-actions { display: flex; gap: 8px; flex-wrap: wrap; }
</style>
