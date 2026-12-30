<script setup>
import { onMounted, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useRouter } from "vue-router";
import { useContainer } from "../../application/container.js";
import { useEnumLabel, useErrorText, useFormat } from "../composables/i18n.js";
import PageHeader from "../components/common/PageHeader.vue";
import LoadingScreen from "../components/common/LoadingScreen.vue";
import { CONFLICT_BADGES } from "../../domain/conflicts.js";

const { t } = useI18n();
const router = useRouter();
const { api } = useContainer();
const errorText = useErrorText();
const label = useEnumLabel();
const { dateTime } = useFormat();
const PAGE = 30;
const items = ref(null);
const error = ref("");
const more = ref(false); // còn lần chạy cũ hơn chưa tải
const loadingMore = ref(false);

async function load() {
  const offset = items.value?.length || 0;
  const page = (await api.analysis.history(PAGE, offset)).items;
  // trang sau có thể trùng dòng nếu vừa có lần chạy mới: bỏ dòng đã có
  const seen = new Set((items.value || []).map((r) => r.id));
  items.value = [...(items.value || []), ...page.filter((r) => !seen.has(r.id))];
  more.value = page.length === PAGE;
}
async function loadMore() {
  loadingMore.value = true;
  try {
    await load();
  } catch (e) {
    error.value = errorText(e);
  } finally {
    loadingMore.value = false;
  }
}

onMounted(async () => {
  try {
    await load();
  } catch (e) {
    error.value = errorText(e);
  }
});
</script>

<template>
  <section>
    <PageHeader :eyebrow="t('page.history.eyebrow')" :title="t('page.history.title')" :dim="t('page.history.dim')" :subtitle="t('history.subtitle')" />
    <div class="card">
      <div v-if="error" class="alert alert-error">{{ error }}</div>
      <LoadingScreen v-else-if="items === null" />
      <div v-else-if="!items.length" class="empty">{{ t("history.empty") }}</div>
      <table v-else class="table">
        <thead>
          <tr>
            <th>{{ t("history.status") }}</th>
            <th>{{ t("history.project") }}</th>
            <th>{{ t("history.types") }}</th>
            <th>{{ t("history.userStory") }}</th>
            <th>{{ t("history.when") }}</th>
            <th class="col-actions"></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in items" :key="r.id">
            <td>
              <span class="badge" :class="r.is_consistent ? 'b-ok' : 'b-err'">{{ r.is_consistent ? t("runs.ok") : t("runs.conflict") }}</span>
            </td>
            <td class="muted">{{ r.project_name || t("history.adhoc") }}</td>
            <td>
            <span v-if="r.conflict_types.length" class="badge-list">
              <span v-for="c in r.conflict_types" :key="c" class="badge" :class="CONFLICT_BADGES[c]">{{ label("conflictType", c) }}</span>
            </span>
            <span v-else class="muted">—</span>
          </td>
            <td>{{ r.user_story }}</td>
            <td class="muted">{{ dateTime(r.created_at) }}</td>
            <td class="col-actions">
              <button type="button" class="btn btn-secondary btn-sm" @click="router.push(`/runs/${r.id}`)">{{ t("common.view") }}</button>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-if="items?.length && more" class="history-more">
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loadingMore" @click="loadMore">
          {{ loadingMore ? t("common.loading") : t("history.loadMore") }}
        </button>
      </div>
    </div>
  </section>
</template>

<style scoped>
.history-more { display: flex; justify-content: center; margin-top: 14px; }
</style>
