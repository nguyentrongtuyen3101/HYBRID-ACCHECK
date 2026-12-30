-- Cảm xúc (👍 🔥 ❤️ ...) trên bình luận của issue Jira, thả từ ReqSentinel. API công khai của Jira không có cảm xúc
-- nên lưu ở đây; mỗi người thả mỗi loại một lần trên một bình luận.
CREATE TABLE IF NOT EXISTS jira_comment_reactions (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    issue_key  varchar(64) NOT NULL,
    comment_id varchar(32) NOT NULL,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    emoji      varchar(16) NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, comment_id, user_id, emoji)
);
CREATE INDEX IF NOT EXISTS idx_jira_comment_reactions_issue ON jira_comment_reactions (project_id, issue_key);
