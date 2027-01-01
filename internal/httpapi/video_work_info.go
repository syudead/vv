package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/gen"
)

// Work-info mutations are owner-only, use one transaction, and share workInfoFailureOf with other APIs.

type WorkInfo interface {
	Set(ctx context.Context, videoID int64, info domain.WorkInfo) (domain.Video, error)
	// SetMany patches the given fields only and is atomic; indexed errors preserve input order.
	SetMany(ctx context.Context, changes []domain.WorkInfoChange) ([]domain.Video, error)
	// SetDetails saves display name and work information atomically.
	SetDetails(ctx context.Context, videoID int64, displayName string, info domain.WorkInfo) (domain.Video, error)
	// ByUserKeys omits keys that do not exist.
	ByUserKeys(ctx context.Context, userKeys []string) (map[string]domain.WorkInfo, error)
}

func (s *server) SetVideoWorkInfo(w http.ResponseWriter, r *http.Request, id gen.VideoId) {
	var body *gen.WorkInfoInput
	raw, ok := s.readJSONBodyRaw(w, r, &body)
	if !ok {
		return
	}
	if body == nil {
		s.invalidRequest(w, "The body must be a JSON object.")
		return
	}
	info, ok := s.readWorkInfoInput(w, r, *body, raw)
	if !ok || !s.workInfoConfigured(w) {
		return
	}
	video, err := s.workInfo.Set(r.Context(), id, info)
	if err != nil {
		s.writeVideoWorkInfoError(w, err)
		return
	}
	s.writeVideoDetail(w, r, video)
}

