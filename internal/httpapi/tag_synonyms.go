package httpapi

import (
	"net/http"

	"github.com/syudead/vv/internal/httpapi/gen"
)

// The tag page reads one tag and changes one synonym at a time (docs/design-docs/tag-organizing.md).

// GetTag answers the Tag that ListTags gives for id.
func (s *server) GetTag(w http.ResponseWriter, r *http.Request, id gen.TagId) {
	if !s.tagsConfigured(w) {
		return
	}
	tag, err := s.tags.Tag(r.Context(), audienceFrom(r.Context()), id)
	s.answerTag(w, http.StatusOK, func() any { return toAPITag(tag) }, err, "")
}

func (s *server) PromoteTagSynonym(w http.ResponseWriter, r *http.Request, id gen.TagId) {
	var body gen.TagSynonymRequest
	if !s.readJSONBody(w, r, &body) || !s.tagsConfigured(w) {
		return
	}
	tag, err := s.tags.PromoteSynonym(r.Context(), id, body.Name)
	s.answerTag(w, http.StatusOK, func() any { return toAPITag(tag) }, err, normalizedTagNameOrRaw(body.Name))
}

func (s *server) MoveTagSynonym(w http.ResponseWriter, r *http.Request, id gen.TagId) {
	var body gen.MoveTagSynonymRequest
	if !s.readJSONBody(w, r, &body) || !s.tagsConfigured(w) {
		return
	}
	source, target, err := s.tags.MoveSynonym(r.Context(), id, body.Name, body.TargetId)
	s.answerTag(w, http.StatusOK, func() any {
		return gen.TagSynonymMoveResponse{Source: toAPITag(source), Target: toAPITag(target)}
	}, err, "")
}

func (s *server) DetachTagSynonym(w http.ResponseWriter, r *http.Request, id gen.TagId) {
	var body gen.TagSynonymRequest
	if !s.readJSONBody(w, r, &body) || !s.tagsConfigured(w) {
		return
	}
	source, created, err := s.tags.DetachSynonym(r.Context(), id, body.Name)
	s.answerTag(w, http.StatusCreated, func() any {
		return gen.TagSynonymDetachResponse{Source: toAPITag(source), Created: toAPITag(created)}
	}, err, "")
}

// answerTag answers the body with status, or err as a tag error naming submittedName.
func (s *server) answerTag(w http.ResponseWriter, status int, body func() any, err error, submittedName string) {
	if err != nil {
		s.writeTagError(w, err, submittedName)
		return
	}
	w.Header().Set("Cache-Control", cacheNoStore)
	writeJSON(w, status, body(), s.logger)
}
