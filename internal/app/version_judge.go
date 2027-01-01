package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/syudead/vv/internal/domain"
)

// errJudgingTurnedOff snoozes a pair whose judging was turned off mid-judgement, so it waits without spending an
// attempt.
var errJudgingTurnedOff = fmt.Errorf("duplicate judging was turned off: %w", domain.ErrJobSnoozed)

type VersionJudgeStore interface {
	// JudgementInput reads both fingerprints and properties of a claimed pair.
	JudgementInput(ctx context.Context, keys [2]string) (domain.VersionJudgeJob, error)
	// ApplyJudgement records the result and ends the pair's job, or leaves it waiting out its retry delay.
	ApplyJudgement(ctx context.Context, keys [2]string, result domain.VersionJudgeResult) (bool, error)
	RecoverRunningJudgements(ctx context.Context) (int, error)
}

type VersionJudgeSettingsStore interface {
	VersionJudgingEnabled(ctx context.Context) (bool, error)
	SaveVersionJudgingEnabled(ctx context.Context, enabled bool) error
}

type VersionJudgeOptions struct {
	Store    VersionJudgeStore
	Settings VersionJudgeSettingsStore
	// Wake wakes the job scheduler, which runs version_judge jobs through HandleJob.
	Wake Waker
	// Nil uses slog.Default.
	Logger *slog.Logger
}

// VersionJudge judges the version_judge jobs the scheduler grants, comparing the stored
// fingerprints and file properties; see docs/design-docs/duplicate-judging.md.
type VersionJudge struct {
	store    VersionJudgeStore
	settings VersionJudgeSettingsStore
	logger   *slog.Logger
	// Wake reacts to candidate changes and to settings that make pairs claimable.
	Waker

	// Serialize result application with the judging switch, so no result commits after judging is turned off.
	saveMu sync.Mutex
}

// NewVersionJudge does not process work until the scheduler runs its HandleJob.
func NewVersionJudge(opts VersionJudgeOptions) *VersionJudge {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &VersionJudge{
		store:    opts.Store,
		settings: opts.Settings,
		logger:   logger.With(slog.String("component", "duplicate-judging")),
		Waker:    opts.Wake,
	}
}

func (j *VersionJudge) Enabled(ctx context.Context) (bool, error) {
	return j.settings.VersionJudgingEnabled(ctx)
}

// SaveEnabled wakes the scheduler, so turning judging on resumes the jobs it kept queued while paused.
func (j *VersionJudge) SaveEnabled(ctx context.Context, enabled bool) error {
	j.saveMu.Lock()
	err := j.settings.SaveVersionJudgingEnabled(ctx, enabled)
	j.saveMu.Unlock()
	if err != nil {
		return err
	}
	j.Wake()
	return nil
}

// PausedJobKinds pauses version_judge jobs while judging is off, so they keep their attempts until it is turned on.
func (j *VersionJudge) PausedJobKinds(ctx context.Context) ([]domain.JobKind, error) {
	on, err := j.Enabled(ctx)
	if err != nil || on {
		return nil, err
	}
	return []domain.JobKind{domain.JobVersionJudge}, nil
}

// Recover returns pairs interrupted by a restart to waiting; it runs before the scheduler starts.
func (j *VersionJudge) Recover(ctx context.Context) error {
	recovered, err := j.store.RecoverRunningJudgements(ctx)
	if err != nil {
		return err
	}
	if recovered > 0 {
		j.logger.Info("requeued interrupted duplicate judgements", slog.Int("count", recovered))
	}
	return nil
}

// HandleJob judges the claimed pair and records the result, which ends the job or schedules its retry. An error goes
// back to the scheduler, which records it as a failed judgement, or as a snooze for errJudgingTurnedOff.
func (j *VersionJudge) HandleJob(ctx context.Context, job domain.Job) error {
	keys := [2]string{job.ContentKey, job.ContentKeyB}
	input, err := j.store.JudgementInput(ctx, keys)
	if err != nil {
		// Judging turned off first discards this failure as it would any other result.
		if off := j.requireOn(ctx, keys); errors.Is(off, errJudgingTurnedOff) {
			return off
		}
		return err
	}
	result := j.judge(input)
	return j.record(ctx, input.Keys, result)
}

func (j *VersionJudge) judge(job domain.VersionJudgeJob) domain.VersionJudgeResult {
	rule := domain.JudgeVersionFrames(job.Fingerprints[0], job.Fingerprints[1])
	evidence := domain.NewVersionJudgeEvidence(job.Fingerprints[0], job.Fingerprints[1], rule)
	evidence.Properties = domain.CompareVersionProperties(job.Properties[0], job.Properties[1])
	verdict := domain.VersionUndecided
	switch {
	case rule.Outcome == domain.VersionFramesSame:
		verdict = domain.VersionSame
	case domain.VersionPropertiesSame(evidence.Properties):
		verdict, evidence.ByProperties = domain.VersionSame, true
	}
	j.logger.Info("judged a possible duplicate",
		slog.String("key_a", job.Keys[0]), slog.String("key_b", job.Keys[1]),
		slog.String("rule", rule.Outcome.String()), slog.Int("frames_compared", rule.Compared),
		slog.Int("frames_differing", rule.Differing), slog.String("verdict", verdict.String()),
		slog.Bool("by_properties", evidence.ByProperties))
	return domain.VersionJudgeResult{Verdict: verdict, Evidence: evidence}
}

// record applies the result under the settings lock only while judging is on; otherwise the pair snoozes, so no
// bundle or dismissal commits after SaveEnabled(false) returns.
func (j *VersionJudge) record(ctx context.Context, keys [2]string, result domain.VersionJudgeResult) error {
	j.saveMu.Lock()
	defer j.saveMu.Unlock()
	if err := j.requireOn(ctx, keys); err != nil {
		return err
	}
	_, err := j.store.ApplyJudgement(ctx, keys, result)
	return err
}

// requireOn returns errJudgingTurnedOff while judging is off, so the claimed pair snoozes instead of recording a result.
func (j *VersionJudge) requireOn(ctx context.Context, keys [2]string) error {
	on, err := j.Enabled(ctx)
	if err != nil {
		return err
	}
	if !on {
		j.logger.Info("discarded a duplicate judgement because judging was turned off",
			slog.String("key_a", keys[0]), slog.String("key_b", keys[1]))
		return errJudgingTurnedOff
	}
	return nil
}
