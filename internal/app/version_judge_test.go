package app

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

// The in-memory fake keeps the inputs of claimable pairs and the results applied to them.
type fakeVersionJudgeStore struct {
	mu      sync.Mutex
	inputs  map[[2]string]domain.VersionJudgeJob
	results []domain.VersionJudgeResult

	inputErr error
	applyErr error
	// onInput runs while a judgement reads its pair.
	onInput func()
}

func newFakeVersionJudgeStore(jobs ...domain.VersionJudgeJob) *fakeVersionJudgeStore {
	s := &fakeVersionJudgeStore{inputs: map[[2]string]domain.VersionJudgeJob{}}
	for _, job := range jobs {
		s.inputs[job.Keys] = job
	}
	return s
}

func (s *fakeVersionJudgeStore) JudgementInput(_ context.Context, keys [2]string) (domain.VersionJudgeJob, error) {
	if s.onInput != nil {
		s.onInput()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inputErr != nil {
		return domain.VersionJudgeJob{}, s.inputErr
	}
	return s.inputs[keys], nil
}

func (s *fakeVersionJudgeStore) ApplyJudgement(_ context.Context, _ [2]string, result domain.VersionJudgeResult) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.applyErr != nil {
		return false, s.applyErr
	}
	s.results = append(s.results, result)
	return true, nil
}

func (s *fakeVersionJudgeStore) RecoverRunningJudgements(context.Context) (int, error) {
	return 0, nil
}

func (s *fakeVersionJudgeStore) lastResult(t *testing.T) domain.VersionJudgeResult {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.results) == 0 {
		t.Fatal("結果を反映していない")
	}
	return s.results[len(s.results)-1]
}

func (s *fakeVersionJudgeStore) resultCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.results)
}

type fakeVersionJudgeSettings struct {
	mu      sync.Mutex
	enabled bool
}

func (s *fakeVersionJudgeSettings) VersionJudgingEnabled(context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabled, nil
}

func (s *fakeVersionJudgeSettings) SaveVersionJudgingEnabled(_ context.Context, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enabled = enabled
	return nil
}

// Only differing frame indexes have distance 33 in the twenty-frame fingerprints.
func versionJudgeJob(differing ...int) domain.VersionJudgeJob {
	a := domain.Fingerprint{Version: domain.FingerprintVersion, IntervalMs: 1000}
	b := domain.Fingerprint{Version: domain.FingerprintVersion, IntervalMs: 1000}
	for i := range 20 {
		a.Frames = append(a.Frames, domain.FrameHash{})
		var hash uint64
		for _, d := range differing {
			if d == i {
				hash = 1<<33 - 1
			}
		}
		b.Frames = append(b.Frames, domain.FrameHash{Hash: hash})
	}
	return domain.VersionJudgeJob{Keys: [2]string{"key-a", "key-b"}, Fingerprints: [2]domain.Fingerprint{a, b}}
}

func newTestVersionJudge(store *fakeVersionJudgeStore) (*VersionJudge, *fakeVersionJudgeSettings) {
	settings := &fakeVersionJudgeSettings{enabled: true}
	return NewVersionJudge(VersionJudgeOptions{Store: store, Settings: settings}), settings
}

func handleVersionJudge(t *testing.T, judge *VersionJudge, keys [2]string) error {
	t.Helper()
	return judge.HandleJob(context.Background(),
		domain.Job{Kind: domain.JobVersionJudge, ContentKey: keys[0], ContentKeyB: keys[1], Attempts: 1})
}

