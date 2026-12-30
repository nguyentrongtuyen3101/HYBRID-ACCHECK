// Quyền theo role trong project — khớp domain.Permission bên api-service.
// UI dùng để ẩn/hiện thao tác; server vẫn là nơi kiểm tra quyền thật.

export const PROJECT_ROLES = ["owner", "editor", "viewer"];

export const Permission = Object.freeze({
  View: "view",
  Comment: "comment",
  Edit: "edit",
  RunAnalysis: "run_analysis",
  Triage: "triage",
  ManageMembers: "manage_members",
  ManageProject: "manage_project",
});

// READ_ONLY: quyền hiệu lực khi chưa đủ điều kiện thao tác (chưa kết nối Jira / dự án chưa gắn Jira) — chỉ xem.
export const READ_ONLY = "readonly";

const ROLE_PERMISSIONS = {
  [READ_ONLY]: [Permission.View],
  viewer: [Permission.View, Permission.Comment],
  editor: [Permission.View, Permission.Comment, Permission.Edit, Permission.RunAnalysis, Permission.Triage],
  owner: Object.values(Permission),
};

export function can(role, permission) {
  return (ROLE_PERMISSIONS[role] || []).includes(permission);
}

/**
 * Quyền thao tác thật trong project khi máy chủ bật Jira (khớp app.Authorizer bên api-service):
 * chưa kết nối Jira → chỉ xem; dự án chưa gắn project Jira → chỉ còn quản lý thành viên / cài đặt.
 * @param {string} role role trong project
 * @param {{ jiraOn: boolean, connected: boolean, linked: boolean }} jira
 * @param {string} permission
 */
export function canWork(role, { jiraOn, connected, linked }, permission) {
  if (!can(role, permission)) return false;
  if (!jiraOn || permission === Permission.View) return true;
  if (!connected) return false;
  return linked || permission === Permission.ManageMembers || permission === Permission.ManageProject;
}

// Khớp enum user_role / user_status / term_kind / permission_effect của api-service
export const SYSTEM_ROLES = ["admin", "user"];
export const USER_STATUSES = ["active", "disabled"];
export const TERM_KINDS = ["role", "resource", "action"];
export const EFFECTS = ["Allow", "Deny"];

// Người tạo project: không bị xoá / hạ quyền, không tự rời; chỉ người tạo (hoặc admin hệ thống) được xoá project.
// Khớp domain.EnsureCreatorKept / EnsureCanDeleteProject bên api-service.
export const isProjectCreator = (project, userId) => !!project?.owner_id && project.owner_id === userId;

export function canDeleteProject(project, user) {
  if (!can(project?.my_role, Permission.ManageProject)) return false;
  return user?.role === "admin" || !project.owner_id || project.owner_id === user?.id;
}

/** Màu nhãn vai trò: chủ sở hữu cam, biên tập xanh, người xem xám. */
export const roleBadge = (role) => (PROJECT_ROLES.includes(role) ? `b-role-${role}` : "b-user");
