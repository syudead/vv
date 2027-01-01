package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/syudead/vv/internal/app"
	"github.com/syudead/vv/internal/artifacts"
	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/eventbus"
	"github.com/syudead/vv/internal/httpapi"
	"github.com/syudead/vv/internal/jobs"
	"github.com/syudead/vv/internal/mediafs"
	"github.com/syudead/vv/internal/store"
)

type countingWaker struct{ woken atomic.Int32 }

func (w *countingWaker) Wake() { w.woken.Add(1) }

func newTestBus() *eventbus.Bus {
	return eventbus.New(slog.New(slog.DiscardHandler))
}

func TestSubscribeEventsWakesWorkers(t *testing.T) {
	bus := newTestBus()
	wakers := map[domain.JobKind]*countingWaker{}
	workers := map[domain.JobKind]waker{}
	for _, kind := range domain.JobKinds {
		wakers[kind] = &countingWaker{}
		workers[kind] = wakers[kind]
	}
	judge := &countingWaker{}
	subs := subscribeEvents(bus, eventSubscribers{Workers: workers, VersionJudge: judge})

	bus.Publish(domain.JobsQueued{Kinds: []domain.JobKind{domain.JobProbe, domain.JobPreview}})
	bus.Publish(domain.ProcessingChanged{})
	bus.Publish(domain.VersionCandidatesChanged{})
	bus.Publish(domain.VideoIngestChanged{VideoID: 1, Stage: domain.JobProbe})
	bus.Publish(domain.VideoIngestChanged{VideoID: 1, Stage: domain.JobThumbnail})
	bus.Publish(domain.VideoIngestChanged{VideoID: 1})
	bus.Publish(domain.VideoIngestChanged{VideoID: 1, Stage: domain.JobSeekThumbnail})
	bus.Publish(domain.VideoIngestChanged{VideoID: 1, Stage: domain.JobPreview})
	want := map[domain.JobKind]int32{
		domain.JobProbe: 1, domain.JobThumbnail: 1, domain.JobPreview: 1,
		// Probe, thumbnail, and video deletion each wake the worker.
		domain.JobSeekThumbnail: 3,
	}
	check := func() bool {
		if judge.woken.Load() != 2 {
			return false
		}
		for kind, w := range wakers {
			if w.woken.Load() != want[kind] {
				return false
			}
		}
		return true
	}
	// Delivery is asynchronous.
	for deadline := time.Now().Add(5 * time.Second); !check() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	subs.StopWorkers()
	bus.Publish(domain.JobsQueued{Kinds: domain.JobKinds})
	bus.Close()

	for kind, w := range wakers {
		if got := w.woken.Load(); got != want[kind] {
			t.Errorf("%s の起床 = %d, want %d", kind, got, want[kind])
		}
	}
	if got := judge.woken.Load(); got != 2 {
		t.Errorf("重複の判定の起床 = %d, want 2", got)
	}
}

type probeOnlyGenerator struct{}

func (probeOnlyGenerator) CheckSource(string) error { return nil }
func (probeOnlyGenerator) Probe(context.Context, string) (domain.Probe, error) {
	return domain.Probe{DurationMs: 60_000, VideoCodec: "h264", AudioCodec: "aac"}, nil
}
func (probeOnlyGenerator) Thumbnail(context.Context, string, int64, string, string) (bool, error) {
	return false, nil
}
func (probeOnlyGenerator) ThumbnailAt(context.Context, string, int64, string, string) error {
	return nil
}
func (probeOnlyGenerator) SpriteFingerprint(domain.SeekSprite, [][]byte) (domain.Fingerprint, error) {
	return domain.Fingerprint{}, nil
}
func (probeOnlyGenerator) SeekSprite(context.Context, string, string, domain.SeekSpriteLayout) error {
	return nil
}
func (probeOnlyGenerator) Preview(context.Context, string, string, int64) error { return nil }
func (probeOnlyGenerator) ComposeWholeImage(_ context.Context, image []byte, _ float64) ([]byte, error) {
	return image, nil
}

func (probeOnlyGenerator) FitThumbnailImage(_ context.Context, image []byte, _ float64) ([]byte, error) {
	return image, nil
}
func (probeOnlyGenerator) FitThumbnailSource(_ context.Context, image []byte, _ float64) ([]byte, error) {
	return image, nil
}

type emptyClaims struct {
	jobs.Queue
	kind  domain.JobKind
	empty chan struct{}
}

func (q emptyClaims) ClaimJobOn(ctx context.Context, claim domain.JobClaim) (domain.Job, error) {
	job, err := q.Queue.ClaimJobOn(ctx, claim)
	if claim.Kind == q.kind && errors.Is(err, domain.ErrNoJob) {
		select {
		case q.empty <- struct{}{}:
		default:
		}
	}
	return job, err
}

