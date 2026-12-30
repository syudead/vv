package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

type fakeActivityLog struct {
	entries   map[int64]domain.ActivityEntry
	recovered int
}

func (f *fakeActivityLog) ListActivity(
	context.Context, domain.Audience, domain.ActivityQuery, string, int,
) (domain.ActivityPage, error) {
	return domain.ActivityPage{}, nil
}

func (f *fakeActivityLog) ActivityEntry(_ context.Context, id int64) (domain.ActivityEntry, error) {
	entry, ok := f.entries[id]
	if !ok {
		return domain.ActivityEntry{}, domain.ErrNotFound
	}
	return entry, nil
}

func (f *fakeActivityLog) ActivityDetail(context.Context, int64) (domain.ActivityDetail, error) {
	return domain.ActivityDetail{}, nil
}

func (f *fakeActivityLog) RecoverInterruptedActivity(context.Context) (int, error) {
	return f.recovered, nil
}

type recordingRetrier struct{ retried []int64 }

func (r *recordingRetrier) RetryActivity(_ context.Context, entry domain.ActivityEntry) error {
	r.retried = append(r.retried, entry.ID)
	return nil
}

type recordingUndoer struct{ undone []int64 }

func (u *recordingUndoer) UndoActivity(_ context.Context, entry domain.ActivityEntry) (domain.ActivityEntry, error) {
	u.undone = append(u.undone, entry.ID)
	return domain.ActivityEntry{ID: 100, Kind: domain.ActivityUndo, UndoesID: entry.ID}, nil
}

func activityLogFixture() *fakeActivityLog {
	failed := domain.ActivityEntry{ID: 1, Kind: domain.ActivityImport, Status: domain.ActivityAttention, Reason: domain.ActivityFailed}
	done := domain.ActivityEntry{ID: 2, Kind: domain.ActivityImport, Status: domain.ActivityDone, Outcome: domain.ActivityCompleted}
	same := domain.ActivityEntry{ID: 3, Kind: domain.ActivityVersionJudgement, Status: domain.ActivityDone,
		Outcome: domain.ActivitySame, Decider: domain.ActivityByAI}
	// An entry an earlier version left, which offers neither action.
	tags := domain.ActivityEntry{ID: 4, Kind: domain.ActivityAutoTag, Status: domain.ActivityDone, Decider: domain.ActivityByAI}
	return &fakeActivityLog{entries: map[int64]domain.ActivityEntry{
		1: failed, 2: done, 3: same, 4: tags,
	}}
}

func TestActivityRetryWithoutRetriers(t *testing.T) {
	activity := NewActivity(ActivityOptions{Store: activityLogFixture()})
	if err := activity.RetryActivity(context.Background(), 1); !errors.Is(err, domain.ErrActivityNotRetryable) {
		t.Errorf("振り分け先の無い import = %v, want ErrActivityNotRetryable", err)
	}
	if err := activity.RetryActivity(context.Background(), 99); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("無い記録 = %v, want ErrNotFound", err)
	}
	if _, err := activity.UndoActivity(context.Background(), 3); !errors.Is(err, domain.ErrActivityNotUndoable) {
		t.Errorf("振り分け先の無い version_judgement = %v, want ErrActivityNotUndoable", err)
	}
}

func TestActivityDispatchesByKind(t *testing.T) {
	retrier := &recordingRetrier{}
	undoer := &recordingUndoer{}
	activity := NewActivity(ActivityOptions{
		Store:    activityLogFixture(),
		Retriers: map[domain.ActivityKind]ActivityRetrier{domain.ActivityImport: retrier},
		Undoers: map[domain.ActivityKind]ActivityUndoer{
			domain.ActivityVersionJudgement: undoer, domain.ActivityAutoTag: undoer,
		},
	})
	ctx := context.Background()
	if err := activity.RetryActivity(ctx, 1); err != nil {
		t.Fatalf("失敗した import のやり直し: %v", err)
	}
	if err := activity.RetryActivity(ctx, 2); !errors.Is(err, domain.ErrActivityNotRetryable) {
		t.Errorf("done の import = %v, want ErrActivityNotRetryable", err)
	}
	if len(retrier.retried) != 1 || retrier.retried[0] != 1 {
		t.Errorf("やり直した記録 = %v, want [1]", retrier.retried)
	}

	if undo, err := activity.UndoActivity(ctx, 3); err != nil || undo.UndoesID != 3 {
		t.Fatalf("自動の束ねの取り消し = %+v, %v", undo, err)
	}
	if _, err := activity.UndoActivity(ctx, 4); !errors.Is(err, domain.ErrActivityNotUndoable) {
		t.Errorf("以前の版の auto_tag = %v, want ErrActivityNotUndoable", err)
	}
	if _, err := activity.UndoActivity(ctx, 2); !errors.Is(err, domain.ErrActivityNotUndoable) {
		t.Errorf("import の取り消し = %v, want ErrActivityNotUndoable", err)
	}
	if want := []int64{3}; !slices.Equal(undoer.undone, want) {
		t.Errorf("取り消した記録 = %v, want %v", undoer.undone, want)
	}
}

func TestActivityRecoverInterrupted(t *testing.T) {
	store := activityLogFixture()
	store.recovered = 2
	if recovered, err := NewActivity(ActivityOptions{Store: store}).RecoverInterrupted(context.Background()); err != nil || recovered != 2 {
		t.Errorf("RecoverInterrupted = %d, %v; want 2", recovered, err)
	}
}
