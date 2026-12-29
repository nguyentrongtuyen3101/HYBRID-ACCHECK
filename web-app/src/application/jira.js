// Kết nối Jira của người đang đăng nhập (OAuth 2.0 3LO của Atlassian).
// start(): xin URL trang đồng ý, giữ state + trang cần quay lại, chuyển sang Atlassian.
// complete(): ở trang /jira/callback, so state rồi gửi code cho api-service đổi lấy token.
import { reactive } from "vue";

/**
 * @param {{ jiraApi: ReturnType<typeof import("../infrastructure/api/index.js").createJiraApi>,
 *           storage: { save: (p: object) => void, take: () => any, redirect: (url: string) => void } }} deps
 */
export function createJiraConnector({ jiraApi, storage }) {
  // Dùng chung cho mọi component: tình trạng kết nối của người đang đăng nhập.
  const state = reactive({ loaded: false, configured: false, connected: false, display_name: "", site_url: "" });

  async function refresh() {
    Object.assign(state, await jiraApi.connection(), { loaded: true });
    return state;
  }

  async function start(returnTo) {
    const { authorize_url: url, state: oauthState } = await jiraApi.start();
    storage.save({ state: oauthState, returnTo });
    storage.redirect(url);
  }

  /** @returns {Promise<string>} trang cần quay lại */
  async function complete(query) {
    const pending = storage.take();
    if (query.error) throw Object.assign(new Error(query.error_description || query.error), { code: "jira_connect_denied" });
    if (!pending || !query.code || pending.state !== query.state) {
      throw Object.assign(new Error("state mismatch"), { code: "jira_connect_invalid" });
    }
    Object.assign(state, await jiraApi.complete(query.code, query.state), { loaded: true });
    return pending.returnTo || "/";
  }

  // Đổi người đăng nhập: quên kết nối của người trước, lần sau hỏi lại máy chủ.
  function reset() {
    Object.assign(state, { loaded: false, connected: false, display_name: "", site_url: "" });
  }

  async function disconnect() {
    await jiraApi.disconnect();
    Object.assign(state, { connected: false, display_name: "" });
  }

  const issueUrl = (key) => (state.site_url && key ? `${state.site_url}/browse/${key}` : "");

  return { state, refresh, reset, start, complete, disconnect, issueUrl };
}
