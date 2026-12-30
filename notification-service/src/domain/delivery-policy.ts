import { type DomainEvent, EventTypes, num, str } from "./event.js";
import {
  type DeliveryPlan,
  type EmailMessage,
  type EmailTemplate,
  type NotificationDraft,
  type NotificationParams,
  emptyPlan,
  toLocale,
} from "./notification.js";

/**
 * Luật nghiệp vụ: mỗi loại sự kiện → ai nhận gì, qua kênh nào.
 * Thêm loại sự kiện mới = thêm 1 rule vào bảng (không sửa chỗ xử lý chung).
 *
 * Thông báo in-app lưu `type` + `params` để client hiển thị theo ngôn ngữ người dùng;
 * title/body tiếng Anh chỉ là bản dự phòng. Không đưa link chứa token vào params.
 */
export type DeliveryRule = (event: DomainEvent) => DeliveryPlan;

function actorName(e: DomainEvent): string {
  return e.actor?.name || e.actor?.email || "Someone";
}

function toEach(
  e: DomainEvent,
  params: NotificationParams,
  draft: { title: string; body: string; link: string | null },
): NotificationDraft[] {
  return e.recipients.map((userId) => ({ userId, type: e.type, params, ...draft }));
}

function projectLink(e: DomainEvent, query = ""): string {
  return `/projects/${str(e.data, "project_id")}${query}`;
}

function conflictLink(e: DomainEvent): string {
  return projectLink(e, `?tab=conflicts&issue=${str(e.data, "issue_id")}`);
}

/** Lấy phần path từ URL tuyệt đối để dùng làm link trong app. */
function pathOf(url: string): string | null {
  try {
    const u = new URL(url);
    return u.pathname + u.search;
  } catch {
    return null;
  }
}

/**
 * Email cho chủ tài khoản bị tác động: api-service gắn sẵn email/name/locale người nhận vào `data`.
 * Không có email (vd tự giao việc cho mình) → không gửi.
 */
function emailTo(e: DomainEvent, template: EmailTemplate, data: Record<string, unknown>): EmailMessage[] {
  const to = str(e.data, "email");
  if (!to) return [];
  return [
    {
      to,
      template,
      locale: toLocale(e.data.locale),
      data: { name: str(e.data, "name"), actorName: actorName(e), at: e.occurred_at, ...data },
    },
  ];
}

/**
 * Email cho nhiều người nhận: api-service gắn `recipients_email: [{email, name, locale}]`.
 * Link trong email luôn dẫn về ReqSentinel (`conflict_url`), kể cả khi thao tác đến từ Jira.
 */
function emailToEach(e: DomainEvent, template: EmailTemplate, data: Record<string, unknown>): EmailMessage[] {
  const list = Array.isArray(e.data.recipients_email) ? (e.data.recipients_email as Record<string, unknown>[]) : [];
  return list
    .filter((r) => r && typeof r === "object" && str(r, "email"))
    .map((r) => ({
      to: str(r, "email"),
      template,
      locale: toLocale(r.locale),
      data: { name: str(r, "name"), actorName: actorName(e), at: e.occurred_at, ...data },
    }));
}

/** Tham số chung của thông báo về conflict. */
function conflictParams(e: DomainEvent) {
  return {
    actor: actorName(e),
    project: str(e.data, "project_name"),
    conflict_type: str(e.data, "conflict_type"),
    explanation: str(e.data, "explanation"),
  };
}

function taskParams(e: DomainEvent) {
  return {
    actor: actorName(e),
    project: str(e.data, "project_name"),
    jira_key: str(e.data, "jira_key"),
    summary: str(e.data, "summary"),
  };
}

/** Các trường đã đổi trên issue: [{ field, from, to }]. */
function taskChanges(e: DomainEvent): { field: string; from: string; to: string }[] {
  const list = Array.isArray(e.data.changes) ? (e.data.changes as Record<string, unknown>[]) : [];
  return list
    .filter((c) => c && typeof c === "object" && str(c, "field"))
    .map((c) => ({ field: str(c, "field"), from: str(c, "from"), to: str(c, "to") }));
}

function taskLink(e: DomainEvent): string {
  return projectLink(e, `?tab=conflicts&view=tasks&task=${encodeURIComponent(str(e.data, "jira_key"))}`);
}

