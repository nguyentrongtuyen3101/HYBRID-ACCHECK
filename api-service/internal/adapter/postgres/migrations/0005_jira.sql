-- Tích hợp Jira Cloud: mỗi thành viên tự kết nối tài khoản Atlassian của mình (OAuth 2.0 3LO),
-- ReqSentinel thao tác trên Jira bằng chính tài khoản đó nên lịch sử Jira ghi đúng người làm.
-- Không có tài khoản dùng chung.

-- Kết nối Jira của từng người dùng. Token mã hoá AES-256-GCM (khoá JIRA_TOKEN_KEY), không lưu bản rõ.
CREATE TABLE IF NOT EXISTS jira_links (
    user_id       uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    cloud_id      text        NOT NULL,
    account_id    text        NOT NULL,  -- accountId Atlassian, dùng khi giao việc trên Jira
    display_name  text        NOT NULL DEFAULT '',
    access_token  bytea       NOT NULL,
    refresh_token bytea       NOT NULL,
    expires_at    timestamptz NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS jira_links_account_idx ON jira_links (account_id);

-- Project ReqSentinel gắn với một project Jira (theo key, vd "RS").
ALTER TABLE projects ADD COLUMN IF NOT EXISTS jira_project_key text;

-- Conflict đã đẩy lên / gắn với issue Jira nào (vd "RS-12").
ALTER TABLE conflict_issues ADD COLUMN IF NOT EXISTS jira_issue_key text;
-- Đồng bộ ngược (Jira → ReqSentinel): lúc gắn, và giá trị "updated" của issue Jira đã xử lý gần nhất.
ALTER TABLE conflict_issues ADD COLUMN IF NOT EXISTS jira_linked_at timestamptz;
ALTER TABLE conflict_issues ADD COLUMN IF NOT EXISTS jira_updated_at timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS conflict_issues_jira_key_uq
    ON conflict_issues (project_id, jira_issue_key) WHERE jira_issue_key IS NOT NULL;

-- Hoạt động mới trên conflict: gắn / gỡ issue Jira.
ALTER TYPE issue_activity_kind ADD VALUE IF NOT EXISTS 'jira_linked';
ALTER TYPE issue_activity_kind ADD VALUE IF NOT EXISTS 'jira_unlinked';

-- Hoạt động đến từ Jira (người sửa trực tiếp trên Jira):
--   via_jira: hiện nhãn "qua Jira"; actor_label: tên trên Jira khi người đó chưa kết nối tài khoản với ReqSentinel;
--   jira_comment_id: bình luận Jira tương ứng (bình luận đẩy lên từ ReqSentinel cũng ghi id, để không kéo về trùng).
ALTER TABLE conflict_activities ADD COLUMN IF NOT EXISTS via_jira boolean NOT NULL DEFAULT false;
ALTER TABLE conflict_activities ADD COLUMN IF NOT EXISTS actor_label text;
ALTER TABLE conflict_activities ADD COLUMN IF NOT EXISTS jira_comment_id text;
CREATE UNIQUE INDEX IF NOT EXISTS conflict_activities_jira_comment_uq
    ON conflict_activities (issue_id, jira_comment_id) WHERE jira_comment_id IS NOT NULL;

-- Đồng bộ project hai chiều:
--   tạo project trên ReqSentinel (người tạo đã kết nối) → tạo luôn project Jira và gắn;
--   tạo project trên Jira (người làm lead đã kết nối) → tạo luôn project ReqSentinel, người đó làm owner.
-- jira_projects_seen: project Jira đã xử lý (đã nhập, đã gắn, hoặc có sẵn lúc người đó mới kết nối), để gỡ gắn
-- rồi cũng không bị nhập lại. Dòng chèn trước khi nhập nên hai lượt đồng bộ chạy song song không nhập trùng.
CREATE TABLE IF NOT EXISTS jira_projects_seen (
    jira_project_id text PRIMARY KEY,
    seen_at         timestamptz NOT NULL DEFAULT now()
);
-- false: chưa ghi nhận các project Jira có sẵn của người này (lần quét đầu chỉ đánh dấu, không nhập).
ALTER TABLE jira_links ADD COLUMN IF NOT EXISTS projects_baselined boolean NOT NULL DEFAULT false;

-- Báo cáo dữ liệu cá nhân cho Atlassian (Personal Data Reporting API, bắt buộc với app lưu accountId):
--   profile_at: lúc đọc accountId / tên Jira (gửi đi làm updatedAt);
--   reported_at: lần báo gần nhất (mỗi tài khoản không báo dày hơn chu kỳ, mặc định 7 ngày).
ALTER TABLE jira_links ADD COLUMN IF NOT EXISTS profile_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE jira_links ADD COLUMN IF NOT EXISTS reported_at timestamptz;

-- Đồng bộ thành viên hai chiều: vai trò Jira (role id) đã khớp lần cuối của từng tài khoản trong project,
-- để biết bên nào vừa đổi (ReqSentinel hay Jira).
CREATE TABLE IF NOT EXISTS jira_member_snapshot (
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    account_id text NOT NULL,
    role_id    text NOT NULL,
    PRIMARY KEY (project_id, account_id)
);
