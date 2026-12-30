<script setup>
// Atlassian quay về đây kèm ?code=&state= (hoặc ?error= khi người dùng từ chối).
import { onMounted, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";
import { useContainer } from "../../application/container.js";
import { useErrorText } from "../composables/i18n.js";
import { showToast } from "../composables/ui.js";
import LoadingScreen from "../components/common/LoadingScreen.vue";

const { t } = useI18n();
const route = useRoute();
const router = useRouter();
const { jira } = useContainer();
const errorText = useErrorText();
const error = ref("");

onMounted(async () => {
  try {
    const back = await jira.complete(route.query);
    showToast(t("jira.connected", { name: jira.state.display_name }), "success");
    router.replace(back);
  } catch (e) {
    error.value = errorText(e);
  }
});
</script>

<template>
  <section class="card">
    <h2>{{ t("jira.callbackTitle") }}</h2>
    <div v-if="error" class="stack">
      <div class="alert alert-error">{{ error }}</div>
      <button type="button" class="btn btn-secondary" @click="router.replace('/')">{{ t("jira.backHome") }}</button>
    </div>
    <LoadingScreen v-else compact :text="t('jira.finishing')" />
  </section>
</template>
