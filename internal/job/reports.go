package job

import (
	"context"
	"strings"
	"time"

	"github.com/emaori/ziba/internal/domain"
)

// Reporting is a side effect of processing, never a prerequisite for it.
func (r *Runner) observeProblem(ctx context.Context, p domain.ProcessingProblem, recovered bool) {
	if ctx.Err() != nil {
		return
	}
	for _, source := range r.sources {
		if source.ID == p.SourceID && source.Newsletter != nil {
			for _, secret := range []string{source.Newsletter.Username, source.Newsletter.Password} {
				if secret != "" {
					p.Reason = strings.ReplaceAll(p.Reason, secret, "[credential omitted]")
				}
			}
		}
	}
	reportCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var err error
	if recovered {
		err = r.store.RecoverProblem(reportCtx, p)
	} else {
		_, err = r.store.RecordProblem(reportCtx, p)
	}
	if err != nil {
		r.log.Error("could not persist processing report", "stage", p.Stage, "error", domain.SafeDiagnostic(err.Error()))
	}
}
