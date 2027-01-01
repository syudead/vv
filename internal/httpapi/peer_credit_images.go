package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/syudead/vv/internal/domain"
)

// The image of a person or organization follows the name to the links
// (docs/design-docs/peer-library.md#images-follow-the-name). A link that does not take one keeps what it has: the
// image never fails the change that carries it.

// linkImageTimeout bounds one image sent to or read from a link, so a stalled link cannot hold the change.
const linkImageTimeout = 15 * time.Second

// shareCreditImage gives every connected link's entry of credit's name the image credit has now, or removes the
// link's when credit has none. A name another entry here shares reaches no link, since it may name another person
// there. It runs after the local change, which stays when the caller leaves.
func (s *server) shareCreditImage(ctx context.Context, kind domain.CreditKind, credit domain.Credit) {
	slots := s.connectedSlots(ctx)
	if credit.Name == "" || len(slots) == 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if shared, err := s.sharesCreditName(ctx, kind, credit.ID); err != nil || shared {
		if err != nil {
			s.logger.Warn("could not read the names for the read VVMDMs", slog.Any("error", err))
		}
		return
	}
	image, err := s.creditImageBytes(ctx, kind, credit.ID)
	if err != nil {
		s.logger.Warn("could not read the image for the read VVMDMs", slog.Any("error", err))
		return
	}
	_, errs := eachLink(slots, func(slot int64) (struct{}, error) {
		return struct{}{}, s.setLinkImageByName(ctx, slot, kind, credit.Name, image)
	})
	for i, err := range errs {
		if err != nil {
			s.logger.Warn("a read VVMDM did not take the image", slog.Int64("slot", slots[i]), slog.Any("error", err))
		}
	}
}

// sharesCreditName reports whether another entry on the node of one of ids has the same name as it.
func (s *server) sharesCreditName(ctx context.Context, kind domain.CreditKind, ids ...int64) (bool, error) {
	_, shared, err := s.vocabulary.Names(ctx, s.links(), domain.VocabularyKindOf(kind), ids)
	return len(shared) > 0, err
}

func (s *server) setLinkImageByName(ctx context.Context, slot int64, kind domain.CreditKind, name string, image []byte) error {
	items, err := s.peerEntries(ctx, slot, domain.VocabularyKindOf(kind))
	if err != nil {
		return err
	}
	names := linkNameIndexOf(items)
	id, found := names.byName[name]
	if !found || names.shared[name] || (image == nil && !names.images[id]) {
		return nil
	}
	return s.setLinkImage(ctx, slot, kind, id, image)
}

// setLinkImage replaces the image of the link's own id, or removes it when image is nil.
func (s *server) setLinkImage(ctx context.Context, slot int64, kind domain.CreditKind, id int64, image []byte) error {
	ctx, cancel := context.WithTimeout(ctx, linkImageTimeout)
	defer cancel()
	method, contentType := http.MethodDelete, ""
	var body bytes.Buffer
	if image != nil {
		method = http.MethodPut
		writer := multipart.NewWriter(&body)
		part, err := writer.CreateFormFile("image", "image.jpg")
		if err != nil {
			return err
		}
		if _, err := part.Write(image); err != nil {
			return err
		}
		if err := writer.Close(); err != nil {
			return err
		}
		contentType = writer.FormDataContentType()
	}
	req, err := http.NewRequestWithContext(ctx, method, linkImagePath(kind, id), &body)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	_, err = s.peerSend(req, slot, false, true)
	return err
}

func linkImagePath(kind domain.CreditKind, id int64) string {
	return vocabularyListPaths[domain.VocabularyKindOf(kind)] + "/" + strconv.FormatInt(id, 10) + "/image"
}

// creditImageBytes is the JPEG of id, which a link's entity names by its remote id, or nil without an image.
func (s *server) creditImageBytes(ctx context.Context, kind domain.CreditKind, id int64) ([]byte, error) {
	if domain.IsRemoteID(id) {
		ctx, cancel := context.WithTimeout(ctx, linkImageTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, linkImagePath(kind, domain.FromRemoteID(id)), nil)
		if err != nil {
			return nil, err
		}
		image, err := s.peerSend(req, domain.RemoteSlot(id), false, true)
		var refusal *peerRefusal
		if errors.As(err, &refusal) && refusal.status == http.StatusNotFound {
			return nil, nil
		}
		return image, err
	}
	if s.personImages == nil {
		return nil, nil
	}
	image, err := s.personImages.CreditImage(ctx, kind, id)
	if errors.Is(err, domain.ErrPersonImageNotFound) || errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	return image.JPEG, err
}

