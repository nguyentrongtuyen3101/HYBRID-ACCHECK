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

/** Màu như Jira: To Do xám, đang làm xanh dương, đã đóng xanh lá. */
export const ISSUE_STATUS_BADGES = {
  todo: "b-todo",
  in_progress: "b-progress",
  pending: "b-progress",
  review: "b-progress",
  reopened: "b-progress",
  done: "b-closed",
  cancel: "b-closed",
};

/** Màu badge cho một trạng thái Jira (theo tên, không khớp thì theo nhóm new / indeterminate / done). */
export function jiraStatusBadge(name, category) {
  const n = String(name || "").trim().toLowerCase();
  if (["to do", "todo"].includes(n)) return "b-todo";
  if (["done", "cancel", "cancelled", "canceled"].includes(n)) return "b-closed";
  if (["in progress", "pending", "review", "in review", "reopened", "reopen"].includes(n)) return "b-progress";
  if (category === "done") return "b-closed";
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
