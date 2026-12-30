-- Bộ trạng thái mới giống Jira: To Do, In Progress, Pending, Review, Reopened, Done, Cancel.
-- Đổi tên giá trị cũ (dữ liệu tự theo): open→todo, acknowledged→in_progress, resolved→done, false_positive→cancel.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_enum e JOIN pg_type t ON t.oid = e.enumtypid
               WHERE t.typname = 'issue_status' AND e.enumlabel = 'open') THEN
        ALTER TYPE issue_status RENAME VALUE 'open' TO 'todo';
        ALTER TYPE issue_status RENAME VALUE 'acknowledged' TO 'in_progress';
        ALTER TYPE issue_status RENAME VALUE 'resolved' TO 'done';
        ALTER TYPE issue_status RENAME VALUE 'false_positive' TO 'cancel';
    END IF;
END $$;

ALTER TYPE issue_status ADD VALUE IF NOT EXISTS 'pending' AFTER 'in_progress';
ALTER TYPE issue_status ADD VALUE IF NOT EXISTS 'review' AFTER 'pending';
ALTER TYPE issue_status ADD VALUE IF NOT EXISTS 'reopened' AFTER 'review';

-- Lịch sử hoạt động lưu trạng thái dạng chữ.
UPDATE conflict_activities SET from_value = CASE from_value
        WHEN 'open' THEN 'todo' WHEN 'acknowledged' THEN 'in_progress'
        WHEN 'resolved' THEN 'done' WHEN 'false_positive' THEN 'cancel' END
    WHERE kind IN ('detected', 'reopened', 'auto_resolved', 'status_changed')
      AND from_value IN ('open', 'acknowledged', 'resolved', 'false_positive');
UPDATE conflict_activities SET to_value = CASE to_value
        WHEN 'open' THEN 'todo' WHEN 'acknowledged' THEN 'in_progress'
        WHEN 'resolved' THEN 'done' WHEN 'false_positive' THEN 'cancel' END
    WHERE kind IN ('detected', 'reopened', 'auto_resolved', 'status_changed')
      AND to_value IN ('open', 'acknowledged', 'resolved', 'false_positive');
