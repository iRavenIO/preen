package startup

import (
	"context"
	"errors"
	"fmt"

	"gitlab.com/koushamad/preen/core/launchd"
)

// MaxSystemJobLabels bounds the labels of one call of SystemJobs.
const MaxSystemJobLabels = 50

// SystemJob is what launchd holds for one job of the system domain.
type SystemJob struct {
	Label string
	// PID is the process id of the job, 0 when it does not run or when this
	// could not be read. It is never guessed.
	PID int
	// Program is the absolute path launchd prints as the job's program, "" when
	// it prints none or one that is not an absolute path.
	Program string
	// Loaded is true when launchd answered for the label and the answer was
	// read. A job that is not loaded, or whose answer could not be read, is
	// Loaded false with PID 0 and no program.
	Loaded bool
}

// SystemJobs asks launchd, for each label, what the system domain holds. It
// runs the one fixed read form "launchctl print system/<label>" through the
// vetted runner and nothing else. This is allowed for the person's own engine
// because that form is readable by every user, so no right is needed and
// nothing is changed. No plist is read and no folder is opened.
//
// A label that does not pass the label rule of package launchd, or more than
// MaxSystemJobLabels labels, is refused as an error for the whole call. An
// answer that cannot be read gives a job with Loaded false. The context
// ending is an error.
func SystemJobs(ctx context.Context, labels []string) ([]SystemJob, error) {
	if len(labels) > MaxSystemJobLabels {
		return nil, fmt.Errorf("startup: more than %d labels", MaxSystemJobLabels)
	}
	for _, l := range labels {
		if err := launchd.ValidLabel(l); err != nil {
			return nil, errors.New("startup: a label is not valid")
		}
	}
	a := &asker{ctx: ctx, uid: ownUID()}
	out := make([]SystemJob, 0, len(labels))
	for _, l := range labels {
		job := SystemJob{Label: l}
		r, err := a.ask(formPrintSystemService, l)
		if err != nil {
			return nil, err
		}
		if r.Status == answerOK {
			if info, ok := parseService(r.Text, domainSystem, l); ok {
				job.Loaded = true
				job.Program = info.Program
				if info.HasPID && info.PID > 0 {
					job.PID = info.PID
				}
			}
		}
		out = append(out, job)
	}
	return out, nil
}