export const deliveryRules: Record<string, DeliveryRule> = {
  [EventTypes.MemberInvited]: (e) => {
    const params = { actor: actorName(e), project: str(e.data, "project_name"), role: str(e.data, "role") };
    return {
      notifications: toEach(e, params, {
        title: `You were invited to ${params.project}`,
        body: `${params.actor} invited you to join as ${params.role}.`,
        link: pathOf(str(e.data, "accept_url")),
      }),
      emails: [
        {
          to: str(e.data, "email"),
          template: "project_invitation",
          locale: toLocale(e.data.locale),
          data: {
            projectName: params.project,
            inviterName: str(e.data, "inviter_name") || params.actor,
            role: params.role,
            acceptUrl: str(e.data, "accept_url"),
            expiresAt: str(e.data, "expires_at"),
          },
        },
      ],
      signals: [],
    };
  },

  [EventTypes.MemberJoined]: (e) => {
    const params = {
      member: str(e.data, "member_name") || actorName(e),
      project: str(e.data, "project_name"),
      role: str(e.data, "role"),
    };
    return {
      ...emptyPlan(),
      notifications: toEach(e, params, {
        title: `${params.member} joined ${params.project}`,
        body: `They accepted your invitation as ${params.role}.`,
        link: projectLink(e, "?tab=members"),
      }),
    };
  },

  [EventTypes.MemberRoleChanged]: (e) => {
    const params = { actor: actorName(e), project: str(e.data, "project_name"), role: str(e.data, "role") };
    return {
      ...emptyPlan(),
      notifications: toEach(e, params, {
        title: `Your role in ${params.project} changed`,
        body: `${params.actor} changed your role to ${params.role}.`,
        link: projectLink(e),
      }),
      emails: emailTo(e, "member_role_changed", {
        projectName: params.project,
        role: params.role,
        fromRole: str(e.data, "from_role"),
        url: str(e.data, "project_url"),
      }),
    };
  },

  [EventTypes.MemberRemoved]: (e) => {
    const params = { actor: actorName(e), project: str(e.data, "project_name") };
    return {
      ...emptyPlan(),
      notifications: toEach(e, params, {
        title: `You were removed from ${params.project}`,
        body: `${params.actor} removed you from the project.`,
        link: null,
      }),
      emails: emailTo(e, "member_removed", {
        projectName: params.project,
        role: str(e.data, "role"),
        url: str(e.data, "app_url"),
      }),
    };
  },

  [EventTypes.ConflictAssigned]: (e) => {
    const params = conflictParams(e);
    return {
      ...emptyPlan(),
      notifications: toEach(e, params, {
        title: `${params.actor} assigned you a ${params.conflict_type}`,
        body: `${params.project}: ${params.explanation}`,
        link: conflictLink(e),
      }),
      emails: emailTo(e, "conflict_assigned", {
        projectName: params.project,
        conflictType: params.conflict_type,
        explanation: params.explanation,
        url: str(e.data, "conflict_url"),
      }),
    };
  },

  [EventTypes.ConflictStatusChanged]: (e) => {
    const params = { ...conflictParams(e), from: str(e.data, "from"), to: str(e.data, "to") };
    return {
      ...emptyPlan(),
      notifications: toEach(e, params, {
        title: `${params.actor} marked a ${params.conflict_type} as ${params.to}`,
        body: `${params.project}: ${params.explanation}`,
        link: conflictLink(e),
      }),
      emails: emailToEach(e, "conflict_status_changed", {
        projectName: params.project,
        conflictType: params.conflict_type,
        explanation: params.explanation,
        from: params.from,
        to: params.to,
        viaJira: str(e.data, "via") === "jira",
        url: str(e.data, "conflict_url"),
      }),
    };
  },

  [EventTypes.ConflictCommented]: (e) => {
    const params = { ...conflictParams(e), comment: str(e.data, "comment") };
    return {
      ...emptyPlan(),
      notifications: toEach(e, params, {
        title: `${params.actor} commented on a ${params.conflict_type}`,
        body: params.comment,
        link: conflictLink(e),
      }),
      emails: emailToEach(e, "conflict_commented", {
        projectName: params.project,
        conflictType: params.conflict_type,
        comment: params.comment,
        viaJira: str(e.data, "via") === "jira",
        url: str(e.data, "conflict_url"),
      }),
    };
  },

  // Task Jira không gắn xung đột (tab Task): giao việc / bình luận qua ReqSentinel
  [EventTypes.JiraTaskAssigned]: (e) => {
    const params = taskParams(e);
    return {
      ...emptyPlan(),
      notifications: toEach(e, params, {
        title: `${params.actor} assigned you ${params.jira_key}`,
        body: `${params.project}: ${params.summary}`,
        link: taskLink(e),
      }),
      emails: emailToEach(e, "jira_task_assigned", {
        projectName: params.project,
        jiraKey: params.jira_key,
        summary: params.summary,
        url: str(e.data, "task_url"),
      }),
    };
  },

  [EventTypes.JiraTaskCommented]: (e) => {
    const params = { ...taskParams(e), comment: str(e.data, "comment") };
    return {
      ...emptyPlan(),
      notifications: toEach(e, params, {
        title: `${params.actor} commented on ${params.jira_key}`,
        body: params.comment,
        link: taskLink(e),
      }),
      emails: emailToEach(e, "jira_task_commented", {
        projectName: params.project,
        jiraKey: params.jira_key,
        summary: params.summary,
        comment: params.comment,
        url: str(e.data, "task_url"),
      }),
    };
  },

  // Được @nhắc trong bình luận issue Jira (như Jira: báo riêng người được nhắc)
  [EventTypes.JiraTaskMentioned]: (e) => {
    const params = { ...taskParams(e), comment: str(e.data, "comment") };
    return {
      ...emptyPlan(),
      notifications: toEach(e, params, {
        title: `${params.actor} mentioned you on ${params.jira_key}`,
        body: params.comment,
        link: taskLink(e),
      }),
      emails: emailToEach(e, "jira_task_mentioned", {
        projectName: params.project,
        jiraKey: params.jira_key,
        summary: params.summary,
        comment: params.comment,
        url: str(e.data, "task_url"),
      }),
    };
  },

  // Issue Jira được sửa qua ReqSentinel: báo người liên quan (người nhận, người tạo) như Jira
  [EventTypes.JiraTaskUpdated]: (e) => {
    const changes = taskChanges(e);
    const params = { ...taskParams(e), fields: changes.map((c) => c.field).join(",") };
    return {
      ...emptyPlan(),
      notifications: toEach(e, params, {
        title: `${params.actor} updated ${params.jira_key}`,
        body: changes.map((c) => (c.to || c.from ? `${c.field}: ${c.from || "—"} → ${c.to || "—"}` : c.field)).join(" · "),
        link: taskLink(e),
      }),
      emails: emailToEach(e, "jira_task_updated", {
        projectName: params.project,
        jiraKey: params.jira_key,
        summary: params.summary,
        changes,
        url: str(e.data, "task_url"),
      }),
    };
  },

  // Tiến độ job: chỉ đẩy realtime, không lưu thành thông báo
  [EventTypes.JobProgress]: (e) => ({
    ...emptyPlan(),
    signals: e.recipients.map((userId) => ({ userId, channel: "job:progress", payload: e.data })),
  }),

  [EventTypes.JobFinished]: (e) => {
    const failed = str(e.data, "status") === "failed";
    const params = {
      project: str(e.data, "project_name"),
      status: str(e.data, "status"),
      succeeded: num(e.data, "processed") - num(e.data, "failed"),
      total: num(e.data, "total"),
      open_issues: num(e.data, "open_issues"),
      error: str(e.data, "error"),
    };
    return {
      notifications: toEach(e, params, {
        title: failed ? `Analysis of ${params.project} failed` : `Analysis of ${params.project} finished`,
        body: failed
          ? params.error
          : `${params.succeeded}/${params.total} stories analyzed · ${params.open_issues} open conflicts`,
        link: projectLink(e, "?tab=conflicts"),
      }),
      emails: [],
      signals: e.recipients.map((userId) => ({ userId, channel: "job:progress", payload: e.data })),
    };
  },

  [EventTypes.PasswordResetRequested]: (e) => ({
    ...emptyPlan(),
    emails: [
      {
        to: str(e.data, "email"),
        template: "password_reset",
        locale: toLocale(e.data.locale),
        data: { name: str(e.data, "name"), resetUrl: str(e.data, "reset_url"), expiresAt: str(e.data, "expires_at") },
      },
    ],
  }),

  // ---- Tác động lên chính tài khoản: chỉ email (người dùng có thể đang không đăng nhập)
  [EventTypes.AccountCreated]: (e) => ({
    ...emptyPlan(),
    emails: emailTo(e, "account_created", {
      email: str(e.data, "email"),
      role: str(e.data, "role"),
      url: str(e.data, "login_url"),
      forgotUrl: str(e.data, "forgot_url"),
    }),
  }),

  [EventTypes.AccountRoleChanged]: (e) => ({
    ...emptyPlan(),
    emails: emailTo(e, "account_role_changed", {
      fromRole: str(e.data, "from_role"),
      role: str(e.data, "role"),
      url: str(e.data, "app_url"),
    }),
  }),

  [EventTypes.AccountStatusChanged]: (e) => ({
    ...emptyPlan(),
    emails: emailTo(e, "account_status_changed", { status: str(e.data, "status"), url: str(e.data, "app_url") }),
  }),

  [EventTypes.PasswordChanged]: (e) => ({
    ...emptyPlan(),
    emails: emailTo(e, "password_changed", {
      by: str(e.data, "by"),
      url: str(e.data, "login_url"),
      forgotUrl: str(e.data, "forgot_url"),
    }),
  }),
};

/** Sự kiện không có rule → không gửi gì (service khác có thể quan tâm). */
export function planDelivery(event: DomainEvent, rules: Record<string, DeliveryRule> = deliveryRules): DeliveryPlan {
  const rule = rules[event.type];
  if (!rule) return emptyPlan();
  const plan = rule(event);
  return { ...plan, emails: plan.emails.filter((m) => m.to.includes("@")) };
}
