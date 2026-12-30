-- Trả lời bình luận dạng cây (một cấp, như Jira): bình luận nào trả lời bình luận nào. Jira không lưu quan hệ này
-- nên ReqSentinel lưu khi trả lời từ webapp; bình luận viết thẳng trên Jira là bình luận gốc.
CREATE TABLE IF NOT EXISTS jira_comment_threads (
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    issue_key  varchar(64) NOT NULL,
    comment_id varchar(32) NOT NULL,
    parent_id  varchar(32) NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, comment_id)
);
CREATE INDEX IF NOT EXISTS idx_jira_comment_threads_issue ON jira_comment_threads (project_id, issue_key);
