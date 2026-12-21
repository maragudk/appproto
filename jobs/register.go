package jobs

import (
	"log/slog"

	"maragu.dev/glue/jobs"
)

type RegisterOpts struct {
	Log *slog.Logger
}

// Register all available jobs with the given dependencies.
//
// There are none yet. Each job goes in with r.Register, under an [app/model.JobName], as a [jobs.Func]
// that gets what it needs from opts.
func Register(r *jobs.Runner, opts RegisterOpts) {
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
}