func (s *server) SetVideoDetails(w http.ResponseWriter, r *http.Request, id gen.VideoId) {
	// Check raw field presence so generated zero values cannot silently clear data.
	var body struct {
		DisplayName    *string            `json:"displayName"`
		WorkInfo       *gen.WorkInfoInput `json:"workInfo"`
		ContentVersion *string            `json:"contentVersion"`
	}
	raw, ok := s.readJSONBodyRaw(w, r, &body)
	if !ok {
		return
	}
	if body.DisplayName == nil || body.WorkInfo == nil {
		s.invalidRequest(w, "displayName and workInfo are required.")
		return
	}
	virtual, ok := s.virtualSaveTarget(w, r, id, body.ContentVersion)
	if !ok {
		return
	}
	// Validate displayName before work-info enums and required fields, even when both are invalid.
	if virtual {
		if !s.virtualTitleUsable(w, *body.DisplayName, "displayName") {
			return
		}
	} else if _, _, err := domain.NormalizeDisplayName(*body.DisplayName); s.writeDetailsDisplayNameError(w, err) {
		return
	}
	var fields struct {
		WorkInfo json.RawMessage `json:"workInfo"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		s.invalidBody(w, err, "Cannot parse the JSON body.")
		return
	}
	info, ok := s.readWorkInfoInput(w, r, *body.WorkInfo, fields.WorkInfo)
	if !ok || !s.workInfoConfigured(w) {
		return
	}
	if virtual {
		s.saveVirtualDetails(w, r, id, *body.ContentVersion, *body.DisplayName, info)
		return
	}
	video, err := s.workInfo.SetDetails(r.Context(), id, *body.DisplayName, info)
	if s.writeDetailsDisplayNameError(w, err) {
		return
	}
	if err != nil {
		s.writeVideoWorkInfoError(w, err)
		return
	}
	s.writeVideoDetail(w, r, video)
}

func (s *server) saveVirtualDetails(
	w http.ResponseWriter, r *http.Request, id int64, contentVersion, title string, info domain.WorkInfo,
) {
	video, err := s.virtualVideos.SaveDetails(r.Context(), id, contentVersion, title, info)
	if _, ok := workInfoFailureOf(err); ok || errors.Is(err, domain.ErrInvalidWorkInfo) {
		s.writeVideoWorkInfoError(w, err)
		return
	}
	if err != nil {
		s.writeVirtualVideoError(w, err, "displayName", "Could not save the video details.")
		return
	}
	s.writeVideoDetail(w, r, video)
}

func (s *server) writeDetailsDisplayNameError(w http.ResponseWriter, err error) bool {
	failure, ok := displayNameFailureOf(err)
	if !ok {
		return false
	}
	failure.field = "displayName"
	s.writeWorkInfoFailure(w, failure)
	return true
}

func (s *server) writeVideoWorkInfoError(w http.ResponseWriter, err error) {
	if failure, ok := workInfoFailureOf(err); ok {
		s.writeWorkInfoFailure(w, failure)
		return
	}
	switch {
	case errors.Is(err, domain.ErrInvalidWorkInfo):
		s.invalidRequest(w, "The work information cannot be used.")
	case errors.Is(err, domain.ErrNotFound):
		s.notFoundReason(w, reasonVideoNotFound, "Video not found.")
	default:
		s.internalError(w, "Could not save the work information.", err)
	}
}

func (s *server) workInfoConfigured(w http.ResponseWriter) bool {
	if s.workInfo == nil {
		s.internalError(w, "Work information storage is not configured.", nil)
		return false
	}
	return true
}

// Check required nested fields before decoding: missing dates must not silently clear values. Omitted or null lists clear them; enum values are validated.
// A link's person or organization becomes this node's by name, created here when missing, as in a bulk edit.
func (s *server) readWorkInfoInput(
	w http.ResponseWriter, r *http.Request, input gen.WorkInfoInput, raw json.RawMessage,
) (domain.WorkInfo, bool) {
	if message, ok := workInfoInputValid(input, raw); !ok {
		s.invalidRequest(w, message)
		return domain.WorkInfo{}, false
	}
	if err := translateWorkInfoCredits(&input, s.localEditVocabulary(r, s.linkEntryCache(r))); err != nil {
		s.writeSplitEditError(w, err)
		return domain.WorkInfo{}, false
	}
	return workInfoOf(input), true
}

// Share body parsing with the REST API.
func workInfoFromInput(input gen.WorkInfoInput, raw json.RawMessage) (domain.WorkInfo, string, bool) {
	if message, ok := workInfoInputValid(input, raw); !ok {
		return domain.WorkInfo{}, message, false
	}
	return workInfoOf(input), "", true
}

func workInfoInputValid(input gen.WorkInfoInput, raw json.RawMessage) (string, bool) {
	if message, ok := workInfoInputRequiredPresent(raw); !ok {
		return message, false
	}
	return workInfoInputEnumsValid(input)
}

func workInfoOf(input gen.WorkInfoInput) domain.WorkInfo {
	info := domain.WorkInfo{Code: valueOrZero(input.Code), Description: valueOrZero(input.Description)}
	for _, date := range valueOrZero(input.Dates) {
		info.Dates = append(info.Dates, domain.WorkDate{Kind: domain.DateKind(date.Kind), Date: date.Date})
	}
	for _, person := range valueOrZero(input.People) {
		info.People = append(info.People, domain.WorkPerson{
			Role: domain.PersonRole(person.Role), Person: domain.CreditRef{ID: valueOrZero(person.Person.Id)},
		})
	}
	for _, organization := range valueOrZero(input.Organizations) {
		info.Organizations = append(info.Organizations, domain.WorkOrganization{
			Role: domain.OrganizationRole(organization.Role), Organization: domain.CreditRef{ID: valueOrZero(organization.Organization.Id)},
		})
	}
	info.URLs = valueOrZero(input.Urls)
	info.ExternalIDs = fromAPIExternalIDs(input.ExternalIds)
	return info
}

func workInfoInputEnumsValid(input gen.WorkInfoInput) (string, bool) {
	for _, date := range valueOrZero(input.Dates) {
		if !date.Kind.Valid() {
			return "dates[].kind must be release, recorded or published.", false
		}
	}
	for _, person := range valueOrZero(input.People) {
		if !person.Role.Valid() {
			return "people[].role must be performer, director, photographer or streamer.", false
		}
	}
	for _, organization := range valueOrZero(input.Organizations) {
		if !organization.Role.Valid() {
			return "organizations[].role must be maker or label.", false
		}
	}
	return "", true
}

// Omitted or null lists are empty; null entries still fail required-field checks.
type workInfoInputEntries struct {
	Dates         []map[string]json.RawMessage `json:"dates"`
	People        []map[string]json.RawMessage `json:"people"`
	Organizations []map[string]json.RawMessage `json:"organizations"`
	ExternalIds   []map[string]json.RawMessage `json:"externalIds"`
}

// Check required fields in schema order, including reference IDs.
var workInfoInputRequired = []struct {
	list     string
	entries  func(workInfoInputEntries) []map[string]json.RawMessage
	required []string
	ref      string
}{
	{"dates", func(e workInfoInputEntries) []map[string]json.RawMessage { return e.Dates }, []string{"kind", "date"}, ""},
	{"people", func(e workInfoInputEntries) []map[string]json.RawMessage { return e.People }, []string{"role", "person"}, "person"},
	{"organizations", func(e workInfoInputEntries) []map[string]json.RawMessage { return e.Organizations },
		[]string{"role", "organization"}, "organization"},
	{"externalIds", func(e workInfoInputEntries) []map[string]json.RawMessage { return e.ExternalIds },
		[]string{"source", "value"}, ""},
}

// workInfoInputRequiredPresent checks the work information of a local video, whose credits are given by id.
func workInfoInputRequiredPresent(raw json.RawMessage) (string, bool) {
	return workInfoRequiredPresent(raw, false)
}

// workInfoRequiredPresent checks required fields; byName also accepts a credit given by name alone, as the
// peer's video does.
func workInfoRequiredPresent(raw json.RawMessage, byName bool) (string, bool) {
	var entries workInfoInputEntries
	if err := json.Unmarshal(raw, &entries); err != nil {
		return "The work information must be a JSON object.", false
	}
	for _, list := range workInfoInputRequired {
		for i, entry := range list.entries(entries) {
			for _, name := range list.required {
				if !jsonPropertyNotNull(entry, name) {
					return fmt.Sprintf("%s[%d].%s is required.", list.list, i, name), false
				}
			}
			if list.ref == "" {
				continue
			}
			if message, ok := creditRefPresent(entry, list.ref, fmt.Sprintf("%s[%d].%s", list.list, i, list.ref), byName); !ok {
				return message, false
			}
		}
	}
	return "", true
}

// creditRefPresent requires the id of the reference at path, or with byName exactly one of id and name.
func creditRefPresent(entry map[string]json.RawMessage, property, path string, byName bool) (string, bool) {
	value, _ := jsonProperty(entry, property)
	var ref map[string]json.RawMessage
	if err := json.Unmarshal(value, &ref); err != nil {
		return path + ".id is required.", false
	}
	id, name := jsonPropertyNotNull(ref, "id"), jsonPropertyNotNull(ref, "name")
	switch {
	case !byName && name:
		return path + ".name is only for a video of the paired VVMDM.", false
	case byName && id == name:
		return path + " needs either id or name.", false
	case !byName && !id:
		return path + ".id is required.", false
	}
	return "", true
}

func jsonPropertyNotNull(fields map[string]json.RawMessage, name string) bool {
	value, ok := jsonProperty(fields, name)
	return ok && !bytes.Equal(bytes.TrimSpace(value), []byte("null"))
}

func valueOrZero[T any](value *T) T {
	if value == nil {
		var zero T
		return zero
	}
	return *value
}

// Guests read work information too, and forAudience keeps only its description and links.
func (s *server) workInfoForDetail(ctx context.Context, video domain.Video) (domain.Video, error) {
	if s.workInfo == nil || video.UserKey == "" {
		return video, nil
	}
	infos, err := s.workInfo.ByUserKeys(ctx, []string{video.UserKey})
	if err != nil {
		return domain.Video{}, err
	}
	if info, ok := infos[video.UserKey]; ok {
		video.WorkInfo = &info
	}
	return video, nil
}

// Omit nil work information.
func toAPIWorkInfo(info *domain.WorkInfo) *gen.WorkInfo {
	if info == nil {
		return nil
	}
	out := gen.WorkInfo{
		Code: optionalString(info.Code), Description: optionalString(info.Description),
		Dates:         make([]gen.WorkDate, 0, len(info.Dates)),
		People:        make([]gen.WorkPerson, 0, len(info.People)),
		Organizations: make([]gen.WorkOrganization, 0, len(info.Organizations)),
		Urls:          append([]string{}, info.URLs...),
		ExternalIds:   toAPIExternalIDs(info.ExternalIDs),
	}
	for _, date := range info.Dates {
		out.Dates = append(out.Dates, gen.WorkDate{Kind: gen.WorkDateKind(date.Kind), Date: date.Date})
	}
	for _, person := range info.People {
		out.People = append(out.People, toAPIWorkPerson(person))
	}
	for _, organization := range info.Organizations {
		out.Organizations = append(out.Organizations, gen.WorkOrganization{
			Role:         gen.WorkOrganizationRole(organization.Role),
			Organization: toAPIOrganizationRef(organization.Organization),
		})
	}
	return &out
}

func toAPIWorkPerson(person domain.WorkPerson) gen.WorkPerson {
	return gen.WorkPerson{
		Role:        gen.WorkPersonRole(person.Role),
		Person:      toAPIPersonRef(person.Person),
		Provisional: person.Person.Provisional, ImageRevision: optionalPositive(person.ImageRevision),
	}
}

func toAPIPersonRef(person domain.CreditRef) gen.CreditRef {
	return gen.CreditRef{Id: person.ID, Name: person.Name, Provisional: person.Provisional}
}

func toAPIOrganizationRef(organization domain.CreditRef) gen.CreditRef {
	return gen.CreditRef{Id: organization.ID, Name: organization.Name}
}
