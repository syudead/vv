package domain

import (
	"errors"
	"time"
)

const (
	DefaultLimit = 60
	MaxLimit     = 200
)

var ErrNotFound = errors.New("not found")

var (
	ErrNoMediaFolders         = errors.New("no media folders are configured")
	ErrScanRunning            = errors.New("a scan is in progress")
	ErrFolderConflict         = errors.New("media folders overlap or contain each other")
	ErrVersionConflict        = errors.New("media folders were changed by another operation")
	ErrInvalidMediaFolder     = errors.New("cannot be added as a media folder")
	ErrUnsupportedMediaFolder = errors.New("unsupported media folder")
)

var ErrProbeNotFailed = errors.New("the video has not failed to probe")

// Reject invalid cursors rather than restarting pagination, which would loop the same infinite-scroll results.
var ErrInvalidCursor = errors.New("invalid cursor")

type VideoSort string

const (
	SortAddedAsc     VideoSort = "addedAsc"
	SortAddedDesc    VideoSort = "addedDesc"
	SortModifiedAsc  VideoSort = "modifiedAsc"
	SortModifiedDesc VideoSort = "modifiedDesc"
	// Creation-time sorting falls back to modification time when creation time is unavailable.
	SortCreatedAsc  VideoSort = "createdAsc"
	SortCreatedDesc VideoSort = "createdDesc"
	// Videos without an edit sort by added time.
	SortEditedAsc  VideoSort = "editedAsc"
	SortEditedDesc VideoSort = "editedDesc"
	SortTitleAsc   VideoSort = "titleAsc"
	SortTitleDesc  VideoSort = "titleDesc"
	// Videos with unknown duration sort last.
	SortDurationAsc VideoSort = "durationAsc"
	// Videos with unknown duration sort last.
	SortDurationDesc VideoSort = "durationDesc"
	SortSizeAsc      VideoSort = "sizeAsc"
	SortSizeDesc     VideoSort = "sizeDesc"
	// Videos without playback history sort last.
	SortPlayedAsc VideoSort = "playedAsc"
	// Videos without playback history sort last.
	SortPlayedDesc VideoSort = "playedDesc"
	// Non-favorite items sort last.
	SortFavoritedAsc VideoSort = "favoritedAsc"
	// Non-favorite items sort last.
	SortFavoritedDesc VideoSort = "favoritedDesc"
	SortRandom        VideoSort = "random"
)

func (s VideoSort) Valid() bool {
	switch s {
	case SortAddedAsc, SortAddedDesc, SortModifiedAsc, SortModifiedDesc,
		SortCreatedAsc, SortCreatedDesc, SortEditedAsc, SortEditedDesc, SortTitleAsc, SortTitleDesc, SortDurationAsc, SortDurationDesc,
		SortSizeAsc, SortSizeDesc, SortPlayedAsc, SortPlayedDesc, SortFavoritedAsc, SortFavoritedDesc, SortRandom:
		return true
	default:
		return false
	}
}

const MaxShuffleSeed = 2147483647

// ShuffleKey is stable across pages and membership changes for a given seed and ID; callers break collisions by ID.
func ShuffleKey(seed, id int64) int64 {
	z := uint64(seed)*0x9e3779b97f4a7c15 + uint64(id)
	z += 0x9e3779b97f4a7c15
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	z ^= z >> 31
	// Clear the sign bit to keep signed 64-bit values nonnegative.
	return int64(z >> 1)
}