// Matching frames or a strong property settle a pair; anything else is left to the owner with the differing frames.
func TestVersionJudgeVerdict(t *testing.T) {
	titled := domain.VersionProperties{Chapters: []domain.MediaChapter{
		{StartMs: 0, Title: "Opening"}, {StartMs: 5000, Title: "Middle"}, {StartMs: 15000, Title: "End"}}}
	for _, c := range []struct {
		name         string
		differing    []int
		properties   domain.VersionProperties
		want         domain.VersionVerdict
		byProperties bool
	}{
		{"matching frames", nil, domain.VersionProperties{}, domain.VersionSame, false},
		{"differing frames, matching titled chapters", []int{8, 9, 10, 11}, titled, domain.VersionSame, true},
		{"differing frames, equal embedded title", []int{8, 9, 10, 11},
			domain.VersionProperties{EmbeddedTitle: "Summer Trip"}, domain.VersionUndecided, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			job := versionJudgeJob(c.differing...)
			job.Properties = [2]domain.VersionProperties{c.properties, c.properties}
			store := newFakeVersionJudgeStore(job)
			judge, _ := newTestVersionJudge(store)

			if err := handleVersionJudge(t, judge, job.Keys); err != nil {
				t.Fatal(err)
			}

			got := store.lastResult(t)
			if got.Verdict != c.want || got.Evidence == nil || got.Evidence.ByProperties != c.byProperties ||
				len(got.Evidence.Frames) != len(c.differing) {
				t.Errorf("result = %+v (evidence %+v), want %v, by properties %v, %d frames",
					got, got.Evidence, c.want, c.byProperties, len(c.differing))
			}
		})
	}
}

// An input or a result that cannot be read or written goes back to the scheduler, which records the failure.
func TestVersionJudgeReturnsStoreErrors(t *testing.T) {
	cause := errors.New("database is locked")
	for name, set := range map[string]func(*fakeVersionJudgeStore){
		"読めない": func(s *fakeVersionJudgeStore) { s.inputErr = cause },
		"書けない": func(s *fakeVersionJudgeStore) { s.applyErr = cause },
	} {
		t.Run(name, func(t *testing.T) {
			store := newFakeVersionJudgeStore(versionJudgeJob())
			set(store)
			judge, _ := newTestVersionJudge(store)
			if err := handleVersionJudge(t, judge, versionJudgeJob().Keys); !errors.Is(err, cause) {
				t.Fatalf("HandleJob = %v, want %v", err, cause)
			}
		})
	}
}

// A judgement finished after judging was turned off records nothing and snoozes, so the pair waits for judging to be
// turned on without spending an attempt.
func TestVersionJudgeDiscardsAJudgementTurnedOffMidway(t *testing.T) {
	store := newFakeVersionJudgeStore(versionJudgeJob())
	judge, _ := newTestVersionJudge(store)
	store.onInput = func() {
		if err := judge.SaveEnabled(context.Background(), false); err != nil {
			t.Error(err)
		}
	}

	if err := handleVersionJudge(t, judge, versionJudgeJob().Keys); !errors.Is(err, domain.ErrJobSnoozed) {
		t.Fatalf("HandleJob = %v, want domain.ErrJobSnoozed", err)
	}
	if n := store.resultCount(); n != 0 {
		t.Fatalf("切ったあとに結果を反映した: %+v", store.lastResult(t))
	}
}

// An input that cannot be read after judging was turned off snoozes like any other result, so the pair does not spend
// an attempt and wait out a retry delay.
func TestVersionJudgeSnoozesAnInputErrorWhileOff(t *testing.T) {
	store := newFakeVersionJudgeStore(versionJudgeJob())
	store.inputErr = errors.New("database is locked")
	judge, settings := newTestVersionJudge(store)
	settings.enabled = false

	if err := handleVersionJudge(t, judge, versionJudgeJob().Keys); !errors.Is(err, domain.ErrJobSnoozed) {
		t.Fatalf("HandleJob = %v, want domain.ErrJobSnoozed", err)
	}
}

// While judging is off its jobs are paused, and turning it on wakes the scheduler to claim them.
func TestVersionJudgePausesItsJobsWhileOff(t *testing.T) {
	judge, settings := newTestVersionJudge(newFakeVersionJudgeStore())
	settings.enabled = false
	woken := 0
	judge.Waker = func() { woken++ }
	paused := PausedJobKinds(judge)
	ctx := context.Background()

	if got, err := paused(ctx); err != nil || !reflect.DeepEqual(got, map[domain.JobKind]bool{domain.JobVersionJudge: true}) {
		t.Fatalf("切の間に止めた種類 = %v, %v", got, err)
	}
	if err := judge.SaveEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if woken != 1 {
		t.Fatalf("入れたときに起こした回数 = %d, want 1", woken)
	}
	if got, err := paused(ctx); err != nil || len(got) != 0 {
		t.Fatalf("入れた後に止めた種類 = %v, %v", got, err)
	}
}
