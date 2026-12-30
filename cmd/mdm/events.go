package main

import (
	"slices"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/eventbus"
)

type waker interface {
	Wake()
}

// Publishers do not depend on subscribers.
type eventSubscribers struct {
	// Screen maps overrides and bundle changes to video events, and activity changes to owner-only
	// activity events; overrides do not wake workers.
	Screen func(domain.Event)
	// Background is told of every change that can move the background work status: the switch, the running work,
	// a queued or settled job, a scan, a media folder and a feature's switch or runtime. It throttles the owner's background event; see
	// docs/design-docs/background-pause.md.
	Background       func()
	Workers          map[domain.JobKind]waker
	ReleaseArtifacts func(domain.ContentUnreferenced)
	// Wakes the scheduler for auto-tagging after the seek stage, whose result transaction queued the video;
	// see docs/design-docs/auto-tagging.md.
	ImagesFinished func(videoID int64)
	// Wakes the scheduler when a pair may have become judgeable: a hold lifted, a location registered or a candidate
	// changed; see docs/design-docs/duplicate-judging.md.
	VersionJudge waker
	// Told of every event that can change the external video list or a value in it; see docs/design-docs/webhooks.md.
	VideosChanged func()
}

type eventSubscriptions struct {
	// Unsubscribe before closing screen connections.
	StopScreen func()
	// Unsubscribe before stopping workers.
	StopWorkers func()
}

// Register subscribers here without changing publishers. Artifact cleanup stays subscribed until
// bus.Close drains pending events to avoid leaking artifacts.
func subscribeEvents(bus *eventbus.Bus, s eventSubscribers) eventSubscriptions {
	var stops eventSubscriptions
	stops.StopScreen = func() {}
	if s.Screen != nil {
		stops.StopScreen = bus.Subscribe("screen notifications", s.Screen)
	}
	if s.Background != nil {
		stopScreen, stopBackground := stops.StopScreen, subscribeBackground(bus, s.Background)
		stops.StopScreen = func() {
			stopBackground()
			stopScreen()
		}
	}

	var stopWorkers []func()
	for kind, worker := range s.Workers {
		// Workers wake on events instead of polling queues.
		stopWorkers = append(stopWorkers, eventbus.On(bus, "worker wake-up ("+string(kind)+")",
			func(event domain.JobsQueued) {
				if slices.Contains(event.Kinds, kind) {
					worker.Wake()
				}
			}))
	}
	// Thumbnails wait for probe results because extraction position depends on duration.
	if thumbnail, ok := s.Workers[domain.JobThumbnail]; ok {
		stopWorkers = append(stopWorkers, eventbus.On(bus, "thumbnail after probe",
			func(event domain.VideoIngestChanged) {
				if event.Stage == domain.JobProbe {
					thumbnail.Wake()
				}
			}))
	}
	// Wake seek workers when probing, thumbnail completion, or deletion can satisfy
	// domain.ClaimConditionFor; these conditions do not cancel running jobs.
	if seek, ok := s.Workers[domain.JobSeekThumbnail]; ok {
		stopWorkers = append(stopWorkers, eventbus.On(bus, "seek thumbnail after thumbnail",
			func(event domain.VideoIngestChanged) {
				switch event.Stage {
				case domain.JobProbe, domain.JobThumbnail, "":
					seek.Wake()
				}
			}))
	}
	// Fingerprint jobs arrive through JobsQueued when sprites finish; they need no extra wakeup.
	// A failed seek stage also queues automatic tagging, which uses any remaining images and metadata.
	if s.ImagesFinished != nil {
		finished := s.ImagesFinished
		stopWorkers = append(stopWorkers, eventbus.On(bus, "auto-tagging after seek thumbnails",
			func(event domain.VideoIngestChanged) {
				if event.Stage == domain.JobSeekThumbnail {
					finished(event.VideoID)
				}
			}))
	}
	if judge := s.VersionJudge; judge != nil {
		stopWorkers = append(stopWorkers,
			eventbus.On(bus, "duplicate judging after jobs", func(domain.ProcessingChanged) { judge.Wake() }),
			eventbus.On(bus, "duplicate judging after candidates", func(domain.VersionCandidatesChanged) { judge.Wake() }))
	}
	if changed := s.VideosChanged; changed != nil {
		stopWorkers = append(stopWorkers, bus.Subscribe("webhooks", func(event domain.Event) {
			if changesExternalVideos(event) {
				changed()
			}
		}))
	}
	stops.StopWorkers = func() {
		for _, stop := range stopWorkers {
			stop()
		}
	}

	if s.ReleaseArtifacts != nil {
		eventbus.On(bus, "artifact release", s.ReleaseArtifacts)
	}
	return stops
}

// changesExternalVideos leaves out only the frequent notices that never carry a video's value.
func changesExternalVideos(event domain.Event) bool {
	switch event.(type) {
	case domain.JobsQueued, domain.ProcessingChanged, domain.ScanActivityChanged, domain.BackgroundChanged,
		domain.AssistantChanged, domain.PeerChanged, domain.PeerStateChanged, domain.OnboardingChanged:
		return false
	default:
		return true
	}
}

// subscribeBackground forwards the events after which the background work status can differ.
func subscribeBackground(bus *eventbus.Bus, changed func()) (stop func()) {
	stops := []func(){
		eventbus.On(bus, "background status", func(domain.BackgroundChanged) { changed() }),
		eventbus.On(bus, "background status after queued jobs", func(domain.JobsQueued) { changed() }),
		eventbus.On(bus, "background status after job results", func(domain.ProcessingChanged) { changed() }),
		eventbus.On(bus, "background status after scans", func(domain.ScanChanged) { changed() }),
		// Counts leave out videos only under a removed or switched-off folder.
		eventbus.On(bus, "background status after media folders", func(domain.MediaFoldersChanged) { changed() }),
	}
	return func() {
		for _, stop := range stops {
			stop()
		}
	}
}