type VideoQuery struct {
	// Query uses ParseSearchQuery syntax; no remaining terms means no filtering.
	Query string
	Sort  VideoSort
	// Seed is used only by SortRandom and ranges from zero to MaxShuffleSeed.
	Seed   int64
	Cursor string
	Limit  int
	// TagIDs uses AND matching; missing IDs are excluded from filters and returned in MissingTagIDs (docs/design-docs/catalog-organization.md).
	TagIDs       []int64
	FavoriteOnly bool
	// Person matches any role; zero disables filtering and nonexistent IDs match nothing.
	Person       int64
	Organization int64
	// PersonRole narrows Person to one role; it requires Person and is empty when unset.
	PersonRole PersonRole
	// OrganizationRole narrows Organization to one role; it requires Organization and is empty when unset.
	OrganizationRole OrganizationRole
	// TagKindID matches manual or folder-derived tags; zero disables filtering and nonexistent IDs match nothing.
	TagKindID int64
	// Kind narrows the listing to file or virtual videos; empty means VideoKindAll.
	Kind VideoKind
	VideoConditions
	// TagNames, TagKindName, PersonName and OrganizationName filter by name with the semantics of the ID
	// filters beside them; a name no entity has matches nothing. The paired node sends its filters this way.
	TagNames         []string
	TagKindName      string
	PersonName       string
	OrganizationName string
}

// ByName reports whether q filters by any name.
func (q VideoQuery) ByName() bool {
	return len(q.TagNames) > 0 || q.TagKindName != "" || q.PersonName != "" || q.OrganizationName != ""
}

type VideoPage struct {
	Items []Video
	// Total is independent of pagination.
	Total      int
	NextCursor string
	// Limit reports the effective, potentially clamped page size.
	Limit         int
	MissingTagIDs []int64
	// ItemCursors holds each item's place in order, for merging with the paired node's list.
	ItemCursors []ItemCursor
	// EmptyReason is set only on an empty page whose emptiness has a cause the screens name.
	EmptyReason EmptyReason
}

// EmptyReason names why a list has no item.
type EmptyReason string

// EmptyAllFoldersOff marks a library left empty because every folder this node shows is switched off.
const EmptyAllFoldersOff EmptyReason = "all_folders_off"

// LibraryEmptyReason answers EmptyAllFoldersOff for an empty page while folders exist and none is on.
func LibraryEmptyReason(items int, folders []MediaFolder) EmptyReason {
	if items > 0 || len(folders) == 0 {
		return ""
	}
	for _, folder := range folders {
		if folder.Enabled {
			return ""
		}
	}
	return EmptyAllFoldersOff
}

type ScanState string

const (
	// Only one ScanRunning may exist at a time.
	ScanRunning ScanState = "running"
	// ScanDone may still contain individual file failures.
	ScanDone   ScanState = "done"
	ScanFailed ScanState = "failed"
	// ScanPaused is a scan a pause of background work stopped, or one requested during the pause; no scanner runs
	// for it until the resume reopens it. At most one exists, and it is the latest scan.
	ScanPaused ScanState = "paused"
)

// Open reports whether work of the scan remains: it runs, or waits for the resume of background work.
func (s ScanState) Open() bool {
	return s == ScanRunning || s == ScanPaused
}

type Scan struct {
	ID    int64
	State ScanState
	// Origin defaults to manual for rows predating the field.
	Origin ScanOrigin
	// Rescan is nil for an ordinary scan; a force rescan keeps origin manual.
	Rescan     *RescanScope
	StartedAt  time.Time
	FinishedAt time.Time
	Total      int
	Completed  int
	Failed     int
	// Error excludes individual file failures.
	Error string
	// ErrorCode may be empty for older failed rows.
	ErrorCode ScanErrorCode
	// ErrorPath is absolute or empty when no location applies.
	ErrorPath     string
	Videos        int
	SettledVideos int
	// SettledAt is zero until all target videos settle.
	SettledAt      time.Time
	IssuesRevision int64
	// Import is populated by internal/app, not storage.
	Import ImportProgress
	// Issues is populated by internal/app, not storage.
	Issues ScanIssueCounts
	// Activity is populated by internal/app from memory, not storage.
	Activity ScanActivity
}

func (s Scan) Tally(unregisteredIssues, failedIssues int) ImportTally {
	return ImportTally{
		State:              s.State,
		ScanTotal:          s.Total,
		ScanCompleted:      s.Completed,
		ScanFailed:         s.Failed,
		Videos:             s.Videos,
		SettledVideos:      s.SettledVideos,
		UnregisteredIssues: unregisteredIssues,
		FailedIssues:       failedIssues,
	}
}

type ScanProgress struct {
	Total     int
	Completed int
	Failed    int
}
