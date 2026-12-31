<script setup>
import { onMounted, reactive, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";
import { useContainer } from "../../application/container.js";
import { useErrorText } from "../composables/i18n.js";
import AuthCard from "../components/common/AuthCard.vue";

const { t } = useI18n();
const route = useRoute();
const router = useRouter();
const { session, google } = useContainer();
const errorText = useErrorText();

const tab = ref(route.query.tab === "register" ? "register" : "login");
const busy = ref(false);
const error = ref("");
const prefill = String(route.query.email || "");
const login = reactive({ email: prefill, password: "" });
const reg = reactive({ fullName: "", email: prefill, password: "" });
const emailInput = ref(null);
const googleOn = ref(false);

function nextUrl() {
  const next = String(route.query.next || "/");
  const safe = next.startsWith("/") && !next.startsWith("//") && !next.startsWith("/login");
  return safe ? next : "/";
}

function switchTab(value) {
  tab.value = value;
  error.value = "";
}

async function submit(action) {
  busy.value = true;
  error.value = "";
  try {
    await action();
    router.replace(nextUrl());
  } catch (e) {
    error.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

const onLogin = () => submit(() => session.login(login.email, login.password));
const onRegister = () => submit(() => session.register(reg));

async function onGoogle() {
  busy.value = true;
  error.value = "";
  try {
    await google.start(nextUrl()); // chuyển sang trang Google, quay về /auth/google/callback
  } catch (e) {
    error.value = errorText(e);
    busy.value = false;
  }
}

onMounted(async () => {
  emailInput.value?.focus();
  googleOn.value = await google.isEnabled();
});
</script>

<template>
  <AuthCard>
    <div class="tabs">
      <button type="button" :class="{ active: tab === 'login' }" @click="switchTab('login')">{{ t("auth.signIn") }}</button>
      <button type="button" :class="{ active: tab === 'register' }" @click="switchTab('register')">{{ t("auth.createAccount") }}</button>
    </div>

    <form v-if="tab === 'login'" class="stack" @submit.prevent="onLogin">
      <div>
        <label class="label" for="login-email">{{ t("auth.email") }}</label>
        <input id="login-email" ref="emailInput" v-model="login.email" class="field" type="email" autocomplete="username" required />
      </div>
      <div>
        <label class="label" for="login-password">{{ t("auth.password") }}</label>
        <input id="login-password" v-model="login.password" class="field" type="password" autocomplete="current-password" required />
      </div>
      <button type="submit" class="btn btn-primary btn-arrow" :disabled="busy">{{ t("auth.signIn") }}</button>
      <RouterLink class="muted" to="/forgot-password">{{ t("auth.forgotLink") }}</RouterLink>
    </form>

    <form v-else class="stack" @submit.prevent="onRegister">
      <div>
        <label class="label" for="reg-name">{{ t("auth.fullName") }}</label>
        <input id="reg-name" v-model="reg.fullName" class="field" autocomplete="name" />
      </div>
      <div>
        <label class="label" for="reg-email">{{ t("auth.email") }}</label>
        <input id="reg-email" v-model="reg.email" class="field" type="email" autocomplete="username" required />
      </div>
      <div>
        <label class="label" for="reg-password">{{ t("auth.passwordHint") }}</label>
        <input id="reg-password" v-model="reg.password" class="field" type="password" autocomplete="new-password" minlength="8" required />
      </div>
      <button type="submit" class="btn btn-primary btn-arrow" :disabled="busy">{{ t("auth.createAccount") }}</button>
    </form>

    <template v-if="googleOn">
      <div class="or-line"><span>{{ t("auth.or") }}</span></div>
      <button type="button" class="btn btn-secondary google-btn" :disabled="busy" @click="onGoogle">
        <svg viewBox="0 0 48 48" width="18" height="18" aria-hidden="true">
          <path fill="#EA4335" d="M24 9.5c3.5 0 6.6 1.2 9.1 3.6l6.8-6.8C35.8 2.4 30.3 0 24 0 14.6 0 6.6 5.4 2.6 13.2l7.9 6.2C12.4 13.6 17.7 9.5 24 9.5z" />
          <path fill="#4285F4" d="M46.1 24.5c0-1.6-.1-3.1-.4-4.5H24v9h12.4c-.5 2.9-2.2 5.3-4.6 6.9l7.4 5.8c4.3-4 6.9-9.9 6.9-17.2z" />
          <path fill="#FBBC05" d="M10.5 28.6c-.5-1.4-.8-3-.8-4.6s.3-3.2.8-4.6l-7.9-6.2C.9 16.6 0 20.2 0 24s.9 7.4 2.6 10.8l7.9-6.2z" />
          <path fill="#34A853" d="M24 48c6.5 0 11.9-2.1 15.9-5.8l-7.4-5.8c-2.1 1.4-4.8 2.3-8.5 2.3-6.3 0-11.6-4.1-13.5-9.9l-7.9 6.2C6.6 42.6 14.6 48 24 48z" />
        </svg>
        <span>{{ t("auth.google") }}</span>
      </button>
    </template>

    <div v-if="error" class="alert alert-error mt-3">{{ error }}</div>
  </AuthCard>
</template>

<style scoped>
.or-line {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  margin: 1rem 0 0.75rem;
  color: var(--muted, #888);
  font-size: 0.85rem;
}
.or-line::before,
.or-line::after {
  content: "";
  flex: 1;
  border-top: 1px solid var(--border, #ddd);
}
.google-btn {
  width: 100%;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.6rem;
}
</style>