// fillLinkImage gives the link's own target the image of source, an entity of another node, when it has none.
func (s *server) fillLinkImage(ctx context.Context, slot int64, kind domain.CreditKind, source, target int64, entries linkEntries) {
	names, err := entries(slot, domain.VocabularyKindOf(kind))
	if err != nil || names.images[target] {
		return
	}
	s.fillImage(ctx, kind, source, domain.RemoteID(slot, target), func(image []byte) error {
		return s.setLinkImage(ctx, slot, kind, target, image)
	})
}

// fillLocalImage gives this node's target the image of source, a link's entity, when it has none.
func (s *server) fillLocalImage(ctx context.Context, kind domain.CreditKind, source, target int64) {
	if s.personImages == nil {
		return
	}
	credit, err := s.credits.Get(ctx, kind, target)
	if err != nil || credit.ImageRevision != 0 {
		return
	}
	s.fillImage(ctx, kind, source, target, func(image []byte) error {
		_, err := s.personImages.UploadCreditImage(ctx, kind, target, image)
		return err
	})
}

// fillImage copies nothing when the name of source or target is shared on its node, as the two may be different
// people.
func (s *server) fillImage(ctx context.Context, kind domain.CreditKind, source, target int64, set func(image []byte) error) {
	var image []byte
	shared, err := s.sharesCreditName(ctx, kind, source, target)
	if err == nil && !shared {
		image, err = s.creditImageBytes(ctx, kind, source)
	}
	if err == nil && image != nil {
		err = set(image)
	}
	if err != nil {
		s.logger.Warn("could not copy the image to the other VVMDM", slog.Any("error", fmt.Errorf("%s %d: %w", kind, source, err)))
	}
}

// linkedImage is the image of the first connected link whose entry of credit's name has one: the entry's remote id
// and the revision in the offset form, both 0 without one. credit, an entry here, takes it on the screens while it
// has none. A name several entries share here gets none, and a link where several share it is passed over, since
// the image may be another person's.
func (s *server) linkedImage(ctx context.Context, kind domain.CreditKind, credit domain.Credit) (id, revision int64) {
	slots := s.connectedSlots(ctx)
	if credit.Name == "" || len(slots) == 0 {
		return 0, 0
	}
	if shared, err := s.sharesCreditName(ctx, kind, credit.ID); err != nil || shared {
		if err != nil {
			s.logger.Warn("could not read the names for the links' image", slog.Any("error", err))
		}
		return 0, 0
	}
	for _, slot := range slots {
		var answer struct {
			Items []peerVocabularyItem `json:"items"`
		}
		path := vocabularyListPaths[domain.VocabularyKindOf(kind)]
		if err := s.peerCallContext(ctx, slot, http.MethodGet, path, url.Values{"q": {credit.Name}}, nil, &answer); err != nil {
			s.logger.Info("the image leaves out a read VVMDM", slog.Int64("slot", slot), slog.Any("error", err))
			continue
		}
		named := slices.DeleteFunc(answer.Items, func(item peerVocabularyItem) bool { return item.Name != credit.Name })
		if len(named) == 1 && named[0].ImageRevision != 0 {
			return domain.RemoteID(slot, named[0].ID), domain.RemoteID(slot, named[0].ImageRevision)
		}
	}
	return 0, 0
}

func (s *server) withLinkedImage(ctx context.Context, kind domain.CreditKind, credit domain.Credit) domain.Credit {
	if credit.ImageRevision == 0 {
		_, credit.ImageRevision = s.linkedImage(ctx, kind, credit)
	}
	return credit
}

// linkedCreditImage is the link's image that stands in for the missing one of this node's id.
func (s *server) linkedCreditImage(ctx context.Context, kind domain.CreditKind, id int64) (domain.PersonImage, error) {
	if s.credits == nil {
		return domain.PersonImage{}, domain.ErrPersonImageNotFound
	}
	credit, err := s.credits.Get(ctx, kind, id)
	if err != nil {
		return domain.PersonImage{}, err
	}
	source, revision := s.linkedImage(ctx, kind, credit)
	if source == 0 {
		return domain.PersonImage{}, domain.ErrPersonImageNotFound
	}
	image, err := s.creditImageBytes(ctx, kind, source)
	if err == nil && image == nil {
		err = domain.ErrPersonImageNotFound
	}
	return domain.PersonImage{JPEG: image, Revision: revision}, err
}
