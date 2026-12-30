-- Luật kết nối Jira: tài khoản Atlassian phải cùng email với tài khoản ReqSentinel (không ai dùng tài khoản Jira
-- của người khác). Tài khoản Jira của quản trị viên ReqSentinel làm "tài khoản hệ thống": mời người vào site Jira,
-- tạo project, cài trạng thái, tắt email Jira.
ALTER TABLE jira_links ADD COLUMN IF NOT EXISTS email text;

-- Kết nối cũ chưa xác minh email: gỡ để người dùng kết nối lại bằng đúng tài khoản Atlassian của mình.
DELETE FROM jira_links WHERE email IS NULL;
