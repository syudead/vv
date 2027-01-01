package app

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

// fakeFolders answers this node's videos of a smart folder.
type fakeFolders map[int64][]int64

func (f fakeFolders) SmartFolderVideoIDs(_ context.Context, ids []int64) ([]int64, error) {
	var out []int64
	for _, id := range ids {
		out = append(out, f[id]...)
	}
	return out, nil
}

const addLiveTag = `{"target":%s,"tagNames":["ライブ"]}`

// newListedPeerFixture lists clip 7 of this node, and the peer's clip behind a cursor.
func newListedPeerFixture(t *testing.T, replies ...domain.ChatReply) *writeFixture {
	t.Helper()
	f := newPeerVideoFixture(t, replies...)
	local := domain.Video{ID: 7, UserKey: "key-7", Title: "Clip 7"}
	f.a.videos = &fakeLibraryVideos{videos: map[int64]domain.Video{7: local}, items: []domain.Video{local}, total: 1}
	f.a.smartFolders = fakeFolders{3: {7}}
	f.runner.pages = map[string]string{
		"":  `{"items":[{"id":7,"title":"Clip 7"}],"total":2,"nextCursor":"n"}`,
		"n": `{"items":[{"id":1099511627818,"title":"Peer clip"}],"total":2}`,
	}
	f.runner.bodies["getSmartFolder"] = `{"items":[{"kind":"smartFolder","smartFolder":{"id":4}},
		{"kind":"video","video":{"id":7,"title":"Clip 7"}}],"nextCursor":"n"}`
	f.runner.bodies["listSmartFolderItems"] = `{"items":[{"kind":"video","video":{"id":1099511627818,"title":"Peer clip"}}]}`
	return f
}

func (f *writeFixture) readCount(operation string) int {
	n := 0
	for _, read := range f.runner.reads {
		if read.Operation == operation {
			n++
		}
	}
	return n
}

func TestListedTargetsIncludeThePeersVideos(t *testing.T) {
	library := domain.AssistantTurnContext{Route: domain.AssistantRouteLibrary}
	for name, c := range map[string]struct {
		target string
		screen domain.AssistantTurnContext
		args   string
	}{
		"library screen": {target: `{"kind":"current"}`, screen: library},
		"tag screen": {
			target: `{"kind":"current"}`, args: `"tag":[1]`,
			screen: domain.AssistantTurnContext{Route: domain.AssistantRouteTag, RouteID: 1},
		},
		"filter": {target: `{"kind":"filter","filter":{"q":"clip"}}`, args: `"query":"clip"`, screen: library},
		"smart folder screen": {
			target: `{"kind":"current"}`, screen: domain.AssistantTurnContext{Route: domain.AssistantRouteSmartFolder, RouteID: 3},
		},
		"the peer's smart folder selected": {
			target: `{"kind":"selection"}`,
			screen: domain.AssistantTurnContext{
				Route: domain.AssistantRouteLibrary, SelectedSmartFolderIDs: []int64{domain.RemoteID(1, 3)},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newListedPeerFixture(t, calls(toolCall("updateVideoTags__add", fmt.Sprintf(addLiveTag, c.target))), text("提案しました。"))

			turn := f.runIn(t, 0, "全部にライブタグを付けて", c.screen)

			if len(f.store.plans) != 1 {
				t.Fatalf("turn = %+v, plans = %+v; want one step", turn, f.store.plans)
			}
			got := f.store.plans[0].Targets.VideoKeys
			if !slices.Equal(got, []string{"key-7", domain.AssistantRemoteVideoKey(peerClip)}) {
				t.Fatalf("targets = %v; want both nodes' videos", got)
			}
			if slices.ContainsFunc(f.runner.reads, func(read domain.AssistantRead) bool { return !read.WholeList }) {
				t.Errorf("reads = %+v; want each to refuse a partial list", f.runner.reads)
			}
			if f.readCount("getVideo") != 0 {
				t.Error("a listed video was read again one by one")
			}
			if c.args != "" && !strings.Contains(string(f.runner.reads[0].Arguments), c.args) {
				t.Errorf("listing arguments = %s, want %s", f.runner.reads[0].Arguments, c.args)
			}
		})
	}
}

func TestListedTargetOfAnOperationWithoutPeerVideosStaysOnThisNode(t *testing.T) {
	f := newListedPeerFixture(t, calls(toolCall("reprobeVideo", `{"target":{"kind":"current"}}`)), text("提案しました。"))

	f.runIn(t, 0, "読み直して", domain.AssistantTurnContext{Route: domain.AssistantRouteLibrary})

	if len(f.store.plans) != 1 || !slices.Equal(f.store.plans[0].Targets.VideoKeys, []string{"key-7"}) {
		t.Fatalf("plans = %+v; want this node's video", f.store.plans)
	}
}

// A listing that fails or is too long must not leave a step on a part of the target.
func TestUnreadListingProposesNothing(t *testing.T) {
	for name, c := range map[string]struct{ q, page string }{
		"refused read":             {q: "bad"},
		"more than the limit":      {q: "clip", page: `{"items":[],"total":20001}`},
		"answer that is no object": {q: "clip", page: `[`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newListedPeerFixture(t, calls(toolCall("updateVideoTags__add",
				fmt.Sprintf(addLiveTag, `{"kind":"filter","filter":{"q":"`+c.q+`"}}`))), text("できません。"))
			f.runner.pages[""] = c.page

			turn := f.runIn(t, 0, "付けて", domain.AssistantTurnContext{Route: domain.AssistantRouteLibrary})

			if len(f.store.plans) != 0 {
				t.Fatalf("turn = %+v, plans = %+v; want no step", turn, f.store.plans)
			}
		})
	}
}

