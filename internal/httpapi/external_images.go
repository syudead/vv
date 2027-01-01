package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"

	"github.com/syudead/vv/internal/domain"
	"github.com/syudead/vv/internal/httpapi/extgen"
)

// Images arrive as Base64 in JSON, so REST and MCP share one body; they take the path of the screens' uploads, whose
// buffer budget and detached timeout apply here too.

func (e *externalServer) SetVideoImage(w http.ResponseWriter, r *http.Request) {
	if e.s.thumbnailUploads == nil || e.s.externalVideos == nil {
		e.internalError(w, "Thumbnail uploads are not configured.", nil)
		return
	}
	release, ok := e.reserveUpload(r)
	if !ok {
		return
	}
	defer release()
	var body extgen.VideoImageRequest
	fields, ok := e.readJSONBodyFields(w, r, &body)
	if !ok || !e.requireProperties(w, fields, "video", "image") {
		return
	}
	ref, ok := externalVideoRef(body.Video)
	if !ok {
		e.invalidRequest(w, nil, "The video must have exactly one of id, contentKey and path.")
		return
	}
	videos := []extgen.VideoRef{body.Video}
	slot, ok := peerVideos(e, w, r, videos, func(video *extgen.VideoRef) *extgen.VideoRef { return video })
	if !ok {
		return
	}
	if slot != 0 {
		body.Video = videos[0]
		forwardExternal(e, w, r, externalForward{slot: slot, path: "/video-images", body: body}, rewriteExternalVideoImage)
		return
	}
	image, ok := e.decodeImage(w, body.Image)
	if !ok {
		return
	}
	fit := domain.ThumbnailFill
	if body.Fit != nil {
		if !body.Fit.Valid() {
			e.invalidRequest(w, nil, "fit must be fill or whole.")
			return
		}
		fit = domain.ThumbnailFit(*body.Fit)
	}
	found, err := e.s.externalVideos.LookupExternalVideo(r.Context(), ref)
	if err != nil {
		e.writeImageError(w, extgen.VideoNotFound, "The video is not in the library.", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), thumbnailUploadTimeout)
	defer cancel()
	saved, err := e.s.thumbnailUploads.UploadThumbnailImage(ctx, found.Video.ID, found.Video.ContentKey, image, fit)
	if err != nil {
		e.writeImageError(w, extgen.VideoNotFound, "The video is not in the library.", err)
		return
	}
	writeExternalBody(w, e.s, extgen.VideoImageResponse{
		Video: extgen.VideoTagsVideo{Id: saved.ID, ContentKey: saved.ContentKey},
	})
}

func (e *externalServer) GetPersonImage(w http.ResponseWriter, r *http.Request, params extgen.GetPersonImageParams) {
	e.getCreditImage(w, r, externalPeople, params.Id)
}

func (e *externalServer) GetOrganizationImage(w http.ResponseWriter, r *http.Request, params extgen.GetOrganizationImageParams) {
	e.getCreditImage(w, r, externalOrganizations, params.Id)
}

func (e *externalServer) getCreditImage(w http.ResponseWriter, r *http.Request, api externalCreditKind, id int64) {
	if e.s.personImages == nil {
		e.internalError(w, "Person images are not configured.", nil)
		return
	}
	image, err := e.s.personImages.CreditImage(r.Context(), api.kind, id)
	if err != nil {
		e.writeImageError(w, api.notFound, "The "+string(api.kind)+" was not found.", err)
		return
	}
	e.s.writeCreditImage(w, r, api.kind, id, image)
}

func (e *externalServer) SetPersonImage(w http.ResponseWriter, r *http.Request) {
	e.setCreditImage(w, r, externalPeople)
}

func (e *externalServer) SetOrganizationImage(w http.ResponseWriter, r *http.Request) {
	e.setCreditImage(w, r, externalOrganizations)
}

