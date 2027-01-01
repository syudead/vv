package app

import (
	"context"
	"encoding/json"
	"fmt"
	"unicode/utf8"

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

// peerListedItem is a video of listVideos, or a smart folder's item holding a video or a group.
type peerListedItem struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Video *struct {
		ID    int64  `json:"id"`
		Title string `json:"title"`
	} `json:"video"`
	// Group stands for all its members, as this node's folders expand a listed group.
	Group *struct {
		Name     string  `json:"name"`
		VideoIDs []int64 `json:"videoIds"`
	} `json:"group"`
}

// peerTitle names a peer's video a listing holds. A group lists its members without their titles, so they carry the
// group's name.
type peerTitle struct {
	name    string
	ofGroup bool
}

func (d *planDraft) readsPeerVideos() bool { return d.t.runner != nil && d.row.RemoteVideos() }

// withPeerRuleVideos adds the peers' videos rule matches to ids, this node's. The merged list counts every node, so
// its first page tells when no peer has one. A search longer than a list takes matches none of the peers', as in a
// smart folder.
func (d *planDraft) withPeerRuleVideos(
	ctx context.Context, rule domain.SmartRule, capped bool, ids []int64, local int,
) ([]int64, bool, error) {
	if !d.readsPeerVideos() || utf8.RuneCountInString(rule.Q) > domain.ListMaxQueryLength {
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
// which this node's store does not hold. A filter may still narrow them, so the caller checks the limit.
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
	result, err := d.t.runner.Read(ctx, domain.AssistantRead{Operation: operation, Arguments: encoded, WholeList: true})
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

// addListed adds the page's videos ids lacks, keeping the titles of the peers'. listVideos adds the peers' alone, as
// ids already has this node's.
func (d *planDraft) addListed(ids []int64, page peerListing) []int64 {
	if d.peerTitles == nil {
		d.peerTitles = map[int64]peerTitle{}
	}
	known := make(map[int64]bool, len(ids))
	for _, id := range ids {
		known[id] = true
	}
	add := func(id int64, title peerTitle) {
		if held, ok := d.peerTitles[id]; domain.IsRemoteID(id) && (!ok || held.ofGroup) {
			d.peerTitles[id] = title
		}
		if !known[id] {
			known[id] = true
			ids = append(ids, id)
		}
	}
	for _, item := range page.Items {
		switch {
		case item.Video != nil:
			add(item.Video.ID, peerTitle{name: item.Video.Title})
		case item.Group != nil:
			for _, id := range item.Group.VideoIDs {
				add(id, peerTitle{name: item.Group.Name, ofGroup: true})
			}
		case domain.IsRemoteID(item.ID):
			add(item.ID, peerTitle{name: item.Title})
		}
	}
	return ids
}

// listedVideos are the peers' videos of ids a listing already named, and the ids left to read. A group's member is
// read only among the first, whose titles the proposal shows.
func (d *planDraft) listedVideos(ids []int64) (listed []domain.Video, unread []int64) {
	for i, id := range ids {
		title, ok := d.peerTitles[id]
		if !ok || (title.ofGroup && i < assistantCardVideos) {
			unread = append(unread, id)
			continue
		}
		listed = append(listed, domain.Video{ID: id, UserKey: domain.AssistantRemoteVideoKey(id), Title: title.name})
	}
	return listed, unread
}
