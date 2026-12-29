-- Tự đẩy xung đột mới phát hiện lên Jira, bật / tắt theo từng project (mặc định tắt).
ALTER TABLE projects ADD COLUMN IF NOT EXISTS jira_auto_push boolean NOT NULL DEFAULT false;