// A folder lists a group's members by id alone: all are targets, and only the titles the proposal shows are read.
func TestPeerSmartFolderTargetIncludesItsGroupsMembers(t *testing.T) {
	f := newListedPeerFixture(t, calls(toolCall("updateVideoTags__add", fmt.Sprintf(addLiveTag, `{"kind":"current"}`))), text("提案しました。"))
	var members, want []string
	for i := range int64(assistantCardVideos + 2) {
		id := domain.RemoteID(1, 100+i)
		members = append(members, strconv.FormatInt(id, 10))
		want = append(want, domain.AssistantRemoteVideoKey(id))
	}
	f.runner.bodies["getSmartFolder"] = `{"items":[{"kind":"group","group":{"id":9,"name":"Group","videoIds":[` +
		strings.Join(members, ",") + `]}}]}`

	f.runIn(t, 0, "付けて", domain.AssistantTurnContext{Route: domain.AssistantRouteSmartFolder, RouteID: domain.RemoteID(1, 3)})

	if len(f.store.plans) != 1 || !slices.Equal(f.store.plans[0].Targets.VideoKeys, want) {
		t.Fatalf("plans = %+v; want every member", f.store.plans)
	}
	if got := f.store.plans[0].Targets.Labels[0].Name; got != "Peer clip" || f.readCount("getVideo") != assistantCardVideos {
		t.Errorf("first label = %q after %d reads; want the member's title and %d reads", got, f.readCount("getVideo"), assistantCardVideos)
	}
}

// The limit applies to the videos a filter leaves, not to the folder it narrows.
func TestFilterNarrowsASmartFolderPastTheLimit(t *testing.T) {
	f := newListedPeerFixture(t, calls(toolCall("updateVideoTags__add",
		fmt.Sprintf(addLiveTag, `{"kind":"current","filter":{"q":"clip"}}`))), text("提案しました。"))
	members := make([]int64, domain.AssistantSelectionMax+1)
	for i := range members {
		members[i] = int64(i + 1)
	}
	f.a.smartFolders = fakeFolders{3: members}

	f.runIn(t, 0, "付けて", domain.AssistantTurnContext{Route: domain.AssistantRouteSmartFolder, RouteID: 3})

	if len(f.store.plans) != 1 || !slices.Equal(f.store.plans[0].Targets.VideoKeys, []string{"key-7", domain.AssistantRemoteVideoKey(peerClip)}) {
		t.Fatalf("plans = %+v; want the two videos the filter leaves", f.store.plans)
	}
}

// The store ignores a tag id it does not know, so the page of a tag only the peer has once took the whole library.
func TestPeerTagScreenTargetsNoneOfThisNodesVideos(t *testing.T) {
	peerTag := domain.AssistantTurnContext{Route: domain.AssistantRouteTag, RouteID: domain.RemoteID(1, 5)}
	for call, want := range map[string][]string{
		"updateVideoTags__add": {domain.AssistantRemoteVideoKey(peerClip), domain.AssistantRemoteVideoKey(peerClip + 1)},
		"reprobeVideo":         nil,
	} {
		t.Run(call, func(t *testing.T) {
			arguments := `{"target":{"kind":"current"}}`
			if call != "reprobeVideo" {
				arguments = fmt.Sprintf(addLiveTag, `{"kind":"current"}`)
			}
			f := newListedPeerFixture(t, calls(toolCall(call, arguments)), text("提案しました。"))
			f.a.videos.(*fakeLibraryVideos).total = 500
			f.runner.pages[""] = `{"items":[{"id":1099511627818,"title":"Peer clip"}],"total":2,"nextCursor":"n"}`
			f.runner.pages["n"] = `{"items":[{"id":1099511627819,"title":"Peer clip 2"}],"total":2}`

			f.runIn(t, 0, "全部", peerTag)

			var got []string
			for _, plan := range f.store.plans {
				got = append(got, plan.Targets.VideoKeys...)
			}
			if !slices.Equal(got, want) {
				t.Errorf("targets = %v, want %v", got, want)
			}
		})
	}
}

// A filter takes a longer search than a list does, which the listing would refuse.
func TestFilterLongerThanAListTakesKeepsThisNodesVideos(t *testing.T) {
	q := strings.Repeat("あ", domain.ListMaxQueryLength+1)
	f := newListedPeerFixture(t, calls(toolCall("updateVideoTags__add",
		fmt.Sprintf(addLiveTag, `{"kind":"filter","filter":{"q":"`+q+`"}}`))), text("提案しました。"))

	f.runIn(t, 0, "付けて", domain.AssistantTurnContext{Route: domain.AssistantRouteLibrary})

	if len(f.store.plans) != 1 || !slices.Equal(f.store.plans[0].Targets.VideoKeys, []string{"key-7"}) || f.readCount("listVideos") != 0 {
		t.Fatalf("plans = %+v; want this node's video without a listing", f.store.plans)
	}
}
