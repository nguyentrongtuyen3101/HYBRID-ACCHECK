// Truy cập trình duyệt: ngôn ngữ, chế độ sáng/tối, thuộc tính của <html>, localStorage.
import { matchLocale } from "../../domain/preferences.js";

const PREFS_KEY = "reqsentinel.preferences";

export const browserEnvironment = {
  browserLocale: () => matchLocale(navigator.languages?.length ? navigator.languages : [navigator.language]),
  prefersDark: () => window.matchMedia?.("(prefers-color-scheme: dark)").matches ?? false,
};

export const documentAppearance = {
  locale(locale) {
    document.documentElement.lang = locale;
  },
  theme(theme) {
    document.documentElement.dataset.theme = theme;
  },
};

export const preferenceStorage = {
  load() {
    try {
      return JSON.parse(localStorage.getItem(PREFS_KEY)) || {};
    } catch {
      return {};
    }
  },
  save(prefs) {
    try {
      localStorage.setItem(PREFS_KEY, JSON.stringify(prefs));
    } catch {
      /* chế độ riêng tư / hết dung lượng: bỏ qua */
    }
  },
};

// Lượt chuyển sang trang khác rồi quay về (Jira, Google): giữ state để so + trang cần quay lại trong sessionStorage.
function pendingRedirect(key) {
  return {
    save(pending) {
      sessionStorage.setItem(key, JSON.stringify(pending));
    },
    take() {
      try {
        return JSON.parse(sessionStorage.getItem(key));
      } catch {
        return null;
      } finally {
        sessionStorage.removeItem(key);
      }
    },
    redirect(url) {
      window.location.assign(url);
    },
  };
}

// Lượt đăng nhập Google đang dở.
export const googleLoginStorage = pendingRedirect("reqsentinel.google.login");

// Lượt kết nối Jira đang dở: state để so khi Atlassian quay về + trang cần quay lại.
const JIRA_KEY = "reqsentinel.jira.connect";

export const jiraConnectStorage = pendingRedirect(JIRA_KEY);