// setCreditImage removes the image on null; removing a missing image is a no-op.
func (e *externalServer) setCreditImage(w http.ResponseWriter, r *http.Request, api externalCreditKind) {
	if e.s.personImages == nil {
		e.internalError(w, "Person images are not configured.", nil)
		return
	}
	release, ok := e.reserveUpload(r)
	if !ok {
		return
	}
	defer release()
	var body extgen.CreditImageRequest
	fields, ok := e.readJSONBodyFields(w, r, &body)
	if !ok || !e.requireProperties(w, fields, "id") {
		return
	}
	if !fields.has("image") {
		e.invalidRequest(w, nil, "image is required; null removes the image.")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), thumbnailUploadTimeout)
	defer cancel()
	var credit domain.Credit
	var err error
	if body.Image == nil {
		credit, err = e.s.personImages.DeleteCreditImage(ctx, api.kind, body.Id)
	} else {
		image, ok := e.decodeImage(w, *body.Image)
		if !ok {
			return
		}
		credit, err = e.s.personImages.UploadCreditImage(ctx, api.kind, body.Id, image)
	}
	if err != nil {
		e.writeImageError(w, api.notFound, "The "+string(api.kind)+" was not found.", err)
		return
	}
	e.s.shareCreditImage(r.Context(), api.kind, credit)
	writeExternalBody(w, e.s, api.one(credit))
}

// ReframePersonImage carries no image, so it takes no upload budget.
func (e *externalServer) ReframePersonImage(w http.ResponseWriter, r *http.Request) {
	if e.s.personImages == nil {
		e.internalError(w, "Person images are not configured.", nil)
		return
	}
	var body extgen.PersonImageReframeRequest
	fields, ok := e.readJSONBodyFields(w, r, &body)
	if !ok || !e.requireProperties(w, fields, "id") {
		return
	}
	frame := domain.WidestPortrait
	for _, given := range []struct{ value, target *float64 }{
		{body.X, &frame.X}, {body.Y, &frame.Y}, {body.Width, &frame.Width},
	} {
		if given.value != nil {
			*given.target = *given.value
		}
	}
	if !frame.Valid() {
		e.invalidRequest(w, nil, "x and y must be from 0 to 1, and width over 0 and at most 1. Nothing was changed.")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), thumbnailUploadTimeout)
	defer cancel()
	credit, err := e.s.personImages.ReframePersonImage(ctx, body.Id, frame)
	if err != nil {
		e.writeImageError(w, externalPeople.notFound, "The person was not found.", err)
		return
	}
	e.s.shareCreditImage(r.Context(), externalPeople.kind, credit)
	writeExternalBody(w, e.s, externalPeople.one(credit))
}

// reserveUpload waits for body memory from the budget the screens' uploads share; false means the client left.
func (e *externalServer) reserveUpload(r *http.Request) (release func(), ok bool) {
	weight := thumbnailUploadWeight(r)
	if err := e.s.thumbnailUploadBuffers.Acquire(r.Context(), weight); err != nil {
		return nil, false
	}
	return func() { e.s.thumbnailUploadBuffers.Release(weight) }, true
}

func (e *externalServer) decodeImage(w http.ResponseWriter, encoded string) ([]byte, bool) {
	image, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		reason := extgen.ImageInvalid
		e.invalidRequest(w, &reason, "image must be standard Base64. Nothing was changed.")
		return nil, false
	}
	return image, true
}

func (e *externalServer) writeImageError(w http.ResponseWriter, notFound extgen.ErrorReason, missing string, err error) {
	var tooLarge *domain.ThumbnailUploadTooLargeError
	switch {
	case errors.As(err, &tooLarge):
		e.invalidRequestLimit(w, extgen.ImageTooLarge, tooLarge.Limit, thumbnailTooLargeMessage(tooLarge.Limit))
	case errors.Is(err, domain.ErrThumbnailUploadInvalid), errors.Is(err, domain.ErrPersonImageInvalid),
		errors.Is(err, domain.ErrThumbnailImageInvalid):
		reason := extgen.ImageInvalid
		e.invalidRequest(w, &reason, "The image must be a readable PNG, JPEG or still WebP of at most 120 megapixels.")
	case errors.Is(err, domain.ErrPersonImageNotFound):
		reason := extgen.ImageNotFound
		writeExternalError(w, e.s, http.StatusNotFound, extgen.Error{
			Code: extgen.ErrorCodeNotFound, Reason: &reason, Message: "No image is stored.",
		})
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrContentChanged):
		writeExternalError(w, e.s, http.StatusNotFound, extgen.Error{
			Code: extgen.ErrorCodeNotFound, Reason: &notFound, Message: missing,
		})
	default:
		e.internalError(w, "Could not read or change the image.", err)
	}
}
