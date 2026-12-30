// Người trên Jira (người nhận, người tạo, người bình luận) → tên + avatar để hiển thị.
// Người đã kết nối ReqSentinel lấy ảnh đại diện từ danh sách thành viên dự án; người chỉ có trên Jira hiện chữ cái đầu.
import { computed, unref } from "vue";
import { useI18n } from "vue-i18n";

export function useJiraPeople(members) {
  const { t } = useI18n();
  const byId = computed(() => Object.fromEntries((unref(members) || []).map((m) => [m.user_id, m])));

  /** Tên hiển thị: tên trên ReqSentinel, kèm tên trên Jira khi khác (vd tài khoản Jira tên "Req Sentinel"). */
  function personName(p) {
    if (!p) return "";
    if (p.user_name && p.name && p.user_name !== p.name) return t("jiraView.personBoth", { name: p.user_name, jira: p.name });
    return p.user_name || p.name;
  }
  /** Đối tượng cho UserAvatar từ người Jira. */
  function personAvatar(p) {
    if (!p) return null;
    const m = p.user_id ? byId.value[p.user_id] : null;
    return { full_name: m?.full_name || p.user_name || p.name || "", email: m?.email || "", avatar_url: m?.avatar_url || p.avatar_url || "" };
  }
  /** Đối tượng cho UserAvatar từ id người dùng ReqSentinel (dùng cho danh sách người nhận; url = ảnh máy chủ trả kèm). */
  function userAvatar(userId, name, url) {
    const m = byId.value[userId];
    return { full_name: m?.full_name || name || "", email: m?.email || "", avatar_url: m?.avatar_url || url || "" };
  }
  return { personName, personAvatar, userAvatar };
}
