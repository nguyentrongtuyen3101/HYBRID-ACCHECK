// Đăng nhập bằng Google (OpenID Connect, luồng authorization code).
// start(): xin URL trang chọn tài khoản Google + state, giữ state và trang cần quay lại, chuyển sang Google.
// complete(): ở trang /auth/google/callback, so state rồi gửi code cho api-service đổi lấy phiên đăng nhập.

/**
 * @param {{ authApi: ReturnType<typeof import("../infrastructure/api/index.js").createAuthApi>,
 *           session: ReturnType<typeof import("./session.js").createSession>,
 *           storage: { save: (p: object) => void, take: () => any, redirect: (url: string) => void } }} deps
 */
export function createGoogleLogin({ authApi, session, storage }) {
  let enabled = null; // null = chưa hỏi máy chủ

  async function isEnabled() {
    if (enabled === null) {
      try {
        enabled = !!(await authApi.googleConfig()).enabled;
      } catch {
        return false; // lỗi mạng: không hiện nút, lần sau hỏi lại
      }
    }
    return enabled;
  }

  async function start(returnTo) {
    const { authorize_url: url, state } = await authApi.googleStart();
    storage.save({ state, returnTo });
    storage.redirect(url);
  }

  /** @returns {Promise<string>} trang cần quay lại */
  async function complete(query) {
    const pending = storage.take();
    if (query.error) throw Object.assign(new Error(String(query.error)), { code: "google_login_denied" });
    if (!pending || !query.code || pending.state !== query.state) {
      throw Object.assign(new Error("state mismatch"), { code: "google_login_invalid" });
    }
    await session.loginWithGoogle(String(query.code), String(query.state));
    return pending.returnTo || "/";
  }

  return { isEnabled, start, complete };
}
