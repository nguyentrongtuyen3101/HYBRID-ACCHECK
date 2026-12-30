<script setup>
// Google quay về đây kèm ?code=&state= (hoặc ?error= khi người dùng huỷ).
import { onMounted, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";
import { useContainer } from "../../application/container.js";
import { useErrorText } from "../composables/i18n.js";
import AuthCard from "../components/common/AuthCard.vue";
import LoadingScreen from "../components/common/LoadingScreen.vue";

const { t } = useI18n();
const route = useRoute();
const router = useRouter();
const { google } = useContainer();
const errorText = useErrorText();
const error = ref("");

function safe(next) {
  return typeof next === "string" && next.startsWith("/") && !next.startsWith("//") ? next : "/";
}

onMounted(async () => {
  try {
    router.replace(safe(await google.complete(route.query)));
  } catch (e) {
    error.value = errorText(e);
  }
});
</script>

<template>
  <AuthCard>
    <div v-if="error" class="stack">
      <div class="alert alert-error">{{ error }}</div>
      <button type="button" class="btn btn-secondary" @click="router.replace('/login')">{{ t("auth.backToLogin") }}</button>
    </div>
  </AuthCard>
  <LoadingScreen v-if="!error" fullscreen :text="t('auth.googleFinishing')" />
</template>
