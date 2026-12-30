// Loại conflict và vòng đời xử lý — khớp domain.IssueStatus bên api-service.

export const CONFLICT_TYPES = [
  "Missing Permission",
  "Action Conflict",
  "Effect Conflict",
  "Scope Conflict",
  "Condition Conflict",
];

export const CONFLICT_BADGES = {
  Normal: "b-normal",
  "Missing Permission": "b-missing",
  "Action Conflict": "b-action",
  "Effect Conflict": "b-effect",
  "Scope Conflict": "b-scope",
  "Condition Conflict": "b-condition",
};

/** Vòng đời xử lý conflict, giống trạng thái Jira (nhãn hiển thị nằm trong i18n: enums.issueStatus.*). */
export const ISSUE_STATUSES = ["todo", "in_progress", "pending", "review", "reopened", "done", "cancel"];

/** Đang xử lý (chưa Done / Cancel). */
export const ACTIVE_STATUSES = ["todo", "in_progress", "pending", "review", "reopened"];

/** Màu như Jira, mỗi trạng thái một màu: To Do xám, In Progress xanh dương, Pending vàng, Review tím,
 * Reopened cam, Done xanh lá, Cancel xám đậm. */
export const ISSUE_STATUS_BADGES = {
  todo: "b-todo",
  in_progress: "b-progress",
  pending: "b-pending",
  review: "b-review",
  reopened: "b-reopened",
  done: "b-done",
  cancel: "b-cancel",
};

/** Màu (biến CSS) từng trạng thái / loại conflict, cho biểu đồ thanh của báo cáo. */
export const ISSUE_STATUS_COLORS = {
  todo: "var(--muted)", in_progress: "var(--info)", pending: "var(--warn)", review: "var(--violet)",
  reopened: "var(--accent)", done: "var(--ok)", cancel: "var(--dim)",
};
export const CONFLICT_COLORS = {
  Normal: "var(--ok)", "Missing Permission": "var(--accent)", "Action Conflict": "var(--info)", "Effect Conflict": "var(--err)",
  "Scope Conflict": "var(--violet)", "Condition Conflict": "var(--warn)",
};

const JIRA_STATUS_NAMES = {
  "to do": "todo", todo: "todo", "in progress": "in_progress", pending: "pending", review: "review", "in review": "review",
  reopened: "reopened", reopen: "reopened", done: "done", cancel: "cancel", cancelled: "cancel", canceled: "cancel",
};

/** Màu badge cho một trạng thái Jira (theo tên, không khớp thì theo nhóm new / indeterminate / done). */
export function jiraStatusBadge(name, category) {
  const known = JIRA_STATUS_NAMES[String(name || "").trim().toLowerCase()];
  if (known) return ISSUE_STATUS_BADGES[known];
  if (category === "done") return "b-done";
  if (category === "new") return "b-todo";
  return "b-progress";
}

/** Màu badge cho độ ưu tiên Jira (Highest → Lowest, kể cả tên tiếng Việt / Nhật hay gặp). */
export function jiraPriorityBadge(name) {
  const n = String(name || "").trim().toLowerCase();
  if (!n) return "";
  if (["highest", "blocker", "critical", "rất cao", "最高"].includes(n)) return "prio prio-highest";
  if (["high", "major", "cao", "高"].includes(n)) return "prio prio-high";
  if (["medium", "normal", "trung bình", "中"].includes(n)) return "prio prio-medium";
  if (["low", "minor", "thấp", "低"].includes(n)) return "prio prio-low";
  if (["lowest", "trivial", "rất thấp", "最低"].includes(n)) return "prio prio-lowest";
  return "prio";
}

/** Trạng thái chuyển tới được: đang xử lý → mọi trạng thái khác; Done / Cancel → chỉ Reopened. */
export function nextStatuses(status) {
  if (!ISSUE_STATUSES.includes(status)) return [];
  if (!ACTIVE_STATUSES.includes(status)) return ["reopened"];
  return ISSUE_STATUSES.filter((s) => s !== status);
}

export const JOB_STATUSES = ["queued", "running", "completed", "failed"];

export const JOB_STATUS_BADGES = { queued: "b-missing", running: "b-missing", completed: "b-ok", failed: "b-err" };
