package worker

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"time"
)

// JiraPuller kéo thay đổi làm trực tiếp trên Jira về ReqSentinel (hiện thực: jira.Service).
type JiraPuller interface {
	PullAll(ctx context.Context) error
}

// RunJiraSync gọi PullAll theo chu kỳ cho tới khi ctx bị huỷ.
func RunJiraSync(ctx context.Context, p JiraPuller, interval time.Duration, log *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if err := p.PullAll(runCtx); err != nil && ctx.Err() == nil {
			log.Warn("jira sync error", "err", err)
		}
		cancel()
	}
}

// JiraReporter báo dữ liệu cá nhân (accountId Jira) cho Atlassian (hiện thực: jira.Service).
type JiraReporter interface {
	ReportPersonalData(ctx context.Context) error
}

// RunJiraPrivacy gọi ReportPersonalData mỗi giờ (lệch ngẫu nhiên vài phút, Atlassian khuyên tránh giờ chẵn);
// mỗi tài khoản chỉ thực sự được báo khi đến hạn.
func RunJiraPrivacy(ctx context.Context, r JiraReporter, log *slog.Logger) {
	wait := time.Duration(1+rand.IntN(10)) * time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		if err := r.ReportPersonalData(runCtx); err != nil && ctx.Err() == nil {
			log.Warn("jira personal data report error", "err", err)
		}
		cancel()
		wait = time.Hour + time.Duration(rand.IntN(600))*time.Second
	}
}
