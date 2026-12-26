package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/service"
)

func (s *JobServer) jobPublishRun(ctx context.Context, job dbgen.Job) error {
	var p service.PublishRunPayload
	if err := json.Unmarshal([]byte(job.Payload), &p); err != nil {
		return fmt.Errorf("publish job: parse payload: %w", err)
	}
	return s.publishSvc.ExecuteRun(ctx, job.WorkspaceID, p.PublishTargetID, p.PublishRunID)
}

// PublishScheduler ticks every minute and enqueues runs for after_quiet
// publish targets whose project changed and has since been quiet.
type PublishScheduler struct {
	svc publishService
}

// NewPublishScheduler creates a PublishScheduler using the job server's publish service.
func NewPublishScheduler(s *JobServer) *PublishScheduler {
	return &PublishScheduler{svc: s.publishSvc}
}

// Start launches the scheduler goroutine. It exits when ctx is cancelled.
func (p *PublishScheduler) Start(ctx context.Context) {
	if p.svc == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if n, err := p.svc.EnqueueDue(ctx); err != nil {
					slog.ErrorContext(ctx, "publish scheduler: enqueue due targets", "error", err)
				} else if n > 0 {
					slog.InfoContext(ctx, "publish scheduler: enqueued runs", "count", n)
				}
			}
		}
	}()
}
