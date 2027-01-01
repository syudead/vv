package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/syudead/vv/internal/domain"
)

// A filter, the current screen or a smart folder also names the peers' videos its screen lists, for a row that takes
// them (docs/design-docs/assistant.md#the-peers-videos). They are read through the runner, whose lists merge the
// nodes as the screens' do; any other row keeps this node's videos.

// peerListing is one page of listVideos, getSmartFolder or listSmartFolderItems.
type peerListing struct {
	Items      []peerListedItem `json:"items"`
	Total      int              `json:"total"`
	NextCursor string           `json:"nextCursor"`
}

// peerListedItem is a video of listVideos, or a smart folder's item holding one.
type peerListedItem struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Video *struct {
		ID    int64  `json:"id"`
		Title string `json:"title"`
	} `json:"video"`
}

func (d *planDraft) readsPeerVideos() bool { return d.t.runner != nil && d.row.RemoteVideos() }

// withPeerRuleVideos adds the peers' videos rule matches to ids, this node's. The merged list counts every node, so
// its first page tells when no peer has one.
func (d *planDraft) withPeerRuleVideos(
	ctx context.Context, rule domain.SmartRule, capped bool, ids []int64, local int,
) ([]int64, bool, error) {
	if !d.readsPeerVideos() {
		return ids, true, nil
	}
	args := ruleArgs(rule)
	for {
		page, ok, err := d.readListing(ctx, "listVideos", args)
		if !ok || err != nil {
			return nil, false, err
		}
		if capped && page.Total > domain.AssistantSelectionMax {
			return nil, false, domain.ErrAssistantTooManyVideos
		}
		ids = d.addListed(ids, page)
		if page.NextCursor == "" || page.Total <= local {
			return ids, true, nil
		}
		args["cursor"] = page.NextCursor
	}
}

// withPeerFolderVideos adds the peers' videos of the smart folders to ids, and every video of a peer's folder,
// which this node's store does not hold.
func (d *planDraft) withPeerFolderVideos(ctx context.Context, folders, ids []int64) ([]int64, bool, error) {
	if !d.readsPeerVideos() {
		return ids, true, nil
	}
	for _, folder := range folders {
		operation, args := "getSmartFolder", map[string]any{"id": folder}
		for {
			page, ok, err := d.readListing(ctx, operation, args)
			if !ok || err != nil {
				return nil, false, err
			}
			ids = d.addListed(ids, page)
			if len(ids) > domain.AssistantSelectionMax {
				return nil, false, domain.ErrAssistantTooManyVideos
			}
			if page.NextCursor == "" {
				break
			}
			operation, args["cursor"] = "listSmartFolderItems", page.NextCursor
		}
	}
	return ids, true, nil
}

// readListing reads one page of the operation; a refused read is the call's failure, so a change never leaves out a
// part of its target silently.
func (d *planDraft) readListing(ctx context.Context, operation string, args map[string]any) (peerListing, bool, error) {
	args["limit"] = statsPage
	encoded, _ := json.Marshal(args) // Plain values always encode.
	result, err := d.t.runner.Read(ctx, domain.AssistantRead{Operation: operation, Arguments: encoded})
	if ctx.Err() != nil {
		return peerListing{}, false, ctx.Err()
	}
	if err != nil {
		return peerListing{}, d.t.refuse("the target videos cannot be read: %s", readFailure(err)), nil
	}
	var page peerListing
	if err := json.Unmarshal(result.Body, &page); err != nil {
		return peerListing{}, false, fmt.Errorf("cannot read a page of the target videos: %w", err)
	}
	return page, true, nil
}

// addListed adds the page's videos ids lacks, keeping the titles of the peers'.
func (d *planDraft) addListed(ids []int64, page peerListing) []int64 {
	if d.peerTitles == nil {
		d.peerTitles = map[int64]string{}
	}
	known := make(map[int64]bool, len(ids))
	for _, id := range ids {
		known[id] = true
	}
	for _, item := range page.Items {
		id, title := item.ID, item.Title
		if item.Video != nil {
			id, title = item.Video.ID, item.Video.Title
		}
		if !domain.IsRemoteID(id) && item.Video == nil {
			continue
		}
		if domain.IsRemoteID(id) {
			d.peerTitles[id] = title
		}
		if !known[id] {
			known[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// listedVideos are the peers' videos of ids a listing already named, and the ids left to read.
func (d *planDraft) listedVideos(ids []int64) (listed []domain.Video, unread []int64) {
	unread = slices.Clone(ids)
	return listed, slices.DeleteFunc(unread, func(id int64) bool {
		title, ok := d.peerTitles[id]
		if ok {
			listed = append(listed, domain.Video{ID: id, UserKey: domain.AssistantRemoteVideoKey(id), Title: title})
		}
		return ok
	})
}