func openTestDB(t *testing.T) (context.Context, *store.DB, string) {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	db, err := store.OpenMigratedForTest(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	mediaDir := t.TempDir()
	if _, err := db.Settings().AddMediaFolder(ctx, mediaDir); err != nil {
		t.Fatal(err)
	}
	return ctx, db, mediaDir
}

// indexMovie writes and indexes movie.mp4 under mediaDir; a folder that lists nothing while it holds an indexed video
// counts as unmounted and parks its jobs.
func indexMovie(t *testing.T, ctx context.Context, db *store.DB, mediaDir string) domain.UpsertResult {
	t.Helper()
	path := filepath.Join(mediaDir, "movie.mp4")
	if err := os.WriteFile(path, []byte("movie"), 0o600); err != nil {
		t.Fatal(err)
	}
	video, err := db.ScanIndex().UpsertVideo(ctx, domain.VideoFile{
		Path: path, Title: "movie", ContentKey: "key-movie", SizeBytes: 1, MTime: time.Unix(1, 0), Container: "mp4",
	})
	if err != nil {
		t.Fatal(err)
	}
	return video
}

// Verify a queued probe wakes the sleeping scheduler and its completion starts thumbnail work, without queue polling.
func TestProbeCompletionStartsThumbnailWithoutPolling(t *testing.T) {
	ctx, db, mediaDir := openTestDB(t)
	video := indexMovie(t, ctx, db, mediaDir)
	if err := db.Ingest().EnqueueJob(ctx, domain.JobThumbnail, video.ID, domain.ActivityByRule); err != nil {
		t.Fatal(err)
	}

	bus := newTestBus()
	db.PublishTo(bus)
	logger := slog.New(slog.DiscardHandler)
	ingest := app.NewIngest(app.IngestOptions{
		Store: db.Ingest(), Generator: probeOnlyGenerator{}, Artifacts: artifacts.New(t.TempDir()),
		Sources: app.MediaFiles{Folders: db.Settings(), Resolver: mediafs.New()}, Publisher: bus, Logger: logger,
	})
	thumbnailStarted := make(chan domain.Job, 1)
	queue := emptyClaims{Queue: db.Ingest(), kind: domain.JobThumbnail, empty: make(chan struct{}, 1)}
	scheduler := jobs.NewScheduler(jobs.Options{
		Queue: queue, Folders: db.ScanIndex(), Disks: mediafs.New().ResolveDisk, CPUSlots: domain.JobCPUSlots(1),
		Logger: logger,
		Handlers: map[domain.JobKind]jobs.Handler{
			domain.JobProbe: ingest.Handler(domain.JobProbe),
			domain.JobThumbnail: func(_ context.Context, job domain.Job) error {
				thumbnailStarted <- job
				return nil
			},
		},
		Finished: ingest.JobFinished,
	})
	subs := subscribeEvents(bus, eventSubscribers{Workers: map[domain.JobKind]waker{
		domain.JobProbe: scheduler, domain.JobThumbnail: scheduler,
	}})

	runCtx, stop := context.WithCancel(ctx)
	var running sync.WaitGroup
	defer func() {
		subs.StopWorkers()
		stop()
		running.Wait()
		bus.Close()
	}()
	running.Go(func() { scheduler.Run(runCtx) })
	// Before probing, the scheduler finds no claimable thumbnail and sleeps.
	select {
	case <-queue.empty:
	case <-time.After(5 * time.Second):
		t.Fatal("スケジューラーがサムネイルの待ち行列を見ない")
	}

	if err := db.Ingest().EnqueueJob(ctx, domain.JobProbe, video.ID, domain.ActivityByRule); err != nil {
		t.Fatal(err)
	}
	select {
	case job := <-thumbnailStarted:
		if job.VideoID != video.ID {
			t.Fatalf("VideoID = %d, want %d", job.VideoID, video.ID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("解析が終わってもサムネイルの生成が始まらない")
	}
}

type eventLog struct {
	mu     sync.Mutex
	events []domain.Event
}

func (l *eventLog) handle(event domain.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event)
}

func (l *eventLog) has(match func(domain.Event) bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.events, match)
}

type finishedScanner struct{}

func (finishedScanner) Scan(context.Context, domain.ActivityDecider) (domain.ScanResult, error) {
	return domain.ScanResult{}, nil
}

func (finishedScanner) ScanScoped(context.Context, []domain.DirtyDirectory) (domain.ScanResult, error) {
	return domain.ScanResult{}, nil
}

func (finishedScanner) Rescan(context.Context, int64, domain.RescanScope, domain.ActivityDecider) (domain.ScanResult, error) {
	return domain.ScanResult{}, nil
}

func TestAddedSubscriberReceivesEveryEventWithoutPublisherChanges(t *testing.T) {
	ctx, db, mediaDir := openTestDB(t)
	video := indexMovie(t, ctx, db, mediaDir)

	bus := newTestBus()
	db.PublishTo(bus)
	logger := slog.New(slog.DiscardHandler)
	ingest := app.NewIngest(app.IngestOptions{
		Store: db.Ingest(), Artifacts: artifacts.New(t.TempDir()), Publisher: bus, Logger: logger,
	})
	scans := app.NewScans(app.ScansOptions{
		Store: db.Scans(), Jobs: db.Ingest(),
		NewScanner: func(app.ScanReporter) app.Scanner { return finishedScanner{} },
		Publisher:  bus, Logger: logger,
	})
	subscribeEvents(bus, eventSubscribers{
		Screen:           httpapi.NewEvents().Handle,
		Workers:          map[domain.JobKind]waker{domain.JobProbe: &countingWaker{}},
		ReleaseArtifacts: ingest.ReleaseArtifacts,
	})
	log := &eventLog{}
	bus.Subscribe("テスト用の購読者", log.handle)

	if _, _, err := scans.StartScan(ctx); err != nil {
		t.Fatal(err)
	}
	scans.Wait()
	if err := db.Ingest().EnqueueJob(ctx, domain.JobProbe, video.ID, domain.ActivityByRule); err != nil {
		t.Fatal(err)
	}
	ingest.JobFinished(domain.Job{Kind: domain.JobProbe, VideoID: video.ID})
	if _, err := db.Overrides().SetDisplayName(ctx, video.ID, "renamed"); err != nil {
		t.Fatal(err)
	}
	if err := db.ScanIndex().DeleteVideos(ctx, []int64{video.ID}); err != nil {
		t.Fatal(err)
	}
	bus.Close()
	ingest.Wait()

	for name, match := range map[string]func(domain.Event) bool{
		"走査の状態の変化":   func(e domain.Event) bool { return e == domain.ScanChanged{} },
		"段階ごとの残りの変化": func(e domain.Event) bool { return e == domain.ProcessingChanged{} },
		"仕事が積まれたこと": func(e domain.Event) bool {
			queued, ok := e.(domain.JobsQueued)
			return ok && slices.Equal(queued.Kinds, []domain.JobKind{domain.JobProbe})
		},
		"動画の ingest 状態の変化": func(e domain.Event) bool {
			return e == domain.VideoIngestChanged{VideoID: video.ID, Stage: domain.JobProbe}
		},
		"動画の行が消えたこと": func(e domain.Event) bool { return e == domain.VideoIngestChanged{VideoID: video.ID} },
		"動画の上書きの変化":  func(e domain.Event) bool { return e == domain.VideoOverrideChanged{VideoID: video.ID} },
		"content key の参照が無くなったこと": func(e domain.Event) bool {
			released, ok := e.(domain.ContentUnreferenced)
			return ok && slices.Equal(released.ContentKeys, []string{"key-movie"})
		},
	} {
		if !log.has(match) {
			t.Errorf("%s が届かない", name)
		}
	}
}

func TestWaitAtMost(t *testing.T) {
	if !waitAtMost(func() {}, time.Second) {
		t.Fatal("終わった待ちを諦めた")
	}
	block := make(chan struct{})
	defer close(block)
	started := time.Now()
	if waitAtMost(func() { <-block }, 20*time.Millisecond) {
		t.Fatal("終わらない待ちが終わったことになった")
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("上限で諦めていない: %s", elapsed)
	}
}

// The switch, the running work, queued and settled jobs, scans and media folders move the background status; other
// events do not.
func TestSubscribeEventsForwardsBackgroundChanges(t *testing.T) {
	bus := newTestBus()
	var changed atomic.Int32
	subscribeEvents(bus, eventSubscribers{Background: func() { changed.Add(1) }})

	bus.Publish(domain.BackgroundChanged{}, domain.JobsQueued{Kinds: []domain.JobKind{domain.JobVersionJudge}},
		domain.ProcessingChanged{}, domain.ScanChanged{}, domain.MediaFoldersChanged{ViewOnly: true},
		domain.VideoIngestChanged{VideoID: 1})
	// Close delivers every pending event before it returns.
	bus.Close()

	if got := changed.Load(); got != 5 {
		t.Fatalf("background changes = %d, want 5", got)
	}
}
